package localjson

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestConcurrentWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "usage.json")
	start := make(chan struct{})
	done := make(chan error, 24)
	values := make(map[string]bool)
	for i := range cap(done) {
		value := strings.Repeat(string(rune('a'+i)), (i+1)*4096)
		values[value] = true
		go func() {
			<-start
			done <- Write(path, value)
		}()
	}
	close(start)
	for range cap(done) {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got string
	if err := json.Unmarshal(data, &got); err != nil || !values[got] || data[len(data)-1] != '\n' {
		t.Fatalf("expected one complete writer's JSON and a newline, got %d bytes, error %v", len(data), err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		t.Fatalf("file accessible by other users: %v", info.Mode())
	}
}

func TestWriteCleansUpFailedRename(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, "fixture"); err == nil {
		t.Fatal("expected failure replacing a directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || !entries[0].IsDir() {
		t.Fatalf("failed write changed destination or left temporary data: %v, %v", entries, err)
	}
}
