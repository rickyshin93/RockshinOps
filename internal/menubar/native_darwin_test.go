//go:build darwin

package menubar

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestNativeDarwinAdapterContractSmoke(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "adapter-smoke")
	cmd := exec.Command(
		"clang",
		"-fobjc-arc",
		"-framework", "Cocoa",
		"-framework", "ApplicationServices",
		"-o", bin,
		"testdata/adapter_smoke_darwin.m",
		"panel_darwin.m",
		"windowserver_darwin.m",
		"agent_darwin.m",
		"events_darwin.m",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile native adapter smoke test: %v\n%s", err, out)
	}
	if out, err := exec.Command(bin).CombinedOutput(); err != nil {
		t.Fatalf("run native adapter smoke test: %v\n%s", err, out)
	}
}
