package main

import (
	"archive/zip"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type progressState struct {
	Phase   string
	Current int
	Total   int
	Detail  string
}

func processWorkspace(root string, progress func(progressState)) (string, error) {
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
	totalFiles := 0
	for _, dir := range targets {
		n, err := countRegularFiles(dir)
		if err != nil {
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
			if err := archiveDirAsCBZ(item.path, func(current, total int, detail string) {
				if progress != nil {
					progress(progressState{Phase: "archive", Current: done + current, Total: totalFiles, Detail: detail})
				}
			}); err != nil {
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
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			n++
		}
		return nil
	})
	return n, err
}

func archiveDirAsCBZ(dir string, progress func(done, total int, detail string)) error {
	parent := filepath.Dir(dir)
	base := filepath.Base(dir)
	zipPath := filepath.Join(parent, base+".zip")
	cbzPath := filepath.Join(parent, base+".cbz")

	_ = os.Remove(zipPath)
	_ = os.Remove(cbzPath)

	file, err := os.Create(zipPath)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(file)

	totalFiles, err := countRegularFiles(dir)
	if err != nil {
		zw.Close()
		file.Close()
		return err
	}

	done := 0
	err = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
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
		if !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if err := addStoredFile(zw, path, rel, info); err != nil {
			return err
		}
		done++
		if progress != nil {
			progress(done, totalFiles, rel)
		}
		return nil
	})

	if closeErr := zw.Close(); err == nil {
		err = closeErr
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(zipPath, cbzPath); err != nil {
		return err
	}
	if progress != nil {
		progress(totalFiles, totalFiles, "删除原目录")
	}
	return os.RemoveAll(dir)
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
		newPath := filepath.Join(root, strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))+".cbz")
		_ = os.Remove(newPath)
		if err := os.Rename(oldPath, newPath); err != nil {
			return renamed, err
		}
		renamed++
		if progress != nil {
			progress(i+1, total, entry.Name())
		}
	}
	return renamed, nil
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

func isImageFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".bmp", ".webp", ".tif", ".tiff", ".avif", ".jfif", ".heic", ".heif", ".ico":
		return true
	default:
		return false
	}
}
