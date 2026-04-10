package main

import (
	"archive/zip"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

type progressState struct {
	Phase   string
	Current int
	Total   int
	Detail  string
}

type archiveFile struct {
	sourcePath  string
	archiveName string
	info        os.FileInfo
}

type imageRenamePlan struct {
	oldPath  string
	tempPath string
	newPath  string
}

type dirRenamePlan struct {
	oldPath  string
	tempPath string
	newPath  string
}

type imageSource struct {
	path string
	dir  string
	base string
	ext  string
	stem string
}

type archiveTracker struct {
	archivedDirs map[string]struct{}
}

type retryLaterError struct {
	detail string
}

func (e retryLaterError) Error() string {
	if e.detail == "" {
		return "retry later"
	}
	return e.detail
}

func newRetryLaterError(detail string, err error) error {
	if detail == "" {
		detail = err.Error()
	}
	if err != nil {
		return retryLaterError{detail: detail + ": " + err.Error()}
	}
	return retryLaterError{detail: detail}
}

func markArchivedDir(tracker *archiveTracker, dir string) {
	if tracker == nil {
		return
	}
	if tracker.archivedDirs == nil {
		tracker.archivedDirs = make(map[string]struct{})
	}
	tracker.archivedDirs[filepath.Clean(dir)] = struct{}{}
}

func removeArchivedDir(tracker *archiveTracker, dir string) error {
	if tracker != nil {
		if _, ok := tracker.archivedDirs[filepath.Clean(dir)]; ok {
			return forceRemoveAll(dir)
		}
	}
	return os.RemoveAll(dir)
}

func forceRemoveAll(root string) error {
	if err := os.RemoveAll(root); err == nil {
		return nil
	}

	if _, err := os.Lstat(root); os.IsNotExist(err) {
		return nil
	}

	var paths []string
	if err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		paths = append(paths, path)
		return nil
	}); err != nil {
		return err
	}

	sort.Slice(paths, func(i, j int) bool {
		di := strings.Count(filepath.Clean(paths[i]), string(os.PathSeparator))
		dj := strings.Count(filepath.Clean(paths[j]), string(os.PathSeparator))
		if di == dj {
			return paths[i] > paths[j]
		}
		return di > dj
	})

	for _, path := range paths {
		_ = os.Chmod(path, 0o777)
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			continue
		}
	}

	if err := os.Remove(root); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func removeEmptySubdirs(root string) error {
	var dirs []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && path != root {
			dirs = append(dirs, path)
		}
		return nil
	})
	if err != nil {
		return err
	}

	sort.Slice(dirs, func(i, j int) bool {
		di := strings.Count(filepath.Clean(dirs[i]), string(os.PathSeparator))
		dj := strings.Count(filepath.Clean(dirs[j]), string(os.PathSeparator))
		if di == dj {
			return dirs[i] < dirs[j]
		}
		return di > dj
	})

	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) || isRetryableArchiveFileError(err) {
				continue
			}
			return err
		}
		if len(entries) == 0 {
			_ = os.Remove(dir)
		}
	}

	return nil
}

func processWorkspace(root string, progress func(progressState)) (string, error) {
	tracker := &archiveTracker{
		archivedDirs: make(map[string]struct{}),
	}
	if progress != nil {
		progress(progressState{Phase: "prepare", Detail: "准备开始"})
	}

	targets, err := collectLeafTargets(root, progress)
	if err != nil {
		return "", err
	}

	var archivedDirs int
	var archivedFiles int
	var renamedFiles int

	sort.Slice(targets, func(i, j int) bool {
		di := strings.Count(filepath.Clean(targets[i]), string(os.PathSeparator))
		dj := strings.Count(filepath.Clean(targets[j]), string(os.PathSeparator))
		if di == dj {
			return targets[i] < targets[j]
		}
		return di > dj
	})

	type targetInfo struct {
		path  string
		files int
	}

	infos := make([]targetInfo, 0, len(targets))
	pendingInfos := make([]targetInfo, 0)
	pendingTargets := make([]string, 0)
	totalFiles := 0
	for _, dir := range targets {
		n, err := countRegularFiles(dir)
		if err != nil {
			var retryErr retryLaterError
			if errors.As(err, &retryErr) {
				pendingTargets = append(pendingTargets, dir)
				continue
			}
			return "", err
		}
		if n > 0 {
			infos = append(infos, targetInfo{path: dir, files: n})
			totalFiles += n
		}
	}

	if totalFiles > 0 {
		if progress != nil {
			progress(progressState{Phase: "archive", Current: 0, Total: totalFiles, Detail: "开始压缩"})
		}
		done := 0
		for _, item := range infos {
			if err := archiveDirAsCBZ(tracker, item.path, func(current, total int, detail string) {
				if progress != nil {
					progress(progressState{Phase: "archive", Current: done + current, Total: totalFiles, Detail: detail})
				}
			}); err != nil {
				var retryErr retryLaterError
				if errors.As(err, &retryErr) {
					pendingInfos = append(pendingInfos, item)
					continue
				}
				return "", err
			}
			done += item.files
			archivedDirs++
			archivedFiles += item.files
			if progress != nil {
				progress(progressState{Phase: "archive", Current: done, Total: totalFiles, Detail: filepath.Base(item.path) + " 已完成"})
			}
		}
	} else if progress != nil {
		progress(progressState{Phase: "archive", Current: 0, Total: 0, Detail: "没有需要压缩的目录"})
	}

	if len(pendingTargets) > 0 {
		for _, dir := range pendingTargets {
			n, err := countRegularFiles(dir)
			if err != nil {
				var retryErr retryLaterError
				if errors.As(err, &retryErr) {
					continue
				}
				return "", err
			}
			if n > 0 {
				pendingInfos = append(pendingInfos, targetInfo{path: dir, files: n})
				totalFiles += n
			}
		}
	}

	if len(pendingInfos) > 0 {
		if err := removeEmptySubdirs(root); err != nil {
			return "", err
		}
	}

	if len(pendingInfos) > 0 {
		if progress != nil {
			progress(progressState{Phase: "archive", Current: 0, Total: totalFiles, Detail: "重试占用目录"})
		}
		retryTotal := len(pendingInfos)
		retryDone := 0
		remaining := make([]targetInfo, 0)
		for _, item := range pendingInfos {
			if err := archiveDirAsCBZ(tracker, item.path, func(current, total int, detail string) {
				if progress != nil {
					progress(progressState{Phase: "archive", Current: retryDone + current, Total: retryTotal, Detail: detail})
				}
			}); err != nil {
				var retryErr retryLaterError
				if errors.As(err, &retryErr) {
					remaining = append(remaining, item)
					continue
				}
				return "", err
			}
			retryDone++
			archivedDirs++
			archivedFiles += item.files
			if progress != nil {
				progress(progressState{Phase: "archive", Current: retryDone, Total: retryTotal, Detail: filepath.Base(item.path) + " 已完成"})
			}
		}
		if len(remaining) > 0 && progress != nil {
			progress(progressState{Phase: "done", Current: 1, Total: 1, Detail: fmt.Sprintf("已跳过 %d 个仍被占用的目录", len(remaining))})
		}
	}

	if progress != nil {
		progress(progressState{Phase: "rename", Current: 0, Total: 0, Detail: "开始重命名 zip"})
	}
	renamedFiles, err = renameSiblingZipFiles(root, func(current, total int, detail string) {
		if progress != nil {
			progress(progressState{Phase: "rename", Current: current, Total: total, Detail: detail})
		}
	})
	if err != nil {
		return "", err
	}
	truncatedFiles, err := normalizeCBZFileNames(root, func(current, total int, detail string) {
		if progress != nil {
			progress(progressState{Phase: "rename", Current: current, Total: total, Detail: detail})
		}
	})
	if err != nil {
		return "", err
	}
	renamedFiles += truncatedFiles

	if archivedDirs == 0 && renamedFiles == 0 {
		if progress != nil {
			progress(progressState{Phase: "done", Current: 1, Total: 1, Detail: "未发现包含图片的子目录，也没有可重命名的 zip 文件"})
		}
		return "未发现包含图片的子目录，也没有可重命名的 zip 文件", nil
	}

	if progress != nil {
		progress(progressState{Phase: "done", Current: 1, Total: 1, Detail: "处理完成"})
	}

	if renamedFiles > 0 {
		return fmt.Sprintf("完成：%d 个目录，%d 个文件，另重命名 %d 个 zip 文件", archivedDirs, archivedFiles, renamedFiles), nil
	}
	return fmt.Sprintf("完成：%d 个目录，%d 个文件", archivedDirs, archivedFiles), nil
}

func collectLeafTargets(root string, progress func(progressState)) ([]string, error) {
	var targets []string
	scanned := 0
	_, err := walkLeafTargets(root, root, &targets, progress, &scanned)
	return targets, err
}

func walkLeafTargets(root, dir string, targets *[]string, progress func(progressState), scanned *int) (bool, error) {
	*scanned = *scanned + 1
	if progress != nil {
		progress(progressState{Phase: "scan", Current: *scanned, Total: 0, Detail: dir})
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}

	hasImage := false
	hasImageChild := false
	for _, entry := range entries {
		if entry.IsDir() {
			ok, err := walkLeafTargets(root, filepath.Join(dir, entry.Name()), targets, progress, scanned)
			if err != nil {
				return false, err
			}
			if ok {
				hasImageChild = true
			}
			continue
		}
		if isImageFile(entry.Name()) {
			hasImage = true
		}
	}

	if dir != root && hasImage && !hasImageChild {
		*targets = append(*targets, dir)
	}
	return hasImage || hasImageChild, nil
}

func countRegularFiles(dir string) (int, error) {
	n := 0
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if isRetryableArchiveFileError(err) {
				return newRetryLaterError(path, err)
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			if isRetryableArchiveFileError(err) {
				return newRetryLaterError(path, err)
			}
			return err
		}
		if info.Mode().IsRegular() {
			n++
		}
		return nil
	})
	return n, err
}

func archiveDirAsCBZ(tracker *archiveTracker, dir string, progress func(done, total int, detail string)) error {
	parent := filepath.Dir(dir)
	base := filepath.Base(dir)
	tmpZipPath := filepath.Join(parent, base+".zip.tmp")
	cbzPath := filepath.Join(parent, base+".cbz")

	_ = os.Remove(tmpZipPath)

	plans, err := collectImageRenamePlans(dir)
	if err != nil {
		return err
	}
	if err := applyImageRenamePlans(plans, progress); err != nil {
		return err
	}

	dirPlans, err := collectDirRenamePlans(dir)
	if err != nil {
		rollbackImageRename(plans, len(plans), len(plans))
		return err
	}
	if err := applyDirRenamePlans(dirPlans, progress); err != nil {
		rollbackDirectoryRename(dirPlans, len(dirPlans), len(dirPlans))
		rollbackImageRename(plans, len(plans), len(plans))
		return err
	}

	files, err := collectArchiveFiles(dir)
	if err != nil {
		rollbackDirectoryRename(dirPlans, len(dirPlans), len(dirPlans))
		rollbackImageRename(plans, len(plans), len(plans))
		return err
	}

	file, err := os.Create(tmpZipPath)
	if err != nil {
		rollbackDirectoryRename(dirPlans, len(dirPlans), len(dirPlans))
		rollbackImageRename(plans, len(plans), len(plans))
		return err
	}
	zw := zip.NewWriter(file)

	done := 0
	totalFiles := len(files)
	pending := make([]archiveFile, 0)
	for _, item := range files {
		if err := addStoredFile(zw, item.sourcePath, item.archiveName, item.info); err != nil {
			if isRetryableArchiveFileError(err) {
				pending = append(pending, item)
				continue
			}
			_ = zw.Close()
			_ = file.Close()
			_ = os.Remove(tmpZipPath)
			rollbackDirectoryRename(dirPlans, len(dirPlans), len(dirPlans))
			rollbackImageRename(plans, len(plans), len(plans))
			return err
		}
		done++
		if progress != nil {
			progress(done, totalFiles, item.archiveName)
		}
	}

	if len(pending) > 0 {
		if progress != nil {
			progress(done, totalFiles, "重试被占用文件")
		}
		retryPending := pending[:0]
		for _, item := range pending {
			if err := addStoredFile(zw, item.sourcePath, item.archiveName, item.info); err != nil {
				if isRetryableArchiveFileError(err) {
					retryPending = append(retryPending, item)
					continue
				}
				_ = zw.Close()
				_ = file.Close()
				_ = os.Remove(tmpZipPath)
				rollbackDirectoryRename(dirPlans, len(dirPlans), len(dirPlans))
				rollbackImageRename(plans, len(plans), len(plans))
				return err
			}
			done++
			if progress != nil {
				progress(done, totalFiles, item.archiveName)
			}
		}
		if len(retryPending) > 0 {
			_ = zw.Close()
			_ = file.Close()
			_ = os.Remove(tmpZipPath)
			rollbackDirectoryRename(dirPlans, len(dirPlans), len(dirPlans))
			rollbackImageRename(plans, len(plans), len(plans))
			return retryLaterError{detail: fmt.Sprintf("文件仍被占用：%s", retryPending[0].archiveName)}
		}
	}

	if closeErr := zw.Close(); err == nil {
		err = closeErr
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(tmpZipPath)
		rollbackDirectoryRename(dirPlans, len(dirPlans), len(dirPlans))
		rollbackImageRename(plans, len(plans), len(plans))
		return err
	}
	if err := replacePath(tmpZipPath, cbzPath); err != nil {
		_ = os.Remove(tmpZipPath)
		rollbackDirectoryRename(dirPlans, len(dirPlans), len(dirPlans))
		rollbackImageRename(plans, len(plans), len(plans))
		return err
	}
	if progress != nil {
		progress(totalFiles, totalFiles, "删除原目录")
	}
	markArchivedDir(tracker, dir)
	if err := removeArchivedDir(tracker, dir); err != nil {
		rollbackDirectoryRename(dirPlans, len(dirPlans), len(dirPlans))
		rollbackImageRename(plans, len(plans), len(plans))
		return err
	}
	return nil
}

func renameSiblingZipFiles(root string, progress func(done, total int, detail string)) (int, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0, err
	}

	zipEntries := make([]os.DirEntry, 0)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if strings.ToLower(filepath.Ext(entry.Name())) == ".zip" {
			zipEntries = append(zipEntries, entry)
		}
	}

	total := len(zipEntries)
	renamed := 0
	for i, entry := range zipEntries {
		oldPath := filepath.Join(root, entry.Name())
		newPath := filepath.Join(root, cbzFileName(entry.Name()))
		if err := replacePath(oldPath, newPath); err != nil {
			return renamed, err
		}
		renamed++
		if progress != nil {
			progress(i+1, total, entry.Name())
		}
	}
	return renamed, nil
}

func normalizeCBZFileNames(root string, progress func(done, total int, detail string)) (int, error) {
	var cbzPaths []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if strings.ToLower(filepath.Ext(d.Name())) == ".cbz" {
			cbzPaths = append(cbzPaths, path)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}

	total := len(cbzPaths)
	renamed := 0
	for i, oldPath := range cbzPaths {
		newName := cbzFileName(filepath.Base(oldPath))
		newPath := filepath.Join(filepath.Dir(oldPath), newName)
		if samePath(oldPath, newPath) {
			continue
		}
		if err := replacePath(oldPath, newPath); err != nil {
			return renamed, err
		}
		renamed++
		if progress != nil {
			progress(i+1, total, filepath.Base(oldPath))
		}
	}
	return renamed, nil
}

func collectDirRenamePlans(root string) ([]dirRenamePlan, error) {
	var dirs []string

	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && path != root {
			dirs = append(dirs, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Slice(dirs, func(i, j int) bool {
		di := strings.Count(filepath.Clean(dirs[i]), string(os.PathSeparator))
		dj := strings.Count(filepath.Clean(dirs[j]), string(os.PathSeparator))
		if di == dj {
			return dirs[i] < dirs[j]
		}
		return di > dj
	})

	reserved := make(map[string]map[string]struct{})
	plans := make([]dirRenamePlan, 0, len(dirs))
	for i, oldPath := range dirs {
		parent := filepath.Dir(oldPath)
		base := filepath.Base(oldPath)
		newBase := sanitizeZipDirName(base)
		if newBase == base {
			continue
		}
		newBase = uniqueZipDirName(parent, oldPath, newBase, reserved)
		newPath := filepath.Join(parent, newBase)
		if samePath(oldPath, newPath) {
			continue
		}
		plans = append(plans, dirRenamePlan{
			oldPath:  oldPath,
			tempPath: uniqueTempPath(parent, base, i),
			newPath:  newPath,
		})
	}

	return plans, nil
}

func applyDirRenamePlans(plans []dirRenamePlan, progress func(done, total int, detail string)) error {
	if len(plans) == 0 {
		return nil
	}

	if progress != nil {
		progress(0, len(plans), "閲嶅懡鍚嶇洰褰?")
	}

	renamedToTemp := 0
	for i := range plans {
		if err := replacePath(plans[i].oldPath, plans[i].tempPath); err != nil {
			rollbackDirectoryRename(plans, renamedToTemp, 0)
			return err
		}
		renamedToTemp++
		if progress != nil {
			progress(renamedToTemp, len(plans), filepath.Base(plans[i].oldPath))
		}
	}

	renamedToFinal := 0
	for i := range plans {
		if err := replacePath(plans[i].tempPath, plans[i].newPath); err != nil {
			rollbackDirectoryRename(plans, renamedToTemp, renamedToFinal)
			return err
		}
		renamedToFinal++
		if progress != nil {
			progress(renamedToFinal, len(plans), filepath.Base(plans[i].newPath))
		}
	}

	return nil
}

func rollbackDirectoryRename(plans []dirRenamePlan, renamedToTemp, renamedToFinal int) {
	for i := renamedToFinal - 1; i >= 0; i-- {
		_ = replacePath(plans[i].newPath, plans[i].tempPath)
	}
	for i := renamedToTemp - 1; i >= 0; i-- {
		_ = replacePath(plans[i].tempPath, plans[i].oldPath)
	}
}

func collectArchiveFiles(root string) ([]archiveFile, error) {
	var files []archiveFile

	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if isRetryableArchiveFileError(err) {
				return newRetryLaterError(path, err)
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			if isRetryableArchiveFileError(err) {
				return newRetryLaterError(path, err)
			}
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}

		files = append(files, archiveFile{
			sourcePath:  path,
			archiveName: rel,
			info:        info,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Slice(files, func(i, j int) bool {
		return filepath.ToSlash(files[i].archiveName) < filepath.ToSlash(files[j].archiveName)
	})
	return files, nil
}

func renameImageFilesInTree(root string, progress func(done, total int, detail string)) error {
	plans, err := collectImageRenamePlans(root)
	if err != nil {
		return err
	}
	return applyImageRenamePlans(plans, progress)
}

func applyImageRenamePlans(plans []imageRenamePlan, progress func(done, total int, detail string)) error {
	if len(plans) == 0 {
		return nil
	}

	if progress != nil {
		progress(0, len(plans), "重命名图片文件")
	}

	renamedToTemp := 0
	for i := range plans {
		if err := replacePath(plans[i].oldPath, plans[i].tempPath); err != nil {
			rollbackImageRename(plans, renamedToTemp, 0)
			return err
		}
		renamedToTemp++
		if progress != nil {
			progress(renamedToTemp, len(plans), filepath.Base(plans[i].oldPath))
		}
	}

	renamedToFinal := 0
	for i := range plans {
		if err := replacePath(plans[i].tempPath, plans[i].newPath); err != nil {
			rollbackImageRename(plans, renamedToTemp, renamedToFinal)
			return err
		}
		renamedToFinal++
		if progress != nil {
			progress(renamedToFinal, len(plans), filepath.Base(plans[i].newPath))
		}
	}

	return nil
}

func collectImageRenamePlans(root string) ([]imageRenamePlan, error) {
	var sources []imageSource

	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || !isImageFile(d.Name()) {
			return nil
		}

		base := filepath.Base(path)
		sources = append(sources, imageSource{
			path: path,
			dir:  filepath.Dir(path),
			base: base,
			ext:  filepath.Ext(base),
			stem: strings.TrimSuffix(base, filepath.Ext(base)),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Slice(sources, func(i, j int) bool {
		if sources[i].dir != sources[j].dir {
			return sources[i].dir < sources[j].dir
		}
		if naturalLessString(sources[i].base, sources[j].base) {
			return true
		}
		if naturalLessString(sources[j].base, sources[i].base) {
			return false
		}
		return sources[i].path < sources[j].path
	})

	var plans []imageRenamePlan
	for i := 0; i < len(sources); {
		j := i + 1
		for j < len(sources) && sources[j].dir == sources[i].dir {
			j++
		}
		groupPlans, err := buildImagePlansForGroup(sources[i:j])
		if err != nil {
			return nil, err
		}
		plans = append(plans, groupPlans...)
		i = j
	}

	sort.Slice(plans, func(i, j int) bool {
		return filepath.ToSlash(plans[i].oldPath) < filepath.ToSlash(plans[j].oldPath)
	})
	for i := range plans {
		plans[i].tempPath = uniqueTempPath(filepath.Dir(plans[i].oldPath), filepath.Base(plans[i].oldPath), i)
	}
	return plans, nil
}

func buildImagePlansForGroup(sources []imageSource) ([]imageRenamePlan, error) {
	used := make(map[string]string)
	var plans []imageRenamePlan
	type unresolvedItem struct {
		path string
		dir  string
		ext  string
	}
	var unresolved []unresolvedItem

	for _, src := range sources {
		digits := extractTrailingDigits(src.stem)
		if digits != "" {
			if len(digits) < 4 {
				digits = strings.Repeat("0", 4-len(digits)) + digits
			}
			key := strings.ToLower(digits)
			if prev, ok := used[key]; ok && !samePath(prev, src.path) {
				unresolved = append(unresolved, unresolvedItem{path: src.path, dir: src.dir, ext: src.ext})
				continue
			}
			used[key] = src.path
			plans = append(plans, imageRenamePlan{
				oldPath: src.path,
				newPath: filepath.Join(src.dir, digits+src.ext),
			})
			continue
		}
		unresolved = append(unresolved, unresolvedItem{path: src.path, dir: src.dir, ext: src.ext})
	}

	next := 1
	for _, item := range unresolved {
		for {
			target := fmt.Sprintf("%04d", next)
			next++
			key := strings.ToLower(target)
			if prev, ok := used[key]; ok && !samePath(prev, item.path) {
				continue
			}
			used[key] = item.path
			plans = append(plans, imageRenamePlan{
				oldPath: item.path,
				newPath: filepath.Join(item.dir, target+item.ext),
			})
			break
		}
	}

	return plans, nil
}

func rollbackImageRename(plans []imageRenamePlan, renamedToTemp, renamedToFinal int) {
	for i := renamedToFinal - 1; i >= 0; i-- {
		_ = replacePath(plans[i].newPath, plans[i].tempPath)
	}
	for i := renamedToTemp - 1; i >= 0; i-- {
		_ = replacePath(plans[i].tempPath, plans[i].oldPath)
	}
}

func sanitizeZipDirName(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		if isZipUnsupportedDirRune(r) {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	result := b.String()
	if result == "" {
		return "_"
	}
	return result
}

func isZipUnsupportedDirRune(r rune) bool {
	switch r {
	case '<', '>', ':', '"', '/', '\\', '|', '?', '*':
		return true
	}
	return r < 32 || r == 127
}

func uniqueZipDirName(parent, oldPath, base string, reserved map[string]map[string]struct{}) string {
	for attempt := 0; ; attempt++ {
		candidate := base
		if attempt > 0 {
			candidate = fmt.Sprintf("%s_%d", base, attempt)
		}
		if reserved != nil {
			if reserved[parent] == nil {
				reserved[parent] = make(map[string]struct{})
			}
			if _, exists := reserved[parent][candidate]; exists {
				continue
			}
		}
		candidatePath := filepath.Join(parent, candidate)
		if samePath(candidatePath, oldPath) {
			if reserved != nil {
				reserved[parent][candidate] = struct{}{}
			}
			return candidate
		}
		if _, err := os.Stat(candidatePath); os.IsNotExist(err) {
			if reserved != nil {
				reserved[parent][candidate] = struct{}{}
			}
			return candidate
		}
	}
}

func uniqueTempPath(dir, base string, index int) string {
	safeBase := strings.NewReplacer(string(os.PathSeparator), "_", ":", "_").Replace(base)
	for attempt := 0; attempt < 100; attempt++ {
		candidate := filepath.Join(dir, fmt.Sprintf(".__onekeycbz_tmp__%d_%d_%s", index, attempt, safeBase))
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate
		} else if err == nil {
			continue
		} else {
			return candidate
		}
	}
	return filepath.Join(dir, fmt.Sprintf(".__onekeycbz_tmp__%d_fallback", index))
}

func samePath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}

func cbzFileName(name string) string {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	base = truncateNameByRunes(base, 64)
	return base + ".cbz"
}

func truncateNameByRunes(name string, limit int) string {
	if limit < 0 {
		return ""
	}
	if utf8.RuneCountInString(name) <= limit {
		return name
	}
	var b strings.Builder
	b.Grow(len(name))
	count := 0
	for _, r := range name {
		if count >= limit {
			break
		}
		b.WriteRune(r)
		count++
	}
	return b.String()
}

func extractTrailingDigits(s string) string {
	end := len(s)
	start := end
	for start > 0 {
		r := s[start-1]
		if r < '0' || r > '9' {
			break
		}
		start--
	}
	return s[start:end]
}

func naturalLessString(a, b string) bool {
	ai, bi := 0, 0
	for ai < len(a) && bi < len(b) {
		ar := a[ai]
		br := b[bi]
		if isASCIIDigit(ar) && isASCIIDigit(br) {
			astr, anext := nextDigitRun(a, ai)
			bstr, bnext := nextDigitRun(b, bi)
			astr = strings.TrimLeft(astr, "0")
			bstr = strings.TrimLeft(bstr, "0")
			if astr == "" {
				astr = "0"
			}
			if bstr == "" {
				bstr = "0"
			}
			if len(astr) != len(bstr) {
				return len(astr) < len(bstr)
			}
			if astr != bstr {
				return astr < bstr
			}
			ai = anext
			bi = bnext
			continue
		}
		la := strings.ToLower(string(ar))
		lb := strings.ToLower(string(br))
		if la != lb {
			return la < lb
		}
		ai++
		bi++
	}
	return len(a) < len(b)
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func nextDigitRun(s string, start int) (string, int) {
	end := start
	for end < len(s) && isASCIIDigit(s[end]) {
		end++
	}
	return s[start:end], end
}

func addStoredFile(zw *zip.Writer, filePath, name string, info os.FileInfo) error {
	hdr, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	hdr.Name = filepath.ToSlash(name)
	hdr.Method = zip.Store

	file, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer file.Close()

	crc := crc32.NewIEEE()
	size, err := io.Copy(crc, file)
	if err != nil {
		return err
	}
	hdr.CRC32 = crc.Sum32()
	hdr.UncompressedSize64 = uint64(size)

	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, file)
	return err
}

func isRetryableArchiveFileError(err error) bool {
	if err == nil {
		return false
	}
	for current := err; current != nil; current = errors.Unwrap(current) {
		msg := strings.ToLower(current.Error())
		if strings.Contains(msg, "being used by another process") ||
			strings.Contains(msg, "the process cannot access the file because it is being used by another process") ||
			strings.Contains(msg, "used by another process") ||
			strings.Contains(msg, "cannot find the file specified") ||
			strings.Contains(msg, "the system cannot find the file specified") ||
			strings.Contains(msg, "file not found") ||
			strings.Contains(msg, "path not found") {
			return true
		}
	}
	return false
}

func isImageFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".bmp", ".webp", ".tif", ".tiff", ".avif", ".jfif", ".heic", ".heif", ".ico":
		return true
	default:
		return false
	}
}
