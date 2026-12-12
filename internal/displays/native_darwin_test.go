package displays

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestNativeExternalDiscovery(t *testing.T) {
	rows, err := (native{}).list()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("macOS reported %d external displays", len(rows))
	for _, row := range rows {
		if row.ID == "" || row.Name == "" || row.Number == 0 {
			t.Fatal("incomplete identity")
		}
	}
}

func TestNativeMediaKeyEvents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "media-keys")
	cmd := exec.Command("clang", "-fobjc-arc", "testdata/keys_darwin.m", "-framework", "Cocoa", "-framework", "ApplicationServices", "-framework", "CoreAudio", "-o", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile fixture: %s %v", out, err)
	}
	if out, err := exec.Command(path).CombinedOutput(); err != nil {
		t.Fatalf("offline key events: %s %v", out, err)
	}
}
