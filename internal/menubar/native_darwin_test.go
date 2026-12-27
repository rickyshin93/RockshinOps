//go:build darwin

package menubar

import (
	"bytes"
	"encoding/json"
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
		"-framework", "Carbon",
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
	var stderr bytes.Buffer
	run := exec.Command(bin)
	run.Stderr = &stderr
	out, err := run.Output()
	if err != nil {
		t.Fatalf("run native adapter smoke test: %v\n%s", err, &stderr)
	}

	var got struct {
		Caps  Capabilities
		Agent AgentSnapshot
		WS    WindowServerSnapshot
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("decode native menu bar snapshots: %v", err)
	}
	if !got.Caps.ControlActive || got.Caps.AlwaysDividerActive {
		t.Error("expected active control without an always-hidden divider")
	}
	if ws := got.WS; !ws.HasControl || ws.HasAlways ||
		len(ws.Windows) != 1 || !ws.Windows[0].HasRawName || !ws.Windows[0].OnScreen {
		t.Error("missing control or named on-screen window in WindowServer snapshot")
	}
	if snap := got.Agent; len(snap.Slots) != 1 || !snap.Slots[0].HasSlotBounds ||
		len(snap.OwnItems) != 1 || !snap.OwnItems[0].Toggle || !snap.OwnItems[0].Visible {
		t.Error("missing slot or visible toggle in MenuBarAgent snapshot")
	}

	// Replay the native scan in a fresh enable transaction with isolated settings and no real filter.
	disabled := testDefaultSettings()
	disabled.Enabled = false
	path := filepath.Join(t.TempDir(), "menu-bar.json")
	drv := &fakeDriver{agent: &fakeAgent{snap: got.Agent}, caps: Capabilities{Supported: true, AgentLayout: true}}
	eng := NewEngine(disabled, path, drv, &fakeLayoutStore{}, newFakeHotkeys())
	service := &Service{engine: eng}
	if err := service.SaveMenuBarSettings(testDefaultSettings()); err != nil {
		t.Fatalf("enable menu bar management: %v", err)
	}
	cfg, err := service.MenuBarConfiguration()
	if err != nil || cfg.State.Error != "" || !cfg.Settings.Enabled || len(cfg.State.Items) == 0 {
		t.Fatalf("expected enabled menu bar with items: %v %s", err, cfg.State.Error)
	}
	if saved, err := Load(path, disabled); err != nil || !saved.Enabled {
		t.Fatalf("menu bar management did not stay enabled: %v", err)
	}
}
