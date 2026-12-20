package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
)

func readJSON(path string, destination any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, destination)
}

func writeJSON(path string, value any) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".raptor-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(value)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func writeAt(file *os.File, data []byte, offset int64) error {
	written, err := file.WriteAt(data, offset)
	if err == nil && written != len(data) {
		return io.ErrShortWrite
	}
	return err
}
