package localjson

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// Write atomically persists compact JSON with a final newline.
func Write(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return WriteBytes(path, append(data, '\n'))
}

// WriteBytes preserves the caller's existing JSON formatting.
func WriteBytes(path string, data []byte) error {
	tmp, err := Stage(path, data)
	if err != nil {
		return err
	}
	return Commit(tmp, path)
}

// Stage prepares an owner-only file before a hardware or shortcut change.
// The caller must commit it or remove it if the change is canceled.
func Stage(path string, data []byte) (string, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".localjson-*")
	if err != nil {
		return "", err
	}
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Close()); err != nil {
		return "", errors.Join(err, os.Remove(tmp.Name()))
	}
	return tmp.Name(), nil
}

// Windows can reject simultaneous replacements of the same destination.
var commitMu sync.Mutex

// Commit publishes a staged file and discards it on failure.
func Commit(tmp, path string) error {
	commitMu.Lock()
	defer commitMu.Unlock()
	if err := os.Rename(tmp, path); err != nil {
		return errors.Join(err, os.Remove(tmp))
	}
	return nil
}
