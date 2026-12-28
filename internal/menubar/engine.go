package menubar

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"rockshinops/internal/localjson"
)

// engineMutex wraps sync.Mutex with optional goroutine-owner tracking enabled only in
// lock-order tests so tests distinguish same-goroutine lock violations from legal concurrent locking.
type engineMutex struct {
	sync.Mutex
	trackOwner atomic.Bool
	owner      atomic.Int64
}

func (m *engineMutex) Lock() {
	m.Mutex.Lock()
	if m.trackOwner.Load() {
		m.owner.Store(currentGoroutineID())
	}
}

func (m *engineMutex) Unlock() {
	if m.trackOwner.Load() {
		m.owner.Store(0)
	}
	m.Mutex.Unlock()
}

func (m *engineMutex) heldByCurrentGoroutine() bool {
	return m.trackOwner.Load() && m.owner.Load() == currentGoroutineID()
}

func currentGoroutineID() int64 {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	line := string(buf[:n])
	rest, ok := strings.CutPrefix(line, "goroutine ")
	if !ok {
		return 0
	}
	idStr, _, ok := strings.Cut(rest, " ")
	if !ok {
		return 0
	}
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		return 0
	}
	return id
}

type capturePlacement struct {
	pid        int
	x          float64
	width      float64
	section    string
	expanded   bool
	showingAll bool
}

type TemporaryState struct {
	Token       uint64
	ID          uint32
	PID         int
	GroupKey    string
	ItemKey     string
	Section     string
	Before      uint32
	BeforePID   int
	Placeholder bool
	Frame       Rect
	Windows     map[uint32]bool
	Deadline    time.Time
}

// Engine is the deep domain module governing macOS menu-bar layout, section classification,
// move validation, transactional rollback, temporary reveal, capture scheduling, and settings persistence.
//
// Lock discipline:
// - e.writeMu serializes settings transactions (Start, SaveSettings) across native UI,
//   hotkey registration, and disk writes. Main-thread callbacks (Stop, HandleUIEvent, etc.)
//   MUST NEVER acquire e.writeMu.
// - e.mu protects ONLY pure in-memory Go state. Never invoke Driver, WindowServerPort,
//   AgentPort, or HotkeyRegistrar methods while holding e.mu, because macOS AppKit / MyGo
//   calls marshal synchronously onto the main queue and would deadlock if the main thread
//   concurrently invokes Engine.Stop during quit.
type Engine struct {
	writeMu      sync.Mutex
	mu           engineMutex
	settingsPath string
	driver       Driver
	layoutStore  LayoutStore
	hotkeys      HotkeyRegistrar
	stringsFn    func() map[string]string
	now          func() time.Time
	moveTimeout  time.Duration
	// assessmentTimeout bounds waiting for macOS to accept a MenuBarAgent assessment. It is longer
	// than moveTimeout because a slow XPC reply is not a rejection.
	assessmentTimeout time.Duration
	pollInterval time.Duration
	agentWait    time.Duration
	expandDelay  time.Duration

	settings          Settings
	pendingSettings   *Settings
	savingSettings    bool
	strings           map[string]string
	startupError      string
	lastError         string
	assertionError    string
	hotkeysRegistered bool
	// layoutSaveMu orders layoutStore saves; it is never acquired while holding e.mu.
	layoutSaveMu sync.Mutex

	expanded             bool
	showingAll           bool
	menusHidden          bool
	committedExpanded    bool
	committedShowingAll  bool
	committedMenusHidden bool
	moving               bool
	activating         bool
	togglingCount      int
	temporary          *TemporaryState
	tempToken          uint64
	returningTemporary bool
	returningTempToken uint64

	capturing            bool
	refreshPending       bool
	captureGeneration    uint64
	captureAttempts      map[uint32]capturePlacement
	liveCaptured         map[ItemIdentity]bool
	liveIdentities       map[ItemIdentity]bool
	hasLiveSnapshot      bool
	scanGeneration       uint64
	lastCommittedScanGen uint64
	images               map[ItemIdentity]string
	imageVersion         uint64
	fallbackDark         bool
	inputSourceID        string
	fallbackTheme        map[ItemIdentity]bool

	stopped                   bool
	stopState                 stopPhase
	stopSeq                   uint64
	stopRestoreLifecycle      uint64
	stopRestoreToken          uint64
	stopRestoreSeq            uint64
	stopWaiters               []func(string)
	retiredStopWaiters        map[uint64][]func(string)
	retiredWaitingOpWaiters   []func(string)
	unrecoveredTemporary      *TemporaryState
	lastStopRestoreErr        string
	tempRestoreFileMu         sync.Mutex
	pendingWorkspaceSync      bool
	uiGeneration              uint64
	layoutGeneration          uint64
	menusGeneration           uint64
	lifecycleGeneration       uint64
	assertionGeneration       uint64
	lastCommittedAssertionGen uint64
	assertionReturnTokens     map[uint64]uint64
	ownGeneration             uint64
	layout                    LayoutData
	agentCache                map[string]*AgentEntry
	lastItems                 []Item
	lastItemsVersion          uint64
	lastItemsSnapVer          uint64
	panelNotice               string

	imagePublishMu sync.Mutex
	captureWG      sync.WaitGroup
	onImage        func(ImageUpdate)
}

type EngineOption func(*Engine)

func WithClock(now func() time.Time) EngineOption {
	return func(e *Engine) { e.now = now }
}

func WithTimings(moveTimeout, pollInterval, agentWait, expandDelay time.Duration) EngineOption {
	return func(e *Engine) {
		e.moveTimeout = moveTimeout
		e.pollInterval = pollInterval
		e.agentWait = agentWait
		e.expandDelay = expandDelay
	}
}

func WithStringsProvider(fn func() map[string]string) EngineOption {
	return func(e *Engine) { e.stringsFn = fn }
}

func WithImageCallback(fn func(ImageUpdate)) EngineOption {
	return func(e *Engine) { e.onImage = fn }
}

func NewEngine(defaults Settings, settingsPath string, driver Driver, layoutStore LayoutStore, hotkeys HotkeyRegistrar, opts ...EngineOption) *Engine {
	e := &Engine{
		settingsPath:    settingsPath,
		driver:          driver,
		layoutStore:     layoutStore,
		hotkeys:         hotkeys,
		stringsFn:       menuBarStrings,
		now:             time.Now,
		moveTimeout:     250 * time.Millisecond,
		assessmentTimeout: 2 * time.Second,
		pollInterval:    time.Second / 60,
		agentWait:       350 * time.Millisecond,
		expandDelay:     450 * time.Millisecond,
		settings:        defaults,
		strings:         map[string]string{},
		captureAttempts: map[uint32]capturePlacement{},
		liveCaptured:    map[ItemIdentity]bool{},
		liveIdentities:  map[ItemIdentity]bool{},
		images:          map[ItemIdentity]string{},
		fallbackTheme:         map[ItemIdentity]bool{},
		agentCache:            map[string]*AgentEntry{},
		assertionReturnTokens: map[uint64]uint64{},
		layout:                LayoutData{Sections: map[string]string{}},
	}
	for _, opt := range opts {
		opt(e)
	}
	if e.layoutStore != nil {
		loaded := e.layoutStore.Load()
		if loaded.Sections == nil {
			loaded.Sections = map[string]string{}
		}
		for k := range loaded.Sections {
			if strings.HasPrefix(k, "pid:") {
				delete(loaded.Sections, k)
			}
		}
		e.layout = loaded
	}
	return e
}

func (e *Engine) currentStringsLocked() map[string]string {
	if len(e.strings) == 0 && e.stringsFn != nil {
		e.strings = e.stringsFn()
	}
	return e.strings
}

func (e *Engine) stringsSnapshot() map[string]string {
	e.mu.Lock()
	out := maps.Clone(e.currentStringsLocked())
	e.mu.Unlock()
	return out
}

func (e *Engine) msgLocked(key string) string {
	return text(e.currentStringsLocked(), key)
}

func (e *Engine) msg(key string) string {
	e.mu.Lock()
	out := e.msgLocked(key)
	e.mu.Unlock()
	return out
}

// Stopped reports whether the Engine has entered terminal shutdown.
func (e *Engine) Stopped() bool {
	e.mu.Lock()
	stopped := e.stopped
	e.mu.Unlock()
	return stopped
}

func (e *Engine) publishImage(update ImageUpdate, lcGen uint64) {
	// R8-P2-02: Serialize image publication with StopForQuit so once Stop returns,
	// zero image callbacks or broadcasts can remain in flight or start afterward.
	e.imagePublishMu.Lock()
	defer e.imagePublishMu.Unlock()
	e.mu.Lock()
	if e.stopped || (lcGen != 0 && e.lifecycleGeneration != lcGen) {
		e.mu.Unlock()
		return
	}
	cb := e.onImage
	e.mu.Unlock()
	if cb != nil {
		cb(update)
		return
	}
	emitImage(update)
}

func (e *Engine) cancelCaptureLocked() bool {
	e.captureGeneration++
	hadWork := e.capturing || e.refreshPending
	e.capturing = false
	e.refreshPending = false
	clear(e.captureAttempts)
	return hadWork
}

type stopPhase uint8

const (
	stopPhaseNone stopPhase = iota
	stopPhaseWaitingOp
	stopPhaseRestoring
	stopPhaseTearingDown
	stopPhaseDone
)

func (e *Engine) loadPersistedTemporaryRestore() *TemporaryState {
	p := e.temporaryRestorePath()
	if p == "" {
		return nil
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("read menu bar pending restore file: %v", err)
		}
		return nil
	}
	var temp TemporaryState
	if err := json.Unmarshal(raw, &temp); err != nil {
		log.Printf("parse menu bar pending restore file: %v", err)
		e.clearPersistedTemporaryRestore()
		return nil
	}
	if (temp.ID == 0 && temp.PID == 0) || (temp.Section != "hidden" && temp.Section != "alwaysHidden") {
		e.clearPersistedTemporaryRestore()
		return nil
	}
	return &temp
}

func (e *Engine) temporaryRestorePath() string {
	if e.settingsPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(e.settingsPath), "menu-bar-pending-restore.json")
}

func (e *Engine) persistUnrecoveredTemporary(temp TemporaryState) {
	e.tempRestoreFileMu.Lock()
	defer e.tempRestoreFileMu.Unlock()
	e.persistUnrecoveredTemporaryLocked(temp)
}

func (e *Engine) persistUnrecoveredTemporaryLocked(temp TemporaryState) {
	p := e.temporaryRestorePath()
	if p == "" {
		return
	}
	if err := localjson.Write(p, temp); err != nil {
		log.Printf("persist unrecovered menu bar temporary item: %v", err)
	}
}

func (e *Engine) clearPersistedTemporaryRestore() {
	e.tempRestoreFileMu.Lock()
	defer e.tempRestoreFileMu.Unlock()
	e.clearPersistedTemporaryRestoreLocked()
}

func (e *Engine) clearPersistedTemporaryRestoreLocked() {
	p := e.temporaryRestorePath()
	if p == "" {
		return
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		log.Printf("remove menu bar pending restore file: %v", err)
	}
}

// UnrecoveredTemporary returns a copy of any temporary hidden icon whose original section/order
// could not be restored during shutdown (for diagnostics, retry, or recovery).
func (e *Engine) UnrecoveredTemporary() *TemporaryState {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.unrecoveredTemporary == nil {
		return nil
	}
	cp := *e.unrecoveredTemporary
	return &cp
}

// LastStopRestoreError returns the last temporary-icon restoration error observed during Stop.
func (e *Engine) LastStopRestoreError() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.lastStopRestoreErr
}

func (e *Engine) effectiveSettingsLocked() Settings {
	if e.pendingSettings != nil {
		return *e.pendingSettings
	}
	return e.settings
}

func (e *Engine) nextInteractionTokenLocked() (UIToken, bool) {
	if e.stopped || !e.effectiveSettingsLocked().Enabled {
		return UIToken{}, false
	}
	e.uiGeneration++
	return UIToken{Lifecycle: e.lifecycleGeneration, Action: e.uiGeneration}, true
}

// Start loads saved settings, applies them to the OS adapter, and registers global shortcuts.
func (e *Engine) Start(defaults Settings) {
	e.writeMu.Lock()
	defer e.writeMu.Unlock()

	str := e.stringsFn()
	saved, err := Load(e.settingsPath, defaults)
	if err != nil {
		e.mu.Lock()
		immediate := e.resetStopForStartLocked()
		e.strings = str
		e.startupError = err.Error()
		e.settings = defaults
		e.settings.Enabled = false
		e.pendingSettings = nil
		e.mu.Unlock()
		for _, fn := range immediate {
			fn("")
		}
		return
	}
	e.mu.Lock()
	immediate := e.resetStopForStartLocked()
	e.strings = str
	e.settings = saved
	e.pendingSettings = nil
	e.mu.Unlock()
	for _, fn := range immediate {
		fn("")
	}

	if !e.driver.Capabilities().Supported {
		return
	}

	// Start may execute on the macOS AppKit main thread (App.WhenReady), so assessment must be async.
	if state, _, applyErr := e.applySettings(saved, saved, false, false); applyErr != nil {
		e.mu.Lock()
		e.settings.Enabled = false
		e.pendingSettings = nil
		if !state.IceRunning {
			e.startupError = applyErr.Error()
		}
		e.mu.Unlock()
		return
	}
	e.mu.Lock()
	if e.stopped {
		e.pendingSettings = nil
		e.mu.Unlock()
		return
	}
	e.pendingSettings = nil
	e.mu.Unlock()

	// A shortcut conflict is reported but must not skip restoring an icon left revealed last session.
	hotkeyErr := e.registerHotkeys(saved)
	if hotkeyErr != nil {
		e.mu.Lock()
		e.startupError = hotkeyErr.Error()
		e.mu.Unlock()
	}
	var recoverToken uint64
	var retryInterval time.Duration
	var retryLifecycle uint64
	pendingRestore := e.loadPersistedTemporaryRestore()
	agentMode := e.driver.Agent() != nil
	e.mu.Lock()
	if e.stopped {
		e.mu.Unlock()
		if hotkeyErr == nil {
			e.unregisterHotkeys(saved)
		}
		return
	}
	e.hotkeysRegistered = saved.Enabled && hotkeyErr == nil
	if pendingRestore != nil {
		e.tempToken++
		pendingRestore.Token = e.tempToken
		pendingRestore.Deadline = time.Time{}
		cp := *pendingRestore
		e.unrecoveredTemporary = &cp
		if !agentMode && saved.Enabled {
			cp2 := *pendingRestore
			e.temporary = &cp2
			recoverToken = pendingRestore.Token
			retryInterval, retryLifecycle, _ = e.rearmTemporaryRetryLocked()
		}
	}
	e.mu.Unlock()
	if retryInterval > 0 && recoverToken != 0 {
		e.driver.ScheduleTemporaryCheck(retryInterval, retryLifecycle, recoverToken)
	}
	if recoverToken != 0 {
		go e.CheckTemporaryExpiryForToken(recoverToken)
	}
}

// Stop restores any temporary item and releases OS menu-bar resources.
// Stop is terminal for the current lifecycle: it never waits on writeMu (preventing
// main-thread deadlocks), immediately revokes normal synthetic input and capture, and
// prevents any in-flight SaveSettings rollback from resurrecting native UI.
func (e *Engine) Stop() {
	_, _ = e.StopForQuit(false, nil)
}

// StopForQuit coordinates terminal shutdown for app quit.
//   - Always revokes normal synthetic input, capture, and image broadcast immediately without
//     blocking the AppKit main thread.
//   - On ordinary quit (!sessionEnding), if an off-main-thread move/activation/synthetic-input
//     transaction is in flight (with or without a temporary item), returns pending=true so Quit
//     can PreventDefault() and let the background transaction finish compensating MouseUp,
//     restore any temporary icon behind the still-live divider, tear down UI, and invoke
//     onDone(restoreErr) to re-trigger Quit/Relaunch.
//   - onDone is invoked ONLY when StopForQuit returns pending=true and async teardown later finishes;
//     synchronous returns (pending=false) never invoke onDone for the current caller.
//   - On OS session end (sessionEnding=true), never depends on background goroutines: revokes
//     all input immediately, synchronously persists unrecovered temporary metadata, and tears down UI.
func (e *Engine) StopForQuit(sessionEnding bool, onDone func(restoreErr string)) (bool, string) {
	if !e.driver.Capabilities().Supported {
		return false, ""
	}
	agentMode := e.driver.Agent() != nil
	e.mu.Lock()
	if e.stopped && e.stopState == stopPhaseDone {
		lastErr := e.lastStopRestoreErr
		e.mu.Unlock()
		return false, lastErr
	}
	if e.stopped && (e.stopState == stopPhaseWaitingOp || e.stopState == stopPhaseRestoring || e.stopState == stopPhaseTearingDown) {
		if !sessionEnding {
			if onDone != nil {
				e.stopWaiters = append(e.stopWaiters, onDone)
			}
			e.mu.Unlock()
			return true, ""
		}
		// R11-P1-3 & R11-P1-4: OS SessionEnding runs on the AppKit main thread, so it MUST NEVER
		// block waiting on a background goroutine whose teardownNativeUI dispatches synchronously
		// to the main queue (deadlock!). Instead, acquire tempRestoreFileMu (never held across
		// AppKit/driver calls) to atomically claim teardown and persist any unrecovered temporary
		// metadata, then execute idempotent monotonic teardownNativeUI directly on the main thread!
		e.mu.Unlock()

		e.tempRestoreFileMu.Lock()
		e.mu.Lock()
		if e.stopped && e.stopState == stopPhaseDone {
			lastErr := e.lastStopRestoreErr
			e.mu.Unlock()
			e.tempRestoreFileMu.Unlock()
			return false, lastErr
		}
		wasTearingDown := e.stopState == stopPhaseTearingDown
		lcGen := e.stopRestoreLifecycle
		if lcGen == 0 {
			lcGen = e.lifecycleGeneration
		}
		e.stopState = stopPhaseTearingDown
		e.stopSeq++
		seq := e.stopSeq
		e.stopRestoreToken = 0
		var tempCopy *TemporaryState
		restoreErr := e.lastStopRestoreErr
		if !wasTearingDown && e.temporary != nil {
			cp := *e.temporary
			tempCopy = &cp
			e.unrecoveredTemporary = &cp
			restoreErr = e.msgLocked("退出时菜单栏图标尚未归位，已保留原始位置以便恢复。")
			e.lastStopRestoreErr = restoreErr
			e.lastError = restoreErr
		}
		lifecycleGen, filterGen, ownGen, tip, unregisterKeys := e.resetStateForStopLocked(true)
		e.mu.Unlock()
		if tempCopy != nil {
			e.persistUnrecoveredTemporaryLocked(*tempCopy)
		}
		e.tempRestoreFileMu.Unlock()

		e.driver.RevokeInput(lcGen, 0, true)
		if unregisterKeys != nil {
			e.unregisterHotkeys(*unregisterKeys)
		}
		e.teardownNativeUI(lifecycleGen, filterGen, ownGen, tip)
		e.completeStopTeardown(seq, restoreErr)
		return false, restoreErr
	}

	hasTemp := e.temporary != nil
	inFlight := e.moving || e.activating
	lcGen := e.lifecycleGeneration

	// R7-P1-02, R8-P1-01/02 & N-P1-03: If ANY move/activation/synthetic-input op is in flight
	// off the main thread during ordinary quit (whether or not a temporary icon exists), revoke
	// normal input/capture immediately, authorize a unique one-shot restore token ONLY if a WS
	// temporary icon needs restoration, and return pending=true so Quit calls PreventDefault()
	// until in-flight input compensation + any temporary restore + native teardown complete.
	if inFlight && !sessionEnding {
		e.stopped = true
		e.stopState = stopPhaseWaitingOp
		e.stopSeq++
		e.stopRestoreLifecycle = lcGen
		var restoreToken uint64
		if !agentMode && hasTemp {
			e.stopRestoreSeq++
			restoreToken = (uint64(1) << 63) | e.stopRestoreSeq
		}
		e.stopRestoreToken = restoreToken
		if onDone != nil {
			e.stopWaiters = append(e.stopWaiters, onDone)
		}
		e.cancelCaptureLocked()
		var unregisterKeys *Settings
		if e.hotkeysRegistered {
			cp := e.settings
			unregisterKeys = &cp
			e.hotkeysRegistered = false
		}
		e.mu.Unlock()

		// Drain any in-flight image publication before returning.
		e.imagePublishMu.Lock()
		e.imagePublishMu.Unlock()
		e.driver.RevokeInput(lcGen, restoreToken, true)
		if unregisterKeys != nil {
			e.unregisterHotkeys(*unregisterKeys)
		}
		e.driver.CancelTemporaryCheck(0)
		return true, ""
	}

	// Synchronous stop path (no in-flight input op, or OS SessionEnding).
	if inFlight && sessionEnding {
		var sessionTempCopy *TemporaryState
		restoreErr := ""
		if !agentMode && hasTemp {
			cp := *e.temporary
			sessionTempCopy = &cp
			e.unrecoveredTemporary = &cp
			restoreErr = e.msgLocked("退出时菜单栏图标尚未归位，已保留原始位置以便恢复。")
			e.lastStopRestoreErr = restoreErr
			e.lastError = restoreErr
		}
		e.mu.Unlock()

		e.tempRestoreFileMu.Lock()
		e.mu.Lock()
		if e.stopped && e.stopState == stopPhaseDone {
			lastErr := e.lastStopRestoreErr
			e.mu.Unlock()
			e.tempRestoreFileMu.Unlock()
			return false, lastErr
		}
		e.stopped = true
		e.stopState = stopPhaseTearingDown
		e.stopSeq++
		seq := e.stopSeq
		e.stopRestoreLifecycle = lcGen
		e.stopRestoreToken = 0
		e.cancelCaptureLocked()
		lifecycleGen, filterGen, ownGen, tip, unregisterKeys := e.resetStateForStopLocked(true)
		e.mu.Unlock()
		if sessionTempCopy != nil {
			e.persistUnrecoveredTemporaryLocked(*sessionTempCopy)
		}
		e.tempRestoreFileMu.Unlock()

		e.imagePublishMu.Lock()
		e.imagePublishMu.Unlock()
		e.driver.RevokeInput(lcGen, 0, true)
		if unregisterKeys != nil {
			e.unregisterHotkeys(*unregisterKeys)
		}
		e.teardownNativeUI(lifecycleGen, filterGen, ownGen, tip)
		e.completeStopTeardown(seq, restoreErr)
		return false, restoreErr
	}

	e.stopped = true
	e.stopState = stopPhaseRestoring
	e.stopSeq++
	restoreSeq := e.stopSeq
	e.stopRestoreLifecycle = lcGen
	e.cancelCaptureLocked()
	var syncRestoreToken uint64
	restoreErr := ""
	if !agentMode && hasTemp {
		e.stopRestoreSeq++
		syncRestoreToken = (uint64(1) << 63) | e.stopRestoreSeq
	}
	e.mu.Unlock()

	e.imagePublishMu.Lock()
	e.imagePublishMu.Unlock()
	e.driver.RevokeInput(lcGen, syncRestoreToken, true)

	if !agentMode && hasTemp && syncRestoreToken != 0 {
		restoreErr = e.restoreTemporaryItemOpts(false, true, lcGen, syncRestoreToken)
		e.driver.RevokeInput(lcGen, 0, true)
	}

	// R11-P1-4 & R12-P2-C: Serialize pending-restore file mutation AND teardown claim under
	// tempRestoreFileMu so SessionEnding can never have its freshly persisted record deleted,
	// and drain any waiters retired when a concurrent Start() superseded stopPhaseRestoring!
	e.tempRestoreFileMu.Lock()
	e.mu.Lock()
	if !e.stopped || e.stopState != stopPhaseRestoring || e.lifecycleGeneration != lcGen {
		lastErr := e.lastStopRestoreErr
		retired := e.retiredStopWaiters[restoreSeq]
		delete(e.retiredStopWaiters, restoreSeq)
		e.mu.Unlock()
		e.tempRestoreFileMu.Unlock()
		if restoreErr == "" {
			restoreErr = lastErr
		}
		for _, fn := range retired {
			fn(restoreErr)
		}
		return false, restoreErr
	}
	var failedTemp *TemporaryState
	if restoreErr != "" {
		if e.temporary != nil {
			cp := *e.temporary
			failedTemp = &cp
			e.unrecoveredTemporary = &cp
		}
		e.lastStopRestoreErr = restoreErr
		e.lastError = restoreErr
	}
	claimed, seq, lifecycleGen, filterGen, ownGen, tip, unregisterKeys := e.beginStopTeardownLocked()
	e.mu.Unlock()
	if !agentMode && hasTemp && syncRestoreToken != 0 {
		if restoreErr != "" {
			if failedTemp != nil {
				e.persistUnrecoveredTemporaryLocked(*failedTemp)
			}
		} else {
			e.clearPersistedTemporaryRestoreLocked()
		}
	}
	e.tempRestoreFileMu.Unlock()
	if !claimed {
		e.mu.Lock()
		lastErr := e.lastStopRestoreErr
		e.mu.Unlock()
		if restoreErr == "" {
			restoreErr = lastErr
		}
		return false, restoreErr
	}

	if unregisterKeys != nil {
		e.unregisterHotkeys(*unregisterKeys)
	}
	e.teardownNativeUI(lifecycleGen, filterGen, ownGen, tip)
	e.completeStopTeardown(seq, restoreErr)
	return false, restoreErr
}

func (e *Engine) takeRetiredWaitingWaitersLocked() []func(string) {
	if !e.moving && !e.activating && len(e.retiredWaitingOpWaiters) > 0 {
		retired := e.retiredWaitingOpWaiters
		e.retiredWaitingOpWaiters = nil
		return retired
	}
	return nil
}

// finalizePendingStopTeardownLocked MUST be called with e.mu held and always unlocks e.mu before
// returning. Taking retiredWaitingOpWaiters and transitioning stopPhaseWaitingOp inside the same
// lock hold that clears e.moving / e.activating guarantees a new-lifecycle op cannot interleave
// and delay old Stop waiters.
func (e *Engine) finalizePendingStopTeardownLocked() {
	retiredWaiting := e.takeRetiredWaitingWaitersLocked()
	if !e.stopped || e.stopState != stopPhaseWaitingOp || e.moving || e.activating || e.lifecycleGeneration != e.stopRestoreLifecycle {
		e.mu.Unlock()
		for _, fn := range retiredWaiting {
			fn("")
		}
		return
	}
	// R8-P1-01: Transition into stopPhaseRestoring (NOT done!) so any concurrent StopForQuit
	// during restore/persistence still receives pending=true and waits for completion.
	e.stopState = stopPhaseRestoring
	restoreSeq := e.stopSeq
	restoreLifecycle := e.stopRestoreLifecycle
	restoreToken := e.stopRestoreToken
	e.stopRestoreToken = 0
	hasTemp := e.temporary != nil
	e.mu.Unlock()
	for _, fn := range retiredWaiting {
		fn("")
	}

	restoreErr := ""
	if hasTemp && e.driver.Agent() == nil && restoreToken != 0 {
		restoreErr = e.restoreTemporaryItemOpts(false, true, restoreLifecycle, restoreToken)
	}
	e.driver.RevokeInput(restoreLifecycle, 0, true)

	// R11-P1-4 & R12-P2-C: Serialize pending-restore file mutation AND teardown claim under
	// tempRestoreFileMu, and drain any waiters retired if Start() superseded stopPhaseRestoring!
	e.tempRestoreFileMu.Lock()
	e.mu.Lock()
	if !e.stopped || e.stopState != stopPhaseRestoring || e.lifecycleGeneration != restoreLifecycle {
		retired := e.retiredStopWaiters[restoreSeq]
		delete(e.retiredStopWaiters, restoreSeq)
		e.mu.Unlock()
		e.tempRestoreFileMu.Unlock()
		for _, fn := range retired {
			fn(restoreErr)
		}
		return
	}
	var failedTemp *TemporaryState
	if restoreErr != "" {
		if e.temporary != nil {
			cp := *e.temporary
			failedTemp = &cp
			e.unrecoveredTemporary = &cp
		}
		e.lastStopRestoreErr = restoreErr
		e.lastError = restoreErr
	}
	claimed, seq, lifecycleGen, filterGen, ownGen, tip, unregisterKeys := e.beginStopTeardownLocked()
	e.mu.Unlock()
	if restoreErr != "" {
		if failedTemp != nil {
			e.persistUnrecoveredTemporaryLocked(*failedTemp)
		}
	} else {
		e.clearPersistedTemporaryRestoreLocked()
	}
	e.tempRestoreFileMu.Unlock()

	if !claimed {
		return
	}
	if unregisterKeys != nil {
		e.unregisterHotkeys(*unregisterKeys)
	}
	e.teardownNativeUI(lifecycleGen, filterGen, ownGen, tip)
	e.completeStopTeardown(seq, restoreErr)
}

func (e *Engine) beginStopTeardownLocked() (bool, uint64, uint64, uint64, uint64, string, *Settings) {
	if e.stopState == stopPhaseTearingDown || e.stopState == stopPhaseDone {
		return false, 0, 0, 0, 0, "", nil
	}
	e.stopped = true
	if e.stopState == stopPhaseNone || e.stopSeq == 0 {
		e.stopSeq++
	}
	e.stopState = stopPhaseTearingDown
	seq := e.stopSeq
	lifecycleGen, filterGen, ownGen, tip, unregisterKeys := e.resetStateForStopLocked(true)
	return true, seq, lifecycleGen, filterGen, ownGen, tip, unregisterKeys
}

func (e *Engine) resetStopForStartLocked() []func(string) {
	// R11-P2-2 & R12-P2-C: Advance both stopSeq and lifecycleGeneration so any still-running Stop
	// phase from a previous Stop cannot mark the new lifecycle stopPhaseDone or consume its waiters.
	// Retain prior Stop waiters across ALL active stop phases so they still fire exactly once when
	// the superseded op/restore/teardown exits!
	var immediate []func(string)
	if len(e.stopWaiters) > 0 {
		switch e.stopState {
		case stopPhaseTearingDown, stopPhaseRestoring:
			if e.retiredStopWaiters == nil {
				e.retiredStopWaiters = make(map[uint64][]func(string))
			}
			e.retiredStopWaiters[e.stopSeq] = append(e.retiredStopWaiters[e.stopSeq], e.stopWaiters...)
		case stopPhaseWaitingOp:
			if e.moving || e.activating {
				e.retiredWaitingOpWaiters = append(e.retiredWaitingOpWaiters, e.stopWaiters...)
			} else {
				immediate = append(immediate, e.stopWaiters...)
			}
		default:
			immediate = append(immediate, e.stopWaiters...)
		}
	}
	e.stopped = false
	e.stopState = stopPhaseNone
	e.stopSeq++
	e.lifecycleGeneration++
	e.stopRestoreLifecycle = 0
	e.stopRestoreToken = 0
	e.stopWaiters = nil
	e.lastStopRestoreErr = ""
	e.unrecoveredTemporary = nil
	return immediate
}

func (e *Engine) completeStopTeardown(seq uint64, restoreErr string) {
	e.mu.Lock()
	// R11-P2-2: Only complete stopState and drain current waiters if no newer Start() or
	// SessionEnding superseded this teardown sequence!
	if e.stopSeq != seq {
		waiters := e.retiredStopWaiters[seq]
		delete(e.retiredStopWaiters, seq)
		e.mu.Unlock()
		for _, fn := range waiters {
			fn(restoreErr)
		}
		return
	}
	e.stopState = stopPhaseDone
	if restoreErr == "" {
		restoreErr = e.lastStopRestoreErr
	}
	waiters := e.stopWaiters
	e.stopWaiters = nil
	e.mu.Unlock()
	for _, fn := range waiters {
		fn(restoreErr)
	}
}

func (e *Engine) resetStateForStop(terminal bool) (uint64, uint64, uint64, string, *Settings) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.resetStateForStopLocked(terminal)
}

func (e *Engine) resetStateForStopLocked(terminal bool) (uint64, uint64, uint64, string, *Settings) {
	var unregisterKeys *Settings
	if terminal {
		e.stopped = true
		e.stopRestoreLifecycle = 0
		e.stopRestoreToken = 0
		if e.hotkeysRegistered {
			cp := e.settings
			unregisterKeys = &cp
			e.hotkeysRegistered = false
		}
	}
	e.cancelCaptureLocked()
	e.pendingWorkspaceSync = false
	clear(e.assertionReturnTokens)
	tip := ""
	if e.returningTemporary {
		tip = e.msgLocked("展开或收起隐藏图标")
	}
	e.temporary = nil
	e.returningTemporary = false
	e.returningTempToken = 0
	e.assertionError = ""
	e.lifecycleGeneration++
	lifecycleGen := e.lifecycleGeneration
	e.uiGeneration++
	e.layoutGeneration++
	e.menusGeneration++
	e.assertionGeneration++
	filterGen := e.assertionGeneration
	e.ownGeneration++
	ownGen := e.ownGeneration
	e.expanded = false
	e.showingAll = false
	e.menusHidden = false
	e.committedExpanded = false
	e.committedShowingAll = false
	e.committedMenusHidden = false
	return lifecycleGen, filterGen, ownGen, tip, unregisterKeys
}

func (e *Engine) teardownNativeUI(lifecycleGen, filterGen, ownGen uint64, resetTooltip string) {
	e.driver.CancelTemporaryCheck(0)
	if resetTooltip != "" {
		e.driver.SetToggleTooltip(resetTooltip)
	}
	// StopUI atomically cancels rehide, dismisses panel, restores menus, and removes all controls/monitors
	// on the AppKit main thread guarded by lifecycleGen.
	e.driver.StopUI(lifecycleGen)
	if agent := e.driver.Agent(); agent != nil {
		agent.ClearAssessment(filterGen)
		agent.RestoreOwnItems(ownGen)
	}
}

// Localize updates native menu-bar labels after an application language change.
func (e *Engine) Localize() {
	if !e.driver.Capabilities().Supported {
		return
	}
	str := e.stringsFn()
	e.mu.Lock()
	e.strings = str
	e.mu.Unlock()
	e.driver.LocalizeUI(str)
	if e.driver.Capabilities().ControlActive {
		items, imgVer, snapVer, scanErr := e.scanItemsWithVersion()
		e.mu.Lock()
		notice := e.panelNotice
		lifecycleGen := e.lifecycleGeneration
		stopped := e.stopped
		e.mu.Unlock()
		if scanErr == nil && !stopped {
			e.driver.ReconcilePanel(items, notice, imgVer, snapVer, lifecycleGen)
		}
	}
}

// RefreshOwnItems synchronizes RockshinOps' own status-item visibility on macOS 27
// without scanning external application Accessibility trees.
func (e *Engine) RefreshOwnItems() {
	e.mu.Lock()
	enabled := e.effectiveSettingsLocked().Enabled
	e.mu.Unlock()
	if !enabled {
		return
	}
	agent := e.driver.Agent()
	if agent == nil {
		return
	}
	caps := e.driver.Capabilities()
	if !caps.ControlActive {
		return
	}
	ownNames := agent.OwnItemNames()
	e.mu.Lock()
	eff := e.effectiveSettingsLocked()
	if !eff.Enabled {
		e.mu.Unlock()
		return
	}
	plan := e.buildAssessmentPlanLocked(caps, nil, ownNames)
	e.ownGeneration++
	ownGen := e.ownGeneration
	e.mu.Unlock()
	agent.SyncOwnItems(plan.OwnVisibility, ownGen)
}

func (e *Engine) refreshOwnItemsStrict() string {
	agent := e.driver.Agent()
	if agent == nil {
		return ""
	}
	caps := e.driver.Capabilities()
	snap, err := agent.ScanSlots()
	if err != nil {
		return e.msg("无法读取系统菜单栏图标列表，请稍后刷新。")
	}
	e.mu.Lock()
	plan := e.buildAssessmentPlanLocked(caps, snap.RunningApps, ownAutosaveNames(snap.OwnItems))
	eff := e.effectiveSettingsLocked()
	if !eff.Enabled || !caps.ControlActive {
		e.mu.Unlock()
		return ""
	}
	e.ownGeneration++
	ownGen := e.ownGeneration
	e.mu.Unlock()
	agent.SyncOwnItems(plan.OwnVisibility, ownGen)
	return ""
}

// HandleAssessmentResult records asynchronous assessment activation results (used when Start runs on main thread).
func (e *Engine) HandleAssessmentResult(generation uint64, ok bool) {
	e.mu.Lock()
	boundTempToken := e.assertionReturnTokens[generation]
	delete(e.assertionReturnTokens, generation)
	if ok && generation > e.lastCommittedAssertionGen {
		e.lastCommittedAssertionGen = generation
		for g := range e.assertionReturnTokens {
			if g <= generation {
				delete(e.assertionReturnTokens, g)
			}
		}
	}
	if e.assertionGeneration != generation {
		e.mu.Unlock()
		return
	}
	if !ok {
		e.assertionError = e.msgLocked("当前 macOS 版本拒绝了菜单栏隐藏请求，暂无法自动隐藏图标。")
		e.mu.Unlock()
		return
	}
	e.assertionError = ""
	var cleared bool
	var cancelTok uint64
	var resetTip string
	if boundTempToken != 0 {
		cleared, cancelTok, resetTip = e.clearTemporaryIfReturningLocked(boundTempToken)
	}
	e.mu.Unlock()
	if cleared {
		e.driver.CancelTemporaryCheck(cancelTok)
		if resetTip != "" {
			e.driver.SetToggleTooltip(resetTip)
		}
	}
}

// Configuration returns persisted settings together with a fresh live State snapshot.
func (e *Engine) Configuration() (MenuBarConfiguration, error) {
	e.mu.Lock()
	settings := e.settings
	e.mu.Unlock()
	state, err := e.readState(false, true)
	return MenuBarConfiguration{Settings: settings, State: state}, err
}

// SaveSettings validates, applies, updates hotkeys, and persists settings transactionally.
func (e *Engine) SaveSettings(next Settings) error {
	if err := next.Validate(); err != nil {
		return err
	}
	if !e.driver.Capabilities().Supported {
		return fmt.Errorf("menu bar management is only available on macOS")
	}

	e.writeMu.Lock()
	defer e.writeMu.Unlock()

	agentMode := e.driver.Agent() != nil
	if next.Enabled || !agentMode {
		if errText := e.prepareLayoutChange(&next, false); errText != "" {
			return errors.New(errText)
		}
	}

	e.mu.Lock()
	if e.stopped {
		msg := e.msgLocked("请先启用菜单栏管理")
		e.mu.Unlock()
		return errors.New(msg)
	}
	old := e.settings
	registered := e.hotkeysRegistered
	// R6-P1-02: Every SaveSettings transaction advances lifecycleGeneration and mutates native UI,
	// so it MUST serialize against any in-flight move or item activation.
	if e.activating || e.moving || e.removesTemporarySectionLocked(next, agentMode) {
		msg := e.msgLocked("正在调整菜单栏图标，请稍后重试。")
		e.mu.Unlock()
		return errors.New(msg)
	}
	e.savingSettings = true
	e.mu.Unlock()
	defer func() {
		panelVisible := e.driver.Capabilities().PanelVisible
		var rearmTok UIToken
		var shouldRearm bool
		var tempInterval time.Duration
		var tempLifecycle uint64
		var tempToken uint64
		e.mu.Lock()
		e.savingSettings = false
		eff := e.effectiveSettingsLocked()
		if !e.stopped && eff.Enabled && eff.RehideDelay > 0 && (e.expanded || panelVisible) {
			if tok, ok := e.nextInteractionTokenLocked(); ok {
				rearmTok = tok
				shouldRearm = true
			}
		}
		// R7-P2-01: Re-register active temporary reveal timer under the post-save lifecycle
		// (preserving original token & Deadline without extending reveal duration).
		if !e.stopped && eff.Enabled && e.temporary != nil && !e.returningTemporary {
			if interval := time.Duration(eff.RevealCheckInterval * float64(time.Second)); interval > 0 {
				tempInterval = interval
				tempLifecycle = e.lifecycleGeneration
				tempToken = e.temporary.Token
			}
		}
		e.mu.Unlock()
		if shouldRearm {
			e.driver.ArmRehide(rearmTok)
		}
		if tempInterval > 0 {
			e.driver.ScheduleTemporaryCheck(tempInterval, tempLifecycle, tempToken)
		}
	}()

	_, txLifecycle, applyErr := e.applySettings(next, old, true, true)
	if applyErr != nil {
		return applyErr
	}

	e.mu.Lock()
	supersededByStop := e.stopped || e.lifecycleGeneration != txLifecycle
	e.mu.Unlock()
	if supersededByStop {
		return errors.New(e.msg("目标位置已变化，请重新选择。"))
	}

	changeKeys := registered != next.Enabled || (registered && !maps.Equal(menuBarHotkeys(old), menuBarHotkeys(next)))
	var err error
	if changeKeys {
		if registered {
			e.unregisterHotkeys(old)
		}
		err = e.registerHotkeys(next)
	}
	var tmpPath string
	if err == nil {
		tmpPath, err = stageSave(e.settingsPath, next)
		if err != nil && changeKeys {
			e.unregisterHotkeys(next)
		}
	}
	if err == nil {
		// Re-verify transaction ownership right before the durable rename commit point (P2-03).
		e.mu.Lock()
		abortedBeforeCommit := e.stopped || e.lifecycleGeneration != txLifecycle
		e.mu.Unlock()
		if abortedBeforeCommit {
			cleanup := os.Remove(tmpPath)
			if changeKeys && next.Enabled {
				e.unregisterHotkeys(next)
			}
			e.mu.Lock()
			e.pendingSettings = nil
			e.mu.Unlock()
			return errors.Join(errors.New(e.msg("目标位置已变化，请重新选择。")), cleanup)
		}
		err = localjson.Commit(tmpPath, e.settingsPath)
		if err != nil && changeKeys {
			e.unregisterHotkeys(next)
		}
	}
	if err != nil {
		e.mu.Lock()
		canRollback := !e.stopped && e.lifecycleGeneration == txLifecycle
		e.mu.Unlock()
		rollbackLifecycle := txLifecycle
		if canRollback {
			var rollback error
			_, rollbackLifecycle, rollback = e.applySettings(old, next, false, true)
			if rollback != nil {
				err = fmt.Errorf("%w; restore runtime: %v", err, rollback)
			}
		}
		e.mu.Lock()
		e.pendingSettings = nil
		stillAlive := !e.stopped && e.lifecycleGeneration == rollbackLifecycle
		e.mu.Unlock()
		if canRollback && stillAlive && changeKeys && registered {
			if rollback := e.registerHotkeys(old); rollback != nil {
				e.mu.Lock()
				e.hotkeysRegistered = false
				e.mu.Unlock()
				err = fmt.Errorf("%w; restore shortcuts: %v", err, rollback)
			} else {
				// R7-P2-07: Stop() may race while registerHotkeys(old) runs outside e.mu;
				// verify lifecycle ownership after registration and immediately unregister if stopped.
				e.mu.Lock()
				stoppedAfterRollback := e.stopped || e.lifecycleGeneration != rollbackLifecycle
				if stoppedAfterRollback {
					e.hotkeysRegistered = false
				} else {
					e.hotkeysRegistered = old.Enabled
				}
				e.mu.Unlock()
				if stoppedAfterRollback {
					e.unregisterHotkeys(old)
				}
			}
		}
		return err
	}
	// Disk commit succeeded: memory state and return value MUST reflect the committed settings even if Stop() raced during os.Rename.
	e.mu.Lock()
	stoppedDuringRename := e.stopped || e.lifecycleGeneration != txLifecycle
	e.settings = next
	e.pendingSettings = nil
	if stoppedDuringRename {
		e.hotkeysRegistered = false
	} else {
		e.hotkeysRegistered = next.Enabled
		e.startupError = ""
	}
	e.mu.Unlock()
	if stoppedDuringRename && changeKeys && next.Enabled {
		e.unregisterHotkeys(next)
	}
	return nil
}

func (e *Engine) applySettings(next Settings, prev Settings, checkLayoutBusy bool, waitAssessment bool) (State, uint64, error) {
	caps := e.driver.Capabilities()
	agentMode := e.driver.Agent() != nil

	e.mu.Lock()
	if e.stopped {
		msg := e.msgLocked("请先启用菜单栏管理")
		e.mu.Unlock()
		return State{Supported: caps.Supported, Error: msg}, 0, errors.New(msg)
	}
	stringsMap := maps.Clone(e.currentStringsLocked())
	if checkLayoutBusy && (e.activating || e.moving || e.removesTemporarySectionLocked(next, agentMode)) {
		msg := e.msgLocked("正在调整菜单栏图标，请稍后重试。")
		e.mu.Unlock()
		return State{Supported: caps.Supported, Error: msg}, 0, errors.New(msg)
	}
	if next.Enabled && caps.IceRunning {
		msg := text(stringsMap, "请先退出 Ice，避免两个菜单栏管理器同时运行。")
		e.mu.Unlock()
		return State{Supported: caps.Supported, IceRunning: true, Error: msg}, 0, errors.New(msg)
	}
	nextCopy := next
	e.pendingSettings = &nextCopy
	if !next.Enabled {
		e.mu.Unlock()
		lifecycleGen, filterGen, ownGen, tip, _ := e.resetStateForStop(false)
		e.teardownNativeUI(lifecycleGen, filterGen, ownGen, tip)
		return State{Supported: caps.Supported}, lifecycleGen, nil
	}
	// R8-P2-01: Advancing lifecycleGeneration invalidates any running capture batch, so cancel it
	// atomically in the same critical section (releasing e.capturing and clearing captureAttempts).
	cancelledCapture := e.cancelCaptureLocked()
	e.lifecycleGeneration++
	txLifecycle := e.lifecycleGeneration
	e.uiGeneration++
	e.layoutGeneration++
	tok := UIToken{Lifecycle: txLifecycle, Action: e.uiGeneration}
	wasExpanded := e.expanded
	rehideChanged := prev.RehideDelay != next.RehideDelay
	hideMenusChanged := prev.HideAppMenus != next.HideAppMenus
	freshEnable := !caps.ControlActive
	exp, all := e.expanded, e.showingAll
	e.mu.Unlock()

	if err := e.driver.ApplyUI(next, stringsMap, tok); err != nil {
		e.mu.Lock()
		e.pendingSettings = nil
		e.mu.Unlock()
		return State{Supported: caps.Supported, Error: err.Error()}, txLifecycle, err
	}

	if ws := e.driver.WindowServer(); ws != nil {
		ws.SetDividerLengths(exp, all, tok)
	} else if e.driver.Agent() != nil {
		if freshEnable {
			_ = e.scanItems()
		}
		if assessErr, _ := e.syncAgentAssessment(waitAssessment, waitAssessment); assessErr != "" && waitAssessment {
			err := errors.New(assessErr)
			// Never roll back or resurrect native UI if Stop() or another lifecycle already took over.
			e.mu.Lock()
			if e.stopped || e.lifecycleGeneration != txLifecycle {
				e.pendingSettings = nil
				e.mu.Unlock()
				return State{Supported: caps.Supported, Error: err.Error()}, txLifecycle, err
			}
			e.mu.Unlock()

			if !prev.Enabled {
				rbLifecycle, rbFilterGen, rbOwnGen, rbTip, _ := e.resetStateForStop(false)
				e.teardownNativeUI(rbLifecycle, rbFilterGen, rbOwnGen, rbTip)
			} else {
				e.mu.Lock()
				if e.stopped || e.lifecycleGeneration != txLifecycle {
					e.pendingSettings = nil
					e.mu.Unlock()
					return State{Supported: caps.Supported, Error: err.Error()}, txLifecycle, err
				}
				prevCopy := prev
				e.pendingSettings = &prevCopy
				e.cancelCaptureLocked()
				e.lifecycleGeneration++
				rbLifecycle := e.lifecycleGeneration
				e.uiGeneration++
				e.layoutGeneration++
				rbTok := UIToken{Lifecycle: rbLifecycle, Action: e.uiGeneration}
				e.mu.Unlock()
				if rbUIErr := e.driver.ApplyUI(prev, stringsMap, rbTok); rbUIErr != nil {
					err = fmt.Errorf("%w; restore ui: %v", err, rbUIErr)
				} else if rbAssessErr, _ := e.syncAgentAssessment(true, true); rbAssessErr != "" {
					err = fmt.Errorf("%w; restore assessment: %s", err, rbAssessErr)
				}
			}
			e.mu.Lock()
			e.pendingSettings = nil
			e.mu.Unlock()
			return State{Supported: caps.Supported, Error: err.Error()}, txLifecycle, err
		}
	}

	e.mu.Lock()
	stillOwned := !e.stopped && e.lifecycleGeneration == txLifecycle
	var postTok UIToken
	if stillOwned && ((wasExpanded && hideMenusChanged) || rehideChanged) {
		e.uiGeneration++
		postTok = UIToken{Lifecycle: txLifecycle, Action: e.uiGeneration}
		if wasExpanded && hideMenusChanged {
			e.menusHidden = next.HideAppMenus
			e.committedMenusHidden = e.menusHidden
			e.menusGeneration++
		}
	}
	e.mu.Unlock()
	if !stillOwned {
		return State{Supported: caps.Supported}, txLifecycle, nil
	}
	if (wasExpanded || e.driver.Capabilities().PanelVisible) && rehideChanged {
		e.driver.ArmRehide(postTok)
	}
	if wasExpanded && hideMenusChanged {
		e.driver.SetMenusHidden(next.HideAppMenus, postTok)
	}
	if cancelledCapture {
		go func() {
			e.startCapture(e.scanItems(), false)
		}()
	}
	return State{Supported: caps.Supported}, txLifecycle, nil
}

// Action executes a menu-bar action ("state", "refresh", "toggle", "expand", "collapse", "all", "panel", "search", "menus").
func (e *Engine) Action(action string) (State, error) {
	caps := e.driver.Capabilities()
	if !caps.Supported {
		if action == "state" {
			return State{Items: []Item{}}, nil
		}
		return State{Items: []Item{}}, fmt.Errorf("menu bar management is only available on macOS")
	}

	switch action {
	case "state":
		return e.readState(false, true)
	case "refresh":
		e.mu.Lock()
		e.lastError = ""
		e.mu.Unlock()
		return e.readState(true, true)
	case "toggle", "expand", "collapse", "all", "panel", "search", "menus":
		e.mu.Lock()
		if e.stopped || !caps.ControlActive || !e.effectiveSettingsLocked().Enabled {
			msg := e.msgLocked("请先启用菜单栏管理")
			e.lastError = msg
			e.mu.Unlock()
			return e.readStateForOp(msg)
		}
		if e.savingSettings {
			msg := e.msgLocked("正在调整菜单栏图标，请稍后重试。")
			e.lastError = msg
			e.mu.Unlock()
			return e.readStateForOp(msg)
		}
		e.mu.Unlock()

		var opErr string
		switch action {
		case "toggle":
			opErr = e.toggle()
		case "expand":
			opErr = e.expand(false)
		case "collapse":
			opErr = e.collapse()
		case "all":
			opErr = e.expand(true)
		case "panel":
			opErr = e.showPanel(false)
		case "search":
			opErr = e.showPanel(true)
		case "menus":
			panelVisible := e.driver.Capabilities().PanelVisible
			e.mu.Lock()
			eff := e.effectiveSettingsLocked()
			if e.stopped || !eff.Enabled {
				opErr = e.msgLocked("请先启用菜单栏管理")
				e.mu.Unlock()
				break
			}
			if e.savingSettings {
				opErr = e.msgLocked("正在调整菜单栏图标，请稍后重试。")
				e.mu.Unlock()
				break
			}
			e.menusHidden = !e.menusHidden
			e.committedMenusHidden = e.menusHidden
			e.menusGeneration++
			hidden := e.menusHidden
			shouldRearm := eff.RehideDelay > 0 && (e.expanded || panelVisible)
			tok, _ := e.nextInteractionTokenLocked()
			e.mu.Unlock()
			e.driver.SetMenusHidden(hidden, tok)
			if shouldRearm {
				e.driver.ArmRehide(tok)
			}
		}
		e.mu.Lock()
		e.lastError = opErr
		e.mu.Unlock()
		return e.readStateForOp(opErr)
	default:
		return State{Items: []Item{}}, fmt.Errorf("unknown menu bar action: %s", action)
	}
}

// Permission triggers macOS accessibility or screen-recording permission prompts.
func (e *Engine) Permission(permission string) (State, error) {
	if permission != "accessibility" && permission != "screenRecording" {
		return State{}, fmt.Errorf("unknown permission")
	}
	if !e.driver.Capabilities().Supported {
		return State{Items: []Item{}}, fmt.Errorf("menu bar management is only available on macOS")
	}
	var opErr string
	if err := e.driver.RequestPermission(permission); err != nil {
		opErr = err.Error()
	}
	e.mu.Lock()
	e.lastError = opErr
	e.mu.Unlock()
	return e.readStateForOp(opErr)
}

func (e *Engine) toggle() string {
	e.mu.Lock()
	expanded := e.expanded
	usePanel := e.effectiveSettingsLocked().UsePanel
	e.mu.Unlock()
	panelVisible := e.driver.Capabilities().PanelVisible
	if expanded || panelVisible {
		return e.collapse()
	} else if usePanel {
		return e.showPanel(false)
	} else {
		return e.expand(false)
	}
}

func (e *Engine) toggleExpand() string {
	e.mu.Lock()
	expanded := e.expanded
	e.mu.Unlock()
	if expanded || e.driver.Capabilities().PanelVisible {
		return e.collapse()
	} else {
		return e.expand(false)
	}
}

func (e *Engine) lifecycleActiveLocked(opLifecycle uint64) bool {
	return !e.stopped && e.lifecycleGeneration == opLifecycle && e.effectiveSettingsLocked().Enabled
}

func (e *Engine) moveLifecycleActiveLocked(opLifecycle uint64, allowDuringStop bool) bool {
	if allowDuringStop {
		return e.lifecycleGeneration == opLifecycle && e.effectiveSettingsLocked().Enabled
	}
	return e.lifecycleActiveLocked(opLifecycle)
}

func (e *Engine) endToggleAndFlushWorkspaceSync() {
	e.mu.Lock()
	if e.togglingCount > 0 {
		e.togglingCount--
	}
	flushWorkspace := e.togglingCount == 0 && !e.moving && e.pendingWorkspaceSync && !e.stopped && e.effectiveSettingsLocked().Enabled
	if flushWorkspace {
		e.pendingWorkspaceSync = false
	}
	e.mu.Unlock()
	if flushWorkspace {
		_, _ = e.syncAgentAssessmentOpts(false, false, true, 0)
	}
}

func (e *Engine) expand(showAll bool) string {
	agentMode := e.driver.Agent() != nil
	e.mu.Lock()
	eff := e.effectiveSettingsLocked()
	if e.stopped || !eff.Enabled {
		msg := e.msgLocked("请先启用菜单栏管理")
		e.mu.Unlock()
		return msg
	}
	if e.savingSettings {
		msg := e.msgLocked("正在调整菜单栏图标，请稍后重试。")
		e.mu.Unlock()
		return msg
	}
	// R8-P1-03: Always capture rollback baseline from the last COMMITTED layout state so
	// concurrent uncommitted expand/collapse transactions can never corrupt each other's rollback.
	prevExpanded, prevShowingAll, prevMenusHidden := e.committedExpanded, e.committedShowingAll, e.committedMenusHidden
	e.expanded = true
	if showAll {
		e.showingAll = true
	}
	hideMenus := eff.HideAppMenus
	if hideMenus {
		e.menusHidden = true
		e.menusGeneration++
	}
	all := e.showingAll
	delay := e.expandDelay
	e.layoutGeneration++
	layoutGen := e.layoutGeneration
	startMenusGen := e.menusGeneration
	tok, _ := e.nextInteractionTokenLocked()
	if agentMode {
		e.togglingCount++
	}
	e.mu.Unlock()
	if agentMode {
		defer e.endToggleAndFlushWorkspaceSync()
	}

	if ws := e.driver.WindowServer(); ws != nil {
		ws.SetDividerLengths(true, all, tok)
	} else if agentMode {
		// R6-P1-04, R7-P1-06 & R8-P1-03: Wait for real macOS assessment while holding togglingCount.
		// Check layoutGeneration (NOT uiGeneration) on rollback so an independent concurrent "menus"
		// toggle never suppresses expand rollback or clobbers the user's explicit menu choice.
		if assessErr, _ := e.syncAgentAssessment(true, true); assessErr != "" {
			var rbTok UIToken
			var shouldRestoreMenus bool
			var shouldRearm bool
			rolledBack := false
			e.mu.Lock()
			if !e.stopped && e.lifecycleGeneration == tok.Lifecycle && e.layoutGeneration == layoutGen {
				e.expanded = prevExpanded
				e.showingAll = prevShowingAll
				menusUntouched := e.menusGeneration == startMenusGen
				if menusUntouched {
					e.menusHidden = prevMenusHidden
				}
				rolledBack = true
				curEff := e.effectiveSettingsLocked()
				if curEff.Enabled && ((menusUntouched && prevMenusHidden) || (prevExpanded && curEff.RehideDelay > 0)) {
					if t, ok := e.nextInteractionTokenLocked(); ok {
						rbTok = t
						shouldRestoreMenus = menusUntouched && prevMenusHidden
						shouldRearm = prevExpanded && curEff.RehideDelay > 0
					}
				}
			}
			e.mu.Unlock()
			if shouldRestoreMenus {
				e.driver.SetMenusHidden(true, rbTok)
			}
			if rolledBack {
				e.RefreshOwnItems()
			}
			if shouldRearm {
				e.driver.ArmRehide(rbTok)
			}
			return assessErr
		}
	}

	e.mu.Lock()
	stillCurrent := !e.stopped && e.lifecycleGeneration == tok.Lifecycle && e.layoutGeneration == layoutGen && e.expanded && e.effectiveSettingsLocked().Enabled && !e.savingSettings
	applyMenus := stillCurrent && hideMenus && e.menusGeneration == startMenusGen
	if stillCurrent {
		e.committedExpanded = true
		e.committedShowingAll = all
		if applyMenus {
			e.committedMenusHidden = true
		}
	}
	postTok := tok
	if stillCurrent && e.uiGeneration != tok.Action {
		if fresh, ok := e.nextInteractionTokenLocked(); ok {
			postTok = fresh
		}
	}
	e.mu.Unlock()
	if !stillCurrent {
		return ""
	}
	if applyMenus {
		e.driver.SetMenusHidden(true, postTok)
	}
	e.driver.ArmRehide(postTok)

	if e.driver.Agent() != nil && delay > 0 {
		time.AfterFunc(delay, func() {
			e.mu.Lock()
			stillExpanded := !e.stopped && e.expanded && e.lifecycleGeneration == tok.Lifecycle && e.layoutGeneration == layoutGen && e.effectiveSettingsLocked().Enabled
			e.mu.Unlock()
			if stillExpanded && e.driver.Capabilities().ControlActive {
				items, _, _, scanErr := e.scanItemsWithVersion()
				if scanErr == nil {
					e.startCapture(items, true)
				}
			}
		})
	}
	return ""
}

func (e *Engine) collapse() string {
	e.mu.Lock()
	if e.stopped || !e.effectiveSettingsLocked().Enabled {
		msg := e.msgLocked("请先启用菜单栏管理")
		e.mu.Unlock()
		return msg
	}
	if e.savingSettings {
		msg := e.msgLocked("正在调整菜单栏图标，请稍后重试。")
		e.mu.Unlock()
		return msg
	}
	// R8-P1-03: Read rollback baseline from committed layout state so concurrent collapses cannot
	// read another in-flight collapse's uncommitted optimistic false as their rollback target.
	prevExpanded, prevShowingAll, prevMenusHidden := e.committedExpanded, e.committedShowingAll, e.committedMenusHidden
	e.expanded = false
	e.showingAll = false
	e.menusHidden = false
	e.layoutGeneration++
	layoutGen := e.layoutGeneration
	e.menusGeneration++
	startMenusGen := e.menusGeneration
	tok, _ := e.nextInteractionTokenLocked()
	e.mu.Unlock()
	return e.finishCollapse(tok, layoutGen, startMenusGen, prevExpanded, prevShowingAll, prevMenusHidden)
}

func (e *Engine) finishCollapse(tok UIToken, layoutGen uint64, startMenusGen uint64, prevExpanded, prevShowingAll, prevMenusHidden bool) string {
	// CollapseUI atomically dismisses the panel silently (no self-inflicted panel-dismissed callback),
	// cancels rehide, restores app menus, and resets WindowServer divider lengths on the AppKit main thread.
	agentMode := e.driver.Agent() != nil
	if agentMode {
		e.mu.Lock()
		e.togglingCount++
		e.mu.Unlock()
		defer e.endToggleAndFlushWorkspaceSync()
	}
	e.driver.CollapseUI(tok)
	if agentMode {
		// R6-P1-04, R7-P1-06 & R8-P1-03: Wait for real macOS assessment while holding togglingCount.
		// Check layoutGeneration (NOT uiGeneration) on rollback so an independent concurrent "menus"
		// toggle never suppresses collapse rollback or leaves rehide disarmed!
		if assessErr, _ := e.syncAgentAssessment(true, true); assessErr != "" {
			var rbTok UIToken
			var shouldRestoreMenus bool
			var shouldRearm bool
			rolledBack := false
			e.mu.Lock()
			if !e.stopped && e.lifecycleGeneration == tok.Lifecycle && e.layoutGeneration == layoutGen {
				e.expanded = prevExpanded
				e.showingAll = prevShowingAll
				menusUntouched := e.menusGeneration == startMenusGen
				if menusUntouched {
					e.menusHidden = prevMenusHidden
				}
				rolledBack = true
				eff := e.effectiveSettingsLocked()
				if eff.Enabled && ((menusUntouched && prevMenusHidden) || (prevExpanded && eff.RehideDelay > 0)) {
					if t, ok := e.nextInteractionTokenLocked(); ok {
						rbTok = t
						shouldRestoreMenus = menusUntouched && prevMenusHidden
						shouldRearm = prevExpanded && eff.RehideDelay > 0
					}
				}
			}
			e.mu.Unlock()
			if shouldRestoreMenus {
				e.driver.SetMenusHidden(true, rbTok)
			}
			if rolledBack {
				e.RefreshOwnItems()
			}
			if shouldRearm {
				e.driver.ArmRehide(rbTok)
			}
			return assessErr
		}
	}
	e.mu.Lock()
	if !e.stopped && e.lifecycleGeneration == tok.Lifecycle && e.layoutGeneration == layoutGen {
		e.committedExpanded = false
		e.committedShowingAll = false
		if e.menusGeneration == startMenusGen {
			e.committedMenusHidden = false
		}
	}
	e.mu.Unlock()
	return ""
}

func (e *Engine) showPanel(search bool) string {
	caps := e.driver.Capabilities()
	e.mu.Lock()
	if e.stopped || !caps.ControlActive || !e.effectiveSettingsLocked().Enabled {
		msg := e.msgLocked("请先启用菜单栏管理")
		e.lastError = msg
		e.mu.Unlock()
		return msg
	}
	if e.savingSettings {
		msg := e.msgLocked("正在调整菜单栏图标，请稍后重试。")
		e.mu.Unlock()
		return msg
	}
	tok, _ := e.nextInteractionTokenLocked()
	e.mu.Unlock()

	notice := ""
	var items []Item
	var imgVer uint64
	var snapVer uint64
	var opErr string
	if !caps.AgentLayout && !caps.ScreenRecording {
		e.mu.Lock()
		notice = e.msgLocked("展开栏需要屏幕录制权限以显示真实菜单栏图标。")
		e.lastError = notice
		e.panelNotice = notice
		imgVer = e.imageVersion
		snapVer = e.lastItemsSnapVer
		e.mu.Unlock()
		opErr = notice
	} else {
		e.mu.Lock()
		e.panelNotice = ""
		e.mu.Unlock()
		var scanErr error
		items, imgVer, snapVer, scanErr = e.scanItemsWithVersion()
		if scanErr != nil {
			e.mu.Lock()
			notice = e.msgLocked("无法读取系统菜单栏图标列表，请稍后刷新。")
			items = append([]Item(nil), e.lastItems...)
			imgVer = e.lastItemsVersion
			snapVer = e.lastItemsSnapVer
			e.mu.Unlock()
			opErr = notice
		} else {
			panelSubset := items
			if !search {
				panelSubset = hiddenItemsOnly(items)
			}
			e.startCapture(panelSubset, false)
		}
	}

	e.mu.Lock()
	stillCurrent := !e.stopped && e.lifecycleGeneration == tok.Lifecycle && e.uiGeneration == tok.Action && e.effectiveSettingsLocked().Enabled && !e.savingSettings
	e.mu.Unlock()
	if !stillCurrent {
		return opErr
	}
	e.driver.ShowPanel(search, items, notice, imgVer, snapVer, tok)
	e.driver.ArmRehide(tok)
	return opErr
}

func hiddenItemsOnly(items []Item) []Item {
	out := make([]Item, 0, len(items))
	for _, it := range items {
		if it.Section == "hidden" {
			out = append(out, it)
		}
	}
	return out
}

func (e *Engine) readState(refresh bool, includeStartupErr bool) (State, error) {
	e.mu.Lock()
	startStopped := e.stopped
	startLifecycle := e.lifecycleGeneration
	returning := refresh && !e.stopped && e.returningTemporary && !e.activating && !e.moving
	returnTok := e.returningTempToken
	e.mu.Unlock()
	if returning && e.driver.Agent() != nil {
		_, _ = e.syncAgentAssessmentOpts(false, false, false, returnTok)
	}

	items, imgVer, snapVer, scanErr := e.scanItemsWithVersion()
	caps := e.driver.Capabilities()
	e.mu.Lock()
	allowCapture := !startStopped && !e.stopped && e.lifecycleGeneration == startLifecycle
	e.mu.Unlock()
	if scanErr == nil && allowCapture {
		if refresh {
			e.startCapture(items, false)
		} else if caps.AgentLayout && caps.ScreenRecording {
			e.startCapture(items, true)
		} else {
			for _, it := range items {
				if it.Image == "" && !it.Toggle {
					e.startCapture(items, true)
					break
				}
			}
		}
	}

	e.mu.Lock()
	errText := ""
	switch {
	case scanErr != nil:
		errText = e.msgLocked("无法读取系统菜单栏图标列表，请稍后刷新。")
	case e.lastError != "":
		errText = e.lastError
	case e.assertionError != "":
		errText = e.assertionError
	}
	if includeStartupErr && e.startupError != "" {
		errText = e.startupError
	}
	state := State{
		Capturing:       e.capturing,
		Supported:       caps.Supported,
		Accessibility:   caps.Accessibility,
		ScreenRecording: caps.ScreenRecording,
		Expanded:        e.expanded,
		PanelVisible:    caps.PanelVisible,
		IceRunning:      caps.IceRunning,
		BarDark:         caps.BarDark,
		AgentLayout:     caps.AgentLayout,
		ImageVersion:    imgVer,
		Items:           items,
		Error:           errText,
	}
	notice := e.panelNotice
	panelItems := items
	panelVer := imgVer
	panelSnapVer := snapVer
	lifecycleGen := e.lifecycleGeneration
	stopped := e.stopped
	if scanErr != nil {
		panelItems = append([]Item(nil), e.lastItems...)
		panelVer = e.lastItemsVersion
		panelSnapVer = e.lastItemsSnapVer
		if errText != "" {
			notice = errText
		}
	}
	e.mu.Unlock()

	if caps.PanelVisible && !stopped {
		e.driver.ReconcilePanel(panelItems, notice, panelVer, panelSnapVer, lifecycleGen)
	}
	if errText != "" && !includeStartupErr {
		return state, errors.New(errText)
	}
	return state, nil
}

// readStateForOp builds a live State snapshot for a specific mutating RPC, ensuring
// its returned Go error reflects ONLY this operation's opErr or scan failure rather
// than a concurrent request's shared e.lastError / e.assertionError.
func (e *Engine) readStateForOp(opErr string) (State, error) {
	items, imgVer, snapVer, scanErr := e.scanItemsWithVersion()
	caps := e.driver.Capabilities()
	if scanErr == nil {
		if caps.AgentLayout && caps.ScreenRecording {
			e.startCapture(items, true)
		} else {
			for _, it := range items {
				if it.Image == "" && !it.Toggle {
					e.startCapture(items, true)
					break
				}
			}
		}
	}

	e.mu.Lock()
	scanErrText := ""
	if scanErr != nil {
		scanErrText = e.msgLocked("无法读取系统菜单栏图标列表，请稍后刷新。")
	}
	displayErr := opErr
	if displayErr == "" {
		switch {
		case scanErrText != "":
			displayErr = scanErrText
		case e.lastError != "":
			displayErr = e.lastError
		case e.assertionError != "":
			displayErr = e.assertionError
		}
	}
	state := State{
		Capturing:       e.capturing,
		Supported:       caps.Supported,
		Accessibility:   caps.Accessibility,
		ScreenRecording: caps.ScreenRecording,
		Expanded:        e.expanded,
		PanelVisible:    caps.PanelVisible,
		IceRunning:      caps.IceRunning,
		BarDark:         caps.BarDark,
		AgentLayout:     caps.AgentLayout,
		ImageVersion:    imgVer,
		Items:           items,
		Error:           displayErr,
	}
	notice := e.panelNotice
	panelItems := items
	panelVer := imgVer
	panelSnapVer := snapVer
	lifecycleGen := e.lifecycleGeneration
	stopped := e.stopped
	if scanErr != nil {
		panelItems = append([]Item(nil), e.lastItems...)
		panelVer = e.lastItemsVersion
		panelSnapVer = e.lastItemsSnapVer
		if scanErrText != "" {
			notice = scanErrText
		}
	}
	e.mu.Unlock()

	if caps.PanelVisible && !stopped {
		e.driver.ReconcilePanel(panelItems, notice, panelVer, panelSnapVer, lifecycleGen)
	}
	retErrText := opErr
	if retErrText == "" {
		retErrText = scanErrText
	}
	if retErrText != "" {
		return state, errors.New(retErrText)
	}
	return state, nil
}

// scanItems performs native window/slot scanning strictly outside e.mu and reconciles Go state under e.mu.
func (e *Engine) scanItems() []Item {
	items, _, _, _ := e.scanItemsWithVersion()
	return items
}

func (e *Engine) scanItemsWithVersion() ([]Item, uint64, uint64, error) {
	caps := e.driver.Capabilities()
	// Allocate scanReqGen BEFORE invoking native scans so an older slow snapshot can never
	// overwrite liveIdentities, image caches, or lastItems committed by a newer scan (P2-09).
	e.mu.Lock()
	e.scanGeneration++
	scanReqGen := e.scanGeneration
	e.mu.Unlock()

	if ws := e.driver.WindowServer(); ws != nil {
		snap, err := ws.ScanWindows()
		if err != nil {
			e.mu.Lock()
			ver := e.lastItemsVersion
			snapVer := e.lastItemsSnapVer
			e.mu.Unlock()
			return []Item{}, ver, snapVer, err
		}
		var extrasLoaded bool
		var extras []AXExtra
		lazyAX := func() []AXExtra {
			if !extrasLoaded {
				extras = ws.ScanAXExtras()
				extrasLoaded = true
			}
			return extras
		}
		// Pre-fetch AX extras outside e.mu if macOS 26 Control Center items need attribution.
		if snap.IsMacOS26 {
			for _, w := range snap.Windows {
				if w.BundleID == "com.apple.controlcenter" && (w.RawName == "" || strings.HasPrefix(w.RawName, "Item-")) {
					_ = lazyAX()
					break
				}
			}
		}
		e.mu.Lock()
		if scanReqGen < e.lastCommittedScanGen {
			latest := append([]Item(nil), e.lastItems...)
			ver := e.lastItemsVersion
			snapVer := e.lastItemsSnapVer
			e.mu.Unlock()
			return latest, ver, snapVer, nil
		}
		items := ClassifyWindowServerItems(snap, lazyAX, e.images, caps.TogglePNG, e.currentStringsLocked())
		live := make(map[ItemIdentity]bool, len(items)+1)
		liveWIDs := make(map[uint32]bool, len(items)+1)
		for _, it := range items {
			live[ItemIdentity{ID: it.ID, PID: it.PID}] = true
			liveWIDs[it.ID] = true
		}
		if e.temporary != nil {
			live[ItemIdentity{ID: e.temporary.ID, PID: e.temporary.PID}] = true
			liveWIDs[e.temporary.ID] = true
		}
		prevLive := e.liveIdentities
		e.liveIdentities = live
		e.hasLiveSnapshot = true
		e.lastCommittedScanGen = scanReqGen
		var pruned []ItemIdentity
		prunedSet := make(map[ItemIdentity]bool)
		for ident := range e.images {
			if !live[ident] {
				delete(e.images, ident)
				delete(e.liveCaptured, ident)
				pruned = append(pruned, ident)
				prunedSet[ident] = true
			}
		}
		for ident := range prevLive {
			if !live[ident] && !prunedSet[ident] {
				delete(e.liveCaptured, ident)
				pruned = append(pruned, ident)
				prunedSet[ident] = true
			}
		}
		for wid := range e.captureAttempts {
			if !liveWIDs[wid] {
				delete(e.captureAttempts, wid)
			}
		}
		var pruneVer uint64
		if len(pruned) > 0 {
			e.imageVersion++
			pruneVer = e.imageVersion
		}
		ver := e.imageVersion
		e.lastItems = append([]Item(nil), items...)
		e.lastItemsVersion = ver
		e.lastItemsSnapVer = scanReqGen
		e.mu.Unlock()
		if len(pruned) > 0 {
			e.driver.PruneCachedImages(pruned, pruneVer)
		}
		return items, ver, scanReqGen, nil
	}

	if agent := e.driver.Agent(); agent != nil {
		snap, err := agent.ScanSlots()
		if err != nil {
			e.mu.Lock()
			ver := e.lastItemsVersion
			snapVer := e.lastItemsSnapVer
			e.mu.Unlock()
			return []Item{}, ver, snapVer, err
		}

		e.mu.Lock()
		if scanReqGen < e.lastCommittedScanGen {
			latest := append([]Item(nil), e.lastItems...)
			ver := e.lastItemsVersion
			snapVer := e.lastItemsSnapVer
			e.mu.Unlock()
			return latest, ver, snapVer, nil
		}
		eff := e.effectiveSettingsLocked()
		items, pruned, droppedKeys := ReconcileAgentCache(
			e.agentCache,
			snap,
			e.layout,
			eff.AlwaysHidden,
			e.images,
			caps.TogglePNG,
			e.currentStringsLocked(),
		)
		live := make(map[ItemIdentity]bool, len(items)+1)
		for _, it := range items {
			live[ItemIdentity{ID: it.ID, PID: it.PID}] = true
		}
		if e.temporary != nil {
			live[ItemIdentity{ID: e.temporary.ID, PID: e.temporary.PID}] = true
		}
		e.liveIdentities = live
		e.hasLiveSnapshot = true
		e.lastCommittedScanGen = scanReqGen
		var pruneVer uint64
		if len(pruned) > 0 {
			for _, id := range pruned {
				if !live[id] {
					delete(e.liveCaptured, id)
					delete(e.images, id)
					delete(e.fallbackTheme, id)
				}
			}
			e.imageVersion++
			pruneVer = e.imageVersion
		}
		dark := snap.BarDark
		themeChanged := e.fallbackDark != dark
		sourceChanged := e.inputSourceID != snap.InputSourceID
		e.fallbackDark, e.inputSourceID = dark, snap.InputSourceID
		type fallbackJob struct {
			index int
			req   FallbackIconRequest
		}
		var fallbackJobs []fallbackJob
		for i := range items {
			it := items[i]
			if it.Own || it.Toggle {
				continue
			}
			ident := ItemIdentity{ID: it.ID, PID: it.PID}
			if themeChanged {
				delete(e.liveCaptured, ident)
			}
			if sourceChanged && it.ID == HashID("sys:4") && it.Image != "" {
				delete(e.liveCaptured, ident)
				delete(e.fallbackTheme, ident)
				delete(e.images, ident)
				items[i].Image = ""
				e.imageVersion++
			}
			// R6-P2-06: Track the actual committed fallback theme per identity so a concurrent scan
			// or failed icon generation never permanently strands stale-theme fallback icons in cache.
			curTheme, hasTheme := e.fallbackTheme[ident]
			if e.images[ident] != "" && (e.liveCaptured[ident] || (hasTheme && curTheme == dark)) {
				continue
			}
			entry := e.agentEntryByItemLocked(it)
			if entry == nil {
				continue
			}
			fallbackJobs = append(fallbackJobs, fallbackJob{
				index: i,
				req: FallbackIconRequest{
					ID:     entry.ID,
					PID:    entry.PID,
					Bundle: entry.Bundle,
					SysID:  entry.SysID,
					Name:   entry.Name,
					Dark:   dark,
				},
			})
		}
		ver := e.imageVersion
		e.lastItems = append([]Item(nil), items...)
		e.lastItemsVersion = ver
		e.lastItemsSnapVer = scanReqGen
		if len(droppedKeys) > 0 {
			e.layout.Order = slices.DeleteFunc(slices.Clone(e.layout.Order), func(key string) bool {
				return slices.Contains(droppedKeys, key)
			})
		}
		e.mu.Unlock()

		if len(droppedKeys) > 0 {
			e.persistLayout()
		}
		if len(pruned) > 0 {
			e.driver.PruneCachedImages(pruned, pruneVer)
		}
		if len(fallbackJobs) > 0 {
			type fallbackResult struct {
				index int
				ident ItemIdentity
				url   string
			}
			results := make([]fallbackResult, 0, len(fallbackJobs))
			for _, job := range fallbackJobs {
				if url := agent.EnsureFallbackIcon(job.req); url != "" {
					results = append(results, fallbackResult{
						index: job.index,
						ident: ItemIdentity{ID: job.req.ID, PID: job.req.PID},
						url:   url,
					})
				}
			}
			if len(results) > 0 {
				e.mu.Lock()
				// P2-10: Reject stale-scan or stale-theme fallback results BEFORE touching e.images or e.lastItems.
				if scanReqGen != e.lastCommittedScanGen || dark != e.fallbackDark {
					latest := append([]Item(nil), e.lastItems...)
					ver = e.lastItemsVersion
					snapVer := e.lastItemsSnapVer
					e.mu.Unlock()
					return latest, ver, snapVer, nil
				}
				for _, res := range results {
					if !e.liveIdentities[res.ident] {
						continue
					}
					if !e.liveCaptured[res.ident] {
						if e.images[res.ident] != res.url {
							e.imageVersion++
							e.images[res.ident] = res.url
						}
						e.fallbackTheme[res.ident] = dark
					}
				}
				// Re-populate every item from live e.images under e.mu (including empty for evicted items) so returned items match ver exactly.
				for i := range items {
					if items[i].Own || items[i].Toggle {
						continue
					}
					items[i].Image = e.images[ItemIdentity{ID: items[i].ID, PID: items[i].PID}]
				}
				ver = e.imageVersion
				e.lastItems = append([]Item(nil), items...)
				e.lastItemsVersion = ver
				e.lastItemsSnapVer = scanReqGen
				e.mu.Unlock()
			}
		}
		return items, ver, scanReqGen, nil
	}
	return []Item{}, 0, 0, nil
}

func (e *Engine) agentEntryByItemLocked(item Item) *AgentEntry {
	for _, entry := range e.agentCache {
		if entry.ID == item.ID && entry.PID == item.PID {
			return entry
		}
	}
	return nil
}

func (e *Engine) canCaptureAgentEntryLocked(entry *AgentEntry) bool {
	if entry == nil || entry.OwnID != "" || !entry.Live || entry.Overflowed {
		return false
	}
	sec := e.layout.Sections[entry.GroupKey]
	return sec == "" || sec == "visible" || e.images[ItemIdentity{ID: entry.ID, PID: entry.PID}] == ""
}

func (e *Engine) startCapture(items []Item, missingOnly bool) {
	caps := e.driver.Capabilities()
	if !caps.ScreenRecording {
		e.mu.Lock()
		clear(e.captureAttempts)
		e.mu.Unlock()
		return
	}

	ws := e.driver.WindowServer()
	agent := e.driver.Agent()
	var barWindows []AgentBarWindow
	if agent != nil {
		barWindows = agent.BarWindows()
		if len(barWindows) == 0 {
			return
		}
	}

	e.mu.Lock()
	// R6-P2-05: Never start or queue capture after terminal Stop() (ordinary disabled preview remains allowed).
	if e.stopped {
		e.mu.Unlock()
		return
	}
	if e.capturing {
		if !missingOnly {
			e.refreshPending = true
		}
		e.mu.Unlock()
		return
	}
	if e.moving || e.activating {
		e.mu.Unlock()
		return
	}

	timeout := time.Duration(math.Max(0.05, e.settings.CaptureTimeoutSeconds) * float64(time.Second))

	if ws != nil {
		requested := make([]Item, 0, len(items))
		for _, item := range items {
			if item.Toggle {
				continue
			}
			placement := capturePlacement{
				pid: item.PID, x: item.X, width: item.Width,
				section: item.Section, expanded: e.expanded, showingAll: e.showingAll,
			}
			ident := ItemIdentity{ID: item.ID, PID: item.PID}
			if missingOnly && (e.images[ident] != "" || e.captureAttempts[item.ID] == placement) {
				continue
			}
			e.captureAttempts[item.ID] = placement
			requested = append(requested, item)
		}
		if len(requested) == 0 {
			e.mu.Unlock()
			return
		}
		e.capturing = true
		e.captureGeneration++
		gen := e.captureGeneration
		lcGen := e.lifecycleGeneration
		remaining := len(requested)
		e.mu.Unlock()

		time.AfterFunc(timeout, func() {
			e.mu.Lock()
			if e.stopped || e.captureGeneration != gen || e.lifecycleGeneration != lcGen {
				e.mu.Unlock()
				return
			}
			e.lastError = e.msgLocked("部分菜单栏图标捕获超时，可点击刷新重试。")
			followUp := e.finishCaptureLocked()
			e.mu.Unlock()
			if followUp {
				e.startCapture(e.scanItems(), false)
			}
		})

		for _, item := range requested {
			item := item
			e.captureWG.Add(1)
			go func() {
				defer e.captureWG.Done()
				// R7-P2-04: Pre-capture gate aborts queued goroutines before touching native capture after Stop.
				e.mu.Lock()
				if e.stopped || e.captureGeneration != gen || e.lifecycleGeneration != lcGen {
					e.mu.Unlock()
					return
				}
				e.mu.Unlock()
				url, err := ws.CaptureWindowIcon(item.ID, item.PID, lcGen)
				var publish *ImageUpdate
				var pubVer uint64
				followUp := false
				e.mu.Lock()
				if e.stopped || e.captureGeneration != gen || e.lifecycleGeneration != lcGen {
					e.mu.Unlock()
					return
				}
				if errors.Is(err, ErrCaptureUnsupported) {
					e.lastError = e.msgLocked("当前系统不支持菜单栏窗口捕获。")
					followUp = e.finishCaptureLocked()
					e.mu.Unlock()
					if followUp {
						e.startCapture(e.scanItems(), false)
					}
					return
				}
				if err == nil && url != "" {
					ident := ItemIdentity{ID: item.ID, PID: item.PID}
					if !e.hasLiveSnapshot || e.liveIdentities[ident] {
						e.imageVersion++
						pubVer = e.imageVersion
						e.images[ident] = url
						publish = &ImageUpdate{ID: item.ID, PID: item.PID, Image: url, Version: pubVer}
					}
				} else {
					e.lastError = e.msgLocked("无法捕获菜单栏图标：") + item.Name
				}
				remaining--
				if remaining == 0 {
					followUp = e.finishCaptureLocked()
				}
				e.mu.Unlock()
				if publish != nil {
					e.mu.Lock()
					stillLive := !e.stopped && e.lifecycleGeneration == lcGen
					e.mu.Unlock()
					if stillLive {
						e.driver.UpdatePanelButtonImage(publish.ID, publish.PID, publish.Image, pubVer, lcGen)
						e.publishImage(*publish, lcGen)
					}
				}
				if followUp {
					e.startCapture(e.scanItems(), false)
				}
			}()
		}
		return
	}

	if agent != nil {
		var specs []AgentCaptureSpec
		for _, item := range items {
			entry := e.agentEntryByItemLocked(item)
			if !e.canCaptureAgentEntryLocked(entry) || entry.Rect.Empty() {
				continue
			}
			ident := ItemIdentity{ID: entry.ID, PID: entry.PID}
			if missingOnly && e.liveCaptured[ident] {
				continue
			}
			center := Point{X: entry.Rect.MidX(), Y: entry.Rect.MidY()}
			var matched *AgentBarWindow
			for i := range barWindows {
				if barWindows[i].Bounds.ContainsPoint(center) {
					matched = &barWindows[i]
					break
				}
			}
			if matched == nil && len(barWindows) == 1 && barWindows[0].Bounds.Empty() {
				matched = &barWindows[0]
			}
			if matched == nil {
				continue
			}
			crop := AgentCaptureRect(entry.Rect, matched.Bounds)
			if crop.Empty() {
				continue
			}
			specs = append(specs, AgentCaptureSpec{
				ID:          entry.ID,
				PID:         entry.PID,
				ItemKey:     entry.ItemKey,
				Name:        entry.Name,
				BarWID:      matched.WID,
				CropRect:    crop,
				EntryRect:   entry.Rect,
				FixedSystem: IsSystemHost(entry.Bundle) && entry.SysID < 0,
				Dark:        e.fallbackDark,
			})
		}
		if len(specs) == 0 {
			e.mu.Unlock()
			return
		}
		e.capturing = true
		e.captureGeneration++
		gen := e.captureGeneration
		lcGen := e.lifecycleGeneration
		inputSourceID := e.inputSourceID
		remaining := len(specs)
		e.mu.Unlock()

		time.AfterFunc(timeout, func() {
			e.mu.Lock()
			if e.stopped || e.captureGeneration != gen || e.lifecycleGeneration != lcGen {
				e.mu.Unlock()
				return
			}
			e.lastError = e.msgLocked("部分菜单栏图标捕获超时，可点击刷新重试。")
			followUp := e.finishCaptureLocked()
			e.mu.Unlock()
			if followUp {
				e.startCapture(e.scanItems(), false)
			}
		})

		for _, spec := range specs {
			spec := spec
			e.captureWG.Add(1)
			go func() {
				defer e.captureWG.Done()
				// R7-P2-04: Pre-capture gate aborts queued goroutines before touching native capture after Stop.
				e.mu.Lock()
				if e.stopped || e.captureGeneration != gen || e.lifecycleGeneration != lcGen {
					e.mu.Unlock()
					return
				}
				e.mu.Unlock()
				url, err := agent.CaptureAgentIcon(spec, lcGen)
				var publish *ImageUpdate
				var pubVer uint64
				followUp := false
				e.mu.Lock()
				if e.stopped || e.captureGeneration != gen || e.lifecycleGeneration != lcGen {
					e.mu.Unlock()
					return
				}
				if errors.Is(err, ErrCaptureUnsupported) {
					e.lastError = e.msgLocked("当前系统不支持菜单栏窗口捕获。")
					followUp = e.finishCaptureLocked()
					e.mu.Unlock()
					if followUp {
						e.startCapture(e.scanItems(), false)
					}
					return
				}
				cur := e.agentCache[spec.ItemKey]
				ident := ItemIdentity{ID: spec.ID, PID: spec.PID}
				alive := !e.hasLiveSnapshot || e.liveIdentities[ident]
				valid := alive && e.canCaptureAgentEntryLocked(cur) && cur.PID == spec.PID && cur.Rect.Equal(spec.EntryRect) &&
					spec.Dark == e.fallbackDark && (cur.SysID != 4 || inputSourceID == e.inputSourceID)
				if valid && (err != nil || url == "") {
					e.lastError = e.msgLocked("无法捕获菜单栏图标：") + spec.Name
				}
				if valid && err == nil && url != "" {
					e.liveCaptured[ident] = true
					delete(e.fallbackTheme, ident)
					if e.images[ident] != url {
						e.imageVersion++
						pubVer = e.imageVersion
						e.images[ident] = url
						publish = &ImageUpdate{ID: spec.ID, PID: spec.PID, Image: url, Version: pubVer}
					}
				}
				remaining--
				if remaining == 0 {
					followUp = e.finishCaptureLocked()
				}
				e.mu.Unlock()
				if publish != nil {
					e.mu.Lock()
					stillLive := !e.stopped && e.lifecycleGeneration == lcGen
					e.mu.Unlock()
					if stillLive {
						e.driver.UpdatePanelButtonImage(publish.ID, publish.PID, publish.Image, pubVer, lcGen)
						e.publishImage(*publish, lcGen)
					}
				}
				if followUp {
					e.startCapture(e.scanItems(), false)
				}
			}()
		}
		return
	}
	e.mu.Unlock()
}

func (e *Engine) finishCaptureLocked() bool {
	e.captureGeneration++
	e.capturing = false
	if e.stopped {
		e.refreshPending = false
		return false
	}
	if e.refreshPending {
		e.refreshPending = false
		return true
	}
	return false
}

// clearTemporaryIfReturningLocked atomically verifies the active temporary reveal identity
// and clears temporary state under e.mu so a late async completion can never wipe a newer reveal.
func (e *Engine) clearTemporaryIfReturningLocked(expectedToken uint64) (bool, uint64, string) {
	if !e.returningTemporary || e.temporary == nil {
		return false, 0, ""
	}
	if expectedToken != 0 && e.temporary.Token != expectedToken {
		return false, 0, ""
	}
	tok := e.temporary.Token
	resetTip := e.msgLocked("展开或收起隐藏图标")
	e.temporary = nil
	e.returningTemporary = false
	e.returningTempToken = 0
	return true, tok, resetTip
}

func (e *Engine) removesTemporarySectionLocked(next Settings, agentMode bool) bool {
	if e.temporary == nil {
		return false
	}
	if !next.Enabled {
		// Agent disable clears the assessment directly without needing an external AX scan/restore.
		return !agentMode
	}
	return !next.AlwaysHidden && e.temporary.Section == "alwaysHidden"
}

func ownAutosaveNames(items []OwnStatusItem) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		if !it.Toggle {
			out = append(out, it.AutosaveName)
		}
	}
	return out
}

func (e *Engine) buildAssessmentPlanLocked(caps Capabilities, running []RunningApp, ownNames []string) AssessmentPlan {
	tempGroup := ""
	if e.temporary != nil && !e.returningTemporary {
		tempGroup = e.temporary.GroupKey
	}
	eff := e.effectiveSettingsLocked()
	return BuildAssessmentPlan(
		caps.ControlActive && eff.Enabled,
		e.expanded,
		e.showingAll,
		eff.AlwaysHidden,
		tempGroup,
		e.layout.Sections,
		caps.OwnBundleID,
		caps.DuplicateCopyConflict,
		running,
		ownNames,
		e.agentCache,
	)
}

func (e *Engine) syncAgentAssessment(strict bool, wait bool) (string, bool) {
	return e.syncAgentAssessmentOpts(strict, wait, false, 0)
}

func (e *Engine) syncAgentAssessmentOpts(strict bool, wait bool, skipIfMoving bool, expectedTempToken uint64) (string, bool) {
	agent := e.driver.Agent()
	if agent == nil {
		return "", false
	}
	if skipIfMoving {
		if !e.driver.Capabilities().ControlActive {
			return "", false
		}
	}
	// Allocate generation BEFORE scanning so an older ScanSlots snapshot can never overtake a newer request.
	// R6-P2-01 & R7-P1-06: For workspace-settled sync (skipIfMoving), check e.moving and e.togglingCount
	// and allocate assertionGeneration in the SAME critical section so a concurrent MoveItem or user
	// expand/collapse Assessment wait can never lose generation ownership.
	e.mu.Lock()
	if skipIfMoving {
		if e.stopped || !e.effectiveSettingsLocked().Enabled {
			e.mu.Unlock()
			return "", false
		}
		if e.moving || e.togglingCount > 0 || e.returningTemporary || e.activating {
			e.pendingWorkspaceSync = true
			e.mu.Unlock()
			return "", false
		}
	}
	e.assertionGeneration++
	gen := e.assertionGeneration
	if expectedTempToken != 0 {
		e.assertionReturnTokens[gen] = expectedTempToken
	}
	e.ownGeneration++
	ownGen := e.ownGeneration
	lifecycleGen := e.lifecycleGeneration
	e.mu.Unlock()

	snap, err := agent.ScanSlots()
	if err != nil {
		// Never submit an incomplete allowlist when MenuBarAgent cannot be read; preserve existing filter.
		e.mu.Lock()
		delete(e.assertionReturnTokens, gen)
		msg := e.msgLocked("无法读取系统菜单栏图标列表，请稍后刷新。")
		if e.assertionGeneration == gen {
			e.assertionError = msg
		}
		e.mu.Unlock()
		return msg, false
	}

	caps := e.driver.Capabilities()

	e.mu.Lock()
	if skipIfMoving && (e.moving || e.togglingCount > 0 || e.returningTemporary || e.activating) {
		delete(e.assertionReturnTokens, gen)
		e.pendingWorkspaceSync = true
		e.mu.Unlock()
		return "", false
	}
	if e.stopped || e.assertionGeneration != gen || e.lifecycleGeneration != lifecycleGen {
		delete(e.assertionReturnTokens, gen)
		msg := ""
		if strict {
			msg = e.msgLocked("目标位置已变化，请重新选择。")
		}
		e.mu.Unlock()
		return msg, false
	}
	eff := e.effectiveSettingsLocked()
	plan := e.buildAssessmentPlanLocked(caps, snap.RunningApps, ownAutosaveNames(snap.OwnItems))
	e.assertionError = ""
	if !eff.Enabled || !caps.ControlActive {
		delete(e.assertionReturnTokens, gen)
		if gen > e.lastCommittedAssertionGen {
			e.lastCommittedAssertionGen = gen
		}
		e.mu.Unlock()
		agent.ClearAssessment(gen)
		agent.RestoreOwnItems(ownGen)
		return "", true
	}
	if plan.DuplicateCopyConflict {
		delete(e.assertionReturnTokens, gen)
		msg := e.msgLocked("macOS 默认打开的是另一份 RockshinOps。为保留菜单栏按钮，当前副本已暂停隐藏图标。")
		e.assertionError = msg
		if gen > e.lastCommittedAssertionGen {
			e.lastCommittedAssertionGen = gen
		}
		e.mu.Unlock()
		agent.SyncOwnItems(plan.OwnVisibility, ownGen)
		agent.ClearAssessment(gen)
		return msg, true
	}
	timeout := e.assessmentTimeout
	e.mu.Unlock()

	agent.SyncOwnItems(plan.OwnVisibility, ownGen)
	if !plan.Active {
		agent.ClearAssessment(gen)
		e.mu.Lock()
		boundTempToken := e.assertionReturnTokens[gen]
		delete(e.assertionReturnTokens, gen)
		if gen > e.lastCommittedAssertionGen {
			e.lastCommittedAssertionGen = gen
		}
		// R8-P2-03: Mirror ApplyAssessment's strict preemption check so a preempted ClearAssessment
		// never returns ("", true) while leaving returningTemporary stranded without a retry timer.
		if e.assertionGeneration != gen {
			msg := ""
			if strict {
				msg = e.msgLocked("目标位置已变化，请重新选择。")
			}
			e.mu.Unlock()
			return msg, false
		}
		var cleared bool
		var cancelTok uint64
		var resetTip string
		if boundTempToken != 0 {
			cleared, cancelTok, resetTip = e.clearTemporaryIfReturningLocked(boundTempToken)
		}
		e.mu.Unlock()
		if cleared {
			e.driver.CancelTemporaryCheck(cancelTok)
			if resetTip != "" {
				e.driver.SetToggleTooltip(resetTip)
			}
		}
		return "", true
	}

	applyErr := agent.ApplyAssessment(plan, gen, timeout, wait)
	if !wait && applyErr == nil {
		// Async activation on main thread: completion arrives via HandleAssessmentResult.
		return "", true
	}

	e.mu.Lock()
	boundTempToken := e.assertionReturnTokens[gen]
	delete(e.assertionReturnTokens, gen)
	if applyErr == nil && gen > e.lastCommittedAssertionGen {
		e.lastCommittedAssertionGen = gen
		for g := range e.assertionReturnTokens {
			if g <= gen {
				delete(e.assertionReturnTokens, g)
			}
		}
	}
	if e.assertionGeneration != gen {
		msg := ""
		if strict {
			msg = e.msgLocked("目标位置已变化，请重新选择。")
		}
		e.mu.Unlock()
		return msg, applyErr == nil
	}
	if applyErr != nil {
		msg := e.msgLocked("当前 macOS 版本拒绝了菜单栏隐藏请求，暂无法自动隐藏图标。")
		e.assertionError = msg
		e.mu.Unlock()
		return msg, false
	}
	e.assertionError = ""
	var cleared bool
	var cancelTok uint64
	var resetTip string
	if boundTempToken != 0 {
		cleared, cancelTok, resetTip = e.clearTemporaryIfReturningLocked(boundTempToken)
	}
	e.mu.Unlock()
	if cleared {
		e.driver.CancelTemporaryCheck(cancelTok)
		if resetTip != "" {
			e.driver.SetToggleTooltip(resetTip)
		}
	}
	return "", true
}

func (e *Engine) temporaryWindowOwner(temp *TemporaryState) int {
	if temp == nil {
		return 0
	}
	pid := temp.PID
	if !strings.HasPrefix(temp.GroupKey, "sys:") {
		return pid
	}
	if agent := e.driver.Agent(); agent != nil {
		if pid != 0 && pid != agent.AgentPID() {
			return pid
		}
		if cc := agent.ControlCenterPID(); cc != 0 {
			return cc
		}
	}
	return pid
}

func (e *Engine) trackTemporaryButtonLocked(entry *AgentEntry) {
	if e.temporary == nil || entry == nil {
		return
	}
	e.temporary.Frame = entry.Rect
	e.temporary.PID = entry.PID
	e.temporary.ItemKey = entry.ItemKey
	e.temporary.ID = entry.ID
	e.temporary.Placeholder = false
}

func (e *Engine) temporaryInterfaceVisible() bool {
	e.mu.Lock()
	if e.temporary == nil {
		e.mu.Unlock()
		return false
	}
	tempCopy := *e.temporary
	tempCopy.Windows = maps.Clone(e.temporary.Windows)
	e.mu.Unlock()

	agentMode := e.driver.Agent() != nil
	if agentMode && tempCopy.Frame.Empty() {
		_ = e.scanItems()
		e.mu.Lock()
		if e.temporary != nil {
			orig := &AgentEntry{
				ID:          e.temporary.ID,
				PID:         e.temporary.PID,
				GroupKey:    e.temporary.GroupKey,
				ItemKey:     e.temporary.ItemKey,
				Placeholder: e.temporary.Placeholder,
			}
			e.trackTemporaryButtonLocked(LiveAgentEntry(e.agentCache, orig))
			tempCopy = *e.temporary
			tempCopy.Windows = maps.Clone(e.temporary.Windows)
		}
		e.mu.Unlock()
	}
	ownerPID := e.temporaryWindowOwner(&tempCopy)
	if ownerPID == 0 {
		return false
	}
	return e.driver.TemporaryMenuVisible(ownerPID, tempCopy.Frame, tempCopy.Windows, tempCopy.PID == 0, agentMode)
}

func (e *Engine) prepareLayoutChange(next *Settings, callerHoldsMoving bool) string {
	agentMode := e.driver.Agent() != nil
	e.mu.Lock()
	if e.stopped || e.temporary == nil || (next != nil && !e.removesTemporarySectionLocked(*next, agentMode)) {
		e.mu.Unlock()
		return ""
	}
	if e.activating || (!callerHoldsMoving && e.moving) {
		msg := e.msgLocked("正在调整菜单栏图标，请稍后重试。")
		e.mu.Unlock()
		return msg
	}
	startLifecycle := e.lifecycleGeneration
	e.mu.Unlock()

	if e.driver.PressedMouseButtons() {
		return e.msg("移动菜单栏图标前请松开鼠标。")
	}
	if e.temporaryInterfaceVisible() {
		return e.msg("请先关闭当前图标菜单，再操作其他图标。")
	}

	e.mu.Lock()
	if e.stopped || e.lifecycleGeneration != startLifecycle || e.temporary == nil {
		e.mu.Unlock()
		return ""
	}
	if e.activating || (!callerHoldsMoving && e.moving) {
		msg := e.msgLocked("正在调整菜单栏图标，请稍后重试。")
		e.mu.Unlock()
		return msg
	}
	e.activating = true
	e.mu.Unlock()

	defer func() {
		e.mu.Lock()
		e.activating = false
		e.finalizePendingStopTeardownLocked()
	}()
	return e.restoreTemporaryItem(callerHoldsMoving)
}

func (e *Engine) rearmTemporaryRetryLocked() (time.Duration, uint64, uint64) {
	if e.stopped || e.temporary == nil || e.returningTemporary || !e.effectiveSettingsLocked().Enabled {
		return 0, 0, 0
	}
	interval := time.Duration(e.settings.RevealCheckInterval * float64(time.Second))
	if interval <= 0 {
		return 0, 0, 0
	}
	return interval, e.lifecycleGeneration, e.temporary.Token
}

func (e *Engine) restoreTemporaryItem(callerHoldsMoving bool) string {
	return e.restoreTemporaryItemOpts(callerHoldsMoving, false, 0, 0)
}

func (e *Engine) restoreTemporaryItemOpts(callerHoldsMoving bool, allowDuringStop bool, overrideLifecycle uint64, restoreToken uint64) string {
	if e.driver.Agent() != nil {
		e.mu.Lock()
		if e.temporary == nil {
			e.mu.Unlock()
			return ""
		}
		tempToken := e.temporary.Token
		e.returningTemporary = true
		e.returningTempToken = tempToken
		e.mu.Unlock()
		e.driver.CancelTemporaryCheck(tempToken)
		errText, _ := e.syncAgentAssessmentOpts(true, true, false, tempToken)
		var retryInterval time.Duration
		var retryLifecycle uint64
		var retryToken uint64
		var flushWorkspace bool
		e.mu.Lock()
		if errText != "" && e.temporary != nil && e.temporary.Token == tempToken {
			e.returningTemporary = false
			e.returningTempToken = 0
			retryInterval, retryLifecycle, retryToken = e.rearmTemporaryRetryLocked()
		}
		if !e.returningTemporary && !e.moving && e.togglingCount == 0 && !e.activating && e.pendingWorkspaceSync && !e.stopped && e.effectiveSettingsLocked().Enabled {
			e.pendingWorkspaceSync = false
			flushWorkspace = true
		}
		e.mu.Unlock()
		if retryInterval > 0 {
			e.driver.ScheduleTemporaryCheck(retryInterval, retryLifecycle, retryToken)
		}
		if flushWorkspace {
			_, _ = e.syncAgentAssessmentOpts(false, false, true, 0)
		}
		return errText
	}

	e.mu.Lock()
	if e.temporary == nil {
		e.mu.Unlock()
		return ""
	}
	temp := *e.temporary
	opLifecycle := overrideLifecycle
	if opLifecycle == 0 {
		opLifecycle = e.lifecycleGeneration
	}
	e.mu.Unlock()

	items, _, _, scanErr := e.scanItemsWithVersion()
	if scanErr != nil {
		var retryInterval time.Duration
		var retryLifecycle uint64
		var retryToken uint64
		e.mu.Lock()
		retryInterval, retryLifecycle, retryToken = e.rearmTemporaryRetryLocked()
		e.mu.Unlock()
		if retryInterval > 0 {
			e.driver.ScheduleTemporaryCheck(retryInterval, retryLifecycle, retryToken)
		}
		return e.msg("无法读取系统菜单栏图标列表，请稍后刷新。")
	}
	e.mu.Lock()
	stringsMap := maps.Clone(e.currentStringsLocked())
	e.mu.Unlock()

	e.driver.CancelTemporaryCheck(temp.Token)
	exists := false
	beforeExists := false
	for _, it := range items {
		if it.ID == temp.ID && it.PID == temp.PID {
			exists = true
		}
		if temp.Before != 0 && it.ID == temp.Before && it.PID == temp.BeforePID && it.Section == temp.Section {
			beforeExists = true
		}
	}
	req := MoveRequest{
		ID:        temp.ID,
		PID:       temp.PID,
		Section:   temp.Section,
		Before:    temp.Before,
		BeforePID: temp.BeforePID,
		Temporary: true,
	}
	if !beforeExists {
		req.Before = 0
		req.BeforePID = 0
	}
	if !exists || VerifyMove(items, req, !beforeExists, stringsMap) == "" {
		// R12-P1-B: Serialize clearing memory & pending-restore file under tempRestoreFileMu + e.mu
		// with lifecycle/phase validation so a preempted background scan short-circuit can NEVER
		// delete a menu-bar-pending-restore.json freshly written by SessionEnding!
		e.tempRestoreFileMu.Lock()
		e.mu.Lock()
		stale := (allowDuringStop && (!e.stopped || e.stopState != stopPhaseRestoring || e.lifecycleGeneration != opLifecycle)) ||
			(!allowDuringStop && (e.stopped || e.lifecycleGeneration != opLifecycle))
		if stale {
			e.mu.Unlock()
			e.tempRestoreFileMu.Unlock()
			return ""
		}
		if e.temporary != nil && e.temporary.Token == temp.Token {
			e.temporary = nil
		}
		e.unrecoveredTemporary = nil
		e.mu.Unlock()
		e.clearPersistedTemporaryRestoreLocked()
		e.tempRestoreFileMu.Unlock()
		return ""
	}

	errText := e.executeWindowServerMoveOpts(req, opLifecycle, callerHoldsMoving, allowDuringStop, restoreToken)
	var retryInterval time.Duration
	var retryLifecycle uint64
	var retryToken uint64
	if errText == "" {
		e.tempRestoreFileMu.Lock()
		e.mu.Lock()
		stale := (allowDuringStop && (!e.stopped || e.stopState != stopPhaseRestoring || e.lifecycleGeneration != opLifecycle)) ||
			(!allowDuringStop && (e.stopped || e.lifecycleGeneration != opLifecycle))
		if !stale {
			if e.temporary != nil && e.temporary.Token == temp.Token {
				e.temporary = nil
			}
			e.unrecoveredTemporary = nil
			e.mu.Unlock()
			e.clearPersistedTemporaryRestoreLocked()
			e.tempRestoreFileMu.Unlock()
		} else {
			e.mu.Unlock()
			e.tempRestoreFileMu.Unlock()
		}
	} else {
		e.mu.Lock()
		// P2-05: Keep e.temporary alive on failed WindowServer restore and re-arm automatic expiry retry.
		retryInterval, retryLifecycle, retryToken = e.rearmTemporaryRetryLocked()
		e.mu.Unlock()
	}
	if retryInterval > 0 {
		e.driver.ScheduleTemporaryCheck(retryInterval, retryLifecycle, retryToken)
	}
	return errText
}

// CheckTemporaryExpiry restores a temporarily revealed hidden icon once its reveal deadline passes
// and the user has dismissed its menu/popover.
func (e *Engine) CheckTemporaryExpiry() {
	e.CheckTemporaryExpiryForToken(0)
}

func (e *Engine) CheckTemporaryExpiryForToken(expectedToken uint64) {
	e.mu.Lock()
	if e.stopped || !e.effectiveSettingsLocked().Enabled || e.temporary == nil ||
		(expectedToken != 0 && e.temporary.Token != expectedToken) ||
		e.activating || e.moving || e.savingSettings || e.now().Before(e.temporary.Deadline) {
		e.mu.Unlock()
		return
	}
	startLifecycle := e.lifecycleGeneration
	targetToken := e.temporary.Token
	e.mu.Unlock()

	if e.driver.PressedMouseButtons() || e.temporaryInterfaceVisible() {
		return
	}

	e.mu.Lock()
	if e.stopped || !e.effectiveSettingsLocked().Enabled || e.lifecycleGeneration != startLifecycle ||
		e.temporary == nil || e.temporary.Token != targetToken ||
		e.activating || e.moving || e.savingSettings || e.now().Before(e.temporary.Deadline) {
		e.mu.Unlock()
		return
	}
	e.activating = true
	e.mu.Unlock()

	errText := e.restoreTemporaryItem(false)

	agentMode := e.driver.Agent() != nil
	var retryInterval time.Duration
	var retryLifecycle uint64
	var retryToken uint64
	var rehideTok UIToken
	var shouldRearm bool
	e.mu.Lock()
	stillActive := e.lifecycleActiveLocked(startLifecycle)
	e.lastError = errText
	tip := errText
	if tip == "" {
		tip = e.msgLocked("展开或收起隐藏图标")
		eff := e.effectiveSettingsLocked()
		// R8-P2-04: If temporary reveal finishes cleanly while the bar is still expanded,
		// re-arm auto-collapse rehide so the expanded bar never stays permanently open.
		if stillActive && e.expanded && e.temporary == nil && !e.savingSettings && eff.Enabled && eff.RehideDelay > 0 {
			if t, ok := e.nextInteractionTokenLocked(); ok {
				rehideTok = t
				shouldRearm = true
			}
		}
	} else {
		retryInterval, retryLifecycle, retryToken = e.rearmTemporaryRetryLocked()
	}
	e.mu.Unlock()
	if stillActive {
		e.driver.SetToggleTooltip(tip)
	}
	if shouldRearm {
		e.driver.ArmRehide(rehideTok)
	}
	// R6-P2-03: Schedule retry timer BEFORE releasing e.activating so SaveSettings cannot race lifecycleGeneration.
	if retryInterval > 0 {
		e.driver.ScheduleTemporaryCheck(retryInterval, retryLifecycle, retryToken)
	}
	var flushWorkspace bool
	e.mu.Lock()
	e.activating = false
	if agentMode && !e.moving && e.togglingCount == 0 && !e.returningTemporary && e.pendingWorkspaceSync && !e.stopped && e.effectiveSettingsLocked().Enabled {
		e.pendingWorkspaceSync = false
		flushWorkspace = true
	}
	e.finalizePendingStopTeardownLocked()
	if flushWorkspace {
		_, _ = e.syncAgentAssessmentOpts(false, false, true, 0)
	}
}

// MoveItem moves an icon across sections or within a section using the active OS adapter.
func (e *Engine) MoveItem(req MoveRequest) (State, error) {
	if req.Section != "visible" && req.Section != "hidden" && req.Section != "alwaysHidden" {
		return State{}, fmt.Errorf("invalid menu bar section")
	}
	caps := e.driver.Capabilities()
	if !caps.Supported {
		return State{Items: []Item{}}, fmt.Errorf("menu bar management is only available on macOS")
	}
	agentMode := e.driver.Agent() != nil

	// P2-04: Acquire move occupancy atomically BEFORE attempting any temporary restore so a
	// rejected busy/saving MoveItem never triggers side effects on e.temporary.
	e.mu.Lock()
	var busyErr string
	switch {
	case e.stopped || !caps.ControlActive || !e.effectiveSettingsLocked().Enabled:
		busyErr = e.msgLocked("请先启用菜单栏管理")
	case e.savingSettings:
		busyErr = e.msgLocked("正在调整菜单栏图标，请稍后重试。")
	case !caps.Accessibility:
		busyErr = e.msgLocked("需要辅助功能权限以操作菜单栏图标。")
	case caps.IceRunning:
		busyErr = e.msgLocked("请先退出 Ice，避免两个菜单栏管理器同时运行。")
	case e.activating || e.moving:
		busyErr = e.msgLocked("正在调整菜单栏图标，请稍后重试。")
	case req.Section == "alwaysHidden" && ((agentMode && !e.effectiveSettingsLocked().AlwaysHidden) || (!agentMode && !caps.AlwaysDividerActive)):
		busyErr = e.msgLocked("请先启用始终隐藏分区。")
	}
	if busyErr != "" {
		e.lastError = busyErr
		e.mu.Unlock()
		return e.readStateForOp(busyErr)
	}
	e.moving = true
	opLifecycle := e.lifecycleGeneration
	e.mu.Unlock()

	defer func() {
		e.mu.Lock()
		e.moving = false
		flushWorkspace := agentMode && e.togglingCount == 0 && e.pendingWorkspaceSync && !e.stopped && e.effectiveSettingsLocked().Enabled
		if flushWorkspace {
			e.pendingWorkspaceSync = false
		}
		e.finalizePendingStopTeardownLocked()
		if flushWorkspace {
			_, _ = e.syncAgentAssessmentOpts(false, false, true, 0)
		}
	}()

	if errText := e.prepareLayoutChange(nil, true); errText != "" {
		e.mu.Lock()
		e.lastError = errText
		e.mu.Unlock()
		return e.readStateForOp(errText)
	}
	if agentMode {
		return e.moveAgent(req, opLifecycle)
	}
	errText := e.executeWindowServerMove(req, opLifecycle, true)
	e.mu.Lock()
	e.lastError = errText
	e.mu.Unlock()
	return e.readStateForOp(errText)
}

func (e *Engine) executeWindowServerMove(req MoveRequest, opLifecycle uint64, callerHoldsMoving bool) string {
	return e.executeWindowServerMoveOpts(req, opLifecycle, callerHoldsMoving, false, 0)
}

func (e *Engine) executeWindowServerMoveOpts(req MoveRequest, opLifecycle uint64, callerHoldsMoving bool, allowDuringStop bool, inputToken uint64) string {
	ws := e.driver.WindowServer()
	if ws == nil {
		return "menu bar management is only available on macOS"
	}
	caps := e.driver.Capabilities()
	pressed := e.driver.PressedMouseButtons()

	e.mu.Lock()
	if opLifecycle == 0 {
		opLifecycle = e.lifecycleGeneration
	}
	switch {
	case !e.moveLifecycleActiveLocked(opLifecycle, allowDuringStop) || !caps.ControlActive:
		msg := e.msgLocked("请先启用菜单栏管理")
		e.mu.Unlock()
		return msg
	case e.savingSettings && !req.Temporary:
		msg := e.msgLocked("正在调整菜单栏图标，请稍后重试。")
		e.mu.Unlock()
		return msg
	case !caps.Accessibility:
		msg := e.msgLocked("需要辅助功能权限以操作菜单栏图标。")
		e.mu.Unlock()
		return msg
	case caps.IceRunning:
		msg := e.msgLocked("请先退出 Ice，避免两个菜单栏管理器同时运行。")
		e.mu.Unlock()
		return msg
	case !req.Temporary && (e.activating || e.temporary != nil):
		msg := e.msgLocked("正在调整菜单栏图标，请稍后重试。")
		e.mu.Unlock()
		return msg
	case (!callerHoldsMoving && e.moving) || pressed:
		msg := e.msgLocked("移动菜单栏图标前请松开鼠标。")
		e.mu.Unlock()
		return msg
	case req.Section == "alwaysHidden" && !caps.AlwaysDividerActive:
		msg := e.msgLocked("请先启用始终隐藏分区。")
		e.mu.Unlock()
		return msg
	}
	if !callerHoldsMoving {
		e.moving = true
	}
	e.mu.Unlock()

	rearm := false
	defer func() {
		var tok UIToken
		var shouldRearm bool
		e.mu.Lock()
		if !callerHoldsMoving {
			e.moving = false
		}
		if rearm && !e.stopped && e.effectiveSettingsLocked().Enabled && !e.savingSettings {
			if t, ok := e.nextInteractionTokenLocked(); ok {
				tok = t
				shouldRearm = true
			}
		}
		expanded := e.expanded
		if !callerHoldsMoving {
			if shouldRearm {
				retiredWaiting := e.takeRetiredWaitingWaitersLocked()
				e.mu.Unlock()
				if expanded || e.driver.Capabilities().PanelVisible {
					e.driver.ArmRehide(tok)
				}
				for _, fn := range retiredWaiting {
					fn("")
				}
			} else {
				e.finalizePendingStopTeardownLocked()
			}
		} else {
			e.mu.Unlock()
			if shouldRearm && (expanded || e.driver.Capabilities().PanelVisible) {
				e.driver.ArmRehide(tok)
			}
		}
	}()

	snap, err := ws.ScanWindows()
	if err != nil {
		return e.msg("无法读取系统菜单栏图标列表，请稍后刷新。")
	}
	var axExtras []AXExtra
	if snap.IsMacOS26 {
		for _, w := range snap.Windows {
			if w.BundleID == "com.apple.controlcenter" && (w.RawName == "" || strings.HasPrefix(w.RawName, "Item-")) {
				axExtras = ws.ScanAXExtras()
				break
			}
		}
	}

	e.mu.Lock()
	// P1-02: Re-check Stop/lifecycle right before synthesizing any OS drag event.
	if !e.moveLifecycleActiveLocked(opLifecycle, allowDuringStop) {
		msg := e.msgLocked("请先启用菜单栏管理")
		e.mu.Unlock()
		return msg
	}
	items := ClassifyWindowServerItems(snap, func() []AXExtra { return axExtras }, e.images, caps.TogglePNG, e.currentStringsLocked())
	plan, errText := PlanWindowServerMove(items, snap.Windows, req, snap.DividerWindowID, snap.AlwaysWindowID, e.currentStringsLocked())
	var cancelTok UIToken
	var cancelOK bool
	if errText == "" && !allowDuringStop {
		cancelTok, cancelOK = e.nextInteractionTokenLocked()
	}
	e.mu.Unlock()
	if errText != "" {
		return errText
	}
	if !allowDuringStop {
		if !cancelOK {
			return e.msg("请先启用菜单栏管理")
		}
		rearm = true
		e.driver.CancelRehide(cancelTok)
	}
	deliverToken := opLifecycle
	if allowDuringStop && inputToken != 0 {
		deliverToken = inputToken
	}
	received := ws.DeliverMoveGesture(plan, deliverToken)
	if received {
		errText = e.confirmWindowServerMove(req, plan.Append, opLifecycle, allowDuringStop)
	} else {
		errText = e.msg("系统未确认移动事件，请检查辅助功能权限后重试。")
	}
	return errText
}

func (e *Engine) confirmWindowServerMove(req MoveRequest, appendToSection bool, opLifecycle uint64, allowDuringStop bool) string {
	ws := e.driver.WindowServer()
	deadline := e.now().Add(e.moveTimeout)
	for {
		e.mu.Lock()
		active := e.moveLifecycleActiveLocked(opLifecycle, allowDuringStop)
		e.mu.Unlock()
		if !active {
			return e.msg("请先启用菜单栏管理")
		}
		snap, err := ws.ScanWindows()
		if err != nil {
			if !e.now().Before(deadline) {
				return e.msg("无法读取系统菜单栏图标列表，请稍后刷新。")
			}
			time.Sleep(e.pollInterval)
			continue
		}
		caps := e.driver.Capabilities()
		e.mu.Lock()
		// R7-P1-02: Re-check Stop/lifecycle after ScanWindows returns so an interrupted forward
		// move never commits as success while Stop() is waiting to hand off temporary restoration.
		if !e.moveLifecycleActiveLocked(opLifecycle, allowDuringStop) {
			msg := e.msgLocked("请先启用菜单栏管理")
			e.mu.Unlock()
			return msg
		}
		items := ClassifyWindowServerItems(snap, nil, e.images, caps.TogglePNG, e.currentStringsLocked())
		verifyErr := VerifyMove(items, req, appendToSection, e.currentStringsLocked())
		e.mu.Unlock()
		if verifyErr == "" || !e.now().Before(deadline) {
			return verifyErr
		}
		time.Sleep(e.pollInterval)
	}
}

func (e *Engine) moveAgent(req MoveRequest, opLifecycle uint64) (State, error) {
	rearm, errText := e.executeAgentMove(req, opLifecycle)
	var tok UIToken
	var shouldRearm bool
	e.mu.Lock()
	e.lastError = errText
	expanded := e.expanded
	if rearm && !e.stopped && e.effectiveSettingsLocked().Enabled && !e.savingSettings {
		if t, ok := e.nextInteractionTokenLocked(); ok {
			tok = t
			shouldRearm = true
		}
	}
	e.mu.Unlock()
	if shouldRearm && (expanded || e.driver.Capabilities().PanelVisible) {
		e.driver.ArmRehide(tok)
	}
	return e.readStateForOp(errText)
}

func (e *Engine) executeAgentMove(req MoveRequest, opLifecycle uint64) (bool, string) {
	items, _, _, scanErr := e.scanItemsWithVersion()
	if scanErr != nil {
		return false, e.msg("无法读取系统菜单栏图标列表，请稍后刷新。")
	}
	pressed := e.driver.PressedMouseButtons()

	e.mu.Lock()
	if !e.lifecycleActiveLocked(opLifecycle) {
		msg := e.msgLocked("请先启用菜单栏管理")
		e.mu.Unlock()
		return false, msg
	}

	var selected, before *Item
	var sectionItems []Item
	for i := range items {
		it := &items[i]
		if it.ID == req.ID && it.PID == req.PID {
			selected = it
		}
		if it.Section != req.Section {
			continue
		}
		if it.ID == req.Before && it.PID == req.BeforePID {
			before = it
		}
		if it.ID != req.ID {
			sectionItems = append(sectionItems, *it)
		}
	}
	if msg := ValidateMoveRestriction(selected, req.Section, e.currentStringsLocked()); msg != "" {
		e.mu.Unlock()
		return false, msg
	}
	if req.Before != 0 && before == nil {
		msg := e.msgLocked("目标位置已变化，请重新选择。")
		e.mu.Unlock()
		return false, msg
	}
	fixedStart := TrailingFixedIndex(sectionItems)
	if before != nil {
		beforeIdx := -1
		for i := range sectionItems {
			if sectionItems[i].ID == before.ID && sectionItems[i].PID == before.PID {
				beforeIdx = i
				break
			}
		}
		if beforeIdx > fixedStart {
			msg := e.msgLocked("无法将图标移动到固定系统图标之后。")
			e.mu.Unlock()
			return false, msg
		}
	}

	selectedEntry := e.agentEntryByItemLocked(*selected)
	if selectedEntry == nil {
		msg := e.msgLocked("此图标已不在当前菜单栏中，请重新选择。")
		e.mu.Unlock()
		return false, msg
	}
	var beforeEntry *AgentEntry
	if before != nil {
		beforeEntry = e.agentEntryByItemLocked(*before)
	}
	groupKey := selectedEntry.GroupKey
	if req.Section != "visible" && strings.HasPrefix(groupKey, "pid:") {
		msg := e.msgLocked("无法识别图标所属的应用，只能在「可见」区内移动。")
		e.mu.Unlock()
		return false, msg
	}

	original := selectedEntry.clone()
	previousSection, hadPrevious := e.layout.Sections[groupKey]
	var neighbor *Item
	var newOrder []string
	if req.Section == "visible" {
		neighbor = before
		if neighbor == nil && fixedStart > 0 && (!hadPrevious || req.AtEnd) {
			n := sectionItems[fixedStart-1]
			neighbor = &n
		}
		if neighbor != nil && pressed {
			msg := e.msgLocked("移动菜单栏图标前请松开鼠标。")
			e.mu.Unlock()
			return false, msg
		}
		delete(e.layout.Sections, groupKey)
	} else {
		e.layout.Sections[groupKey] = req.Section
		beforeKey := ""
		if beforeEntry != nil {
			beforeKey = beforeEntry.ItemKey
		}
		newOrder = BuildConcealedOrder(items, func(it Item) *AgentEntry { return e.agentEntryByItemLocked(it) }, original, beforeKey, e.layout)
	}

	e.lastError = ""

	hiding := req.Section != "visible" && selected.Section != req.Section
	crowded := false
	if neighbor != nil && len(e.layout.Sections) > 0 {
		neighborEntry := e.agentEntryByItemLocked(*neighbor)
		if original.Overflowed || (neighborEntry != nil && neighborEntry.Overflowed) {
			crowded = true
		}
	}
	closing := (e.expanded || e.showingAll) && (hiding || crowded)
	if closing {
		e.expanded = false
		e.showingAll = false
		e.menusHidden = false
		e.layoutGeneration++
		e.menusGeneration++
	}
	layoutGen, menusGen := e.layoutGeneration, e.menusGeneration
	opTok, _ := e.nextInteractionTokenLocked()

	needsAssessment := false
	ownOnly := original.OwnID != "" && !closing
	if !ownOnly && (closing || selected.Section != req.Section) {
		needsAssessment = true
	}
	genBefore := e.assertionGeneration
	e.mu.Unlock()

	if closing {
		e.driver.CollapseUI(opTok)
	} else {
		e.driver.CancelRehide(opTok)
	}

	var moveErr string
	assessmentCommitted := false
	if ownOnly {
		moveErr = e.refreshOwnItemsStrict()
	} else if needsAssessment {
		moveErr, assessmentCommitted = e.syncAgentAssessment(true, true)
	}

	accepted := moveErr == ""
	if accepted && neighbor != nil {
		moveErr = e.orderVisibleAgent(&req, neighbor, original, opLifecycle)
	}

	if moveErr != "" {
		ctrlActive := e.driver.Capabilities().ControlActive
		e.mu.Lock()
		if hadPrevious {
			e.layout.Sections[groupKey] = previousSection
		} else {
			delete(e.layout.Sections, groupKey)
		}
		if !e.lifecycleActiveLocked(opLifecycle) {
			e.mu.Unlock()
			return false, moveErr
		}
		var rbTok UIToken
		var restoreMenus bool
		if closing && e.layoutGeneration == layoutGen {
			e.expanded = e.committedExpanded
			e.showingAll = e.committedShowingAll
			if e.menusGeneration == menusGen && e.committedMenusHidden {
				e.menusHidden = true
				rbTok, restoreMenus = e.nextInteractionTokenLocked()
			}
		}
		// P2-01: Roll back native assessment whenever ANY assessment (even still in-flight!) was initiated
		// or committed after genBefore, so no async assessment using the tentative layout can win.
		shouldRollbackAssessment := (accepted || assessmentCommitted || e.assertionGeneration > genBefore || e.lastCommittedAssertionGen > genBefore) && ctrlActive
		e.mu.Unlock()

		if restoreMenus {
			e.driver.SetMenusHidden(true, rbTok)
		}
		var restoreErr string
		if shouldRollbackAssessment {
			restoreErr, _ = e.syncAgentAssessment(true, true)
		} else {
			e.RefreshOwnItems()
		}
		if restoreErr != "" {
			var failTok UIToken
			var failOK bool
			e.mu.Lock()
			closeAgain := closing && e.lifecycleActiveLocked(opLifecycle) && e.layoutGeneration == layoutGen
			if closeAgain {
				e.expanded = false
				e.showingAll = false
				e.committedExpanded = false
				e.committedShowingAll = false
				if e.menusGeneration == menusGen {
					e.menusHidden = false
					e.committedMenusHidden = false
					failTok, failOK = e.nextInteractionTokenLocked()
				}
			}
			e.mu.Unlock()
			if failOK {
				e.driver.CollapseUI(failTok)
			}
			if closeAgain {
				e.RefreshOwnItems()
			}
			moveErr = moveErr + " · " + restoreErr
		}
	}

	e.mu.Lock()
	saveLayout := false
	if moveErr == "" {
		if e.lifecycleActiveLocked(opLifecycle) {
			if closing && e.layoutGeneration == layoutGen {
				e.committedExpanded = false
				e.committedShowingAll = false
				if e.menusGeneration == menusGen {
					e.committedMenusHidden = false
				}
			}
			if newOrder != nil {
				e.layout.Order = newOrder
			}
			saveLayout = true
		} else {
			// R6-P1-02: Ownership lost before durable commit; revert in-memory layout mutation and report failure.
			if hadPrevious {
				e.layout.Sections[groupKey] = previousSection
			} else {
				delete(e.layout.Sections, groupKey)
			}
			moveErr = e.msgLocked("目标位置已变化，请重新选择。")
		}
	}
	e.mu.Unlock()

	if saveLayout {
		e.persistLayout()
	}
	return true, moveErr
}

// persistLayout saves the current layout. Saves are serialized and each writes the latest
// in-memory state, so concurrent scan and move commits cannot leave an older layout on disk.
func (e *Engine) persistLayout() {
	if e.layoutStore == nil {
		return
	}
	e.layoutSaveMu.Lock()
	defer e.layoutSaveMu.Unlock()
	e.mu.Lock()
	cp := cloneLayout(e.layout)
	e.mu.Unlock()
	e.layoutStore.Save(cp)
}

func (e *Engine) orderVisibleAgent(req *MoveRequest, neighbor *Item, original *AgentEntry, opLifecycle uint64) string {
	agent := e.driver.Agent()
	temporary := req == nil
	var payload MoveRequest
	if req != nil {
		payload = *req
	}
	appendToSection := !temporary && payload.Before == 0
	sent := false
	var lastSource, lastTarget Rect
	hasLast := false
	deadline := e.now().Add(e.moveTimeout)

	for {
		e.mu.Lock()
		active := e.lifecycleActiveLocked(opLifecycle)
		e.mu.Unlock()
		if !active {
			return e.msg("请先启用菜单栏管理")
		}
		items, _, _, scanErr := e.scanItemsWithVersion()
		if scanErr != nil {
			return e.msg("无法读取系统菜单栏图标列表，请稍后刷新。")
		}
		pressed := e.driver.PressedMouseButtons()

		e.mu.Lock()
		if !e.lifecycleActiveLocked(opLifecycle) {
			msg := e.msgLocked("请先启用菜单栏管理")
			e.mu.Unlock()
			return msg
		}
		lookup := original
		if sent {
			lookup = &AgentEntry{ID: payload.ID, PID: payload.PID, ItemKey: original.ItemKey}
		}
		source := LiveAgentEntry(e.agentCache, lookup)
		var target *AgentEntry
		if temporary {
			if source != nil {
				target = LeftmostLivePeer(e.agentCache, source.ItemKey)
			}
		} else if neighbor != nil {
			target = e.agentEntryByItemLocked(*neighbor)
		}

		if source == nil || (!temporary && (target == nil || !target.Live)) {
			hasLast = false
			msg := e.msgLocked("目标位置已变化，请重新选择。")
			e.mu.Unlock()
			if !e.now().Before(deadline) {
				return msg
			}
			time.Sleep(e.pollInterval)
			continue
		}
		if source.Overflowed || (target != nil && target.Overflowed) {
			hasLast = false
			msg := e.msgLocked("图标或目标位置被遮挡。请先把其他图标移到「隐藏」，再试一次。")
			e.mu.Unlock()
			if !e.now().Before(deadline) {
				return msg
			}
			time.Sleep(e.pollInterval)
			continue
		}

		sourceFrame := source.Rect
		var targetFrame Rect
		if target != nil {
			targetFrame = target.Rect
		}
		// MenuBarAgent can publish a button before its neighbors finish shifting.
		// Require stable endpoints on consecutive frames, never repeat the gesture.
		if !hasLast || !lastSource.Equal(sourceFrame) || !lastTarget.Equal(targetFrame) {
			lastSource = sourceFrame
			lastTarget = targetFrame
			hasLast = true
			msg := e.msgLocked("当前菜单栏未能确认图标的新位置，请刷新后查看。")
			e.mu.Unlock()
			if !e.now().Before(deadline) {
				return msg
			}
			time.Sleep(e.pollInterval)
			continue
		}

		payload.ID = source.ID
		payload.PID = source.PID
		original.ItemKey = source.ItemKey
		var posErr string
		if temporary {
			e.trackTemporaryButtonLocked(source)
			if target != nil && target.Rect.X < source.Rect.X {
				posErr = e.msgLocked("当前菜单栏未能确认图标的新位置，请刷新后查看。")
			}
		} else {
			posErr = VerifyMove(items, payload, appendToSection, e.currentStringsLocked())
		}
		if sent || posErr == "" {
			e.mu.Unlock()
			if posErr == "" || !e.now().Before(deadline) {
				return posErr
			}
			time.Sleep(e.pollInterval)
			continue
		}
		if !source.Movable || (!temporary && (e.layout.Sections[source.GroupKey] != "" || (target != nil && e.layout.Sections[target.GroupKey] != ""))) {
			msg := e.msgLocked("目标位置已变化，请重新选择。")
			e.mu.Unlock()
			return msg
		}
		if pressed {
			msg := e.msgLocked("移动菜单栏图标前请松开鼠标。")
			e.mu.Unlock()
			return msg
		}
		frac := 0.2
		if appendToSection {
			frac = 0.8
		}
		to := Point{X: targetFrame.MinX() + frac*targetFrame.Width, Y: targetFrame.MidY()}
		if sourceFrame.Empty() || targetFrame.Empty() || sourceFrame.ContainsPoint(to) ||
			(sourceFrame.Intersects(targetFrame) && target != nil && source.effectiveBounds().Intersects(target.effectiveBounds())) {
			msg := e.msgLocked("目标位置已变化，请重新选择。")
			e.mu.Unlock()
			return msg
		}
		dragPID := source.PID
		e.mu.Unlock()

		if !agent.DragItem(sourceFrame, dragPID, to, opLifecycle) {
			return e.msg("系统未确认移动事件，请检查辅助功能权限后重试。")
		}
		sent = true
		hasLast = false
		deadline = e.now().Add(e.moveTimeout)
	}
}

// ActivateItem reveals (if concealed) and clicks a status item.
func (e *Engine) ActivateItem(id uint32, pid int) (State, error) {
	if !e.driver.Capabilities().Supported {
		return State{Items: []Item{}}, fmt.Errorf("menu bar management is only available on macOS")
	}
	errText := e.showItem(id, pid, true)
	e.mu.Lock()
	e.lastError = errText
	e.mu.Unlock()
	return e.readStateForOp(errText)
}

func (e *Engine) showItem(id uint32, pid int, openMenu bool) string {
	if e.driver.Agent() != nil {
		return e.showAgentItem(id, pid, openMenu)
	}
	return e.showWindowServerItem(id, pid, openMenu)
}

func (e *Engine) showAgentItem(id uint32, pid int, openMenu bool) string {
	agent := e.driver.Agent()
	caps := e.driver.Capabilities()

	e.mu.Lock()
	var errText string
	switch {
	case e.stopped || !caps.ControlActive || !e.effectiveSettingsLocked().Enabled:
		errText = e.msgLocked("请先启用菜单栏管理")
	case e.savingSettings:
		errText = e.msgLocked("正在调整菜单栏图标，请稍后重试。")
	case openMenu && !caps.Accessibility:
		errText = e.msgLocked("需要辅助功能权限以操作菜单栏图标。")
	case e.activating || e.moving:
		errText = e.msgLocked("正在调整菜单栏图标，请稍后重试。")
	}
	hasTemp := e.temporary != nil
	startLifecycle := e.lifecycleGeneration
	e.mu.Unlock()
	if errText != "" {
		return errText
	}
	if hasTemp && e.temporaryInterfaceVisible() {
		return e.msg("请先关闭当前图标菜单，再操作其他图标。")
	}

	caps2 := e.driver.Capabilities()
	e.mu.Lock()
	if e.stopped || !caps2.ControlActive || !e.effectiveSettingsLocked().Enabled || e.lifecycleGeneration != startLifecycle {
		msg := e.msgLocked("请先启用菜单栏管理")
		e.mu.Unlock()
		return msg
	}
	if e.activating || e.moving || e.savingSettings {
		msg := e.msgLocked("正在调整菜单栏图标，请稍后重试。")
		e.mu.Unlock()
		return msg
	}
	dismissTok, _ := e.nextInteractionTokenLocked()
	e.activating = true
	e.mu.Unlock()

	defer func() {
		var checkInterval time.Duration
		var checkLifecycle uint64
		var checkToken uint64
		var rehideTok UIToken
		var shouldRearm bool
		var flushWorkspace bool
		e.mu.Lock()
		eff := e.effectiveSettingsLocked()
		if !e.stopped && e.temporary != nil && !e.returningTemporary && eff.Enabled {
			e.temporary.Deadline = e.now().Add(time.Duration(e.settings.TemporaryRevealSeconds * float64(time.Second)))
			checkInterval = time.Duration(e.settings.RevealCheckInterval * float64(time.Second))
			checkLifecycle = e.lifecycleGeneration
			checkToken = e.temporary.Token
		} else if !e.stopped && e.expanded && e.temporary == nil && !e.savingSettings && eff.Enabled && eff.RehideDelay > 0 {
			// R8-P2-04: DismissPanel advanced uiGeneration before pressing an already-visible icon while
			// expanded; re-arm rehide cleanly so auto-collapse is never lost after the menu closes.
			if t, ok := e.nextInteractionTokenLocked(); ok {
				rehideTok = t
				shouldRearm = true
			}
		}
		e.mu.Unlock()
		// R6-P2-03: Schedule temp check BEFORE releasing e.activating so SaveSettings cannot advance
		// lifecycleGeneration between releasing activating and registering the native timer.
		if checkInterval > 0 {
			e.driver.ScheduleTemporaryCheck(checkInterval, checkLifecycle, checkToken)
		}
		if shouldRearm {
			e.driver.ArmRehide(rehideTok)
		}
		e.mu.Lock()
		e.activating = false
		if !e.moving && e.togglingCount == 0 && !e.returningTemporary && e.pendingWorkspaceSync && !e.stopped && e.effectiveSettingsLocked().Enabled {
			e.pendingWorkspaceSync = false
			flushWorkspace = true
		}
		e.finalizePendingStopTeardownLocked()
		if flushWorkspace {
			_, _ = e.syncAgentAssessmentOpts(false, false, true, 0)
		}
	}()

	if restoreErr := e.restoreTemporaryItem(false); restoreErr != "" {
		return restoreErr
	}

	e.driver.DismissPanel(dismissTok)

	if _, _, _, scanErr := e.scanItemsWithVersion(); scanErr != nil {
		return e.msg("无法读取系统菜单栏图标列表，请稍后刷新。")
	}

	e.mu.Lock()
	if e.stopped || !e.effectiveSettingsLocked().Enabled || e.lifecycleGeneration != startLifecycle {
		msg := e.msgLocked("请先启用菜单栏管理")
		e.mu.Unlock()
		return msg
	}
	var entry *AgentEntry
	for _, cached := range e.agentCache {
		if cached.ID == id && cached.PID == pid {
			entry = cached.clone()
			break
		}
	}
	if entry == nil {
		msg := e.msgLocked("此图标已不在当前菜单栏中，请重新选择。")
		e.mu.Unlock()
		return msg
	}
	groupKey := entry.GroupKey
	saved := e.layout.Sections[groupKey]
	if saved == "" {
		saved = "visible"
	}
	wasExpanded, wasShowingAll := false, false
	var closeTok UIToken
	if !openMenu && saved != "visible" && e.expanded {
		wasExpanded = true
		wasShowingAll = e.showingAll
		e.expanded = false
		e.showingAll = false
		e.menusHidden = false
		e.layoutGeneration++
		e.menusGeneration++
		closeTok, _ = e.nextInteractionTokenLocked()
	}
	// R8-P2-04: Match actual layout visibility (layout.go): when expanded with showingAll=true,
	// alwaysHidden icons are already visible and must NOT enter a bogus temporary reveal that drops rehide.
	needsReveal := (saved == "hidden" && !e.expanded) ||
		(saved == "alwaysHidden" && (!e.expanded || (e.settings.AlwaysHidden && !e.showingAll)))
	var pendingTemp *TemporaryState
	publishedTempGen := e.assertionGeneration
	if needsReveal {
		e.tempToken++
		pendingTemp = &TemporaryState{
			Token:       e.tempToken,
			ID:          id,
			PID:         pid,
			GroupKey:    groupKey,
			ItemKey:     entry.ItemKey,
			Section:     saved,
			Placeholder: entry.Placeholder,
		}
		e.temporary = pendingTemp
	}
	e.mu.Unlock()

	if pendingTemp != nil {
		ownerPID := e.temporaryWindowOwner(pendingTemp)
		wins := e.driver.VisibleWindowIDs(ownerPID)
		e.mu.Lock()
		if e.temporary == pendingTemp {
			e.temporary.Windows = wins
		}
		e.mu.Unlock()
	}

	if wasExpanded {
		e.driver.CancelRehide(closeTok)
		e.driver.SetMenusHidden(false, closeTok)
	}

	restoreExpanded := func() {
		if !wasExpanded {
			return
		}
		e.mu.Lock()
		if e.stopped || !e.effectiveSettingsLocked().Enabled || e.lifecycleGeneration != startLifecycle {
			e.mu.Unlock()
			return
		}
		e.expanded = true
		e.showingAll = wasShowingAll
		e.committedExpanded = true
		e.committedShowingAll = wasShowingAll
		hideMenus := e.effectiveSettingsLocked().HideAppMenus
		if hideMenus {
			e.menusHidden = true
			e.committedMenusHidden = true
		}
		tok, ok := e.nextInteractionTokenLocked()
		e.mu.Unlock()
		if !ok {
			return
		}
		if hideMenus {
			e.driver.SetMenusHidden(true, tok)
		}
		e.driver.ArmRehide(tok)
	}

	failReveal := func(failure string) string {
		if !needsReveal {
			return failure
		}
		restoreExpanded()
		restoreErr := e.restoreTemporaryItem(false)
		if restoreErr == "" {
			return failure
		}
		if wasExpanded {
			e.mu.Lock()
			e.expanded = false
			e.showingAll = false
			e.menusHidden = false
			e.committedExpanded = false
			e.committedShowingAll = false
			e.committedMenusHidden = false
			failTok, failOK := e.nextInteractionTokenLocked()
			e.mu.Unlock()
			if failOK {
				e.driver.CollapseUI(failTok)
			}
			e.RefreshOwnItems()
		}
		return failure + " · " + restoreErr
	}

	if needsReveal {
		assessErr, committed := e.syncAgentAssessment(true, true)
		if assessErr != "" {
			// P2-02: Atomically check whether ANY other assessment could have observed e.temporary
			// AND clear e.temporary under the SAME e.mu critical section.
			e.mu.Lock()
			otherObserved := e.assertionGeneration != publishedTempGen+1 || e.lastCommittedAssertionGen > publishedTempGen || committed
			clearedInline := false
			var resetTip string
			if !otherObserved && !wasExpanded && e.temporary == pendingTemp {
				if e.returningTemporary {
					resetTip = e.msgLocked("展开或收起隐藏图标")
				}
				e.temporary = nil
				e.returningTemporary = false
				e.returningTempToken = 0
				clearedInline = true
			}
			e.mu.Unlock()
			if clearedInline {
				e.driver.CancelTemporaryCheck(pendingTemp.Token)
				if resetTip != "" {
					e.driver.SetToggleTooltip(resetTip)
				}
				e.RefreshOwnItems()
				return assessErr
			}
			// Keep e.temporary alive during restoreTemporaryItem so a failed restore retries on expiry.
			return failReveal(assessErr)
		}
		if e.driver.Capabilities().Accessibility {
			if orderErr := e.orderVisibleAgent(nil, nil, entry, startLifecycle); orderErr != "" {
				return failReveal(orderErr)
			}
		}
		if wasExpanded {
			e.mu.Lock()
			if e.lifecycleActiveLocked(startLifecycle) && !e.expanded {
				e.committedExpanded = false
				e.committedShowingAll = false
				e.committedMenusHidden = false
			}
			e.mu.Unlock()
		}
	}

	if !openMenu {
		return ""
	}
	if entry.OwnID != "" {
		e.mu.Lock()
		stillActive := e.lifecycleActiveLocked(startLifecycle)
		e.mu.Unlock()
		if !stillActive {
			return e.msg("请先启用菜单栏管理")
		}
		frame, ok := agent.ClickOwnItem(entry.OwnID, startLifecycle)
		if !ok {
			return failReveal(e.msg("此图标已不在当前菜单栏中，请重新选择。"))
		}
		if needsReveal {
			_ = e.scanItems()
			e.mu.Lock()
			if e.lifecycleActiveLocked(startLifecycle) {
				e.trackTemporaryButtonLocked(LiveAgentEntry(e.agentCache, entry))
				if e.temporary != nil && e.temporary.Frame.Empty() {
					e.temporary.Frame = frame
				}
			}
			e.mu.Unlock()
		}
		return ""
	}

	// Wait briefly for MenuBarAgent to materialize a temporarily revealed item before pressing it.
	// Pin the AX element handle immediately upon selection so concurrent scans cannot evict it before PressItem.
	wait := time.Duration(0)
	if needsReveal {
		wait = e.agentWait
	}
	deadline := e.now().Add(wait)
	var live *AgentEntry
	pinnedHandle := uint64(0)
	for {
		e.mu.Lock()
		stillActive := e.lifecycleActiveLocked(startLifecycle)
		e.mu.Unlock()
		if !stillActive {
			return e.msg("请先启用菜单栏管理")
		}
		_, _, _, scanErr := e.scanItemsWithVersion()
		var candidate *AgentEntry
		e.mu.Lock()
		if !e.lifecycleActiveLocked(startLifecycle) {
			msg := e.msgLocked("请先启用菜单栏管理")
			e.mu.Unlock()
			return msg
		}
		if scanErr == nil {
			fresh := LiveAgentEntry(e.agentCache, entry)
			if fresh != nil && !fresh.Overflowed {
				e.trackTemporaryButtonLocked(fresh)
				candidate = fresh.clone()
			}
		}
		e.mu.Unlock()
		if candidate != nil {
			if candidate.ElementHandle == 0 {
				live = candidate
				break
			}
			if agent.PinElementHandle(candidate.ElementHandle) {
				pinnedHandle = candidate.ElementHandle
				live = candidate
				break
			}
		}
		if !e.now().Before(deadline) {
			break
		}
		time.Sleep(e.pollInterval)
	}
	if pinnedHandle != 0 {
		defer agent.UnpinElementHandle(pinnedHandle)
	}
	if live == nil {
		return failReveal(e.msg("此图标已不在当前菜单栏中，请重新选择。"))
	}
	// P1-02: Re-check Stop/lifecycle right before pressing the target AX/CGEvent item.
	e.mu.Lock()
	stillActive := e.lifecycleActiveLocked(startLifecycle)
	e.mu.Unlock()
	if !stillActive {
		return e.msg("请先启用菜单栏管理")
	}
	if agent.PressItem(live.ElementHandle, live.Rect, live.PID, startLifecycle) {
		return ""
	}
	return failReveal(e.msg("无法打开此图标，请展开分区后从系统菜单栏点击。"))
}

func (e *Engine) showWindowServerItem(id uint32, pid int, openMenu bool) (retErr string) {
	ws := e.driver.WindowServer()
	caps := e.driver.Capabilities()

	e.mu.Lock()
	var errText string
	switch {
	case e.stopped || !caps.ControlActive || !e.effectiveSettingsLocked().Enabled:
		errText = e.msgLocked("请先启用菜单栏管理")
	case e.savingSettings:
		errText = e.msgLocked("正在调整菜单栏图标，请稍后重试。")
	case !caps.Accessibility:
		errText = e.msgLocked("需要辅助功能权限以操作菜单栏图标。")
	case e.activating || e.moving:
		errText = e.msgLocked("正在调整菜单栏图标，请稍后重试。")
	}
	hasTemp := e.temporary != nil
	startLifecycle := e.lifecycleGeneration
	e.mu.Unlock()
	if errText != "" {
		return errText
	}
	if hasTemp && e.temporaryInterfaceVisible() {
		return e.msg("请先关闭当前图标菜单，再操作其他图标。")
	}

	caps2 := e.driver.Capabilities()
	e.mu.Lock()
	if e.stopped || !caps2.ControlActive || !e.effectiveSettingsLocked().Enabled || e.lifecycleGeneration != startLifecycle {
		msg := e.msgLocked("请先启用菜单栏管理")
		e.mu.Unlock()
		return msg
	}
	if e.activating || e.moving || e.savingSettings {
		msg := e.msgLocked("正在调整菜单栏图标，请稍后重试。")
		e.mu.Unlock()
		return msg
	}
	e.activating = true
	e.mu.Unlock()

	shown := false
	var returnTo *TemporaryState
	defer func() {
		if !shown && returnTo != nil {
			e.mu.Lock()
			stillActive := e.lifecycleActiveLocked(startLifecycle)
			e.mu.Unlock()
			if stillActive {
				if restoreErr := e.restoreTemporaryItem(false); restoreErr != "" {
					e.mu.Lock()
					e.lastError = restoreErr
					e.mu.Unlock()
					// R6-P2-04: Surface WindowServer temporary-rollback failure to the caller too.
					if retErr == "" {
						retErr = restoreErr
					} else if !strings.Contains(retErr, restoreErr) {
						retErr = retErr + " · " + restoreErr
					}
				}
			}
		}
		var checkInterval time.Duration
		var checkLifecycle uint64
		var checkToken uint64
		e.mu.Lock()
		if !e.stopped && e.temporary != nil && e.effectiveSettingsLocked().Enabled {
			e.temporary.Deadline = e.now().Add(time.Duration(e.settings.TemporaryRevealSeconds * float64(time.Second)))
			checkInterval = time.Duration(e.settings.RevealCheckInterval * float64(time.Second))
			checkLifecycle = e.lifecycleGeneration
			checkToken = e.temporary.Token
		}
		e.mu.Unlock()
		// R6-P2-03: Schedule temp check BEFORE releasing e.activating so SaveSettings cannot race lifecycleGeneration.
		if checkInterval > 0 {
			e.driver.ScheduleTemporaryCheck(checkInterval, checkLifecycle, checkToken)
		}
		e.mu.Lock()
		e.activating = false
		// R7-P1-02 & R13-P2-2: If Stop() raced while this activation held e.temporary (or Start()
		// retired its waitingOp waiters), atomically claim restoration / drain retired waiters before
		// releasing e.mu so no new-lifecycle op can interleave.
		e.finalizePendingStopTeardownLocked()
	}()

	if restoreErr := e.restoreTemporaryItem(false); restoreErr != "" {
		return restoreErr
	}

	items, imgVer, snapVer, scanErr := e.scanItemsWithVersion()
	if scanErr != nil {
		return e.msg("无法读取系统菜单栏图标列表，请稍后刷新。")
	}
	var selected *Item
	for i := range items {
		if items[i].ID == id && items[i].PID == pid {
			it := items[i]
			selected = &it
			if it.Section != "visible" {
				var beforeID uint32
				var beforePID int
				if i+1 < len(items) && items[i+1].Section == it.Section {
					beforeID = items[i+1].ID
					beforePID = items[i+1].PID
				}
				returnTo = &TemporaryState{
					ID:        id,
					PID:       it.PID,
					Section:   it.Section,
					Before:    beforeID,
					BeforePID: beforePID,
				}
			}
			break
		}
	}
	if selected == nil {
		e.mu.Lock()
		notice := e.panelNotice
		stillActive := e.lifecycleActiveLocked(startLifecycle)
		e.mu.Unlock()
		if !openMenu && stillActive && e.driver.Capabilities().PanelVisible {
			e.driver.ReconcilePanel(items, notice, imgVer, snapVer, startLifecycle)
			return ""
		}
		return e.msg("此图标已不在当前菜单栏中，请重新选择。")
	}

	e.mu.Lock()
	wasExpanded := e.expanded || e.showingAll
	e.mu.Unlock()

	var boundary uint32
	var boundaryFrame Rect
	if wasExpanded {
		boundary = ws.DividerWindowID()
		if boundary != 0 {
			boundaryFrame, _ = ws.WindowFrame(boundary, caps.OwnPID)
		}
	}

	if collapseErr := e.collapse(); collapseErr != "" {
		return collapseErr
	}
	if boundary != 0 {
		ws.WaitForFrameChange(boundary, boundaryFrame, e.moveTimeout)
	}

	if returnTo != nil {
		// R6-P1-02: Publish returnTo into e.temporary with a unique token BEFORE executing the move
		// so Stop() or recovery always knows the icon's original section even if lifecycle changes mid-move.
		e.mu.Lock()
		if !e.lifecycleActiveLocked(startLifecycle) {
			msg := e.msgLocked("请先启用菜单栏管理")
			e.mu.Unlock()
			returnTo = nil
			return msg
		}
		e.tempToken++
		returnTo.Token = e.tempToken
		e.temporary = returnTo
		e.mu.Unlock()

		moveErr := e.executeWindowServerMove(MoveRequest{
			ID:        id,
			PID:       selected.PID,
			Section:   "visible",
			Temporary: true,
		}, startLifecycle, false)
		if moveErr != "" {
			return moveErr
		}
	}

	snap, err := ws.ScanWindows()
	if err != nil {
		return e.msg("无法读取系统菜单栏图标列表，请稍后刷新。")
	}
	var frame Rect
	found := false
	for _, w := range snap.Windows {
		if w.ID == id && w.PID == pid {
			frame = w.Bounds
			found = true
			break
		}
	}
	if !found {
		return e.msg("此图标已不在当前菜单栏中，请重新选择。")
	}
	center := Point{X: frame.MidX(), Y: frame.MidY()}
	if frame.Empty() || !ws.PointVisibleOnAnyScreen(center) {
		return e.msg("无法打开此图标，请展开分区后从系统菜单栏点击。")
	}
	wins := e.driver.VisibleWindowIDs(selected.PID)
	e.mu.Lock()
	if !e.lifecycleActiveLocked(startLifecycle) {
		msg := e.msgLocked("请先启用菜单栏管理")
		e.mu.Unlock()
		return msg
	}
	if e.temporary != nil {
		e.temporary.Windows = wins
		e.temporary.Frame = frame
	}
	e.mu.Unlock()

	if !openMenu {
		shown = true
		return ""
	}
	if !ws.ClickPoint(center, startLifecycle) {
		return e.msg("无法打开此图标，请展开分区后从系统菜单栏点击。")
	}
	shown = true
	return ""
}

// HandleUIEvent processes asynchronous notifications dispatched by AppKit UI controls/timers.
// Callers MUST invoke this off the AppKit main thread.
func (e *Engine) HandleUIEvent(ev UIEvent) {
	e.mu.Lock()
	staleEvent := e.stopped || (ev.Lifecycle != 0 && ev.Lifecycle != e.lifecycleGeneration)
	eventLifecycle := ev.Lifecycle
	if eventLifecycle == 0 {
		eventLifecycle = e.lifecycleGeneration
	}
	e.mu.Unlock()
	if staleEvent {
		return
	}

	switch ev.Kind {
	case "toggle":
		_ = e.toggle()
	case "expand-toggle":
		_ = e.toggleExpand()
	case "expand":
		_ = e.expand(false)
	case "collapse":
		_ = e.collapse()
	case "rehide":
		// R6-P2-02: Validate generation + busy state + collapse transition inside ONE critical section
		// so a concurrent MoveItem/activation/expand can never sneak in between the check and collapse.
		panelVisible := e.driver.Capabilities().PanelVisible
		e.mu.Lock()
		eff := e.effectiveSettingsLocked()
		if e.stopped || !eff.Enabled || eff.RehideDelay <= 0 ||
			e.lifecycleGeneration != eventLifecycle ||
			(ev.Action != 0 && ev.Action != e.uiGeneration) {
			e.mu.Unlock()
			return
		}
		if e.moving || e.activating || e.savingSettings {
			var tok UIToken
			var ok bool
			if e.expanded || panelVisible {
				tok, ok = e.nextInteractionTokenLocked()
			}
			e.mu.Unlock()
			if ok {
				e.driver.ArmRehide(tok)
			}
			return
		}
		prevExpanded, prevShowingAll, prevMenusHidden := e.committedExpanded, e.committedShowingAll, e.committedMenusHidden
		e.expanded = false
		e.showingAll = false
		e.menusHidden = false
		e.layoutGeneration++
		layoutGen := e.layoutGeneration
		e.menusGeneration++
		startMenusGen := e.menusGeneration
		tok, _ := e.nextInteractionTokenLocked()
		e.mu.Unlock()
		_ = e.finishCollapse(tok, layoutGen, startMenusGen, prevExpanded, prevShowingAll, prevMenusHidden)
	case "all":
		_ = e.expand(true)
	case "panel":
		_ = e.showPanel(false)
	case "search":
		_ = e.showPanel(true)
	case "refresh":
		caps := e.driver.Capabilities()
		e.mu.Lock()
		e.lastError = ""
		if !caps.AgentLayout && !caps.ScreenRecording {
			msg := e.msgLocked("展开栏需要屏幕录制权限以显示真实菜单栏图标。")
			e.lastError = msg
			canAlert := e.lifecycleActiveLocked(eventLifecycle)
			e.mu.Unlock()
			if canAlert {
				e.driver.ShowAlert(msg, eventLifecycle)
			}
			return
		}
		e.mu.Unlock()
		_, _ = e.readState(true, false)
	case "panel-click":
		errText := e.showItem(ev.ID, ev.PID, ev.OpenMenu)
		e.mu.Lock()
		e.lastError = errText
		canAlert := errText != "" && e.lifecycleActiveLocked(eventLifecycle)
		e.mu.Unlock()
		if canAlert {
			e.driver.ShowAlert(errText, eventLifecycle)
		}
	case "temporary-check":
		e.CheckTemporaryExpiryForToken(ev.Action)
	case "panel-dismissed":
		e.mu.Lock()
		if e.stopped || e.savingSettings {
			// SaveSettings defer re-evaluates rehide arming once the transaction completes.
			e.mu.Unlock()
			return
		}
		expanded := e.expanded && e.effectiveSettingsLocked().Enabled
		tok, ok := e.nextInteractionTokenLocked()
		e.mu.Unlock()
		if !ok {
			return
		}
		if expanded {
			e.driver.ArmRehide(tok)
		} else {
			e.driver.CancelRehide(tok)
		}
	case "input-source-changed":
		if e.driver.Capabilities().PanelVisible {
			_, _ = e.readState(false, false)
		}
	case "workspace-settled":
		// R6-P2-01: Atomically check e.moving and allocate assertionGeneration under one e.mu lock.
		_, _ = e.syncAgentAssessmentOpts(false, false, true, 0)
	case "screen-changed":
		panelVisible := e.driver.Capabilities().PanelVisible
		e.mu.Lock()
		clear(e.captureAttempts)
		busy := e.moving || e.activating
		open := e.expanded || e.showingAll || e.menusHidden || panelVisible
		e.mu.Unlock()
		// Item reveal owns its own collapse; an already collapsed bar needs no new assessment.
		if !busy && open {
			_ = e.collapse()
		}
	case "hover-open":
		if e.driver.Capabilities().PanelVisible || e.driver.PressedMouseButtons() {
			return
		}
		e.mu.Lock()
		if e.moving || e.activating || e.expanded {
			e.mu.Unlock()
			return
		}
		usePanel := e.settings.UsePanel
		e.mu.Unlock()
		if usePanel {
			_ = e.showPanel(false)
		} else {
			_ = e.expand(false)
		}
	case "drag-show-all":
		e.mu.Lock()
		if e.showingAll || !e.settings.ShowAllOnDrag || e.moving || e.activating {
			e.mu.Unlock()
			return
		}
		e.mu.Unlock()
		_ = e.expand(true)
	}
}

func (e *Engine) registerHotkeys(s Settings) error {
	if !s.Enabled || e.hotkeys == nil {
		return nil
	}
	var registered []string
	for action, key := range menuBarHotkeys(s) {
		if key == "" {
			continue
		}
		action := action
		if err := e.hotkeys.Register(key, func() {
			go func() {
				if _, err := e.Action(action); err != nil {
					log.Printf("menu bar shortcut: %v", err)
				}
			}()
		}); err != nil {
			for _, claimed := range registered {
				e.hotkeys.Unregister(claimed)
			}
			return fmt.Errorf("%s: %w", key, err)
		}
		registered = append(registered, key)
	}
	return nil
}

func (e *Engine) unregisterHotkeys(s Settings) {
	if !s.Enabled || e.hotkeys == nil {
		return
	}
	for _, key := range menuBarHotkeys(s) {
		if key != "" {
			e.hotkeys.Unregister(key)
		}
	}
}

func cloneLayout(l LayoutData) LayoutData {
	sec := make(map[string]string, len(l.Sections))
	for k, v := range l.Sections {
		sec[k] = v
	}
	order := append([]string(nil), l.Order...)
	return LayoutData{Sections: sec, Order: order}
}
