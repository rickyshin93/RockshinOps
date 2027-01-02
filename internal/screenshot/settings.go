package screenshot

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"rockshinops/internal/localization"
	"rockshinops/internal/localjson"
)

type Config struct {
	Enabled               bool              `json:"enabled"`
	DefaultShortcut       map[string]string `json:"defaultShortcut"`
	DefaultSaveDir        string            `json:"defaultSaveDir"`
	DefaultFormat         string            `json:"defaultFormat"`
	CaptureTimeoutSeconds int               `json:"captureTimeoutSeconds"`
	TrayCaptureDelayMs    int               `json:"trayCaptureDelayMs"`
	MaxPins               int               `json:"maxPins"`
	MaxScrollPixels       int64             `json:"maxScrollPixels"`
	ScrollIntervalMs      int               `json:"scrollIntervalMs"`
	MaxPinMemoryBytes     int64             `json:"maxPinMemoryBytes"`
	OCRLanguages          []string          `json:"ocrLanguages"`
}

type ScreenshotSettings struct {
	Enabled  bool   `json:"enabled"`
	Shortcut string `json:"shortcut"`
	SaveDir  string `json:"saveDir"`
	Format   string `json:"format"`
}

type ScreenshotStatus struct {
	Supported  bool               `json:"supported"`
	Settings   ScreenshotSettings `json:"settings"`
	Registered bool               `json:"registered"`
	Permission bool               `json:"permission"`
	Error      string             `json:"error"`
}

// A startup failure can be read long after preferences have selected a language.
type settingsError struct {
	key, shortcut string
	cause         error
}

func (e settingsError) Unwrap() error { return e.cause }

func (e settingsError) Error() string {
	text := localization.T(e.key)
	if e.shortcut != "" {
		return fmt.Sprintf("%s%s (%v)", text, e.shortcut, e.cause)
	}
	if e.cause != nil {
		return text + ": " + e.cause.Error()
	}
	return text
}

func (c Config) defaults() ScreenshotSettings {
	return ScreenshotSettings{c.Enabled, c.DefaultShortcut["darwin"], c.DefaultSaveDir, c.DefaultFormat}
}

func (c Config) Validate() error {
	if c.CaptureTimeoutSeconds <= 0 || c.CaptureTimeoutSeconds > int((1<<63-1)/time.Second) ||
		c.TrayCaptureDelayMs < 0 || c.TrayCaptureDelayMs > int((1<<63-1)/time.Millisecond) ||
		c.MaxScrollPixels <= 0 || c.MaxScrollPixels > (1<<63-1)/4 || c.ScrollIntervalMs <= 0 ||
		c.MaxPins <= 0 || c.MaxPinMemoryBytes <= 0 || len(c.OCRLanguages) == 0 || slices.Contains(c.OCRLanguages, "") {
		return errors.New("invalid screenshot timeout, delay, scroll settings, pin limits or OCR languages")
	}
	return c.defaults().validate()
}

// Match the accelerator vocabulary emitted by the shared shortcut recorder.
var keyPattern = regexp.MustCompile("^(?:[A-Z0-9]|F(?:[1-9]|1[0-9]|20)|Space|Enter|Tab|Backspace|Delete|Escape|Up|Down|Left|Right|Home|End|PageUp|PageDown|[-=,./;'\\[\\]\\\\`])$")

func shortcutID(key string) string {
	parts := strings.Split(key, "+")
	mods := parts[:len(parts)-1]
	if !keyPattern.MatchString(parts[len(parts)-1]) {
		return ""
	}
	slices.Sort(mods)
	valid := false
	for i, mod := range mods {
		if i > 0 && mod == mods[i-1] {
			return ""
		}
		switch mod {
		case "Alt", "Ctrl", "Cmd":
			valid = true
		case "Shift":
		default:
			return ""
		}
	}
	if !valid {
		return ""
	}
	return strings.Join(parts, "+")
}

func (p ScreenshotSettings) validate() error {
	if shortcutID(p.Shortcut) == "" {
		return settingsError{key: "截图快捷键无效"}
	}
	if p.Format != "png" && p.Format != "jpg" {
		return settingsError{key: "截图格式无效"}
	}
	if (!strings.HasPrefix(p.SaveDir, "/") && !strings.HasPrefix(p.SaveDir, "~/")) || strings.ContainsRune(p.SaveDir, 0) {
		return settingsError{key: "请输入绝对路径或以 ~/ 开头的路径"}
	}
	return nil
}

func (p ScreenshotSettings) directory(home string) string {
	if tail, ok := strings.CutPrefix(p.SaveDir, "~/"); ok {
		return filepath.Join(home, tail)
	}
	return filepath.Clean(p.SaveDir)
}

type shortcuts interface {
	Register(string, func()) error
	Unregister(string)
}

func (e *Engine) load() error {
	p := e.cfg.defaults()
	data, err := os.ReadFile(e.path)
	if err == nil {
		if err = json.Unmarshal(data, &p); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err = p.validate(); err != nil {
		return err
	}
	e.settings = p
	e.out.setTarget(p, e.home)
	return nil
}

func (e *Engine) change(next ScreenshotSettings, persist bool) error {
	if e.paused || e.closed {
		return errors.New(localization.T("正在退出"))
	}
	if err := next.validate(); err != nil {
		return err
	}
	previous := e.active
	want := ""
	if next.Enabled {
		want = next.Shortcut
	}
	// An unchanged submission explicitly retries a failed startup binding.
	outputOnly := e.settings.Enabled && next.Enabled && e.settings.Shortcut == next.Shortcut &&
		(e.settings.SaveDir != next.SaveDir || e.settings.Format != next.Format)
	same := outputOnly || shortcutID(want) == shortcutID(previous)
	if !same && want != "" {
		err := e.keys.Register(want, func() {
			if e.active == want {
				e.Capture(false)
			}
		})
		if err != nil {
			return settingsError{key: "无法注册快捷键：", shortcut: want, cause: err}
		}
	}
	if persist {
		if err := localjson.Write(e.path, next); err != nil {
			if !same && want != "" {
				e.keys.Unregister(want)
			}
			return settingsError{key: "无法保存截图设置", cause: err}
		}
	}
	e.settings = next
	e.out.setTarget(next, e.home)
	if !outputOnly {
		e.startError = nil
	}
	if !same {
		e.active = want
		if previous != "" {
			e.keys.Unregister(previous)
		}
	}
	if !next.Enabled {
		e.clear()
	}
	if e.visible != nil {
		e.visible(next.Enabled)
	}
	return nil
}
