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

type RecordingConfig struct {
	Shortcut   string `json:"shortcut"`
	MaxSeconds int    `json:"maxSeconds"`
	Countdown  int    `json:"countdown"`
	VideoFPS   int    `json:"videoFPS"`
	GIFFPS     int    `json:"gifFPS"`
	GIFMaxEdge int    `json:"gifMaxEdge"`
}

type Config struct {
	Recording             RecordingConfig   `json:"recording"`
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
	RecordingShortcut string `json:"recordingShortcut"`
	Enabled           bool   `json:"enabled"`
	Shortcut          string `json:"shortcut"`
	SaveDir           string `json:"saveDir"`
	Format            string `json:"format"`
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
	return ScreenshotSettings{c.Recording.Shortcut, c.Enabled, c.DefaultShortcut["darwin"], c.DefaultSaveDir, c.DefaultFormat}
}

func (c Config) Validate() error {
	r := c.Recording
	if r.MaxSeconds < 1 || r.MaxSeconds > 3600 || r.Countdown < 1 || r.Countdown > 10 || r.VideoFPS < 1 || r.VideoFPS > 60 || r.GIFFPS < 1 || r.GIFFPS > r.VideoFPS || r.GIFMaxEdge < 64 || r.GIFMaxEdge > 4096 || shortcutID(r.Shortcut) == "" {
		return errors.New("invalid recording limits, frame rates or shortcut")
	}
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
	if p.RecordingShortcut != "" && (shortcutID(p.RecordingShortcut) == "" || shortcutID(p.RecordingShortcut) == shortcutID(p.Shortcut)) {
		return settingsError{key: "录屏快捷键无效或与截图冲突"}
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
		// Preserve an existing screenshot binding that already uses the recording default.
		if err = json.Unmarshal(data, &p); err != nil {
			return err
		}
		if shortcutID(p.RecordingShortcut) == shortcutID(p.Shortcut) {
			p.RecordingShortcut = ""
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
	outputOnly := e.settings.Enabled && next.Enabled && e.settings.Shortcut == next.Shortcut &&
		e.settings.RecordingShortcut == next.RecordingShortcut && (e.settings.SaveDir != next.SaveDir || e.settings.Format != next.Format)
	held := [2]string{e.active, e.recording}
	want := [2]string{}
	if next.Enabled {
		want = [2]string{next.Shortcut, next.RecordingShortcut}
	}
	if outputOnly {
		want = held
	}
	var added []string
	rollback := func() {
		for _, k := range added {
			e.keys.Unregister(k)
		}
	}
	var conflict error
	for i, k := range want {
		if shortcutID(held[i]) == shortcutID(k) {
			want[i] = held[i]
			continue
		}
		if k == "" {
			continue
		}
		err := e.keys.Register(k, func() {
			if i == 0 && e.active == k {
				e.Capture(false)
			}
			if i == 1 && e.recording == k {
				e.CaptureMode(false, Record)
			}
		})
		if err != nil {
			conflict = settingsError{key: "无法注册快捷键：", shortcut: k, cause: err}
			if persist {
				rollback()
				return conflict
			}
			want[i] = ""
			continue
		}
		added = append(added, k)
	}
	if persist {
		if err := localjson.Write(e.path, next); err != nil {
			rollback()
			return settingsError{key: "无法保存截图设置", cause: err}
		}
	}
	e.settings = next
	e.out.setTarget(next, e.home)
	if !outputOnly {
		e.startError = nil
	}
	e.active, e.recording = want[0], want[1]
	for i, k := range held {
		if k != "" && k != want[i] {
			e.keys.Unregister(k)
		}
	}
	if !next.Enabled {
		e.clear()
	}
	if e.visible != nil {
		e.visible(next.Enabled)
	}
	return conflict
}
