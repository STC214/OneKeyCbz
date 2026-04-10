package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenameImageFilesInTree(t *testing.T) {
	root := t.TempDir()
	mustWriteFile(t, filepath.Join(root, "chapter1", "page12.jpg"))
	mustWriteFile(t, filepath.Join(root, "chapter1", "7.png"))

	if err := renameImageFilesInTree(root, nil); err != nil {
		t.Fatalf("renameImageFilesInTree returned error: %v", err)
	}

	assertFileExists(t, filepath.Join(root, "chapter1", "0012.jpg"))
	assertFileExists(t, filepath.Join(root, "chapter1", "0007.png"))
	assertFileMissing(t, filepath.Join(root, "chapter1", "page12.jpg"))
	assertFileMissing(t, filepath.Join(root, "chapter1", "7.png"))
}

func TestRenameImageFilesInTreeAssignsNumbersToNonNumericNames(t *testing.T) {
	root := t.TempDir()
	mustWriteFile(t, filepath.Join(root, "chapter1", "cover.jpg"))

	if err := renameImageFilesInTree(root, nil); err != nil {
		t.Fatalf("renameImageFilesInTree returned error: %v", err)
	}

	assertFileExists(t, filepath.Join(root, "chapter1", "0001.jpg"))
	assertFileMissing(t, filepath.Join(root, "chapter1", "cover.jpg"))
}

func TestRenameImageFilesInTreeResolvesCollisionsByOrder(t *testing.T) {
	root := t.TempDir()
	mustWriteFile(t, filepath.Join(root, "chapter1", "a1.jpg"))
	mustWriteFile(t, filepath.Join(root, "chapter1", "01.jpg"))

	if err := renameImageFilesInTree(root, nil); err != nil {
		t.Fatalf("renameImageFilesInTree returned error: %v", err)
	}

	assertFileExists(t, filepath.Join(root, "chapter1", "0001.jpg"))
	assertFileExists(t, filepath.Join(root, "chapter1", "0002.jpg"))
}

func TestRenameImageFilesInTreeUsesTrailingDigits(t *testing.T) {
	root := t.TempDir()
	mustWriteFile(t, filepath.Join(root, "chapter1", "page12a34.jpg"))

	if err := renameImageFilesInTree(root, nil); err != nil {
		t.Fatalf("renameImageFilesInTree returned error: %v", err)
	}

	assertFileExists(t, filepath.Join(root, "chapter1", "0034.jpg"))
	assertFileMissing(t, filepath.Join(root, "chapter1", "page12a34.jpg"))
}

func TestRenameImageFilesInTreePrefersExistingNumbers(t *testing.T) {
	root := t.TempDir()
	mustWriteFile(t, filepath.Join(root, "chapter1", "7.png"))
	mustWriteFile(t, filepath.Join(root, "chapter1", "cover.jpg"))

	if err := renameImageFilesInTree(root, nil); err != nil {
		t.Fatalf("renameImageFilesInTree returned error: %v", err)
	}

	assertFileExists(t, filepath.Join(root, "chapter1", "0007.png"))
	assertFileExists(t, filepath.Join(root, "chapter1", "0001.jpg"))
	assertFileMissing(t, filepath.Join(root, "chapter1", "7.png"))
	assertFileMissing(t, filepath.Join(root, "chapter1", "cover.jpg"))
}

func TestSanitizeZipDirName(t *testing.T) {
	cases := map[string]string{
		"chapter":   "chapter",
		"vol:01":    "vol_01",
		"a/b\\c":    "a_b_c",
		"x<y>z?*|":  "x_y_z___",
		"line\x01a": "line_a",
	}
	for input, want := range cases {
		if got := sanitizeZipDirName(input); got != want {
			t.Fatalf("sanitizeZipDirName(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestUniqueZipDirNameAvoidsReservedAndExistingNames(t *testing.T) {
	root := t.TempDir()
	mustWriteFile(t, filepath.Join(root, "chapter"))

	reserved := map[string]map[string]struct{}{
		root: {
			"chapter_1": {},
		},
	}
	got := uniqueZipDirName(root, filepath.Join(root, "old"), "chapter", reserved)
	if got != "chapter_2" {
		t.Fatalf("uniqueZipDirName returned %q, want %q", got, "chapter_2")
	}
}

func TestTruncateNameByRunesLimitsTo64Characters(t *testing.T) {
	got := truncateNameByRunes(strings.Repeat("a", 65), 64)
	if len(got) != 64 {
		t.Fatalf("truncateNameByRunes returned %d bytes, want 64", len(got))
	}
	if strings.Count(got, "a") != 64 {
		t.Fatalf("truncateNameByRunes returned %q, want 64 a characters", got)
	}
}

func TestNormalizeCBZFileNamesTruncatesRecursiveFiles(t *testing.T) {
	root := t.TempDir()
	longName := strings.Repeat("a", 65) + ".cbz"
	keepName := strings.Repeat("b", 64) + ".cbz"
	nestedDir := filepath.Join(root, "nested")
	mustWriteFile(t, filepath.Join(nestedDir, longName))
	mustWriteFile(t, filepath.Join(root, keepName))

	renamed, err := normalizeCBZFileNames(root, nil)
	if err != nil {
		t.Fatalf("normalizeCBZFileNames returned error: %v", err)
	}
	if renamed != 1 {
		t.Fatalf("normalizeCBZFileNames renamed %d files, want 1", renamed)
	}

	assertFileExists(t, filepath.Join(nestedDir, strings.Repeat("a", 64)+".cbz"))
	assertFileMissing(t, filepath.Join(nestedDir, longName))
	assertFileExists(t, filepath.Join(root, keepName))
}

func TestRemoveArchivedDirAllowsMissingMarkedDir(t *testing.T) {
	root := t.TempDir()
	tracker := &archiveTracker{
		archivedDirs: map[string]struct{}{
			filepath.Clean(filepath.Join(root, "missing")): {},
		},
	}
	if err := removeArchivedDir(tracker, filepath.Join(root, "missing")); err != nil {
		t.Fatalf("removeArchivedDir returned error for marked dir: %v", err)
	}
}

func TestRemoveArchivedDirForcesRemovalOfReadOnlyFiles(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "archived")
	mustWriteFile(t, filepath.Join(dir, "chapter", "page1.jpg"))

	if err := os.Chmod(filepath.Join(dir, "chapter", "page1.jpg"), 0o444); err != nil {
		t.Fatalf("chmod read-only file: %v", err)
	}
	if err := os.Chmod(filepath.Join(dir, "chapter"), 0o555); err != nil {
		t.Fatalf("chmod dir read-only: %v", err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatalf("chmod root dir read-only: %v", err)
	}

	tracker := &archiveTracker{archivedDirs: map[string]struct{}{filepath.Clean(dir): {}}}
	if err := removeArchivedDir(tracker, dir); err != nil {
		t.Fatalf("removeArchivedDir returned error: %v", err)
	}
	assertFileMissing(t, dir)
}

func TestRemoveEmptySubdirsRemovesOnlyEmptyDirectories(t *testing.T) {
	root := t.TempDir()
	mustWriteFile(t, filepath.Join(root, "keep", "page1.jpg"))
	if err := os.MkdirAll(filepath.Join(root, "drop", "nested"), 0o755); err != nil {
		t.Fatalf("mkdir empty dirs: %v", err)
	}

	if err := removeEmptySubdirs(root); err != nil {
		t.Fatalf("removeEmptySubdirs returned error: %v", err)
	}

	assertFileExists(t, filepath.Join(root, "keep"))
	assertFileMissing(t, filepath.Join(root, "drop"))
}

func TestIsRetryableArchiveFileError(t *testing.T) {
	cases := []error{
		&os.PathError{
			Op:   "open",
			Path: "sample.tmp",
			Err:  errors.New("The process cannot access the file because it is being used by another process."),
		},
		&os.PathError{
			Op:   "open",
			Path: "sample.tmp",
			Err:  errors.New("The system cannot find the file specified."),
		},
	}
	for _, err := range cases {
		if !isRetryableArchiveFileError(err) {
			t.Fatalf("expected retryable archive file error for %v", err)
		}
	}
}

func mustWriteFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %q: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatalf("write file %q: %v", path, err)
	}
}

func assertFileExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected file %q to exist: %v", path, err)
	}
}

func assertFileMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err == nil {
		t.Fatalf("expected file %q to be missing", path)
	} else if !os.IsNotExist(err) {
		t.Fatalf("stat file %q: %v", path, err)
	}
}
