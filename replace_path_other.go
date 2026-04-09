//go:build !windows

package main

import "os"

func replacePath(oldPath, newPath string) error {
	return os.Rename(oldPath, newPath)
}
