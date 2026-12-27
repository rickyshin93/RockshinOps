package tray

import (
	"bytes"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"rockshinops/internal/metrics"
	"rockshinops/internal/trayimage"
)

const hiddenThrottleInterval = 10 * time.Second

// BatteryIconConfig is the comparable subset of battery icon preferences
// that affects tray projection and coalescing.
type BatteryIconConfig struct {
	Style         string
	ShowPercent   bool
	LowPowerColor bool
}

// Frame is an immutable update emitted by system sampling or preference saves.
type Frame struct {
	Sequence         uint64
	Language         string
	MenuBarItems     []string
	ChargeManagement bool
	BatteryIcon      BatteryIconConfig
	Snapshot         metrics.Snapshot
}

// DispatchKey captures every dimension that changes rendered tray output.
// Because it is a comparable value struct, coalescing cannot drift by forgetting a field.
type DispatchKey struct {
	Title            string
	MenuBarItems     string
	Language         string
	CapacityError    string
	BatteryIcon      BatteryIconConfig
	ChargeManagement bool
	BatteryCharging  bool
	BatteryLowPower  bool
	BatteryExternal  bool
	BatteryPresent   bool
	BatteryError     string
}

// MainView is the projected presentation state for the primary status item.
type MainView struct {
	Title           string
	Image           []byte
	ToolTip         string
	CapacityLabel   string
	ActivityLabel   string
	UpdatedLabel    string
	ShowChargeItem  bool
	HasAwakeFeature bool
}

// BatteryKey describes the visible icon and its localized label, including the reading.
type BatteryKey struct {
	ToolTip    string
	Symbol     string
	Appearance trayimage.Battery
}

// BatteryPlan describes whether the companion battery tray item should exist
// and which menu bar items remain for the primary tray in each outcome.
type BatteryPlan struct {
	BatteryKey
	WantItem      bool
	RenderImage   func() []byte
	SplitItems    []string
	FallbackItems []string
}

// MainTray adapts the OS primary status bar item. All methods are called on the UI thread.
type MainTray interface {
	SetIcon(png []byte, template bool) error
	RestoreDefaultIcon() error
	SetTitle(title string)
	SetToolTip(tip string)
	SetCapacityLabel(label string)
	SetActivityLabel(label string)
	SetUpdatedLabel(label string)
	SetChargeVisible(visible bool)
	Dark() bool
}

// BatteryTray adapts the optional companion battery status bar item (macOS).
// All methods are called on the UI thread.
type BatteryTray interface {
	Ensure(png []byte, template bool, tooltip string) error
	Update(png []byte, template bool, tooltip string) error
	Destroy()
}

// Hooks connects domain projection and OS lifecycle callbacks to Presenter.
type Hooks struct {
	DispatchMain       func(func())
	Now                func() time.Time
	MenuTrackingActive func() bool
	MenuTrackingMain   func() bool
	LowPowerMode       func() bool
	MainVisible        func() bool
	AwakeWatching      func() bool
	AwakeActive        func() (bool, string)
	EvaluateAwake      func(metrics.Battery)
	RefreshAwake       func()
	ApplyLanguage      func(string)
	Title              func(Frame) string
	ProjectBattery     func(frame Frame, dark bool) BatteryPlan
	ProjectMain        func(frame Frame, items []string, awakeActive bool, awakeLabel string) MainView
	LogError           func(op string, err error)
}

// Presenter coordinates producer-side coalescing, sequence ordering, menu-tracking
// deferral, and UI-thread diffing for both the primary and companion battery trays.
type Presenter struct {
	mainTray    MainTray
	batteryTray BatteryTray
	hooks       Hooks

	quitting atomic.Bool

	// Producer-side state guarded by mu. Never held across UI callbacks.
	mu             sync.Mutex
	newestSequence uint64
	lastKey        DispatchKey
	lastDispatched time.Time
	pendingFrame   Frame
	hasPending     bool

	// UI-thread-only state.
	language          string
	latest            Frame
	lastTitle         string
	lastImage         []byte
	lastToolTip       string
	lastCapacityLabel string
	lastActivityLabel string
	lastUpdatedLabel  string
	lastChargeVisible *bool
	batteryCreated    bool
	lastBatteryKey    BatteryKey
}

// NewPresenter constructs a unified tray presenter with safe defaults for optional hooks.
func NewPresenter(initialLanguage string, mainTray MainTray, batteryTray BatteryTray, hooks Hooks) *Presenter {
	if hooks.Now == nil {
		hooks.Now = time.Now
	}
	if hooks.DispatchMain == nil {
		hooks.DispatchMain = func(fn func()) { fn() }
	}
	if hooks.LogError == nil {
		hooks.LogError = func(string, error) {}
	}
	return &Presenter{
		mainTray:    mainTray,
		batteryTray: batteryTray,
		hooks:       hooks,
		language:    initialLanguage,
		lastTitle:   "—",
	}
}

// Shutdown permanently halts future dispatches and UI updates. Safe from any goroutine.
func (p *Presenter) Shutdown() {
	p.quitting.Store(true)
}

// Publish accepts a frame from any producer goroutine, enforces sequence monotonicity,
// coalesces redundant hidden-window updates, defers updates during menu tracking, and
// schedules UI-thread presentation.
func (p *Presenter) Publish(frame Frame) {
	if p.quitting.Load() {
		return
	}
	title := ""
	if p.hooks.Title != nil {
		title = p.hooks.Title(frame)
	}
	now := p.hooks.Now()
	key := DispatchKey{
		Title:            title,
		MenuBarItems:     strings.Join(frame.MenuBarItems, "\x00"),
		Language:         frame.Language,
		CapacityError:    frame.Snapshot.Disk.CapacityError,
		BatteryIcon:      frame.BatteryIcon,
		ChargeManagement: frame.ChargeManagement,
		BatteryCharging:  frame.Snapshot.Battery.Charging,
		BatteryExternal:  frame.Snapshot.Battery.ExternalPower,
		BatteryPresent:   frame.Snapshot.Battery.Present,
		BatteryError:     frame.Snapshot.Battery.Error,
	}
	mainVisible := p.hooks.MainVisible != nil && p.hooks.MainVisible()
	awakeWatching := p.hooks.AwakeWatching != nil && p.hooks.AwakeWatching()
	if frame.BatteryIcon.LowPowerColor && key.BatteryPresent && p.hooks.LowPowerMode != nil && slices.Contains(frame.MenuBarItems, "battery") {
		key.BatteryLowPower = p.hooks.LowPowerMode()
	}

	p.mu.Lock()
	tracking := p.hooks.MenuTrackingActive != nil && p.hooks.MenuTrackingActive()
	if frame.Sequence <= p.newestSequence {
		p.mu.Unlock()
		return
	}
	p.newestSequence = frame.Sequence
	skip := !tracking && !mainVisible &&
		!awakeWatching &&
		!p.lastDispatched.IsZero() &&
		now.Sub(p.lastDispatched) < hiddenThrottleInterval &&
		!frame.Snapshot.Disk.CapacityFresh &&
		key == p.lastKey
	deferred := false
	if !skip {
		p.lastKey = key
		p.lastDispatched = now
		if tracking {
			p.pendingFrame = frame
			p.hasPending = true
			deferred = true
		} else {
			p.hasPending = false
		}
	}
	p.mu.Unlock()

	if skip || deferred {
		return
	}
	p.hooks.DispatchMain(func() {
		p.applyFrame(frame)
	})
}

// MenuTrackingEnded must be called on the UI thread when OS menu tracking finishes.
// It flushes any deferred frame, refreshes awake state, and repaints the latest view.
func (p *Presenter) MenuTrackingEnded() {
	if p.quitting.Load() {
		return
	}
	var pending Frame
	var hasPending bool
	p.mu.Lock()
	if p.hasPending {
		pending, hasPending, p.hasPending = p.pendingFrame, true, false
	}
	p.mu.Unlock()

	if hasPending {
		p.applyFrame(pending)
	}
	if p.hooks.RefreshAwake != nil {
		p.hooks.RefreshAwake()
	}
	p.Repaint()
}

// Repaint must be called on the UI thread after appearance or awake state changes.
func (p *Presenter) Repaint() {
	if p.quitting.Load() || p.latest.Sequence == 0 {
		return
	}
	if p.hooks.MenuTrackingMain != nil && p.hooks.MenuTrackingMain() {
		return
	}
	p.paintLatest()
}

func (p *Presenter) applyFrame(frame Frame) {
	if p.quitting.Load() || frame.Sequence <= p.latest.Sequence {
		return
	}
	// Tracking can begin between Publish and the main-thread callback.
	if p.hooks.MenuTrackingActive != nil && p.hooks.MenuTrackingActive() {
		p.mu.Lock()
		if !p.hasPending || frame.Sequence > p.pendingFrame.Sequence {
			p.pendingFrame, p.hasPending = frame, true
		}
		p.mu.Unlock()
		return
	}
	if p.language != frame.Language {
		p.language = frame.Language
		if p.hooks.ApplyLanguage != nil {
			p.hooks.ApplyLanguage(frame.Language)
		}
	}
	p.latest = frame
	if p.hooks.EvaluateAwake != nil {
		p.hooks.EvaluateAwake(frame.Snapshot.Battery)
	}
	p.Repaint()
}

func (p *Presenter) paintLatest() {
	frame := p.latest
	mainItems := frame.MenuBarItems
	if p.batteryTray != nil && p.hooks.ProjectBattery != nil {
		plan := p.hooks.ProjectBattery(frame, p.mainTray.Dark())
		mainItems = p.paintBattery(plan)
	}

	awakeActive, awakeLabel := false, ""
	if p.hooks.AwakeActive != nil {
		awakeActive, awakeLabel = p.hooks.AwakeActive()
	}
	view := p.hooks.ProjectMain(frame, mainItems, awakeActive, awakeLabel)

	if view.HasAwakeFeature && (p.lastChargeVisible == nil || *p.lastChargeVisible != view.ShowChargeItem) {
		p.mainTray.SetChargeVisible(view.ShowChargeItem)
		v := view.ShowChargeItem
		p.lastChargeVisible = &v
	}

	image := view.Image
	if image != nil && !bytes.Equal(image, p.lastImage) {
		if err := p.mainTray.SetIcon(image, true); err != nil {
			p.hooks.LogError("set menu bar image", err)
			image = nil
		} else {
			p.lastImage = image
		}
	}
	title := ""
	if image == nil {
		title = view.Title
		if p.lastImage != nil {
			if err := p.mainTray.RestoreDefaultIcon(); err != nil {
				p.hooks.LogError("restore menu bar icon", err)
			} else {
				p.lastImage = nil
			}
		}
	}
	if title != p.lastTitle {
		p.mainTray.SetTitle(title)
		p.lastTitle = title
	}
	if view.ToolTip != p.lastToolTip {
		p.mainTray.SetToolTip(view.ToolTip)
		p.lastToolTip = view.ToolTip
	}
	if view.CapacityLabel != p.lastCapacityLabel {
		p.mainTray.SetCapacityLabel(view.CapacityLabel)
		p.lastCapacityLabel = view.CapacityLabel
	}
	if view.ActivityLabel != p.lastActivityLabel {
		p.mainTray.SetActivityLabel(view.ActivityLabel)
		p.lastActivityLabel = view.ActivityLabel
	}
	if view.UpdatedLabel != p.lastUpdatedLabel {
		p.mainTray.SetUpdatedLabel(view.UpdatedLabel)
		p.lastUpdatedLabel = view.UpdatedLabel
	}
}

func (p *Presenter) paintBattery(plan BatteryPlan) []string {
	if !plan.WantItem {
		if p.batteryCreated {
			p.batteryTray.Destroy()
			p.batteryCreated = false
			p.lastBatteryKey = BatteryKey{}
		}
		return plan.FallbackItems
	}
	if p.batteryCreated && plan.BatteryKey == p.lastBatteryKey {
		return plan.SplitItems
	}
	image := plan.RenderImage()
	template := plan.Appearance.Template()
	if !p.batteryCreated {
		if image == nil {
			return plan.FallbackItems
		}
		if err := p.batteryTray.Ensure(image, template, plan.ToolTip); err != nil {
			p.hooks.LogError("create battery item", err)
			return plan.FallbackItems
		}
		p.batteryCreated = true
		p.lastBatteryKey = plan.BatteryKey
		return plan.SplitItems
	}
	// Update can change the tooltip even if rendering or installing the icon fails.
	p.lastBatteryKey = BatteryKey{}
	if err := p.batteryTray.Update(image, template, plan.ToolTip); err != nil {
		p.hooks.LogError("set battery icon", err)
		return plan.SplitItems
	}
	if image == nil {
		return plan.SplitItems
	}
	p.lastBatteryKey = plan.BatteryKey
	return plan.SplitItems
}
