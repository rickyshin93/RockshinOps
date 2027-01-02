// Package screenshot coordinates one interactive capture and independent floating pins.
package screenshot

import (
	"errors"
	"log"
	"path/filepath"
	"time"

	"rockshinops/internal/localization"
)

type adapter interface {
	permission(request, declined bool) bool
	capture(uint64, uintptr, Config, Mode)
	dismiss(uint64)
	closePins()
	localizePins()
	notice(string)
}

type Hooks struct {
	HideLauncher func() uintptr
	Tracking     func() bool
	OnMain       func(func())
}

type Mode string

const (
	Screenshot Mode = "screenshot"
	Record     Mode = "record"
	Scroll     Mode = "scroll"
)

type phase uint8

const (
	idle phase = iota
	waitingMenu
	delaying
	capturing
	interactive
)

type pin struct {
	creatingFor uint64
	bytes       int64
	closed      bool
}

// All engine transitions run on the host main thread. Only the output registry
// is shared with encoders. Never wait for an encoder during teardown.
type Engine struct {
	cfg               Config
	home, path        string
	keys              shortcuts
	hooks             Hooks
	native            adapter
	settings          ScreenshotSettings
	active, recording string
	mode              Mode
	startError        error
	visible           func(bool)
	paused, closed    bool
	declined          bool
	seq, session      uint64
	phase             phase
	timer             *time.Timer
	pins              map[uint64]*pin
	pinBytes          int64
	out               outputs
}

func New(cfg Config, dir, home string, keys shortcuts, hooks Hooks) *Engine {
	e := &Engine{cfg: cfg, path: filepath.Join(dir, "screenshot.json"), home: home, keys: keys, hooks: hooks, pins: make(map[uint64]*pin)}
	e.native = platform(e)
	if e.native != nil {
		if err := e.load(); err != nil {
			e.settings = cfg.defaults()
			e.settings.Enabled = false
			e.startError = settingsError{key: "无法读取截图设置", cause: err}
			log.Print(e.startError)
		}
	}
	return e
}

func (e *Engine) Start() {
	if e.native == nil || e.startError != nil {
		return
	}
	e.startError = e.change(e.settings, false)
}

func (e *Engine) BindTrayVisibility(update func(bool)) {
	e.visible = update
	update(e.native != nil && e.settings.Enabled)
}

func (e *Engine) Capture(tray bool) { e.CaptureMode(tray, Screenshot) }
func (e *Engine) CaptureMode(tray bool, mode Mode) {
	if e.native == nil || !e.settings.Enabled || e.paused || e.closed || e.phase != idle {
		return
	}
	if !e.native.permission(false, e.declined) {
		e.native.notice(localization.T("请在设置中允许屏幕录制后再截图"))
		return
	}
	e.seq++
	e.session = e.seq
	e.mode = mode
	if tray {
		e.phase = waitingMenu
		e.MenuEnded()
	} else {
		e.begin()
	}
}

func (e *Engine) after(d time.Duration, fn func()) {
	id := e.session
	e.timer = time.AfterFunc(d, func() {
		e.hooks.OnMain(func() {
			if e.session == id {
				fn()
			}
		})
	})
}

func (e *Engine) MenuEnded() {
	if e.phase != waitingMenu || e.hooks.Tracking() {
		return
	}
	e.phase = delaying
	e.after(time.Duration(e.cfg.TrayCaptureDelayMs)*time.Millisecond, func() {
		if e.hooks.Tracking() {
			e.phase = waitingMenu
			return
		}
		e.begin()
	})
}

func (e *Engine) begin() {
	if e.paused {
		e.end(e.session)
		return
	}
	e.phase = capturing
	id := e.session
	handle := e.hooks.HideLauncher()
	e.after(time.Duration(e.cfg.CaptureTimeoutSeconds)*time.Second, func() {
		if e.phase == capturing {
			e.end(id)
			e.native.notice(localization.T("截图超时，请重试"))
		}
	})
	e.native.capture(id, handle, e.cfg, e.mode)
}

func (e *Engine) ready(id uint64) bool {
	if e.session != id || e.phase != capturing {
		return false
	}
	e.timer.Stop()
	e.declined = false
	e.phase = interactive
	e.out.allow(id)
	return true
}

func (e *Engine) denied(id uint64) {
	if e.session == id && (e.phase == capturing || e.phase == interactive) {
		e.declined = true
	}
}

func (e *Engine) end(id uint64) {
	if id == 0 || e.session != id {
		return
	}
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	e.out.cancel(id)
	for _, p := range e.pins {
		if p.creatingFor == id {
			p.closed = true
		}
	}
	e.phase = idle
	e.session = 0
	e.native.dismiss(id)
}

func (e *Engine) canStartOutput(owner uint64) bool {
	if e.paused || e.closed {
		return false
	}
	if owner == e.session {
		return e.phase == interactive
	}
	p := e.pins[owner]
	return p != nil && p.creatingFor == 0 && !p.closed
}

func (e *Engine) reserve(session uint64, stride, height int64) uint64 {
	if session != e.session || !e.canStartOutput(session) || stride <= 0 || height <= 0 ||
		stride > (e.cfg.MaxPinMemoryBytes-e.pinBytes)/height {
		return 0
	}
	open := 0
	for _, p := range e.pins {
		if !p.closed {
			open++
		}
	}
	if open >= e.cfg.MaxPins {
		return 0
	}
	e.seq++
	cost := stride * height
	e.pinBytes += cost
	e.pins[e.seq] = &pin{bytes: cost, creatingFor: session}
	return e.seq
}

func (e *Engine) commitPin(id uint64) bool {
	p := e.pins[id]
	if p == nil || p.closed || p.creatingFor == 0 || p.creatingFor != e.session {
		return false
	}
	p.creatingFor = 0
	e.out.allow(id)
	return true
}

func (e *Engine) closePin(id uint64, release bool) {
	if p := e.pins[id]; p != nil {
		p.closed = true
		e.out.cancel(id)
		if release {
			e.pinBytes -= p.bytes
			delete(e.pins, id)
		}
	}
}

func (e *Engine) clear() {
	e.end(e.session)
	for id := range e.pins {
		e.closePin(id, false)
	}
	e.native.closePins()
}

func (e *Engine) Pause(paused bool) { e.paused = paused }

func (e *Engine) Localize() {
	if !e.closed && len(e.pins) > 0 {
		e.native.localizePins()
	}
}

func (e *Engine) Stop() {
	if e.closed || e.native == nil {
		return
	}
	e.closed = true
	e.clear()
	// OnQuit runs after the event loop. No owners can start creating files now.
	// Drain only the gap before a temporary path is tracked, never encoding or writes.
	e.out.creating.Wait()
	if e.recording != "" {
		e.keys.Unregister(e.recording)
		e.recording = ""
	}
	if e.active != "" {
		e.keys.Unregister(e.active)
		e.active = ""
	}
}

type IPC struct{ engine *Engine }

func (e *Engine) IPC() *IPC { return &IPC{e} }
func (e *Engine) status(request bool) ScreenshotStatus {
	if e.native == nil {
		return ScreenshotStatus{}
	}
	granted := e.native.permission(request, e.declined)
	// A settings action cannot prove that ScreenCaptureKit has accepted access.
	// A real negative preflight makes subsequent preflight results meaningful again.
	if !granted && !request {
		e.declined = false
	}
	var message string
	if e.startError != nil {
		message = e.startError.Error()
	}
	return ScreenshotStatus{true, e.settings, e.active != "", granted && !e.declined, message}
}

func (i *IPC) ScreenshotConfiguration() (s ScreenshotStatus) {
	i.engine.hooks.OnMain(func() { s = i.engine.status(false) })
	return
}
func (i *IPC) RequestScreenshotPermission() (s ScreenshotStatus, err error) {
	e := i.engine
	if e.native == nil {
		return s, errors.ErrUnsupported
	}
	e.hooks.OnMain(func() { s = e.status(true) })
	return
}
func (i *IPC) SaveScreenshotSettings(next ScreenshotSettings) (s ScreenshotStatus, err error) {
	e := i.engine
	if e.native == nil {
		return s, errors.ErrUnsupported
	}
	e.hooks.OnMain(func() { err = e.change(next, true); s = e.status(false) })
	return
}
