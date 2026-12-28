package menubar

import (
	"errors"
	"time"
)

// ErrCaptureUnsupported indicates the host OS does not provide menu bar window image capture.
var ErrCaptureUnsupported = errors.New("menu bar window capture unavailable")

// ErrItemListUnavailable indicates WindowServer or MenuBarAgent could not enumerate status items.
var ErrItemListUnavailable = errors.New("menu bar item list unavailable")

// Capabilities captures a single point-in-time read of native macOS menu-bar capabilities and flags.
type Capabilities struct {
	Supported             bool   `json:"supported"`
	AgentLayout           bool   `json:"agentLayout"`
	MacOS26               bool   `json:"macOS26"`
	Accessibility         bool   `json:"accessibility"`
	ScreenRecording       bool   `json:"screenRecording"`
	IceRunning            bool   `json:"iceRunning"`
	BarDark               bool   `json:"barDark"`
	PanelVisible          bool   `json:"panelVisible"`
	ControlActive         bool   `json:"controlActive"`
	AlwaysDividerActive   bool   `json:"alwaysDividerActive"`
	OwnPID                int    `json:"ownPID"`
	OwnBundleID           string `json:"ownBundleID"`
	DuplicateCopyConflict bool   `json:"duplicateCopyConflict"`
	TogglePNG             string `json:"togglePNG"`
}

// RawWindow is a registered WindowServer status-bar window (macOS 15/26).
type RawWindow struct {
	ID         uint32 `json:"id"`
	PID        int    `json:"pid"`
	Layer      int    `json:"layer"`
	OnScreen   bool   `json:"onScreen"`
	HasRawName bool   `json:"hasRawName"`
	RawName    string `json:"rawName"`
	OwnerName  string `json:"ownerName"`
	BundleID   string `json:"bundleID"`
	Bounds     Rect   `json:"bounds"`
}

// AXExtra represents a third-party app's AXExtrasMenuBar button (macOS 26 attribution fallback).
type AXExtra struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	PID   int     `json:"pid"`
	Owner string  `json:"owner"`
	Title string  `json:"title"`
}

// WindowServerSnapshot is the raw observation returned by the macOS 15/26 WindowServer adapter.
type WindowServerSnapshot struct {
	Windows            []RawWindow `json:"windows"`
	Screens            []Rect      `json:"screens"`
	PrimaryScreenMaxY  float64     `json:"primaryScreenMaxY"`
	DividerWindowID    uint32      `json:"dividerWindowID"`
	AlwaysWindowID     uint32      `json:"alwaysWindowID"`
	ToggleWindowID     uint32      `json:"toggleWindowID"`
	DividerScreenIndex int         `json:"dividerScreenIndex"`
	OwnPID             int         `json:"ownPID"`
	HasControl         bool        `json:"hasControl"`
	HasAlways          bool        `json:"hasAlways"`
	IsMacOS26          bool        `json:"isMacOS26"`
	StatusWindowLevel  int         `json:"statusWindowLevel"`
}

// RawAgentSlot is a single parsed AX slot from MenuBarAgent (macOS 27).
type RawAgentSlot struct {
	PID           int    `json:"pid"`
	Bundle        string `json:"bundle"`
	Owner         string `json:"owner"`
	Identifier    string `json:"identifier"`
	Title         string `json:"title"`
	Desc          string `json:"desc"`
	Rect          Rect   `json:"rect"`
	SlotBounds    Rect   `json:"slotBounds"`
	HasSlotBounds bool   `json:"hasSlotBounds"`
	Overflowed    bool   `json:"overflowed"`
	ElementHandle uint64 `json:"elementHandle"`
	ElementKey    string `json:"elementKey"`
}

// OwnStatusItem describes one of RockshinOps' own NSStatusItems (metrics/charge/toggle).
type OwnStatusItem struct {
	AutosaveName string `json:"autosaveName"`
	ToolTip      string `json:"toolTip"`
	Frame        Rect   `json:"frame"`
	Visible      bool   `json:"visible"`
	Toggle       bool   `json:"toggle"`
	ImagePNG     string `json:"imagePNG"`
}

// RunningApp is a lightweight view of NSWorkspace.runningApplications for macOS 27 layout & assessment.
type RunningApp struct {
	PID           int    `json:"pid"`
	BundleID      string `json:"bundleID"`
	LocalizedName string `json:"localizedName"`
}

// AgentSnapshot is the raw observation returned by the macOS 27 MenuBarAgent adapter.
type AgentSnapshot struct {
	Slots              []RawAgentSlot  `json:"slots"`
	OwnItems           []OwnStatusItem `json:"ownItems"`
	RunningApps        []RunningApp    `json:"runningApps"`
	OwnPID             int             `json:"ownPID"`
	OwnBundleID        string          `json:"ownBundleID"`
	ControlX           float64         `json:"controlX"`
	HasControlWindow   bool            `json:"hasControlWindow"`
	ControlCenterOwner string          `json:"controlCenterOwner"`
	InputSourceID      string          `json:"inputSourceID"`
	InputSourceName    string          `json:"inputSourceName"`
	BarDark            bool            `json:"barDark"`
}

// AgentEntry is the Go Engine's tracked identity record for a macOS 27 MenuBarAgent status item.
type AgentEntry struct {
	ID            uint32
	PID           int
	Bundle        string
	GroupKey      string
	ItemKey       string
	SysID         int
	Name          string
	Owner         string
	Rect          Rect
	SlotBounds    Rect
	HasSlotBounds bool
	Movable       bool
	Toggle        bool
	OwnID         string
	Live          bool
	Overflowed    bool
	Placeholder   bool
	ElementHandle uint64
	ElementKey    string
	// missedScans counts consecutive scans where this saved sibling was absent while its app group was live.
	missedScans int
}

func (e *AgentEntry) effectiveBounds() Rect {
	if e.HasSlotBounds {
		return e.SlotBounds
	}
	return e.Rect
}

func (e *AgentEntry) clone() *AgentEntry {
	if e == nil {
		return nil
	}
	cp := *e
	return &cp
}

// AgentBarWindow describes a layer-24 MenuBarAgent backing window for icon cropping.
type AgentBarWindow struct {
	WID    uint32 `json:"wid"`
	Bounds Rect   `json:"bounds"`
}

// AgentCaptureSpec describes one macOS 27 icon crop job.
type AgentCaptureSpec struct {
	ID          uint32
	PID         int
	ItemKey     string
	Name        string
	BarWID      uint32
	CropRect    Rect
	EntryRect   Rect
	FixedSystem bool
	Dark        bool
}

// FallbackIconRequest asks the native adapter to render an app or SF Symbol fallback icon.
type FallbackIconRequest struct {
	ID     uint32 `json:"id"`
	PID    int    `json:"pid"`
	Bundle string `json:"bundle"`
	SysID  int    `json:"sysID"`
	Name   string `json:"name"`
	Dark   bool   `json:"dark"`
}

// AssessmentPlan is the exact macOS 27 visibility filter calculated by the Go Engine.
type AssessmentPlan struct {
	Active                bool            `json:"active"`
	AllowedSystem         []int           `json:"allowedSystem"`
	AllowedBundles        []string        `json:"allowedBundles"`
	OwnVisibility         map[string]bool `json:"ownVisibility"`
	DuplicateCopyConflict bool            `json:"duplicateCopyConflict"`
}

// WindowMovePlan is the exact macOS 15/26 Command-drag gesture calculated by the Go Engine.
type WindowMovePlan struct {
	WID      uint32
	PID      int
	Original Rect
	DestWID  uint32
	Target   Point
	Append   bool
}

// LayoutData is the persisted macOS 27 section assignment and concealed panel order.
type LayoutData struct {
	Sections map[string]string `json:"sections"`
	Order    []string          `json:"order"`
}

// LayoutStore persists macOS 27 layout state (NSUserDefaults on macOS, memory/JSON in tests).
type LayoutStore interface {
	Load() LayoutData
	Save(LayoutData)
}

// HotkeyRegistrar registers and unregisters global menu-bar shortcuts.
type HotkeyRegistrar interface {
	Register(key string, fn func()) error
	Unregister(key string)
}

// UIToken pairs a lifecycle epoch (advanced ONLY by Start, SaveSettings enable/disable, and Stop)
// with a monotonically increasing interaction generation within that lifecycle.
type UIToken struct {
	Lifecycle uint64
	Action    uint64
}

// WindowServerPort is the typed OS adapter seam for macOS 15/26 WindowServer operations.
type WindowServerPort interface {
	ScanWindows() (WindowServerSnapshot, error)
	ScanAXExtras() []AXExtra
	WindowFrame(wid uint32, ownerPID int) (Rect, bool)
	WaitForFrameChange(wid uint32, initial Rect, timeout time.Duration) bool
	DeliverMoveGesture(plan WindowMovePlan, lifecycleGen uint64) bool
	ClickPoint(p Point, lifecycleGen uint64) bool
	PointVisibleOnAnyScreen(p Point) bool
	SetDividerLengths(expanded, showingAll bool, tok UIToken)
	DividerWindowID() uint32
	CaptureWindowIcon(wid uint32, pid int, lifecycleGen uint64) (pngDataURL string, err error)
}

// AgentPort is the typed OS adapter seam for macOS 27 MenuBarAgent operations.
type AgentPort interface {
	ScanSlots() (AgentSnapshot, error)
	OwnItemNames() []string
	BarWindows() []AgentBarWindow
	SyncOwnItems(visibility map[string]bool, generation uint64)
	RestoreOwnItems(generation uint64)
	ApplyAssessment(plan AssessmentPlan, generation uint64, timeout time.Duration, wait bool) error
	ClearAssessment(generation uint64)
	DragItem(frame Rect, pid int, to Point, lifecycleGen uint64) bool
	PinElementHandle(elementHandle uint64) bool
	UnpinElementHandle(elementHandle uint64)
	PressItem(elementHandle uint64, frame Rect, pid int, lifecycleGen uint64) bool
	ClickOwnItem(autosaveName string, lifecycleGen uint64) (Rect, bool)
	ControlCenterPID() int
	AgentPID() int
	EnsureFallbackIcon(req FallbackIconRequest) string
	CaptureAgentIcon(spec AgentCaptureSpec, lifecycleGen uint64) (pngDataURL string, err error)
}

// Driver is the typed platform host seam unifying AppKit UI hosting with either
// WindowServerPort (macOS 15/26) or AgentPort (macOS 27).
type Driver interface {
	Capabilities() Capabilities
	ApplyUI(settings Settings, strings map[string]string, tok UIToken) error
	RevokeInput(lifecycleGen uint64, restoreToken uint64, terminal bool)
	StopUI(lifecycleGen uint64)
	LocalizeUI(strings map[string]string)
	RequestPermission(permission string) error
	SetMenusHidden(hidden bool, tok UIToken)
	CollapseUI(tok UIToken)
	ShowPanel(search bool, items []Item, notice string, imageVersion uint64, snapshotVersion uint64, tok UIToken)
	ReconcilePanel(items []Item, notice string, imageVersion uint64, snapshotVersion uint64, lifecycleGen uint64)
	DismissPanel(tok UIToken)
	ArmRehide(tok UIToken)
	CancelRehide(tok UIToken)
	ScheduleTemporaryCheck(interval time.Duration, lifecycleGen uint64, tempToken uint64)
	CancelTemporaryCheck(tempToken uint64)
	SetToggleTooltip(tip string)
	ShowAlert(message string, lifecycleGen uint64)
	PressedMouseButtons() bool
	VisibleWindowIDs(pid int) map[uint32]bool
	TemporaryMenuVisible(ownerPID int, anchor Rect, baseline map[uint32]bool, unknownPID bool, agentMode bool) bool
	UpdatePanelButtonImage(id uint32, pid int, dataURL string, version uint64, lifecycleGen uint64)
	PruneCachedImages(identities []ItemIdentity, pruneVersion uint64)
	WindowServer() WindowServerPort
	Agent() AgentPort
}

// UIEvent represents an asynchronous user or OS notification originating from AppKit.
type UIEvent struct {
	Kind      string
	ID        uint32
	PID       int
	OpenMenu  bool
	Lifecycle uint64
	Action    uint64
}
