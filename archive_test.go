package main

import (
	"os"
	"path/filepath"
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
