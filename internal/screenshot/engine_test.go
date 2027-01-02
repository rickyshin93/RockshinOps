package screenshot

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

type fakeDesktop struct {
	permissionGranted, tracking     bool
	requested, starts, ends, clears int
	last                            string
	mode                            Mode
	shortcuts                       map[string]func()
}

func (f *fakeDesktop) permission(request, declined bool) bool {
	if request {
		f.requested++
		if declined {
			return false
		}
	}
	return f.permissionGranted
}
func (f *fakeDesktop) capture(_ uint64, _ uintptr, _ Config, m Mode) { f.starts++; f.mode = m }
func (f *fakeDesktop) dismiss(uint64)                                { f.ends++ }
func (f *fakeDesktop) closePins()                                    { f.clears++ }
func (f *fakeDesktop) localizePins()                                 {}
func (f *fakeDesktop) notice(text string)                            { f.last = text }
func (f *fakeDesktop) Register(key string, fn func()) error {
	if f.shortcuts[key] != nil {
		return errors.New("occupied")
	}
	f.shortcuts[key] = fn
	fn() // A callback during registration cannot start capture.
	return nil
}
func (f *fakeDesktop) Unregister(key string) { delete(f.shortcuts, key) }

func setup(t *testing.T) (*Engine, *fakeDesktop) {
	t.Helper()
	f := &fakeDesktop{permissionGranted: true, shortcuts: map[string]func(){}}
	dir := t.TempDir()
	c := Config{Recording: RecordingConfig{"Alt+Shift+R", 3600, 3, 30, 10, 960}, DefaultShortcut: map[string]string{"darwin": "Alt+A"}, DefaultSaveDir: "~/Desktop", DefaultFormat: "png", CaptureTimeoutSeconds: 5, MaxPins: 2, MaxPinMemoryBytes: 64, MaxScrollPixels: 32000000, ScrollIntervalMs: 250, OCRLanguages: []string{"en-US"}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	e := &Engine{cfg: c, home: dir, path: filepath.Join(dir, "screenshot.json"), keys: f, native: f, pins: make(map[uint64]*pin),
		hooks: Hooks{OnMain: func(fn func()) { fn() }, Tracking: func() bool { return f.tracking }, HideLauncher: func() uintptr { return 0 }}}
	if err := e.load(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Stop)
	return e, f
}

func enable(t *testing.T, e *Engine) {
	t.Helper()
	p := e.settings
	p.Enabled = true
	if err := e.change(p, true); err != nil {
		t.Fatal(err)
	}
}

func TestValidation(t *testing.T) {
	e, _ := setup(t)
	data, err := os.ReadFile("testdata/darwin-function-keys.json")
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]bool
	if err := json.Unmarshal(data, &keys); err != nil {
		t.Fatal(err)
	}
	for key, available := range keys {
		if (shortcutID("Alt+"+key) != "") != available {
			t.Errorf("unexpected Darwin availability for %s", key)
		}
	}
	for _, s := range []string{"", "A", "Shift+A", "Ctrl+Ctrl+B", "Alt+", "Alt+Bad", "Cmd+Space+Q"} {
		if shortcutID(s) != "" {
			t.Errorf("accepted %q", s)
		}
	}
	for _, s := range []string{"Cmd+Space", "Shift+Alt+F19", "Ctrl+,", "Alt+\\", "Cmd+`", "Alt+]"} {
		if shortcutID(s) == "" {
			t.Errorf("rejected %q", s)
		}
	}
	p := e.settings
	p.SaveDir = "../Desktop"
	if p.validate() == nil {
		t.Fatal("accepted relative directory")
	}
	p.SaveDir = "~/Desktop"
	if p.directory(e.home) != filepath.Join(e.home, "Desktop") {
		t.Fatal("wrong home")
	}
	p.Format = "gif"
	if p.validate() == nil {
		t.Fatal("accepted gif")
	}
	c := e.cfg
	c.MaxScrollPixels = 0
	if c.Validate() == nil {
		t.Fatal("accepted zero scroll pixel limit")
	}
	c = e.cfg
	c.ScrollIntervalMs = 0
	if c.Validate() == nil {
		t.Fatal("accepted zero capture interval")
	}
	c = e.cfg
	c.MaxPins = 0
	if c.Validate() == nil {
		t.Fatal("accepted zero pin limit")
	}
}

func TestShortcutTransaction(t *testing.T) {
	e, f := setup(t)
	e.Start()
	if len(f.shortcuts) != 0 {
		t.Fatal("default enabled")
	}
	var visible bool
	e.BindTrayVisibility(func(v bool) { visible = v })
	enable(t, e)
	if !visible || f.starts != 0 {
		t.Fatal("uncommitted shortcut active or tray missing")
	}
	old := f.shortcuts["Alt+A"]
	f.shortcuts["Cmd+Space"] = func() {}
	next := e.settings
	next.Shortcut = "Cmd+Space"
	if err := e.change(next, true); err == nil || e.active != "Alt+A" || len(f.shortcuts) != 3 {
		t.Fatal("collision changed binding")
	}
	next.Shortcut = "Ctrl+Alt+B"
	path := e.path
	e.path = filepath.Join(path, "invalid")
	if err := e.change(next, true); err == nil || f.shortcuts[next.Shortcut] != nil || e.settings.Shortcut != "Alt+A" {
		t.Fatal("write rollback failed")
	}
	e.path = path
	if err := e.change(next, true); err != nil {
		t.Fatal(err)
	}
	next.Shortcut = "Alt+Ctrl+B"
	if err := e.change(next, true); err != nil || e.active != "Ctrl+Alt+B" {
		t.Fatal("modifier order changed the active registration")
	}
	old()
	if f.starts != 0 {
		t.Fatal("obsolete callback captured")
	}
	next.Enabled = false
	if err := e.change(next, true); err != nil || visible || len(f.shortcuts) != 1 {
		t.Fatal("disable removed wrong binding")
	}
	if err := e.load(); err != nil || e.settings != next {
		t.Fatal("settings persistence")
	}
}

func TestStartupConflictAndRetry(t *testing.T) {
	e, f := setup(t)
	e.settings.Enabled = true
	f.shortcuts["Alt+A"] = func() {}
	e.Start()
	status := e.IPC().ScreenshotConfiguration()
	if status.Registered || status.Error == "" || !status.Settings.Enabled {
		t.Fatal(status)
	}
	e.Capture(false)
	if f.starts != 1 {
		t.Fatal("registration failure disabled capture")
	}
	e.end(e.session)
	output := status.Settings
	output.Format = "jpg"
	output.SaveDir = "~/Screenshots"
	updated, err := e.IPC().SaveScreenshotSettings(output)
	if err != nil || updated.Registered || updated.Error != status.Error || updated.Settings != output {
		t.Fatal("output-only save during a shortcut conflict", updated, err)
	}
	if err := e.load(); err != nil || e.settings != output {
		t.Fatal("output settings not persisted", err)
	}
	delete(f.shortcuts, "Alt+A")
	status, err = e.IPC().SaveScreenshotSettings(e.settings)
	if err != nil || !status.Registered || status.Error != "" {
		t.Fatal(status, err)
	}
}

func TestCaptureGenerationAndQuit(t *testing.T) {
	e, f := setup(t)
	enable(t, e)
	f.permissionGranted = false
	e.Capture(false)
	if e.session != 0 || f.requested != 0 || f.last == "" {
		t.Fatal("missing preflight")
	}
	_, _ = e.IPC().RequestScreenshotPermission()
	if f.requested != 1 {
		t.Fatal("explicit request missing")
	}
	f.permissionGranted = true
	f.tracking = true
	e.Capture(true)
	first := e.session
	e.Capture(false)
	if first == 0 || e.session != first || f.starts != 0 {
		t.Fatal("parallel capture")
	}
	f.tracking = false
	e.cfg.TrayCaptureDelayMs = 30000
	e.MenuEnded()
	p := e.settings
	p.Enabled = false
	if err := e.change(p, true); err != nil || e.phase != idle {
		t.Fatal("tray timer survived disable")
	}
	enable(t, e)
	e.Pause(true)
	e.Capture(false)
	if e.session != 0 {
		t.Fatal("started while quitting")
	}
	e.Pause(false)
	e.Capture(false)
	id := e.session
	if f.starts != 1 || e.ready(first) || !e.ready(id) || e.ready(id) {
		t.Fatal("generation mismatch")
	}
	e.end(first)
	if e.session != id {
		t.Fatal("old completion canceled new session")
	}
	e.Stop()
	if !e.closed || e.phase != idle || len(f.shortcuts) != 0 || e.ready(id) {
		t.Fatal("incomplete shutdown")
	}
}

func TestLateFrameAfterTimeout(t *testing.T) {
	e, f := setup(t)
	enable(t, e)
	queue := make(chan func(), 2)
	e.hooks.OnMain = func(fn func()) { queue <- fn }
	e.cfg.CaptureTimeoutSeconds = 0
	e.Capture(false)
	first := e.session
	select {
	case timeout := <-queue:
		timeout()
	case <-time.After(time.Second):
		t.Fatal("deadline missed")
	}
	if e.phase != idle || f.ends != 1 || f.last == "" {
		t.Fatal("not canceled")
	}
	e.cfg.CaptureTimeoutSeconds = 5
	e.Capture(false)
	if e.ready(first) || !e.ready(e.session) {
		t.Fatal("late frame accepted")
	}
}

func TestRuntimeDeclineOverridesPositivePreflight(t *testing.T) {
	e, desktop := setup(t)
	enable(t, e)
	e.Capture(false)
	first := e.session
	e.denied(first)
	e.end(first)
	ipc := e.IPC()
	if ipc.ScreenshotConfiguration().Permission || ipc.ScreenshotConfiguration().Permission || desktop.requested != 0 {
		t.Fatal("runtime denial hidden or status read prompted")
	}
	if s, err := ipc.RequestScreenshotPermission(); err != nil || s.Permission || desktop.requested != 1 {
		t.Fatal("expected explicit settings route after runtime denial", s, err)
	}
	if ipc.ScreenshotConfiguration().Permission {
		t.Fatal("opening settings alone must not override a runtime denial")
	}
	desktop.permissionGranted = false
	if ipc.ScreenshotConfiguration().Permission {
		t.Fatal("negative preflight ignored")
	}
	desktop.permissionGranted = true
	e.Capture(false)
	e.denied(first)
	if !ipc.ScreenshotConfiguration().Permission {
		t.Fatal("late denial from a previous capture")
	}
	e.denied(e.session)
	e.end(e.session)
	e.Capture(false)
	if !e.ready(e.session) || !ipc.ScreenshotConfiguration().Permission {
		t.Fatal("successful capture must clear the earlier denial")
	}
}

func TestCanceledPinReturnsSlotBeforeRendererFinishes(t *testing.T) {
	e, _ := setup(t)
	enable(t, e)
	e.cfg.MaxPins = 1
	e.Capture(false)
	e.ready(e.session)
	pending := e.reserve(e.session, 8, 4)
	if pending == 0 || e.canStartOutput(pending) {
		t.Fatal("initial reservation")
	}
	e.end(e.session)
	e.Capture(false)
	e.ready(e.session)
	if e.pinBytes != 32 || e.reserve(e.session, 8, 5) != 0 {
		t.Fatal("in-flight bitmap must still count against the memory cap")
	}
	next := e.reserve(e.session, 4, 2)
	if next == 0 || e.commitPin(pending) {
		t.Fatal("canceled pin still occupies the slot")
	}
	e.closePin(pending, true)
	e.closePin(pending, true)
	if e.pinBytes != 8 {
		t.Fatal("late completion released the wrong bytes")
	}
}

func TestPausePreventsNewPins(t *testing.T) {
	e, _ := setup(t)
	enable(t, e)
	e.Capture(false)
	e.ready(e.session)
	pinID := e.reserve(e.session, 4, 2)
	if !e.commitPin(pinID) || e.commitPin(pinID) {
		t.Fatal("pin should transfer to independent ownership once")
	}
	e.Pause(true)
	if e.canStartOutput(e.session) || e.canStartOutput(pinID) || e.reserve(e.session, 8, 4) != 0 {
		t.Fatal("output started during quit preparation")
	}
	e.Pause(false)
	if !e.canStartOutput(pinID) || e.reserve(e.session, 8, 4) == 0 {
		t.Fatal("existing selection did not resume")
	}
}

func TestPinOwnership(t *testing.T) {
	e, _ := setup(t)
	enable(t, e)
	e.Capture(false)
	id := e.session
	e.ready(id)
	first := e.reserve(id, 8, 4)
	second := e.reserve(id, 4, 2)
	if first == 0 || second == 0 || e.reserve(id, 1, 1) != 0 {
		t.Fatal("count limit")
	}
	if !e.commitPin(first) || !e.commitPin(second) {
		t.Fatal("pin commit")
	}
	e.end(id)
	e.Capture(false)
	e.ready(e.session)
	if _, _, ok := e.out.target(first); !ok {
		t.Fatal("old pin invalidated by new session")
	}
	e.closePin(first, false)
	if _, _, ok := e.out.target(first); ok {
		t.Fatal("closed pin can write")
	}
	if e.reserve(e.session, 8, 4) != 0 || e.reserve(e.session, math.MaxInt64, 3) != 0 {
		t.Fatal("byte cap bypassed")
	}
	e.closePin(first, true)
	e.closePin(first, true)
	if e.pinBytes != 8 || e.reserve(e.session, 8, 7) == 0 {
		t.Fatal("charged bytes not released exactly once")
	}
	e.Stop()
	if _, _, ok := e.out.target(second); ok {
		t.Fatal("pin remained live after quit")
	}
}

func TestQuitWhileRegisteringTempFile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, _ := setup(t)
		enable(t, e)
		e.Capture(false)
		id := e.session
		e.ready(id)
		dir := t.TempDir()
		resume, stopped := make(chan struct{}), make(chan struct{})
		done := make(chan error, 1)
		go func() {
			_, err := e.out.create(id, dir, func(dir, pattern string) (*os.File, error) {
				f, err := os.CreateTemp(dir, pattern)
				<-resume
				return f, err
			})
			done <- err
		}()
		synctest.Wait()
		// Switching away from an owner must not stall the running event loop.
		e.end(id)
		go func() { e.Stop(); close(stopped) }()
		synctest.Wait()
		select {
		case <-stopped:
			t.Error("quit returned before the unregistered temporary file was removed")
		default:
		}
		close(resume)
		<-stopped
		if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
			t.Fatal(files, err)
		}
		if err := <-done; err != errCanceled {
			t.Fatal("expected cancellation", err)
		}
	})
}

func TestCleanupFailureDuringRegistration(t *testing.T) {
	var o outputs
	o.allow(1)
	_, err := o.create(1, t.TempDir(), func(dir, pattern string) (*os.File, error) {
		f, err := os.CreateTemp(dir, pattern)
		if err != nil {
			t.Fatal(err)
		}
		o.cancel(1)
		// Simulate a close failure when the worker discards the unregistered file.
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		return f, nil
	})
	if !errors.Is(err, os.ErrClosed) || errors.Is(err, errCanceled) {
		t.Fatal("cleanup failure hidden as cancellation", err)
	}
	o.allow(2)
	_, err = o.create(2, t.TempDir(), func(dir, pattern string) (*os.File, error) {
		// A nonempty directory makes unlink fail even when tests run as root.
		if err := os.WriteFile(filepath.Join(dir, "entry"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		o.cancel(2)
		return os.Open(dir)
	})
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) || pathErr.Op != "remove" || errors.Is(err, errCanceled) {
		t.Fatal("unlink failure hidden as cancellation", err)
	}
}

func TestCancelBeforePublication(t *testing.T) {
	testSaveCancellation(t, func(t *testing.T, out *outputs, id uint64, file *os.File, stop func()) {
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		stop()
		err := out.publishUnique(id, file.Name(), "png", time.Now(), publish)
		if !errors.Is(err, errCanceled) {
			t.Fatal("canceled save reached publication", err)
		}
	})
}

func testSaveCancellation(t *testing.T, check func(*testing.T, *outputs, uint64, *os.File, func())) {
	t.Helper()
	for _, action := range []string{"cancel", "close-pin", "quit"} {
		t.Run(action, func(t *testing.T) {
			e, _ := setup(t)
			enable(t, e)
			e.Capture(false)
			id := e.session
			e.ready(id)
			stop := func() { e.end(id) }
			switch action {
			case "close-pin":
				id = e.reserve(id, 8, 4)
				if !e.commitPin(id) {
					t.Fatal("commit pin")
				}
				e.end(e.session)
				stop = func() { e.closePin(id, false) }
			case "quit":
				stop = e.Stop
			}
			dir := t.TempDir()
			file, err := e.out.create(id, dir, os.CreateTemp)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := file.WriteString("partial"); err != nil {
				file.Close()
				t.Fatal(err)
			}
			check(t, &e.out, id, file, stop)
			if err := e.out.save(id, dir, "png", []byte("late encoder"), time.Now()); !errors.Is(err, errCanceled) {
				t.Fatal("late encoding succeeded", err)
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
				t.Fatal(files, err)
			}
		})
	}
}

func TestUnsupportedPlatform(t *testing.T) {
	e, _ := setup(t)
	e.native = nil
	if e.IPC().ScreenshotConfiguration().Supported {
		t.Fatal("unsupported backend advertised")
	}
	if _, err := e.IPC().SaveScreenshotSettings(e.settings); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatal(err)
	}
	if _, err := e.IPC().RequestScreenshotPermission(); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatal(err)
	}
}

func TestRecordingBindingsAndLegacySettings(t *testing.T) {
	e, f := setup(t)
	if err := os.WriteFile(e.path, []byte(`{"enabled":true,"shortcut":"Alt+A"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := e.load(); err != nil || e.settings.RecordingShortcut != "Alt+Shift+R" {
		t.Fatal("missing recording default", err)
	}
	e.Start()
	f.shortcuts["Alt+Shift+R"]()
	if f.mode != Record || !e.ready(e.session) {
		t.Fatal("shortcut did not open recording selection")
	}
	e.denied(e.session)
	if e.status(false).Permission {
		t.Fatal("live capture permission denial ignored")
	}
	e.CaptureMode(false, Scroll)
	if f.mode != Record || f.starts != 1 {
		t.Fatal("live session was replaced")
	}
	e.end(e.session)
	e.CaptureMode(false, Scroll)
	if f.mode != Scroll || f.starts != 2 {
		t.Fatal("scroll mode lost")
	}
	e.end(e.session)
	next := e.settings
	next.Shortcut = "Shift+Alt+R"
	if e.change(next, true) == nil {
		t.Fatal("accepted duplicate accelerator")
	}
	next.Shortcut, next.RecordingShortcut = "Cmd+B", "Cmd+R"
	f.shortcuts["Cmd+R"] = func() {}
	if e.change(next, true) == nil || f.shortcuts["Cmd+B"] != nil || e.active != "Alt+A" || e.recording != "Alt+Shift+R" {
		t.Fatal("partial registration survived a conflict")
	}
	e.Stop()
	if len(f.shortcuts) != 1 || f.shortcuts["Cmd+R"] == nil {
		t.Fatal("shortcut leak or removed unrelated binding")
	}
}

func TestRecordingStartupConflict(t *testing.T) {
	e, f := setup(t)
	e.settings.Enabled = true
	f.shortcuts["Alt+Shift+R"] = func() {}
	e.Start()
	if e.startError == nil || e.active != "Alt+A" || e.recording != "" {
		t.Fatal("recording conflict must preserve screenshot capture")
	}
	f.shortcuts["Alt+A"]()
	if f.mode != Screenshot {
		t.Fatal("wrong mode")
	}
	e.end(e.session)
	delete(f.shortcuts, "Alt+Shift+R")
	if err := e.change(e.settings, true); err != nil || e.startError != nil || e.recording != "Alt+Shift+R" {
		t.Fatal("recording retry failed", err)
	}
}
