package screenshot

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"rockshinops/internal/localization"
)

func TestLocalizedStartupErrors(t *testing.T) {
	e, desktop := setup(t)
	previous := current.Load()
	t.Cleanup(func() {
		current.Store(previous)
		localization.SetLanguage("en")
	})
	if err := os.WriteFile(e.path, []byte(`{"format":"gif"}`), 0600); err != nil {
		t.Fatal(err)
	}
	invalid := New(e.cfg, e.home, e.home, desktop, e.hooks)
	invalid.native = desktop
	e.settings.Enabled = true
	desktop.shortcuts["Alt+A"] = func() {}
	e.Start()
	for _, lang := range []string{"zh", "en"} {
		localization.SetLanguage(lang)
		if got := invalid.status(false).Error; !strings.HasPrefix(got, localization.T("无法读取截图设置")) ||
			!strings.Contains(got, localization.T("截图格式无效")) {
			t.Errorf("%s invalid config: %s", lang, got)
		}
		if got := e.status(false).Error; !strings.HasPrefix(got, localization.T("无法注册快捷键：")+"Alt+A") {
			t.Errorf("%s registration conflict: %s", lang, got)
		}
	}
}

func TestOffscreenMacContract(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "screenshot-fixtures")
	cmd := exec.Command("clang", "-fobjc-arc", "-Wall", "-Werror", "-mmacosx-version-min=15.0",
		"-framework", "Cocoa", "-framework", "ImageIO", "-framework", "QuartzCore", "-framework", "Vision",
		"-framework", "CoreImage", "-framework", "ScreenCaptureKit", "-framework", "CoreGraphics",
		"testdata/contract.m", "canvas_darwin.m", "toolbar_darwin.m", "ocr_darwin.m",
		"render_darwin.m", "pins_darwin.m", "capture_darwin.m", "-o", bin)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile: %v\n%s", err, out)
	}
	if out, err := exec.Command(bin).CombinedOutput(); err != nil {
		t.Fatalf("native: %v\n%s", err, out)
	} else {
		t.Log(string(out))
	}
}

// Panels use catalog keys for button titles. Missing bridge entries would pass nil to AppKit.
func TestCaptureLabels(t *testing.T) {
	labels := captureLabels()
	paths, err := filepath.Glob("*_darwin.m")
	if err != nil {
		t.Fatal(err)
	}
	key := regexp.MustCompile(`@"([^"]*\p{Han}[^"]*)"`)
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, group := range key.FindAllSubmatch(data, -1) {
			label := string(group[1])
			if labels[label] == "" || labels[label] == label {
				t.Errorf("%s: missing native label or English translation for %q", path, label)
			}
		}
	}
}
