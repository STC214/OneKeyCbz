package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type windowState struct {
	X         int32  `json:"x"`
	Y         int32  `json:"y"`
	W         int32  `json:"w"`
	H         int32  `json:"h"`
	TargetDir string `json:"targetDir,omitempty"`
}

func configPath() (string, error) {
	exePath, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(exePath), "window.json"), nil
}

func loadWindowState() windowState {
	path, err := configPath()
	if err != nil {
		return windowState{}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return windowState{}
	}
	var st windowState
	if err := json.Unmarshal(data, &st); err != nil {
		return windowState{}
	}
	return st
}

func saveWindowState(st windowState) error {
	path, err := configPath()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
