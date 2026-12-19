package menubar

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeItemsExcludeDisplayReplicas(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "items")
	cmd := exec.Command("clang", "-fobjc-arc", "-DMB_FORCE_OS_MAJOR=15", "testdata/items_darwin.m", "events_darwin.m", "-framework", "Cocoa", "-framework", "ApplicationServices", "-framework", "ScreenCaptureKit", "-o", binary)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile native item regression: %v\n%s", err, output)
	}
	if output, err := exec.Command(binary).CombinedOutput(); err != nil {
		t.Fatalf("native item regression: %v\n%s", err, output)
	}
	raw, err := exec.Command(binary, "--responses").CombinedOutput()
	if err != nil {
		t.Fatalf("native request responses: %v\n%s", err, raw)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 JSON responses, got %d: %s", len(lines), raw)
	}
	state, err := decodeNativeState("apply", lines[0])
	if err != nil || state.IceRunning {
		t.Fatalf("apply disabled must decode boolean iceRunning=false: %#v, err=%v, raw=%s", state, err, lines[0])
	}
	state, err = decodeNativeState("apply", lines[1])
	if err == nil || !state.IceRunning {
		t.Fatalf("apply with Ice running must report error and boolean iceRunning=true: %#v, err=%v, raw=%s", state, err, lines[1])
	}
	state, err = decodeNativeState("state", lines[2])
	if err != nil || !state.IceRunning || !state.Supported || !state.Accessibility || state.ScreenRecording || len(state.Items) != 3 {
		t.Fatalf("state with Ice running must decode all fields: %#v, err=%v, raw=%s", state, err, lines[2])
	}
	state, err = decodeNativeState("state", lines[3])
	if err != nil || state.IceRunning || len(state.Items) != 3 || !state.Items[0].Movable {
		t.Fatalf("state without Ice must decode all fields: %#v, err=%v, raw=%s", state, err, lines[3])
	}
}

func TestNativeTemporaryMoveAndMenuTracking(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "move")
	cmd := exec.Command("clang", "-fobjc-arc", "-DMB_FORCE_OS_MAJOR=15", "testdata/move_darwin.m", "-framework", "Cocoa", "-framework", "ApplicationServices", "-framework", "ScreenCaptureKit", "-o", binary)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile menu move regression: %v\n%s", err, output)
	}
	if output, err := exec.Command(binary).CombinedOutput(); err != nil {
		t.Fatalf("menu move regression: %v\n%s", err, output)
	}
}

func TestNativeCaptureDeliveryAndRetry(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "capture")
	cmd := exec.Command("clang", "-fobjc-arc", "-DMB_FORCE_OS_MAJOR=15", "testdata/capture_darwin.m", "events_darwin.m", "-framework", "Cocoa", "-framework", "ApplicationServices", "-framework", "ScreenCaptureKit", "-o", binary)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile native capture regression: %v\n%s", err, output)
	}
	if output, err := exec.Command(binary).CombinedOutput(); err != nil {
		t.Fatalf("native capture regression: %v\n%s", err, output)
	}
}

func TestNativeMacOS26OwnerAttributionFallback(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "macos26")
	cmd := exec.Command("clang", "-fobjc-arc", "-DMB_FORCE_OS_MAJOR=26", "testdata/macos26_darwin.m", "events_darwin.m", "-framework", "Cocoa", "-framework", "ApplicationServices", "-framework", "ScreenCaptureKit", "-o", binary)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile macOS 26 owner fallback regression: %v\n%s", err, output)
	}
	if output, err := exec.Command(binary).CombinedOutput(); err != nil {
		t.Fatalf("macOS 26 owner fallback regression: %v\n%s", err, output)
	}
}

func TestNativeOwnStatusItemLookup(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "own-status")
	cmd := exec.Command("clang", "-fobjc-arc", "-DMB_FORCE_OS_MAJOR=27", "testdata/own_status_darwin.m", "events_darwin.m", "-framework", "Cocoa", "-framework", "ApplicationServices", "-framework", "ScreenCaptureKit", "-o", binary)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile own status lookup: %v\n%s", err, output)
	}
	if output, err := exec.Command(binary).CombinedOutput(); err != nil {
		t.Fatalf("own status lookup: %v\n%s", err, output)
	}
}

func TestNativeMacOS27MenuBarAgentBackend(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "macos27")
	cmd := exec.Command("clang", "-fobjc-arc", "-DMB_FORCE_OS_MAJOR=27", "testdata/macos27_darwin.m", "events_darwin.m", "-framework", "Cocoa", "-framework", "ApplicationServices", "-framework", "ScreenCaptureKit", "-o", binary)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile macOS 27 MenuBarAgent regression: %v\n%s", err, output)
	}
	if output, err := exec.Command(binary).CombinedOutput(); err != nil {
		t.Fatalf("macOS 27 MenuBarAgent regression: %v\n%s", err, output)
	}
}

func TestNativeMacOS27ApplicationSlots(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "application-slots")
	cmd := exec.Command("clang", "-fobjc-arc", "-DMB_FORCE_OS_MAJOR=27", "testdata/application_slots_darwin.m", "events_darwin.m", "-framework", "Cocoa", "-framework", "ApplicationServices", "-framework", "ScreenCaptureKit", "-o", binary)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile application slot regression: %v\n%s", err, output)
	}
	if output, err := exec.Command(binary).CombinedOutput(); err != nil {
		t.Fatalf("application slot regression: %v\n%s", err, output)
	}
}

func TestNativeStateReadPreservesActionErrorWithoutBlockingLayout(t *testing.T) {
	response := `{"supported":true,"error":"move failed","items":[{"id":7,"name":"Flux"}]}`
	state, err := decodeNativeState("state", response)
	if err != nil || state.Error != "move failed" || len(state.Items) != 1 {
		t.Fatalf("state must remain readable with its error: %#v, %v", state, err)
	}
	if _, err := decodeNativeState("move", response); err == nil {
		t.Fatal("failed actions must still return an error")
	}
	if _, err := decodeNativeState("state", "invalid"); err == nil {
		t.Fatal("invalid responses must still return an error")
	}
}
