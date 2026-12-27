//go:build darwin || linux

package clipboard

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"
)

func TestClipboardPendingTextCleared(t *testing.T) {
	store := clipboardStore{dir: t.TempDir(), config: Config{MaxEntries: 8, MaxHistoryBytes: 2048}}
	content := clipboardContent{format: "txt", data: []byte("fixture")}
	clipboardTestRecord(t, store, content, time.Now())
	files, total, err := store.files()
	if err != nil || len(files) != 1 {
		t.Fatalf("files: %v %v", files, err)
	}
	// Pause an already-open read until Clear History has removed its file.
	path := filepath.Join(store.dir, files[0].name)
	if err := os.Rename(path, path+".real"); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	store.storeCachedFiles(files, total)
	var result History
	done := make(chan error, 1)
	go func() { done <- store.search("fixture", 0, false, &result) }()
	deadline := time.Now().Add(3 * time.Second)
	var pipe *os.File
	for {
		pipe, err = os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0600)
		if !errors.Is(err, syscall.ENXIO) || time.Now().After(deadline) {
			break
		}
		runtime.Gosched()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer pipe.Close()
	if err := os.Rename(path+".real", path); err != nil {
		t.Fatal(err)
	}
	if err := store.clear(); err != nil {
		t.Fatal(err)
	}
	if _, err := pipe.Write(content.data); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 0 || result.ClipboardCount != 0 {
		t.Error("search returned a cleared item")
	}
	clipboardCache.mu.RLock()
	defer clipboardCache.mu.RUnlock()
	if _, ok := clipboardCache.text[path]; ok {
		t.Error("late read restored cleared text in cache")
	}
}
