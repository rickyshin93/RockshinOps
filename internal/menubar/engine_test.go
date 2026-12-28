package menubar

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testDefaultSettings() Settings {
	return Settings{
		Enabled:                true,
		AlwaysHidden:           true,
		UsePanel:               false,
		ShowOnHover:            false,
		HoverDelay:             0.2,
		RehideDelay:            5,
		RevealCheckInterval:    0.25,
		TemporaryRevealSeconds: 10,
		CaptureTimeoutSeconds:  1,
		ShowAllOnDrag:          true,
		HideAppMenus:           false,
		SecondaryMenu:          true,
		Divider:                "line",
		Dynamic:                true,
		Light:                  Appearance{Tint: "none", Color: "#000000", Shape: "none"},
		Dark:                   Appearance{Tint: "none", Color: "#ffffff", Shape: "none"},
	}
}

type fakeLayoutStore struct {
	mu    sync.Mutex
	data  LayoutData
	saves int
}

func (s *fakeLayoutStore) Load() LayoutData {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneLayout(s.data)
}

func (s *fakeLayoutStore) Save(l LayoutData) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saves++
	s.data = cloneLayout(l)
}

type fakeHotkeys struct {
	mu           sync.Mutex
	bound        map[string]bool
	failKey      string
	registerHook func(key string)
	regCalls     []string
	unregCall    []string
}

func newFakeHotkeys() *fakeHotkeys {
	return &fakeHotkeys{bound: map[string]bool{}}
}

func (h *fakeHotkeys) Register(key string, _ func()) error {
	h.mu.Lock()
	hook := h.registerHook
	h.mu.Unlock()
	if hook != nil {
		hook(key)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.regCalls = append(h.regCalls, key)
	if h.failKey != "" && key == h.failKey {
		return errors.New("hotkey already claimed")
	}
	h.bound[key] = true
	return nil
}

func (h *fakeHotkeys) Unregister(key string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.unregCall = append(h.unregCall, key)
	delete(h.bound, key)
}

type panelReconcileCall struct {
	items        []Item
	notice       string
	version      uint64
	snapshotVer  uint64
	lifecycleGen uint64
}

type fakeDriver struct {
	mu                  sync.Mutex
	caps                Capabilities
	ws                  *fakeWindowServer
	agent               *fakeAgent
	pressedMouse        bool
	tempMenuOpen        bool
	tempMenuHook        func()
	visibleWinsHook     func(pid int)
	applyErr            error
	applyHook           func(Settings) error
	setMenusHook        func(hidden bool, tok UIToken)
	applyCalls          []Settings
	stopCalls           int
	collapseCalls       int
	lifecycleGen          uint64
	uiGen                 uint64
	inputGateActive       bool
	inputGateLifecycle    uint64
	inputGateRestoreToken uint64
	captureStopped        bool
	revokeCalls           int
	menusHidden           bool
	alerts              []string
	alertLifecycles     []uint64
	lastTooltip         string
	panelVisible        bool
	rehideArmed          int
	rehideCancelled      int
	lastRehideToken      UIToken
	cancelTempHook       func(uint64)
	stopUIHook           func(uint64)
	tempCheckInterval    time.Duration
	tempCheckLifecycle   uint64
	tempCheckToken       uint64
	tempCheckCancelToken uint64
	tempCheckCalls       int
	visibleWinIDs        map[int]map[uint32]bool
	panelImageUpdates    []ImageUpdate
	panelImageVersions   []uint64
	reconcileCalls       []panelReconcileCall
	showPanelCalls       []panelReconcileCall
	prunedIdentities     []ItemIdentity
	prunedVersions       []uint64
	onDriverCall         func(method string)
	driverCallCount      int
	driverLockViolations []string
}

func (d *fakeDriver) notifyCall(method string) {
	d.mu.Lock()
	d.driverCallCount++
	hook := d.onDriverCall
	d.mu.Unlock()
	if hook != nil {
		hook(method)
	}
}

func (d *fakeDriver) acceptInteractionLocked(tok UIToken, requireControl bool) bool {
	if tok.Lifecycle != d.lifecycleGen {
		return false
	}
	if tok.Action < d.uiGen {
		return false
	}
	if requireControl && !d.caps.ControlActive {
		return false
	}
	d.uiGen = tok.Action
	return true
}

func (d *fakeDriver) Capabilities() Capabilities {
	d.notifyCall("Capabilities")
	d.mu.Lock()
	defer d.mu.Unlock()
	c := d.caps
	c.PanelVisible = d.panelVisible
	return c
}

func (d *fakeDriver) ApplyUI(s Settings, _ map[string]string, tok UIToken) error {
	d.notifyCall("ApplyUI")
	d.mu.Lock()
	if tok.Lifecycle < d.lifecycleGen || (tok.Lifecycle == d.lifecycleGen && tok.Action < d.uiGen) {
		d.mu.Unlock()
		return errors.New("stale lifecycle")
	}
	d.lifecycleGen = tok.Lifecycle
	d.uiGen = tok.Action
	hook := d.applyHook
	d.applyCalls = append(d.applyCalls, s)
	err := d.applyErr
	d.mu.Unlock()
	if hook != nil {
		if herr := hook(s); herr != nil {
			return herr
		}
	}
	if err != nil {
		return err
	}
	d.mu.Lock()
	if tok.Lifecycle == d.lifecycleGen && tok.Action >= d.uiGen {
		d.caps.ControlActive = s.Enabled
		d.caps.AlwaysDividerActive = s.Enabled && s.AlwaysHidden
		d.inputGateLifecycle = tok.Lifecycle
		d.inputGateActive = s.Enabled
		d.inputGateRestoreToken = 0
		if s.Enabled {
			d.captureStopped = false
		}
	}
	d.mu.Unlock()
	return nil
}

func (d *fakeDriver) RevokeInput(lifecycleGen uint64, restoreToken uint64, terminal bool) {
	d.notifyCall("RevokeInput")
	d.mu.Lock()
	d.revokeCalls++
	if lifecycleGen >= d.inputGateLifecycle {
		d.inputGateLifecycle = lifecycleGen
	}
	d.inputGateActive = false
	d.inputGateRestoreToken = restoreToken
	if terminal {
		d.captureStopped = true
	}
	d.mu.Unlock()
}

func (d *fakeDriver) inputTokenAllowed(token uint64) bool {
	if token == 0 {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return (d.inputGateActive && d.inputGateLifecycle == token) ||
		(d.inputGateRestoreToken != 0 && d.inputGateRestoreToken == token)
}

func (d *fakeDriver) StopUI(lifecycleGen uint64) {
	d.notifyCall("StopUI")
	d.mu.Lock()
	if lifecycleGen < d.lifecycleGen {
		d.mu.Unlock()
		return
	}
	d.lifecycleGen = lifecycleGen
	d.uiGen = 0
	d.inputGateLifecycle = lifecycleGen
	d.inputGateActive = false
	d.inputGateRestoreToken = 0
	d.stopCalls++
	d.menusHidden = false
	d.caps.ControlActive = false
	d.caps.AlwaysDividerActive = false
	d.panelVisible = false
	hook := d.stopUIHook
	d.mu.Unlock()
	if hook != nil {
		hook(lifecycleGen)
	}
}

func (d *fakeDriver) LocalizeUI(map[string]string)   { d.notifyCall("LocalizeUI") }
func (d *fakeDriver) RequestPermission(string) error { d.notifyCall("RequestPermission"); return nil }
func (d *fakeDriver) SetMenusHidden(hidden bool, tok UIToken) {
	d.notifyCall("SetMenusHidden")
	d.mu.Lock()
	hook := d.setMenusHook
	d.mu.Unlock()
	if hook != nil {
		hook(hidden, tok)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.acceptInteractionLocked(tok, hidden) {
		return
	}
	d.menusHidden = hidden
}
func (d *fakeDriver) CollapseUI(tok UIToken) {
	d.notifyCall("CollapseUI")
	d.mu.Lock()
	if !d.acceptInteractionLocked(tok, false) {
		d.mu.Unlock()
		return
	}
	d.collapseCalls++
	d.panelVisible = false
	d.rehideCancelled++
	d.menusHidden = false
	ws := d.ws
	ctrlActive := d.caps.ControlActive
	d.mu.Unlock()
	if ws != nil && ctrlActive {
		ws.SetDividerLengths(false, false, tok)
	}
}
func (d *fakeDriver) ShowPanel(_ bool, items []Item, notice string, imageVersion uint64, snapshotVersion uint64, tok UIToken) {
	d.notifyCall("ShowPanel")
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.acceptInteractionLocked(tok, true) {
		return
	}
	d.panelVisible = true
	d.showPanelCalls = append(d.showPanelCalls, panelReconcileCall{
		items:        append([]Item(nil), items...),
		notice:       notice,
		version:      imageVersion,
		snapshotVer:  snapshotVersion,
		lifecycleGen: tok.Lifecycle,
	})
}
func (d *fakeDriver) ReconcilePanel(items []Item, notice string, imageVersion uint64, snapshotVersion uint64, lifecycleGen uint64) {
	d.notifyCall("ReconcilePanel")
	d.mu.Lock()
	d.reconcileCalls = append(d.reconcileCalls, panelReconcileCall{
		items:        append([]Item(nil), items...),
		notice:       notice,
		version:      imageVersion,
		snapshotVer:  snapshotVersion,
		lifecycleGen: lifecycleGen,
	})
	d.mu.Unlock()
}
func (d *fakeDriver) DismissPanel(tok UIToken) {
	d.notifyCall("DismissPanel")
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.acceptInteractionLocked(tok, false) {
		return
	}
	d.panelVisible = false
}
func (d *fakeDriver) ArmRehide(tok UIToken) {
	d.notifyCall("ArmRehide")
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.acceptInteractionLocked(tok, true) {
		return
	}
	d.rehideArmed++
	d.lastRehideToken = tok
}
func (d *fakeDriver) CancelRehide(tok UIToken) {
	d.notifyCall("CancelRehide")
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.acceptInteractionLocked(tok, false) {
		return
	}
	d.rehideCancelled++
}
func (d *fakeDriver) ScheduleTemporaryCheck(iv time.Duration, lifecycleGen uint64, tempToken uint64) {
	d.notifyCall("ScheduleTemporaryCheck")
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.caps.ControlActive || (lifecycleGen != 0 && d.lifecycleGen != 0 && lifecycleGen != d.lifecycleGen) {
		return
	}
	if tempToken != 0 && tempToken < d.tempCheckToken {
		return
	}
	d.tempCheckCalls++
	d.tempCheckInterval = iv
	d.tempCheckLifecycle = lifecycleGen
	d.tempCheckToken = tempToken
}
func (d *fakeDriver) CancelTemporaryCheck(tempToken uint64) {
	d.notifyCall("CancelTemporaryCheck")
	d.mu.Lock()
	if tempToken == 0 || tempToken >= d.tempCheckToken {
		d.tempCheckInterval = 0
		d.tempCheckCancelToken = tempToken
	}
	hook := d.cancelTempHook
	d.mu.Unlock()
	if hook != nil {
		hook(tempToken)
	}
}
func (d *fakeDriver) SetToggleTooltip(tip string) {
	d.notifyCall("SetToggleTooltip")
	d.mu.Lock()
	d.lastTooltip = tip
	d.mu.Unlock()
}
func (d *fakeDriver) ShowAlert(msg string, lifecycleGen uint64) {
	d.notifyCall("ShowAlert")
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.caps.ControlActive || (lifecycleGen != 0 && d.lifecycleGen != 0 && lifecycleGen != d.lifecycleGen) {
		return
	}
	d.alerts = append(d.alerts, msg)
	d.alertLifecycles = append(d.alertLifecycles, lifecycleGen)
}
func (d *fakeDriver) PressedMouseButtons() bool {
	d.notifyCall("PressedMouseButtons")
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.pressedMouse
}
func (d *fakeDriver) VisibleWindowIDs(pid int) map[uint32]bool {
	d.notifyCall("VisibleWindowIDs")
	d.mu.Lock()
	hook := d.visibleWinsHook
	d.mu.Unlock()
	if hook != nil {
		hook(pid)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	out := map[uint32]bool{}
	for id := range d.visibleWinIDs[pid] {
		out[id] = true
	}
	return out
}
func (d *fakeDriver) TemporaryMenuVisible(int, Rect, map[uint32]bool, bool, bool) bool {
	d.notifyCall("TemporaryMenuVisible")
	d.mu.Lock()
	hook := d.tempMenuHook
	d.mu.Unlock()
	if hook != nil {
		hook()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.tempMenuOpen
}
func (d *fakeDriver) UpdatePanelButtonImage(id uint32, pid int, url string, version uint64, lifecycleGen uint64) {
	d.notifyCall("UpdatePanelButtonImage")
	d.mu.Lock()
	d.panelImageUpdates = append(d.panelImageUpdates, ImageUpdate{ID: id, PID: pid, Image: url, Version: version})
	d.panelImageVersions = append(d.panelImageVersions, version)
	d.mu.Unlock()
}
func (d *fakeDriver) PruneCachedImages(ids []ItemIdentity, pruneVersion uint64) {
	d.notifyCall("PruneCachedImages")
	d.mu.Lock()
	d.prunedIdentities = append(d.prunedIdentities, ids...)
	d.prunedVersions = append(d.prunedVersions, pruneVersion)
	d.mu.Unlock()
}
func (d *fakeDriver) WindowServer() WindowServerPort {
	d.notifyCall("WindowServer")
	if d.ws == nil {
		return nil
	}
	return d.ws
}
func (d *fakeDriver) Agent() AgentPort {
	d.notifyCall("Agent")
	d.mu.Lock()
	agent := d.agent
	d.mu.Unlock()
	if agent == nil {
		return nil
	}
	return agent
}

type fakeWindowServer struct {
	mu          sync.Mutex
	snap        WindowServerSnapshot
	scanErr     error
	scanHook    func()
	axExtras    []AXExtra
	axCalls     int
	moveFn          func(WindowMovePlan) bool
	moveTokenFn     func(WindowMovePlan, uint64) bool
	clickCalls      []Point
	clickTokens     []uint64
	clickFn         func(Point, uint64) bool
	clickOK         bool
	dividerWID      uint32
	expanded        bool
	showingAll      bool
	captureFn       func(wid uint32, pid int) (string, error)
	captureGens     []uint64
	onCall          func(method string)
	callCount       int
}

func (w *fakeWindowServer) notifyCall(method string) {
	w.mu.Lock()
	w.callCount++
	hook := w.onCall
	w.mu.Unlock()
	if hook != nil {
		hook(method)
	}
}

func (w *fakeWindowServer) ScanWindows() (WindowServerSnapshot, error) {
	w.notifyCall("WS.ScanWindows")
	w.mu.Lock()
	hook := w.scanHook
	w.mu.Unlock()
	if hook != nil {
		hook()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.scanErr != nil {
		return WindowServerSnapshot{}, w.scanErr
	}
	cp := w.snap
	cp.Windows = append([]RawWindow(nil), w.snap.Windows...)
	cp.Screens = append([]Rect(nil), w.snap.Screens...)
	return cp, nil
}

func (w *fakeWindowServer) ScanAXExtras() []AXExtra {
	w.notifyCall("WS.ScanAXExtras")
	w.mu.Lock()
	defer w.mu.Unlock()
	w.axCalls++
	return append([]AXExtra(nil), w.axExtras...)
}

func (w *fakeWindowServer) WindowFrame(wid uint32, _ int) (Rect, bool) {
	w.notifyCall("WS.WindowFrame")
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, win := range w.snap.Windows {
		if win.ID == wid {
			return win.Bounds, true
		}
	}
	return Rect{}, false
}

func (w *fakeWindowServer) WaitForFrameChange(uint32, Rect, time.Duration) bool {
	w.notifyCall("WS.WaitForFrameChange")
	return true
}

func (w *fakeWindowServer) DeliverMoveGesture(plan WindowMovePlan, token uint64) bool {
	w.notifyCall("WS.DeliverMoveGesture")
	if w.moveTokenFn != nil {
		return w.moveTokenFn(plan, token)
	}
	if w.moveFn != nil {
		return w.moveFn(plan)
	}
	return true
}

func (w *fakeWindowServer) ClickPoint(p Point, token uint64) bool {
	w.notifyCall("WS.ClickPoint")
	if w.clickFn != nil {
		return w.clickFn(p, token)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.clickCalls = append(w.clickCalls, p)
	w.clickTokens = append(w.clickTokens, token)
	return w.clickOK
}

func (w *fakeWindowServer) PointVisibleOnAnyScreen(Point) bool {
	w.notifyCall("WS.PointVisibleOnAnyScreen")
	return true
}

func (w *fakeWindowServer) SetDividerLengths(expanded, showingAll bool, _ UIToken) {
	w.notifyCall("WS.SetDividerLengths")
	w.mu.Lock()
	defer w.mu.Unlock()
	w.expanded = expanded
	w.showingAll = showingAll
}

func (w *fakeWindowServer) DividerWindowID() uint32 {
	w.notifyCall("WS.DividerWindowID")
	return w.dividerWID
}

func (w *fakeWindowServer) CaptureWindowIcon(wid uint32, pid int, lifecycleGen uint64) (string, error) {
	w.notifyCall("WS.CaptureWindowIcon")
	w.mu.Lock()
	w.captureGens = append(w.captureGens, lifecycleGen)
	fn := w.captureFn
	w.mu.Unlock()
	if fn != nil {
		return fn(wid, pid)
	}
	return "data:image/png;base64,iVBORw0KGgo=", nil
}

type fakeAgent struct {
	mu              sync.Mutex
	snap            AgentSnapshot
	scanCount       int
	scanErr         error
	scanHook        func()
	ownNamesHook    func()
	barWindows      []AgentBarWindow
	ownVis          map[string]bool
	ownGens         []uint64
	restoreOwnCalls int
	restoreOwnGens  []uint64
	assessments     []AssessmentPlan
	assessGens      []uint64
	assessWaits     []bool
	assessTimeouts  []time.Duration
	assessErrFn     func(AssessmentPlan) error
	clearCount      int
	clearGens       []uint64
	clearHook       func()
	dragFn          func(frame Rect, pid int, to Point) bool
	dragCalls       int
	pinFn           func(uint64) bool
	pinnedHandles   map[uint64]int
	pinOrder        []string
	pressCalls      int
	pressOK         bool
	clickOwnFn      func(string) (Rect, bool)
	fallbackFn      func(FallbackIconRequest) string
	ccPID           int
	agentPID        int
	captureFn       func(AgentCaptureSpec) (string, error)
	onCall          func(method string)
	callCount       int
}

func (a *fakeAgent) notifyCall(method string) {
	a.mu.Lock()
	a.callCount++
	hook := a.onCall
	a.mu.Unlock()
	if hook != nil {
		hook(method)
	}
}

func (a *fakeAgent) ScanSlots() (AgentSnapshot, error) {
	a.notifyCall("Agent.ScanSlots")
	a.mu.Lock()
	a.scanCount++
	hook := a.scanHook
	a.mu.Unlock()
	if hook != nil {
		hook()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.scanErr != nil {
		return AgentSnapshot{}, a.scanErr
	}
	cp := a.snap
	cp.Slots = append([]RawAgentSlot(nil), a.snap.Slots...)
	cp.OwnItems = append([]OwnStatusItem(nil), a.snap.OwnItems...)
	cp.RunningApps = append([]RunningApp(nil), a.snap.RunningApps...)
	return cp, nil
}

func (a *fakeAgent) OwnItemNames() []string {
	a.notifyCall("Agent.OwnItemNames")
	a.mu.Lock()
	hook := a.ownNamesHook
	a.mu.Unlock()
	if hook != nil {
		hook()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var names []string
	for _, own := range a.snap.OwnItems {
		if !own.Toggle && own.AutosaveName != "" {
			names = append(names, own.AutosaveName)
		}
	}
	return names
}

func (a *fakeAgent) BarWindows() []AgentBarWindow {
	a.notifyCall("Agent.BarWindows")
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]AgentBarWindow(nil), a.barWindows...)
}

func (a *fakeAgent) SyncOwnItems(vis map[string]bool, gen uint64) {
	a.notifyCall("Agent.SyncOwnItems")
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ownGens = append(a.ownGens, gen)
	a.ownVis = map[string]bool{}
	for k, v := range vis {
		a.ownVis[k] = v
	}
}

func (a *fakeAgent) RestoreOwnItems(gen uint64) {
	a.notifyCall("Agent.RestoreOwnItems")
	a.mu.Lock()
	defer a.mu.Unlock()
	a.restoreOwnCalls++
	a.restoreOwnGens = append(a.restoreOwnGens, gen)
	for k := range a.ownVis {
		a.ownVis[k] = true
	}
}

func (a *fakeAgent) ApplyAssessment(plan AssessmentPlan, gen uint64, timeout time.Duration, wait bool) error {
	a.notifyCall("Agent.ApplyAssessment")
	a.mu.Lock()
	fn := a.assessErrFn
	a.assessments = append(a.assessments, plan)
	a.assessGens = append(a.assessGens, gen)
	a.assessWaits = append(a.assessWaits, wait)
	a.assessTimeouts = append(a.assessTimeouts, timeout)
	a.mu.Unlock()
	if fn != nil {
		return fn(plan)
	}
	return nil
}

func (a *fakeAgent) ClearAssessment(gen uint64) {
	a.notifyCall("Agent.ClearAssessment")
	a.mu.Lock()
	a.clearCount++
	a.clearGens = append(a.clearGens, gen)
	hook := a.clearHook
	a.mu.Unlock()
	if hook != nil {
		hook()
	}
}

func (a *fakeAgent) DragItem(frame Rect, pid int, to Point, _ uint64) bool {
	a.notifyCall("Agent.DragItem")
	a.mu.Lock()
	a.dragCalls++
	fn := a.dragFn
	a.mu.Unlock()
	if fn != nil {
		return fn(frame, pid, to)
	}
	return true
}

func (a *fakeAgent) PinElementHandle(handle uint64) bool {
	a.notifyCall("Agent.PinElementHandle")
	a.mu.Lock()
	fn := a.pinFn
	a.mu.Unlock()
	if fn != nil {
		ok := fn(handle)
		a.mu.Lock()
		if ok {
			if a.pinnedHandles == nil {
				a.pinnedHandles = map[uint64]int{}
			}
			a.pinnedHandles[handle]++
			a.pinOrder = append(a.pinOrder, fmt.Sprintf("pin:%d", handle))
		} else {
			a.pinOrder = append(a.pinOrder, fmt.Sprintf("pin-miss:%d", handle))
		}
		a.mu.Unlock()
		return ok
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pinnedHandles == nil {
		a.pinnedHandles = map[uint64]int{}
	}
	a.pinnedHandles[handle]++
	a.pinOrder = append(a.pinOrder, fmt.Sprintf("pin:%d", handle))
	return true
}

func (a *fakeAgent) UnpinElementHandle(handle uint64) {
	a.notifyCall("Agent.UnpinElementHandle")
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pinnedHandles != nil {
		a.pinnedHandles[handle]--
		if a.pinnedHandles[handle] <= 0 {
			delete(a.pinnedHandles, handle)
		}
	}
	a.pinOrder = append(a.pinOrder, fmt.Sprintf("unpin:%d", handle))
}

func (a *fakeAgent) PressItem(handle uint64, _ Rect, _ int, _ uint64) bool {
	a.notifyCall("Agent.PressItem")
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pressCalls++
	a.pinOrder = append(a.pinOrder, fmt.Sprintf("press:%d", handle))
	return a.pressOK
}

func (a *fakeAgent) ClickOwnItem(name string, _ uint64) (Rect, bool) {
	a.notifyCall("Agent.ClickOwnItem")
	if a.clickOwnFn != nil {
		return a.clickOwnFn(name)
	}
	return Rect{X: 1000, Y: 0, Width: 24, Height: 24}, true
}

func (a *fakeAgent) ControlCenterPID() int {
	a.notifyCall("Agent.ControlCenterPID")
	return a.ccPID
}
func (a *fakeAgent) AgentPID() int {
	a.notifyCall("Agent.AgentPID")
	return a.agentPID
}
func (a *fakeAgent) EnsureFallbackIcon(req FallbackIconRequest) string {
	a.notifyCall("Agent.EnsureFallbackIcon")
	a.mu.Lock()
	fn := a.fallbackFn
	a.mu.Unlock()
	if fn != nil {
		return fn(req)
	}
	return "data:image/png;base64,FALLBACK"
}
func (a *fakeAgent) CaptureAgentIcon(spec AgentCaptureSpec, _ uint64) (string, error) {
	a.notifyCall("Agent.CaptureAgentIcon")
	if a.captureFn != nil {
		return a.captureFn(spec)
	}
	return "data:image/png;base64,LIVE", nil
}

// --- 1. WindowServer 15/26 classification & macOS 26 AX attribution ---

func TestWindowServerClassificationAndMacOS26AXFallback(t *testing.T) {
	axCalls := 0
	snap := WindowServerSnapshot{
		PrimaryScreenMaxY:  900,
		Screens:            []Rect{{X: 0, Y: 0, Width: 1440, Height: 900}, {X: 1440, Y: 0, Width: 1920, Height: 1080}, {X: -1440, Width: 1440, Height: 900}},
		DividerWindowID:    10,
		AlwaysWindowID:     11,
		ToggleWindowID:     12,
		DividerScreenIndex: 0,
		OwnPID:             500,
		HasControl:         true,
		HasAlways:          true,
		IsMacOS26:          true,
		StatusWindowLevel:  25,
		Windows: []RawWindow{
			{ID: 11, PID: 500, Layer: 25, HasRawName: true, RawName: "RockshinOps.MenuBar.AlwaysHidden", Bounds: Rect{X: 700, Y: 0, Width: 12, Height: 24}},
			{ID: 10, PID: 500, Layer: 25, HasRawName: true, RawName: "RockshinOps.MenuBar.Hidden", Bounds: Rect{X: 900, Y: 0, Width: 12, Height: 24}},
			{ID: 12, PID: 500, Layer: 25, HasRawName: true, RawName: "RockshinOps.MenuBar.Toggle", Bounds: Rect{X: 930, Y: 0, Width: 24, Height: 24}},
			// Always hidden real item (offscreen negative X still kept!)
			{ID: 20, PID: 200, Layer: 25, HasRawName: true, RawName: "Item-0", OwnerName: "Tailscale", BundleID: "io.tailscale.ipn.macos", Bounds: Rect{X: -40, Y: 0, Width: 24, Height: 24}},
			// Hidden item with redacted title (!HasRawName -> kept!)
			{ID: 21, PID: 201, Layer: 25, HasRawName: false, OwnerName: "Raycast", BundleID: "com.raycast.macos", Bounds: Rect{X: 800, Y: 0, Width: 24, Height: 24}},
			// Secondary display replica (explicit empty RawName -> excluded!)
			{ID: 22, PID: 201, Layer: 25, HasRawName: true, RawName: "", OwnerName: "Raycast", BundleID: "com.raycast.macos", Bounds: Rect{X: 1600, Y: -180, Width: 24, Height: 24}},
			// macOS 26 Control Center wrapper around third-party status item -> AX fallback recovers owner & title!
			{ID: 23, PID: 300, Layer: 25, HasRawName: true, RawName: "Item-1", OwnerName: "Control Center", BundleID: "com.apple.controlcenter", Bounds: Rect{X: 1050, Y: 0, Width: 24, Height: 24}},
			// Second macOS 26 item verifying AX scan runs lazily AT MOST ONCE
			{ID: 24, PID: 300, Layer: 25, HasRawName: true, RawName: "Item-2", OwnerName: "Control Center", BundleID: "com.apple.controlcenter", Bounds: Rect{X: 1090, Y: 0, Width: 24, Height: 24}},
			// Fixed system items: BentoBox & Clock
			{ID: 25, PID: 300, Layer: 25, HasRawName: true, RawName: "BentoBox-0", OwnerName: "Control Center", BundleID: "com.apple.controlcenter", Bounds: Rect{X: 1300, Y: 0, Width: 28, Height: 24}},
			{ID: 26, PID: 300, Layer: 25, HasRawName: true, RawName: "Clock", OwnerName: "Control Center", BundleID: "com.apple.controlcenter", Bounds: Rect{X: 1360, Y: 0, Width: 60, Height: 24}},
			// Item on secondary display stays "visible" even though divider exists on primary display
			{ID: 27, PID: 202, Layer: 25, HasRawName: true, RawName: "ExtraDisplay", OwnerName: "Monitor", BundleID: "com.example.mon", Bounds: Rect{X: 1700, Y: -180, Width: 24, Height: 24}},
			// The aligned display on the left overlaps the offscreen coordinate range of wid=20.
			{ID: 28, PID: 203, Layer: 25, OnScreen: true, HasRawName: true, RawName: "LeftDisplay", Bounds: Rect{X: -290, Width: 24, Height: 24}},
		},
	}

	items := ClassifyWindowServerItems(snap, func() []AXExtra {
		axCalls++
		return []AXExtra{{X: 1051, Y: 0, PID: 400, Owner: "1Password", Title: "1Password Mini"}}
	}, map[ItemIdentity]string{}, "toggle-png", map[string]string{})

	if axCalls != 1 {
		t.Fatalf("expected lazy AX extras scan once, got %d", axCalls)
	}

	byID := map[uint32]Item{}
	for _, it := range items {
		byID[it.ID] = it
	}
	if _, found := byID[22]; found {
		t.Fatalf("expected empty-title secondary replica wid=22 to be excluded")
	}
	if byID[20].Section != "alwaysHidden" {
		t.Fatalf("expected offscreen item wid=20 in alwaysHidden, got %q", byID[20].Section)
	}
	if byID[21].Section != "hidden" {
		t.Fatalf("expected redacted-title item wid=21 in hidden, got %q", byID[21].Section)
	}
	if !byID[12].Toggle || !byID[12].Own || byID[12].Image != "toggle-png" {
		t.Fatalf("expected own toggle wid=12 classified properly: %+v", byID[12])
	}
	if byID[23].Owner != "1Password" || byID[23].Name != "1Password Mini" {
		t.Fatalf("expected macOS 26 AX attribution recovery, got owner=%q name=%q", byID[23].Owner, byID[23].Name)
	}
	if byID[25].Name != "Control Center" || byID[25].Movable || byID[26].Movable {
		t.Fatalf("expected BentoBox & Clock to be non-movable: bento=%+v clock=%+v", byID[25], byID[26])
	}
	if byID[27].Section != "visible" {
		t.Fatalf("expected item on secondary display to remain visible, got %q", byID[27].Section)
	}
	if byID[28].Section != "visible" {
		t.Fatalf("expected on-screen item on aligned left display to remain visible, got %q", byID[28].Section)
	}
}

// --- 2. WindowServer move + temporary reveal + restore lifecycle ---

func TestWindowServerMoveAndTemporaryRevealLifecycle(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	ws := &fakeWindowServer{
		dividerWID: 10,
		clickOK:    true,
		snap: WindowServerSnapshot{
			PrimaryScreenMaxY:  900,
			Screens:            []Rect{{X: 0, Y: 0, Width: 1440, Height: 900}},
			DividerWindowID:    10,
			AlwaysWindowID:     11,
			ToggleWindowID:     12,
			DividerScreenIndex: 0,
			OwnPID:             500,
			HasControl:         true,
			HasAlways:          true,
			StatusWindowLevel:  25,
			Windows: []RawWindow{
				{ID: 11, PID: 500, Layer: 25, HasRawName: true, RawName: "RockshinOps.MenuBar.AlwaysHidden", Bounds: Rect{X: 700, Y: 0, Width: 12, Height: 24}},
				{ID: 20, PID: 200, Layer: 25, HasRawName: true, RawName: "HiddenApp", OwnerName: "HiddenApp", BundleID: "com.example.hidden", Bounds: Rect{X: 800, Y: 0, Width: 24, Height: 24}},
				{ID: 21, PID: 201, Layer: 25, HasRawName: true, RawName: "SecondHidden", OwnerName: "SecondHidden", BundleID: "com.example.second", Bounds: Rect{X: 840, Y: 0, Width: 24, Height: 24}},
				{ID: 10, PID: 500, Layer: 25, HasRawName: true, RawName: "RockshinOps.MenuBar.Hidden", Bounds: Rect{X: 900, Y: 0, Width: 12, Height: 24}},
				{ID: 12, PID: 500, Layer: 25, HasRawName: true, RawName: "RockshinOps.MenuBar.Toggle", Bounds: Rect{X: 940, Y: 0, Width: 24, Height: 24}},
				{ID: 30, PID: 300, Layer: 25, HasRawName: true, RawName: "Clock", OwnerName: "Control Center", BundleID: "com.apple.controlcenter", Bounds: Rect{X: 1360, Y: 0, Width: 60, Height: 24}},
			},
		},
	}
	ws.moveFn = func(plan WindowMovePlan) bool {
		ws.mu.Lock()
		defer ws.mu.Unlock()
		for i := range ws.snap.Windows {
			if ws.snap.Windows[i].ID == plan.WID {
				// Place right of divider when moving to visible, left of target when returning to hidden.
				if plan.Target.X >= 900 {
					ws.snap.Windows[i].Bounds.X = 920
				} else {
					ws.snap.Windows[i].Bounds.X = plan.Target.X - 28
				}
			}
		}
		return true
	}

	drv := &fakeDriver{
		ws: ws,
		caps: Capabilities{
			Supported:           true,
			Accessibility:       true,
			ScreenRecording:     true,
			ControlActive:       true,
			AlwaysDividerActive: true,
			OwnPID:              500,
		},
	}

	eng := NewEngine(
		testDefaultSettings(),
		filepath.Join(t.TempDir(), "menu-bar.json"),
		drv,
		&fakeLayoutStore{},
		newFakeHotkeys(),
		WithClock(func() time.Time { return now }),
		WithTimings(50*time.Millisecond, time.Millisecond, 20*time.Millisecond, 0),
	)

	// Reject moving fixed system Clock.
	if _, err := eng.MoveItem(MoveRequest{ID: 30, PID: 300, Section: "hidden"}); err == nil {
		t.Fatalf("expected error moving fixed system Clock")
	}

	// Activate hidden item wid=20 -> temporarily moves to visible and clicks its center.
	state, err := eng.ActivateItem(20, 200)
	if err != nil {
		t.Fatalf("ActivateItem failed: %v", err)
	}
	if len(ws.clickCalls) != 1 {
		t.Fatalf("expected 1 click on temporarily revealed item, got %d", len(ws.clickCalls))
	}
	foundVisible := false
	for _, it := range state.Items {
		if it.ID == 20 && it.Section == "visible" {
			foundVisible = true
		}
	}
	if !foundVisible {
		t.Fatalf("expected wid=20 temporarily visible after ActivateItem")
	}

	// While its menu is open, expiry check must NOT restore it.
	now = now.Add(20 * time.Second)
	drv.tempMenuOpen = true
	eng.CheckTemporaryExpiry()
	if eng.temporary == nil {
		t.Fatalf("expected temporary item to stay revealed while menu is open")
	}

	// Once menu closes, expiry restores wid=20 back to "hidden" before wid=21.
	drv.tempMenuOpen = false
	eng.CheckTemporaryExpiry()
	if eng.temporary != nil {
		t.Fatalf("expected temporary item restored after menu closed")
	}
	state, err = eng.Action("state")
	if err != nil {
		t.Fatalf("state read failed: %v", err)
	}
	for _, it := range state.Items {
		if it.ID == 20 && it.Section != "hidden" {
			t.Fatalf("expected wid=20 back in hidden section, got %q", it.Section)
		}
	}
}

// --- 3. MenuBarAgent 27 slot dedup, overflow, cache reconciliation & Assessment Mode ---

func TestAgentSlotsFilteringCacheAndAssessmentPlan(t *testing.T) {
	raw := []RawAgentSlot{
		// Overflow chevron at X=500..520 -> everything <520 is behind chevron!
		{PID: 10, Bundle: "com.apple.MenuBarAgent", Identifier: "overflow-indicator", Rect: Rect{X: 500, Y: 0, Width: 20, Height: 24}},
		// Hidden behind chevron (preserve overlapping entries)
		{PID: 101, Bundle: "com.example.a", Owner: "AppA", Rect: Rect{X: 460, Y: 0, Width: 24, Height: 24}, ElementKey: "el:1"},
		{PID: 101, Bundle: "com.example.a", Owner: "AppA", Rect: Rect{X: 460, Y: 0, Width: 24, Height: 24}, ElementKey: "el:2"},
		// Visible duplicate presentation -> deduplicated!
		{PID: 102, Bundle: "com.example.b", Owner: "AppB", Identifier: "btn", Rect: Rect{X: 600, Y: 0, Width: 24, Height: 24}, ElementKey: "el:3"},
		{PID: 102, Bundle: "com.example.b", Owner: "AppB", Identifier: "btn", Rect: Rect{X: 600.4, Y: 0, Width: 24, Height: 24}, ElementKey: "el:4"},
		// System TextInputMenuAgent -> sys:4
		{PID: 103, Bundle: "com.apple.TextInputMenuAgent", Owner: "TextInput", Rect: Rect{X: 700, Y: 0, Width: 24, Height: 24}, ElementKey: "el:5"},
		// System Clock -> sys:2 (fixed)
		{PID: 10, Bundle: "com.apple.MenuBarAgent", Identifier: "com.apple.menuextra.clock", Rect: Rect{X: 1380, Y: 0, Width: 50, Height: 24}, ElementKey: "el:6"},
	}

	filtered := FilterAndTagAgentSlots(raw)
	if len(filtered) != 5 {
		t.Fatalf("expected 5 slots after removing chevron and deduping visible twin, got %d", len(filtered))
	}
	if !filtered[0].Overflowed || !filtered[1].Overflowed {
		t.Fatalf("expected slots behind chevron tagged as overflowed")
	}
	if filtered[2].Overflowed {
		t.Fatalf("expected visible deduplicated slot not overflowed")
	}

	// Reconstruct concealed app from saved layout on restart + build Assessment Mode plan.
	cache := map[string]*AgentEntry{}
	layout := LayoutData{
		Sections: map[string]string{
			"app:com.example.hidden": "hidden",
			"sys:4":                  "alwaysHidden",
		},
		Order: []string{"app:com.example.hidden::0", "sys:4"},
	}
	snap := AgentSnapshot{
		Slots: raw,
		RunningApps: []RunningApp{
			{PID: 101, BundleID: "com.example.a", LocalizedName: "AppA"},
			{PID: 102, BundleID: "com.example.b", LocalizedName: "AppB"},
			{PID: 103, BundleID: "com.apple.TextInputMenuAgent", LocalizedName: "TextInput"},
			{PID: 205, BundleID: "com.example.hidden", LocalizedName: "HiddenRestartApp"},
		},
		OwnPID:      500,
		OwnBundleID: "dev.rockshinops.desktop",
	}
	items, _, _ := ReconcileAgentCache(cache, snap, layout, true, map[ItemIdentity]string{}, "", map[string]string{})
	foundPlaceholder := false
	for _, it := range items {
		if it.Name == "HiddenRestartApp" && it.Section == "hidden" {
			foundPlaceholder = true
		}
	}
	if !foundPlaceholder {
		t.Fatalf("expected concealed running app placeholder reconstructed on restart, got items=%+v", items)
	}

	plan := BuildAssessmentPlan(true, false, false, true, "", layout.Sections, "dev.rockshinops.desktop", false, snap.RunningApps, nil, cache)
	if !plan.Active {
		t.Fatalf("expected active AssessmentPlan")
	}
	for _, b := range plan.AllowedBundles {
		if b == "com.example.hidden" || b == "com.apple.TextInputMenuAgent" {
			t.Fatalf("expected concealed bundle %q excluded from AllowedBundles: %v", b, plan.AllowedBundles)
		}
	}
	for _, id := range plan.AllowedSystem {
		if id == 4 {
			t.Fatalf("expected concealed sys:4 excluded from AllowedSystem: %v", plan.AllowedSystem)
		}
	}

	// Duplicate copy conflict must disable assessment and flag conflict.
	conflictPlan := BuildAssessmentPlan(true, false, false, true, "", layout.Sections, "dev.rockshinops.desktop", true, snap.RunningApps, nil, cache)
	if conflictPlan.Active || !conflictPlan.DuplicateCopyConflict {
		t.Fatalf("expected duplicate copy conflict to pause assessment: %+v", conflictPlan)
	}
}

// --- 4. MenuBarAgent 27 move & transactional rollback ---

func TestAgentMovePreservesExplicitMenuChoice(t *testing.T) {
	for _, tc := range []struct {
		name       string
		autoHide   bool
		during     string
		allow      bool
		wantHidden bool
	}{
		{name: "manual show before rejection", autoHide: true},
		{name: "manual hide before rejection", wantHidden: true},
		{name: "manual hide during rejection", during: "menus", wantHidden: true},
		{name: "manual hide during success", during: "menus", allow: true, wantHidden: true},
		{name: "new collapse supersedes rejection", autoHide: true, during: "collapse"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := testDefaultSettings()
			settings.HideAppMenus = tc.autoHide
			agent := &fakeAgent{snap: AgentSnapshot{Slots: []RawAgentSlot{
				{PID: 51, Bundle: "com.example.a", Identifier: "a", Rect: Rect{X: 1080, Width: 24, Height: 24}},
			}}}
			drv := &fakeDriver{agent: agent, caps: Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true}}
			eng := NewEngine(settings, filepath.Join(t.TempDir(), "menu-bar.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
			eng.expandDelay = 0
			eng.Start(settings)
			state, err := eng.Action("expand")
			if err != nil || !state.Expanded || len(state.Items) != 1 {
				t.Fatalf("expand: %+v, %v", state, err)
			}
			action := func(name string) {
				if _, err := eng.Action(name); err != nil {
					t.Fatal(err)
				}
			}
			if tc.during == "" {
				action("menus")
			}
			agent.assessErrFn = func(AssessmentPlan) error {
				agent.assessErrFn = nil
				if tc.during != "" {
					action(tc.during)
				}
				if tc.allow {
					return nil
				}
				return errors.New("denied")
			}
			item := state.Items[0]
			state, err = eng.MoveItem(MoveRequest{ID: item.ID, PID: item.PID, Section: "hidden"})
			wantExpanded := !tc.allow && tc.during != "collapse"
			if (err == nil) != tc.allow || state.Expanded != wantExpanded {
				t.Fatalf("move: %+v, %v", state, err)
			}
			if eng.menusHidden != tc.wantHidden || eng.committedMenusHidden != tc.wantHidden || drv.menusHidden != tc.wantHidden {
				t.Errorf("want menusHidden=%v, got state=%v committed=%v native=%v", tc.wantHidden, eng.menusHidden, eng.committedMenusHidden, drv.menusHidden)
			}
		})
	}
}

func TestAgentMoveTransactionalRollbackOnDragFailure(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	store := &fakeLayoutStore{data: LayoutData{Sections: map[string]string{}}}
	agent := &fakeAgent{
		agentPID: 10,
		ccPID:    11,
		snap: AgentSnapshot{
			OwnPID:      500,
			OwnBundleID: "dev.rockshinops.desktop",
			Slots: []RawAgentSlot{
				{PID: 102, Bundle: "com.example.beta", Owner: "Beta", Rect: Rect{X: 900, Y: 0, Width: 24, Height: 24}, ElementKey: "el:b"},
				{PID: 101, Bundle: "com.example.alpha", Owner: "Alpha", Rect: Rect{X: 940, Y: 0, Width: 24, Height: 24}, ElementKey: "el:a"},
				{PID: 999, Bundle: "", Owner: "UnknownPID", Rect: Rect{X: 980, Y: 0, Width: 24, Height: 24}, ElementKey: "el:u"},
			},
			RunningApps: []RunningApp{
				{PID: 101, BundleID: "com.example.alpha", LocalizedName: "Alpha"},
				{PID: 102, BundleID: "com.example.beta", LocalizedName: "Beta"},
			},
		},
	}
	drv := &fakeDriver{
		agent: agent,
		caps: Capabilities{
			Supported:       true,
			AgentLayout:     true,
			Accessibility:   true,
			ScreenRecording: true,
			ControlActive:   true,
			OwnPID:          500,
			OwnBundleID:     "dev.rockshinops.desktop",
		},
	}

	eng := NewEngine(
		testDefaultSettings(),
		filepath.Join(t.TempDir(), "menu-bar.json"),
		drv,
		store,
		newFakeHotkeys(),
		WithClock(func() time.Time { return now }),
		WithTimings(40*time.Millisecond, time.Millisecond, 20*time.Millisecond, 0),
	)

	state, err := eng.Action("state")
	if err != nil {
		t.Fatalf("initial state failed: %v", err)
	}
	var alpha, beta, unknown Item
	for _, it := range state.Items {
		switch it.Name {
		case "Alpha":
			alpha = it
		case "Beta":
			beta = it
		case "UnknownPID":
			unknown = it
		}
	}

	// Reject hiding pid:-only item with no bundle ID.
	if _, err := eng.MoveItem(MoveRequest{ID: unknown.ID, PID: unknown.PID, Section: "hidden"}); err == nil {
		t.Fatalf("expected error hiding unknown-bundle pid: item")
	}

	// Move Alpha to hidden -> persists layout and applies assessment.
	state, err = eng.MoveItem(MoveRequest{ID: alpha.ID, PID: alpha.PID, Section: "hidden"})
	if err != nil {
		t.Fatalf("move Alpha to hidden failed: %v", err)
	}
	saved := store.Load()
	if saved.Sections["app:com.example.alpha"] != "hidden" {
		t.Fatalf("expected persisted section=hidden, got %+v", saved)
	}

	// Now expand, attempt to move Alpha back to visible before Beta with failing DragItem ->
	// must roll back section to "hidden", restore expansion, and re-apply rollback assessment!
	_, _ = eng.Action("expand")
	agent.dragFn = func(Rect, int, Point) bool { return false }
	_, err = eng.MoveItem(MoveRequest{ID: alpha.ID, PID: alpha.PID, Section: "visible", Before: beta.ID, BeforePID: beta.PID})
	if err == nil {
		t.Fatalf("expected error when DragItem fails")
	}
	if eng.layout.Sections["app:com.example.alpha"] != "hidden" {
		t.Fatalf("expected transactional rollback to restore hidden section, got %q", eng.layout.Sections["app:com.example.alpha"])
	}
	if !eng.expanded {
		t.Fatalf("expected expanded state preserved after rollback")
	}
	if agent.dragCalls != 1 {
		t.Fatalf("expected exactly 1 drag attempt after 2 stable frames, got %d", agent.dragCalls)
	}
}

// --- 5. Capture scheduler: timeout invalidates late callback & coalesces forced refresh ---

func TestCaptureGenerationTimeoutAndRefreshCoalescing(t *testing.T) {
	gate := make(chan struct{})
	var calls atomic.Int32
	var published atomic.Int32

	ws := &fakeWindowServer{
		snap: WindowServerSnapshot{
			PrimaryScreenMaxY: 900,
			Screens:           []Rect{{X: 0, Y: 0, Width: 1440, Height: 900}},
			OwnPID:            500,
			HasControl:        true,
			StatusWindowLevel: 25,
			Windows: []RawWindow{
				{ID: 55, PID: 200, Layer: 25, HasRawName: true, RawName: "SlowApp", OwnerName: "SlowApp", BundleID: "com.example.slow", Bounds: Rect{X: 1000, Y: 0, Width: 24, Height: 24}},
			},
		},
		captureFn: func(uint32, int) (string, error) {
			if calls.Add(1) == 1 {
				<-gate
				return "data:image/png;base64,STALE", nil
			}
			return "data:image/png;base64,FRESH", nil
		},
	}
	drv := &fakeDriver{
		ws: ws,
		caps: Capabilities{
			Supported:       true,
			ScreenRecording: true,
			ControlActive:   true,
			OwnPID:          500,
		},
	}
	s := testDefaultSettings()
	s.CaptureTimeoutSeconds = 0.06
	eng := NewEngine(
		s,
		filepath.Join(t.TempDir(), "menu-bar.json"),
		drv,
		&fakeLayoutStore{},
		newFakeHotkeys(),
		WithImageCallback(func(ImageUpdate) { published.Add(1) }),
	)

	// First forced refresh starts capture batch #1 and queues batch #2 while #1 is in flight.
	_, _ = eng.Action("refresh")
	_, _ = eng.Action("refresh")

	// Wait for batch #1 to time out and automatically launch coalesced batch #2.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if published.Load() >= 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	// Release stale worker #1 AFTER timeout -> must be ignored!
	close(gate)
	time.Sleep(25 * time.Millisecond)

	if published.Load() != 1 {
		t.Fatalf("expected exactly 1 fresh image publish (stale ignored), got %d", published.Load())
	}
	eng.mu.Lock()
	got := eng.images[ItemIdentity{ID: 55, PID: 200}]
	eng.mu.Unlock()
	if got != "data:image/png;base64,FRESH" {
		t.Fatalf("expected FRESH image preserved against stale overwrite, got %q", got)
	}
	drv.mu.Lock()
	panelUpdates := append([]ImageUpdate(nil), drv.panelImageUpdates...)
	drv.mu.Unlock()
	if len(panelUpdates) != 1 || panelUpdates[0].Image != "data:image/png;base64,FRESH" {
		t.Fatalf("expected native panel image cache updated only once with FRESH image, got %+v", panelUpdates)
	}
}

// --- 6. Settings save rollback on hotkey collision ---

func TestSaveSettingsRollsBackDriverAndHotkeysOnFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "menu-bar.json")
	drv := &fakeDriver{
		ws:   &fakeWindowServer{},
		caps: Capabilities{Supported: true},
	}
	hk := newFakeHotkeys()

	initial := testDefaultSettings()
	initial.ToggleHotkey = "CommandOrControl+Shift+M"
	eng := NewEngine(initial, path, drv, &fakeLayoutStore{}, hk)
	eng.Start(initial)

	if !hk.bound[initial.ToggleHotkey] {
		t.Fatalf("expected initial hotkey registered on Start")
	}

	// Next settings collide on PanelHotkey -> must roll back BOTH driver AND initial ToggleHotkey!
	next := initial
	next.ToggleHotkey = "CommandOrControl+Shift+T"
	next.PanelHotkey = "CommandOrControl+Shift+P"
	hk.failKey = next.PanelHotkey

	err := eng.SaveSettings(next)
	if err == nil || !strings.Contains(err.Error(), next.PanelHotkey) {
		t.Fatalf("expected hotkey registration error, got %v", err)
	}
	if !hk.bound[initial.ToggleHotkey] {
		t.Fatalf("expected initial ToggleHotkey restored after rollback")
	}
	if hk.bound[next.ToggleHotkey] {
		t.Fatalf("expected partially registered next ToggleHotkey unregistered on rollback")
	}
	if len(drv.applyCalls) < 3 || drv.applyCalls[len(drv.applyCalls)-1].ToggleHotkey != initial.ToggleHotkey {
		t.Fatalf("expected driver rolled back to initial settings, applyCalls=%d", len(drv.applyCalls))
	}
}

// --- 7. Regression tests for Codex Review Round 1 P1 findings ---

func TestStopDoesNotDeadlockDuringConcurrentNativeScan(t *testing.T) {
	// Simulates main thread calling Engine.Stop() (e.g., OnBeforeQuit) while a background IPC
	// goroutine is inside ScanWindows() waiting on the main thread (MBMain).
	enteredScan := make(chan struct{})
	releaseMain := make(chan struct{})
	ws := &fakeWindowServer{
		snap: WindowServerSnapshot{
			Screens:           []Rect{{X: 0, Y: 0, Width: 1440, Height: 900}},
			PrimaryScreenMaxY: 900,
			OwnPID:            500,
			HasControl:        true,
			StatusWindowLevel: 25,
		},
		scanHook: func() {
			select {
			case <-enteredScan:
			default:
				close(enteredScan)
			}
			<-releaseMain
		},
	}
	drv := &fakeDriver{
		ws:   ws,
		caps: Capabilities{Supported: true, ControlActive: true, OwnPID: 500},
	}
	eng := NewEngine(testDefaultSettings(), filepath.Join(t.TempDir(), "mb.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())

	actionDone := make(chan struct{})
	go func() {
		defer close(actionDone)
		_, _ = eng.Action("state")
	}()

	<-enteredScan

	stopDone := make(chan struct{})
	go func() {
		defer close(stopDone)
		eng.Stop()
	}()

	select {
	case <-stopDone:
	case <-time.After(500 * time.Millisecond):
		close(releaseMain)
		t.Fatal("Engine.Stop deadlocked while Action(state) was executing native ScanWindows")
	}
	close(releaseMain)
	<-actionDone
}

func TestAgentScanFailureDoesNotInstallIncompleteAssessment(t *testing.T) {
	agent := &fakeAgent{
		scanErr: ErrItemListUnavailable,
	}
	drv := &fakeDriver{
		agent: agent,
		caps:  Capabilities{Supported: true, AgentLayout: true, ControlActive: true, OwnBundleID: "com.rockshin.ops"},
	}
	store := &fakeLayoutStore{data: LayoutData{Sections: map[string]string{"app:com.example.chat": "hidden"}}}
	eng := NewEngine(testDefaultSettings(), filepath.Join(t.TempDir(), "mb.json"), drv, store, newFakeHotkeys())

	msg, _ := eng.syncAgentAssessment(true, true)
	if msg == "" {
		t.Fatal("expected explicit error when ScanSlots fails")
	}
	agent.mu.Lock()
	submitted := len(agent.assessments)
	cleared := agent.clearCount
	agent.mu.Unlock()
	if submitted != 0 || cleared != 0 {
		t.Fatalf("failed ScanSlots must NOT submit or clear assessment, submitted=%d cleared=%d", submitted, cleared)
	}
}

func TestDisableMenuBarRestoresOwnStatusItems(t *testing.T) {
	agent := &fakeAgent{
		snap: AgentSnapshot{
			OwnPID:      500,
			OwnBundleID: "com.rockshin.ops",
			OwnItems: []OwnStatusItem{
				{AutosaveName: "RockshinOps.Metrics", ToolTip: "Metrics", Visible: true},
				{AutosaveName: "RockshinOps.Battery", ToolTip: "Battery", Visible: true},
			},
			RunningApps: []RunningApp{
				{PID: 500, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
			},
		},
	}
	drv := &fakeDriver{
		agent: agent,
		caps:  Capabilities{Supported: true, AgentLayout: true, ControlActive: true, OwnPID: 500, OwnBundleID: "com.rockshin.ops"},
	}
	store := &fakeLayoutStore{data: LayoutData{Sections: map[string]string{"own:RockshinOps.Metrics": "hidden"}}}
	settings := testDefaultSettings()
	eng := NewEngine(settings, filepath.Join(t.TempDir(), "mb.json"), drv, store, newFakeHotkeys())

	// Enable sync hides RockshinOps.Metrics
	eng.RefreshOwnItems()
	if agent.ownVis["RockshinOps.Metrics"] {
		t.Fatal("expected RockshinOps.Metrics hidden while menu bar management enabled")
	}

	// Disabling menu-bar management must restore own items while preserving saved layout!
	disabled := settings
	disabled.Enabled = false
	if err := eng.SaveSettings(disabled); err != nil {
		t.Fatalf("SaveSettings(disabled) failed: %v", err)
	}
	agent.mu.Lock()
	restored := agent.restoreOwnCalls
	metricsVis := agent.ownVis["RockshinOps.Metrics"]
	cleared := agent.clearCount
	agent.mu.Unlock()
	if restored == 0 || !metricsVis {
		t.Fatalf("expected own items restored when disabling management: calls=%d metricsVis=%v", restored, metricsVis)
	}
	if cleared == 0 {
		t.Fatal("expected ClearAssessment invoked when disabling management")
	}
	if store.Load().Sections["own:RockshinOps.Metrics"] != "hidden" {
		t.Fatal("expected saved layout section preserved on disk")
	}
}

func TestStartUsesAsyncAssessmentAndIgnoresStaleResult(t *testing.T) {
	agent := &fakeAgent{
		snap: AgentSnapshot{
			OwnPID:      500,
			OwnBundleID: "com.rockshin.ops",
			RunningApps: []RunningApp{
				{PID: 500, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 201, BundleID: "com.example.chat", LocalizedName: "Chat"},
			},
		},
	}
	drv := &fakeDriver{
		agent: agent,
		caps:  Capabilities{Supported: true, AgentLayout: true, OwnPID: 500, OwnBundleID: "com.rockshin.ops"},
	}
	store := &fakeLayoutStore{data: LayoutData{Sections: map[string]string{"app:com.example.chat": "hidden"}}}
	settings := testDefaultSettings()
	path := filepath.Join(t.TempDir(), "mb.json")
	if err := Save(path, settings); err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(settings, path, drv, store, newFakeHotkeys())
	eng.Start(settings)

	agent.mu.Lock()
	if len(agent.assessWaits) != 1 || agent.assessWaits[0] {
		t.Fatalf("expected Start() to invoke ApplyAssessment asynchronously (wait=false), got waits=%v", agent.assessWaits)
	}
	firstGen := agent.assessGens[0]
	agent.mu.Unlock()

	// Expanding supersedes firstGen; a late failure from firstGen must NOT poison assertionError!
	_, _ = eng.Action("expand")
	eng.HandleAssessmentResult(firstGen, false)

	eng.mu.Lock()
	errText := eng.assertionError
	eng.mu.Unlock()
	if errText != "" {
		t.Fatalf("stale generation failure overwrote assertionError: %q", errText)
	}
}

type hookHotkeys struct {
	fakeHotkeys
	onRegister   func(key string) error
	onUnregister func(key string)
}

func (h *hookHotkeys) Register(key string, cb func()) error {
	if h.onRegister != nil {
		if err := h.onRegister(key); err != nil {
			return err
		}
	}
	return h.fakeHotkeys.Register(key, cb)
}

func (h *hookHotkeys) Unregister(key string) {
	if h.onUnregister != nil {
		h.onUnregister(key)
	}
	h.fakeHotkeys.Unregister(key)
}

type hookLayoutStore struct {
	fakeLayoutStore
	onSave func(LayoutData)
}

func (s *hookLayoutStore) Save(data LayoutData) {
	if s.onSave != nil {
		s.onSave(data)
	}
	s.fakeLayoutStore.Save(data)
}

func testWindowServerSnapshot() WindowServerSnapshot {
	return WindowServerSnapshot{
		OwnPID:            500,
		ToggleWindowID:    901,
		DividerWindowID:   902,
		AlwaysWindowID:    903,
		HasControl:        true,
		HasAlways:         true,
		StatusWindowLevel: 25,
		PrimaryScreenMaxY: 900,
		Screens:           []Rect{{X: 0, Y: 0, Width: 1440, Height: 900}},
		Windows: []RawWindow{
			{ID: 903, PID: 500, Layer: 25, OwnerName: "RockshinOps", BundleID: "com.rockshin.ops", Bounds: Rect{X: 700, Y: 0, Width: 12, Height: 24}},
			{ID: 100, PID: 10, Layer: 25, OwnerName: "HiddenApp", BundleID: "com.example.hidden", HasRawName: true, RawName: "HiddenApp", Bounds: Rect{X: 800, Y: 0, Width: 24, Height: 24}},
			{ID: 902, PID: 500, Layer: 25, OwnerName: "RockshinOps", BundleID: "com.rockshin.ops", Bounds: Rect{X: 900, Y: 0, Width: 12, Height: 24}},
			{ID: 901, PID: 500, Layer: 25, OwnerName: "RockshinOps", BundleID: "com.rockshin.ops", Bounds: Rect{X: 950, Y: 0, Width: 24, Height: 24}},
			{ID: 200, PID: 20, Layer: 25, OwnerName: "VisibleApp", BundleID: "com.example.visible", HasRawName: true, RawName: "VisibleApp", Bounds: Rect{X: 1100, Y: 0, Width: 24, Height: 24}},
		},
	}
}

func TestMenubarHotkeysNeverCalledWhileHoldingEngineLock(t *testing.T) {
	ws := &fakeWindowServer{snap: testWindowServerSnapshot()}
	drv := &fakeDriver{
		ws:   ws,
		caps: Capabilities{Supported: true, Accessibility: true, ScreenRecording: true},
	}
	defaults := testDefaultSettings()
	defaults.ToggleHotkey = "Ctrl+Shift+M"
	path := filepath.Join(t.TempDir(), "mb.json")
	if err := Save(path, defaults); err != nil {
		t.Fatal(err)
	}

	var eng *Engine
	hk := &hookHotkeys{fakeHotkeys: *newFakeHotkeys()}
	hk.onRegister = func(key string) error {
		// Acquiring eng.mu synchronously inside hotkey registration detects any lock inversion immediately.
		eng.mu.Lock()
		_ = eng.settings
		eng.mu.Unlock()
		return nil
	}
	hk.onUnregister = func(key string) {
		eng.mu.Lock()
		_ = eng.settings
		eng.mu.Unlock()
	}

	eng = NewEngine(defaults, path, drv, &fakeLayoutStore{}, hk)
	eng.Start(defaults)

	next := defaults
	next.ToggleHotkey = "Ctrl+Shift+K"
	if err := eng.SaveSettings(next); err != nil {
		t.Fatalf("SaveSettings failed: %v", err)
	}

	// Trigger rollback path (unwritable directory at settingsPath) and confirm rollback re-register is also lock-free.
	dirPath := filepath.Join(t.TempDir(), "as-dir")
	if err := os.MkdirAll(dirPath, 0o755); err != nil {
		t.Fatal(err)
	}
	eng.settingsPath = dirPath
	bad := next
	bad.ToggleHotkey = "Ctrl+Shift+Z"
	if err := eng.SaveSettings(bad); err == nil {
		t.Fatal("expected SaveSettings to fail when settingsPath is a directory")
	}
	if _, ok := hk.bound["Ctrl+Shift+K"]; !ok {
		t.Fatalf("expected old shortcut Ctrl+Shift+K restored after rollback, bound=%v", hk.bound)
	}
}

func TestMenubarSaveSettingsTransactionalIsolationAndRollback(t *testing.T) {
	ws := &fakeWindowServer{snap: testWindowServerSnapshot()}
	drv := &fakeDriver{
		ws:   ws,
		caps: Capabilities{Supported: true, Accessibility: true, ScreenRecording: true},
	}
	defaults := testDefaultSettings()
	path := filepath.Join(t.TempDir(), "mb.json")
	if err := Save(path, defaults); err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(defaults, path, drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.Start(defaults)

	// 1. ApplyUI failure must NOT publish pending settings to e.settings.
	drv.mu.Lock()
	drv.applyErr = errors.New("apply ui failed")
	drv.mu.Unlock()
	next := defaults
	next.UsePanel = !defaults.UsePanel
	if err := eng.SaveSettings(next); err == nil {
		t.Fatal("expected SaveSettings error on ApplyUI failure")
	}
	eng.mu.Lock()
	gotUsePanel := eng.settings.UsePanel
	pending := eng.pendingSettings
	eng.mu.Unlock()
	if gotUsePanel != defaults.UsePanel || pending != nil {
		t.Fatalf("ApplyUI failure leaked uncommitted settings: usePanel=%v pending=%v", gotUsePanel, pending)
	}

	// 2. Concurrent SaveSettings calls must serialize cleanly via writeMu.
	drv.mu.Lock()
	drv.applyErr = nil
	enteredA := make(chan struct{})
	releaseA := make(chan struct{})
	var calls int
	drv.applyHook = func(s Settings) error {
		calls++
		if calls == 1 {
			close(enteredA)
			<-releaseA
		}
		return nil
	}
	drv.mu.Unlock()

	sA := defaults
	sA.RehideDelay = 12
	sB := defaults
	sB.RehideDelay = 24
	doneA := make(chan error, 1)
	doneB := make(chan error, 1)
	go func() { doneA <- eng.SaveSettings(sA) }()
	<-enteredA
	go func() { doneB <- eng.SaveSettings(sB) }()

	// While A is mid-ApplyUI, e.settings must still be defaults (uncommitted A is only in pendingSettings).
	eng.mu.Lock()
	midDelay := eng.settings.RehideDelay
	eng.mu.Unlock()
	if midDelay != defaults.RehideDelay {
		t.Fatalf("uncommitted settings leaked before commit: got %v, want %v", midDelay, defaults.RehideDelay)
	}

	close(releaseA)
	if err := <-doneA; err != nil {
		t.Fatalf("save A failed: %v", err)
	}
	if err := <-doneB; err != nil {
		t.Fatalf("save B failed: %v", err)
	}
	eng.mu.Lock()
	finalDelay := eng.settings.RehideDelay
	eng.mu.Unlock()
	if finalDelay != 24 {
		t.Fatalf("expected serialized final settings from B (24), got %v", finalDelay)
	}
}

func TestMenubarOwnVisibilityGenerationBlocksStaleHideAfterDisable(t *testing.T) {
	enteredScan := make(chan struct{})
	releaseScan := make(chan struct{})
	var scanCalls atomic.Int32
	agent := &fakeAgent{
		snap: AgentSnapshot{
			OwnPID:      500,
			OwnBundleID: "com.rockshin.ops",
			OwnItems: []OwnStatusItem{
				{AutosaveName: "RockshinOps.Metrics", ToolTip: "Metrics", Visible: true},
			},
			RunningApps: []RunningApp{
				{PID: 500, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
			},
		},
	}
	agent.ownNamesHook = func() {
		if scanCalls.Add(1) == 1 {
			close(enteredScan)
			<-releaseScan
		}
	}
	drv := &fakeDriver{
		agent: agent,
		caps:  Capabilities{Supported: true, AgentLayout: true, ControlActive: true, OwnPID: 500, OwnBundleID: "com.rockshin.ops"},
	}
	store := &fakeLayoutStore{data: LayoutData{Sections: map[string]string{"own:RockshinOps.Metrics": "hidden"}}}
	settings := testDefaultSettings()
	eng := NewEngine(settings, filepath.Join(t.TempDir(), "mb.json"), drv, store, newFakeHotkeys())

	refreshDone := make(chan struct{})
	go func() {
		eng.RefreshOwnItems()
		close(refreshDone)
	}()
	<-enteredScan

	// Disable menu bar while RefreshOwnItems is blocked in ScanSlots.
	disabled := settings
	disabled.Enabled = false
	if err := eng.SaveSettings(disabled); err != nil {
		t.Fatalf("SaveSettings(disabled) failed: %v", err)
	}
	close(releaseScan)
	<-refreshDone

	agent.mu.Lock()
	syncCount := len(agent.ownGens)
	restoreCount := len(agent.restoreOwnGens)
	agent.mu.Unlock()
	if restoreCount == 0 {
		t.Fatal("expected RestoreOwnItems called on disable")
	}
	if syncCount != 0 {
		t.Fatalf("stale RefreshOwnItems must NOT call SyncOwnItems after management is disabled, calls=%d", syncCount)
	}
}

func TestMenubarMoveAtomicOccupancyBlocksConcurrentMove(t *testing.T) {
	// 1. WindowServer path: moving flag acquired before ScanWindows.
	enteredWS := make(chan struct{})
	releaseWS := make(chan struct{})
	var wsCalls atomic.Int32
	ws := &fakeWindowServer{
		snap: testWindowServerSnapshot(),
		moveFn: func(WindowMovePlan) bool { return false },
	}
	ws.scanHook = func() {
		if wsCalls.Add(1) == 1 {
			close(enteredWS)
			<-releaseWS
		}
	}
	drvWS := &fakeDriver{
		ws:   ws,
		caps: Capabilities{Supported: true, Accessibility: true, ControlActive: true},
	}
	engWS := NewEngine(testDefaultSettings(), filepath.Join(t.TempDir(), "ws.json"), drvWS, &fakeLayoutStore{}, newFakeHotkeys(),
		WithTimings(50*time.Millisecond, 5*time.Millisecond, 50*time.Millisecond, 5*time.Millisecond))

	doneWS := make(chan struct{})
	go func() {
		_, _ = engWS.MoveItem(MoveRequest{ID: 100, PID: 10, Section: "hidden"})
		close(doneWS)
	}()
	<-enteredWS
	// Second concurrent move must be rejected immediately without entering ScanWindows.
	if _, err := engWS.MoveItem(MoveRequest{ID: 100, PID: 10, Section: "hidden"}); err == nil {
		t.Fatal("expected concurrent WindowServer MoveItem to be rejected as busy")
	}
	close(releaseWS)
	<-doneWS

	// 2. Agent path: moving flag acquired before ScanSlots and held across layoutStore.Save.
	enteredSave := make(chan struct{})
	releaseSave := make(chan struct{})
	agent := &fakeAgent{
		snap: AgentSnapshot{
			OwnPID:      500,
			OwnBundleID: "com.rockshin.ops",
			Slots: []RawAgentSlot{
				{PID: 201, Bundle: "com.example.chat", Owner: "Chat", Title: "Chat", Rect: Rect{X: 1100, Y: 0, Width: 24, Height: 24}},
			},
			RunningApps: []RunningApp{
				{PID: 500, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 201, BundleID: "com.example.chat", LocalizedName: "Chat"},
			},
		},
	}
	drvA := &fakeDriver{
		agent: agent,
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 500, OwnBundleID: "com.rockshin.ops"},
	}
	var busyDuringSave bool
	storeA := &hookLayoutStore{}
	storeA.onSave = func(LayoutData) {
		close(enteredSave)
		<-releaseSave
	}
	engA := NewEngine(testDefaultSettings(), filepath.Join(t.TempDir(), "ag.json"), drvA, storeA, newFakeHotkeys(),
		WithTimings(50*time.Millisecond, 5*time.Millisecond, 50*time.Millisecond, 5*time.Millisecond))
	st, _ := engA.Action("state")
	var chatItem Item
	for _, it := range st.Items {
		if it.Name == "Chat" {
			chatItem = it
		}
	}
	if chatItem.ID == 0 {
		t.Fatalf("expected Chat item in agent state, got %+v", st.Items)
	}
	doneA := make(chan error, 1)
	go func() {
		_, err := engA.MoveItem(MoveRequest{ID: chatItem.ID, PID: chatItem.PID, Section: "hidden"})
		doneA <- err
	}()
	select {
	case <-enteredSave:
		engA.mu.Lock()
		busyDuringSave = engA.moving
		engA.mu.Unlock()
		if !busyDuringSave {
			t.Fatal("expected engA.moving to remain true until layoutStore.Save completes")
		}
		close(releaseSave)
		if err := <-doneA; err != nil {
			t.Fatalf("MoveItem returned error: %v", err)
		}
	case err := <-doneA:
		t.Fatalf("MoveItem exited before layoutStore.Save: err=%v", err)
	}
}

func TestMenubarMoveOwnItemFailsExplicitlyWhenScanSlotsFails(t *testing.T) {
	agent := &fakeAgent{
		snap: AgentSnapshot{
			OwnPID:      500,
			OwnBundleID: "com.rockshin.ops",
			OwnItems: []OwnStatusItem{
				{AutosaveName: "RockshinOps.Metrics", ToolTip: "Metrics", Visible: true, Frame: Rect{X: 1180, Y: 0, Width: 24, Height: 24}},
			},
			RunningApps: []RunningApp{
				{PID: 500, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
			},
		},
	}
	drv := &fakeDriver{
		agent: agent,
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 500, OwnBundleID: "com.rockshin.ops"},
	}
	saveCount := 0
	store := &hookLayoutStore{onSave: func(LayoutData) { saveCount++ }}
	eng := NewEngine(testDefaultSettings(), filepath.Join(t.TempDir(), "own.json"), drv, store, newFakeHotkeys())

	st, _ := eng.Action("state")
	var ownItem Item
	for _, it := range st.Items {
		if it.Own && !it.Toggle {
			ownItem = it
		}
	}
	if ownItem.ID == 0 {
		t.Fatalf("expected own status item, got %+v", st.Items)
	}

	// Succeed on initial Move scan, fail on the subsequent refreshOwnItems ScanSlots call!
	calls := 0
	agent.scanHook = func() {
		calls++
		if calls == 2 {
			agent.mu.Lock()
			agent.scanErr = errors.New("agent unavailable")
			agent.mu.Unlock()
		}
	}
	_, err := eng.MoveItem(MoveRequest{ID: ownItem.ID, PID: ownItem.PID, Section: "hidden"})
	if err == nil {
		t.Fatal("expected MoveItem of own item to return error when refreshOwnItems ScanSlots fails")
	}
	if saveCount != 0 {
		t.Fatalf("expected layout NOT saved when own-item refresh fails, saveCount=%d", saveCount)
	}
	eng.mu.Lock()
	sec := eng.layout.Sections["own:RockshinOps.Metrics"]
	eng.mu.Unlock()
	if sec != "" {
		t.Fatalf("expected layout rolled back on own-item move failure, got section=%q", sec)
	}
}

func TestMenubarShowAgentItemInitialAssessmentFailureRestoresExpandedUI(t *testing.T) {
	agent := &fakeAgent{
		snap: AgentSnapshot{
			OwnPID:      500,
			OwnBundleID: "com.rockshin.ops",
			Slots: []RawAgentSlot{
				{PID: 201, Bundle: "com.example.chat", Owner: "Chat", Title: "Chat", Rect: Rect{X: 1100, Y: 0, Width: 24, Height: 24}},
				{PID: 202, Bundle: "com.example.other", Owner: "Other", Title: "Other", Rect: Rect{X: 1060, Y: 0, Width: 24, Height: 24}},
			},
			RunningApps: []RunningApp{
				{PID: 500, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 201, BundleID: "com.example.chat", LocalizedName: "Chat"},
				{PID: 202, BundleID: "com.example.other", LocalizedName: "Other"},
			},
		},
	}
	drv := &fakeDriver{
		agent: agent,
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 500, OwnBundleID: "com.rockshin.ops"},
	}
	store := &fakeLayoutStore{data: LayoutData{Sections: map[string]string{
		"app:com.example.chat":  "hidden",
		"app:com.example.other": "hidden",
	}}}
	settings := testDefaultSettings()
	settings.HideAppMenus = true
	eng := NewEngine(settings, filepath.Join(t.TempDir(), "reveal.json"), drv, store, newFakeHotkeys())

	st, _ := eng.Action("expand")
	var chatItem Item
	for _, it := range st.Items {
		if it.Name == "Chat" {
			chatItem = it
		}
	}
	if chatItem.ID == 0 {
		t.Fatalf("expected Chat item, got %+v", st.Items)
	}
	drv.mu.Lock()
	rehideBefore := drv.rehideArmed
	drv.mu.Unlock()

	// Make initial reveal assessment fail!
	agent.mu.Lock()
	agent.assessErrFn = func(AssessmentPlan) error { return errors.New("assessment rejected") }
	agent.mu.Unlock()

	if errText := eng.showAgentItem(chatItem.ID, chatItem.PID, false); errText == "" {
		t.Fatal("expected showAgentItem to fail when initial assessment fails")
	}
	eng.mu.Lock()
	expanded := eng.expanded
	menusHidden := eng.menusHidden
	eng.mu.Unlock()
	drv.mu.Lock()
	drvMenus := drv.menusHidden
	rehideAfter := drv.rehideArmed
	drv.mu.Unlock()
	if !expanded || !menusHidden || !drvMenus || rehideAfter <= rehideBefore {
		t.Fatalf("expected expanded UI, menusHidden, and rehide timer restored on initial reveal failure: expanded=%v menus=%v drvMenus=%v rehide=%d->%d",
			expanded, menusHidden, drvMenus, rehideBefore, rehideAfter)
	}
}

func TestMenubarScreenChangeCollapsesOnlyIdleExpandedBar(t *testing.T) {
	ws := &fakeWindowServer{snap: testWindowServerSnapshot()}
	drv := &fakeDriver{
		ws:   ws,
		caps: Capabilities{Supported: true, ScreenRecording: true, ControlActive: true},
	}
	eng := NewEngine(testDefaultSettings(), filepath.Join(t.TempDir(), "screen.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	var collapses atomic.Int32
	drv.onDriverCall = func(method string) {
		if method == "CollapseUI" {
			collapses.Add(1)
		}
	}
	expanded := func() bool {
		eng.mu.Lock()
		defer eng.mu.Unlock()
		return eng.expanded
	}

	eng.HandleUIEvent(UIEvent{Kind: "screen-changed"})
	if collapses.Load() != 0 {
		t.Fatal("a Space or theme change re-collapsed an already collapsed bar")
	}

	eng.HandleUIEvent(UIEvent{Kind: "expand-toggle"})
	eng.mu.Lock()
	eng.activating = true
	eng.mu.Unlock()
	eng.HandleUIEvent(UIEvent{Kind: "screen-changed"})
	if collapses.Load() != 0 || !expanded() {
		t.Fatal("a Space change interrupted an item reveal in progress")
	}

	eng.mu.Lock()
	eng.activating = false
	eng.mu.Unlock()
	eng.HandleUIEvent(UIEvent{Kind: "screen-changed"})
	if collapses.Load() != 1 || expanded() {
		t.Fatalf("a Space change left the bar expanded: collapses=%d", collapses.Load())
	}
}

func TestMenubarExpandToggleUIEventBypassesUsePanel(t *testing.T) {
	ws := &fakeWindowServer{snap: testWindowServerSnapshot()}
	drv := &fakeDriver{
		ws:   ws,
		caps: Capabilities{Supported: true, ScreenRecording: true, ControlActive: true},
	}
	settings := testDefaultSettings()
	settings.UsePanel = true
	eng := NewEngine(settings, filepath.Join(t.TempDir(), "toggle.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())

	eng.HandleUIEvent(UIEvent{Kind: "expand-toggle"})
	eng.mu.Lock()
	expanded := eng.expanded
	eng.mu.Unlock()
	drv.mu.Lock()
	panelVis := drv.panelVisible
	drv.mu.Unlock()
	if !expanded || panelVis {
		t.Fatalf("expected expand-toggle to expand bar directly even with UsePanel=true, got expanded=%v panelVisible=%v", expanded, panelVis)
	}

	eng.HandleUIEvent(UIEvent{Kind: "expand-toggle"})
	eng.mu.Lock()
	expanded = eng.expanded
	eng.mu.Unlock()
	if expanded {
		t.Fatal("expected second expand-toggle to collapse bar")
	}
}

func TestMenubarWindowServerPrunesDepartedCachesAndPreservesLastPanelItemsOnScanFailure(t *testing.T) {
	ws := &fakeWindowServer{
		snap: testWindowServerSnapshot(),
		captureFn: func(wid uint32, pid int) (string, error) {
			return fmt.Sprintf("data:image/png;base64,img-%d-%d", wid, pid), nil
		},
	}
	drv := &fakeDriver{
		ws:   ws,
		caps: Capabilities{Supported: true, ScreenRecording: true, ControlActive: true},
	}
	eng := NewEngine(testDefaultSettings(), filepath.Join(t.TempDir(), "cache.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())

	// Show panel -> populates lastItems and triggers capture for hidden items.
	eng.HandleUIEvent(UIEvent{Kind: "panel"})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		drv.mu.Lock()
		n := len(drv.panelImageUpdates)
		drv.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	drv.mu.Lock()
	if len(drv.panelImageVersions) == 0 || drv.panelImageVersions[0] == 0 {
		t.Fatalf("expected monotonic imageVersion > 0 on UpdatePanelButtonImage, got %v", drv.panelImageVersions)
	}
	drv.mu.Unlock()

	// Failed WindowServer scan must preserve cached images AND preserve lastItems in ReconcilePanel with error banner!
	ws.mu.Lock()
	ws.scanErr = errors.New("windowserver busy")
	ws.mu.Unlock()
	stFail, err := eng.Action("refresh")
	if err != nil || stFail.Error == "" {
		t.Fatalf("expected State.Error populated on failed WindowServer scan, err=%v stateErr=%q", err, stFail.Error)
	}
	drv.mu.Lock()
	prunedOnFail := len(drv.prunedIdentities)
	recCalls := append([]panelReconcileCall(nil), drv.reconcileCalls...)
	drv.mu.Unlock()
	if prunedOnFail != 0 {
		t.Fatalf("failed scan must NOT prune cached images, pruned=%d", prunedOnFail)
	}
	if len(recCalls) == 0 {
		t.Fatal("expected ReconcilePanel invoked while panel is visible")
	}
	lastRec := recCalls[len(recCalls)-1]
	if len(lastRec.items) == 0 || lastRec.notice == "" {
		t.Fatalf("expected failed scan to preserve lastItems and show notice, items=%d notice=%q", len(lastRec.items), lastRec.notice)
	}

	// Next successful scan removes item 100 -> must prune {ID: 100, PID: 10} from Go and native caches!
	ws.mu.Lock()
	ws.scanErr = nil
	var remaining []RawWindow
	for _, w := range ws.snap.Windows {
		if w.ID != 100 {
			remaining = append(remaining, w)
		}
	}
	ws.snap.Windows = remaining
	ws.mu.Unlock()

	if _, err := eng.Action("state"); err != nil {
		t.Fatalf("successful recovery scan failed: %v", err)
	}
	drv.mu.Lock()
	pruned := append([]ItemIdentity(nil), drv.prunedIdentities...)
	drv.mu.Unlock()
	foundPruned := false
	for _, id := range pruned {
		if id.ID == 100 && id.PID == 10 {
			foundPruned = true
		}
	}
	if !foundPruned {
		t.Fatalf("expected departed WindowServer item {100, 10} pruned from native cache, pruned=%+v", pruned)
	}
	eng.mu.Lock()
	_, stillCached := eng.images[ItemIdentity{ID: 100, PID: 10}]
	eng.mu.Unlock()
	if stillCached {
		t.Fatal("expected departed WindowServer item {100, 10} evicted from Go image cache")
	}
}

func TestMenuBarUnifiedUIGenerationRejectsStaleExpandAfterDisable(t *testing.T) {
	agent := &fakeAgent{
		snap: AgentSnapshot{
			OwnPID:      100,
			OwnBundleID: "com.rockshin.ops",
			Slots: []RawAgentSlot{
				{PID: 42, Bundle: "com.example.chat", Owner: "Chat", Identifier: "chat", Rect: Rect{X: 1100, Y: 0, Width: 24, Height: 24}},
			},
			RunningApps: []RunningApp{
				{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 42, BundleID: "com.example.chat", LocalizedName: "Chat"},
			},
		},
	}
	drv := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	store := &fakeLayoutStore{data: LayoutData{Sections: map[string]string{"app:com.example.chat": "hidden"}}}
	initial := testDefaultSettings()
	initial.HideAppMenus = true
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "uigen.json"), drv, store, newFakeHotkeys())
	eng.Start(initial)

	enteredHide := make(chan struct{})
	releaseHide := make(chan struct{})
	var blockedOnce sync.Once
	drv.mu.Lock()
	drv.setMenusHook = func(hidden bool, _ UIToken) {
		if hidden {
			blockedOnce.Do(func() {
				close(enteredHide)
				<-releaseHide
			})
		}
	}
	drv.mu.Unlock()

	expandDone := make(chan struct{})
	go func() {
		defer close(expandDone)
		_, _ = eng.Action("expand")
	}()

	<-enteredHide

	// Concurrently disable menu bar management while expand() is about to call SetMenusHidden(true, oldGen).
	disabled := initial
	disabled.Enabled = false
	if err := eng.SaveSettings(disabled); err != nil {
		t.Fatalf("SaveSettings(disable) failed: %v", err)
	}
	close(releaseHide)
	<-expandDone

	drv.mu.Lock()
	hiddenAfter := drv.menusHidden
	panelAfter := drv.panelVisible
	controlAfter := drv.caps.ControlActive
	drv.mu.Unlock()
	if hiddenAfter {
		t.Fatal("R3-P1-01: stale expand SetMenusHidden(true, oldGen) hid app menus after disable")
	}
	if panelAfter || controlAfter {
		t.Fatalf("R3-P1-01: expected panel and control inactive after disable, panel=%v control=%v", panelAfter, controlAfter)
	}
}

func TestMenuBarAgentPreScanFilterGenAndSupersededRevealRollback(t *testing.T) {
	// Part A: A scan started BEFORE a newer collapse/disable must NEVER commit a stale allowlist.
	agent := &fakeAgent{
		snap: AgentSnapshot{
			OwnPID:      100,
			OwnBundleID: "com.rockshin.ops",
			Slots: []RawAgentSlot{
				{PID: 51, Bundle: "com.example.hidden", Owner: "Hidden", Identifier: "h1", Rect: Rect{X: 1100, Y: 0, Width: 24, Height: 24}},
				{PID: 52, Bundle: "com.example.hidden2", Owner: "Hidden2", Identifier: "h2", Rect: Rect{X: 1060, Y: 0, Width: 24, Height: 24}},
			},
			OwnItems: []OwnStatusItem{
				{AutosaveName: "RockshinOps.Metrics", Visible: true},
			},
			RunningApps: []RunningApp{
				{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 51, BundleID: "com.example.hidden", LocalizedName: "Hidden"},
				{PID: 52, BundleID: "com.example.hidden2", LocalizedName: "Hidden2"},
			},
		},
	}
	drv := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	store := &fakeLayoutStore{data: LayoutData{Sections: map[string]string{
		"app:com.example.hidden":  "hidden",
		"app:com.example.hidden2": "hidden",
	}}}
	initial := testDefaultSettings()
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "prescan.json"), drv, store, newFakeHotkeys())
	eng.Start(initial)

	// Reset recorded assessments after startup.
	agent.mu.Lock()
	agent.assessments = nil
	agent.assessGens = nil
	agent.clearCount = 0
	agent.mu.Unlock()

	scanEntered := make(chan struct{})
	releaseScan := make(chan struct{})
	var blockOnce sync.Once
	agent.mu.Lock()
	agent.scanHook = func() {
		blockOnce.Do(func() {
			close(scanEntered)
			<-releaseScan
		})
	}
	agent.mu.Unlock()

	expandDone := make(chan struct{})
	go func() {
		defer close(expandDone)
		_, _ = eng.Action("expand")
	}()

	<-scanEntered

	// While expand's pre-scan syncAgentAssessment is blocked inside ScanSlots(), disable menu bar management!
	disabled := initial
	disabled.Enabled = false
	if err := eng.SaveSettings(disabled); err != nil {
		t.Fatalf("SaveSettings(disable) failed: %v", err)
	}
	close(releaseScan)
	<-expandDone

	agent.mu.Lock()
	appliedAfterDisable := len(agent.assessments)
	cleared := agent.clearCount
	agent.mu.Unlock()
	if appliedAfterDisable != 0 {
		t.Fatalf("R3-P1-02: stale pre-scan expand applied %d assessment(s) after disable", appliedAfterDisable)
	}
	if cleared == 0 {
		t.Fatal("expected ClearAssessment called on disable")
	}

	// Part B: If showAgentItem's reveal assessment is superseded, it must re-sync assessment to restore filter.
	enabled := initial
	enabled.Enabled = true
	if err := eng.SaveSettings(enabled); err != nil {
		t.Fatalf("SaveSettings(re-enable) failed: %v", err)
	}
	st, err := eng.Action("state")
	if err != nil {
		t.Fatalf("Action(state) failed: %v", err)
	}
	var target Item
	for _, it := range st.Items {
		if it.Owner == "Hidden" {
			target = it
			break
		}
	}
	if target.ID == 0 {
		t.Fatal("expected Hidden item in state")
	}

	var calls atomic.Int32
	agent.mu.Lock()
	agent.assessments = nil
	agent.assessErrFn = func(AssessmentPlan) error {
		if calls.Add(1) == 1 {
			// Simulate concurrent superseding assessment advancing assertionGeneration before returning error!
			eng.mu.Lock()
			eng.assertionGeneration++
			eng.mu.Unlock()
			return errors.New("superseded assessment")
		}
		return nil
	}
	agent.mu.Unlock()

	_, actErr := eng.ActivateItem(target.ID, target.PID)
	if actErr == nil {
		t.Fatal("expected ActivateItem to return error when reveal assessment failed")
	}
	if calls.Load() < 2 {
		t.Fatalf("R3-P1-02: superseded reveal must trigger rollback ApplyAssessment, got %d call(s)", calls.Load())
	}
}

func TestMenuBarSaveSettingsDisableSkipsExternalAXScan(t *testing.T) {
	agent := &fakeAgent{
		snap: AgentSnapshot{
			OwnPID:      100,
			OwnBundleID: "com.rockshin.ops",
			Slots: []RawAgentSlot{
				{PID: 51, Bundle: "com.example.chat", Owner: "Chat", Identifier: "c1", Rect: Rect{X: 1100, Y: 0, Width: 24, Height: 24}},
			},
			OwnItems: []OwnStatusItem{
				{AutosaveName: "RockshinOps.Metrics", Visible: false},
			},
		},
	}
	drv := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	initial := testDefaultSettings()
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "disable-no-scan.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.Start(initial)

	agent.mu.Lock()
	agent.scanCount = 0
	agent.restoreOwnCalls = 0
	agent.clearCount = 0
	agent.mu.Unlock()

	disabled := initial
	disabled.Enabled = false
	if err := eng.SaveSettings(disabled); err != nil {
		t.Fatalf("SaveSettings(disable) failed: %v", err)
	}

	agent.mu.Lock()
	scansOnDisable := agent.scanCount
	restores := agent.restoreOwnCalls
	clears := agent.clearCount
	agent.mu.Unlock()
	if scansOnDisable != 0 {
		t.Fatalf("R3-P2-12: disabling menu bar management must NOT run external AX ScanSlots, got %d scan(s)", scansOnDisable)
	}
	if restores == 0 || clears == 0 {
		t.Fatalf("expected RestoreOwnItems and ClearAssessment on disable, restores=%d clears=%d", restores, clears)
	}
}

func TestMenuBarMoveItemAndActivateItemReturnPerOperationError(t *testing.T) {
	ws := &fakeWindowServer{
		snap:       testWindowServerSnapshot(),
		dividerWID: 902,
		moveFn:     func(WindowMovePlan) bool { return false },
		clickOK:    false,
	}
	drv := &fakeDriver{
		caps: Capabilities{Supported: true, Accessibility: true, ControlActive: true, AlwaysDividerActive: true, OwnPID: 500},
		ws:   ws,
	}
	initial := testDefaultSettings()
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "perop.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.Start(initial)

	// MoveItem failure returns explicit non-nil error and sets State.Error.
	stMove, moveErr := eng.MoveItem(MoveRequest{ID: 9999, PID: 99, Section: "visible"})
	if moveErr == nil || stMove.Error == "" {
		t.Fatalf("R3-P2-04: expected MoveItem to return per-operation error, err=%v state.Error=%q", moveErr, stMove.Error)
	}

	// ActivateItem failure returns explicit non-nil error and sets State.Error.
	stAct, actErr := eng.ActivateItem(9999, 99)
	if actErr == nil || stAct.Error == "" {
		t.Fatalf("R3-P2-04: expected ActivateItem to return per-operation error, err=%v state.Error=%q", actErr, stAct.Error)
	}

	// R3-P2-02: MoveItem while SaveSettings is mid-flight must be rejected cleanly with busy error.
	enteredApply := make(chan struct{})
	releaseApply := make(chan struct{})
	var applyOnce sync.Once
	drv.mu.Lock()
	drv.applyHook = func(Settings) error {
		applyOnce.Do(func() {
			close(enteredApply)
			<-releaseApply
		})
		return nil
	}
	drv.mu.Unlock()

	saveDone := make(chan error, 1)
	go func() {
		next := initial
		next.Divider = "dot"
		saveDone <- eng.SaveSettings(next)
	}()
	<-enteredApply

	_, busyErr := eng.MoveItem(MoveRequest{ID: 100, PID: 10, Section: "visible"})
	close(releaseApply)
	if err := <-saveDone; err != nil {
		t.Fatalf("SaveSettings failed: %v", err)
	}
	if busyErr == nil {
		t.Fatal("R3-P2-02: MoveItem must reject concurrent move while SaveSettings is in-flight")
	}
}

func TestMenuBarLateCaptureDoesNotResurrectEvictedOrReplacedIdentity(t *testing.T) {
	captureEntered := make(chan struct{})
	releaseCapture := make(chan struct{})
	var capOnce sync.Once
	ws := &fakeWindowServer{
		snap:       testWindowServerSnapshot(),
		dividerWID: 902,
		captureFn: func(wid uint32, pid int) (string, error) {
			if wid == 100 && pid == 10 {
				capOnce.Do(func() {
					close(captureEntered)
					<-releaseCapture
				})
				return "data:image/png;base64,LATE", nil
			}
			return "data:image/png;base64,FRESH", nil
		},
	}
	drv := &fakeDriver{
		caps: Capabilities{Supported: true, Accessibility: true, ScreenRecording: true, ControlActive: true, AlwaysDividerActive: true, OwnPID: 500},
		ws:   ws,
	}
	initial := testDefaultSettings()
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "latecap.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.Start(initial)

	// Trigger async capture for {100, 10}.
	if _, err := eng.Action("refresh"); err != nil {
		t.Fatalf("Action(refresh) failed: %v", err)
	}
	<-captureEntered

	// Evict {100, 10} while its capture is still in flight.
	ws.mu.Lock()
	var remaining []RawWindow
	for _, w := range ws.snap.Windows {
		if w.ID != 100 {
			remaining = append(remaining, w)
		}
	}
	ws.snap.Windows = remaining
	ws.mu.Unlock()
	if _, err := eng.Action("state"); err != nil {
		t.Fatalf("Action(state) after eviction failed: %v", err)
	}

	// Release the late capture and wait until in-flight capture clears deterministically.
	close(releaseCapture)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		eng.mu.Lock()
		inFlight := eng.capturing
		eng.mu.Unlock()
		if !inFlight {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}

	eng.mu.Lock()
	_, resurrected := eng.images[ItemIdentity{ID: 100, PID: 10}]
	eng.mu.Unlock()
	if resurrected {
		t.Fatal("R3-P2-08: late capture resurrected evicted item {100, 10} in Go image cache")
	}
	drv.mu.Lock()
	updates := append([]ImageUpdate(nil), drv.panelImageUpdates...)
	pruneVers := append([]uint64(nil), drv.prunedVersions...)
	drv.mu.Unlock()
	for _, u := range updates {
		if u.ID == 100 && u.PID == 10 {
			t.Fatalf("R3-P2-08: late capture pushed UpdatePanelButtonImage for evicted item {100, 10}: %+v", u)
		}
	}
	if len(pruneVers) == 0 || pruneVers[0] == 0 {
		t.Fatalf("R3-P2-08: expected non-zero pruneVersion passed to PruneCachedImages, got %v", pruneVers)
	}
}

func TestMenuBarPanelDismissedEventRearmsRehideWhenExpanded(t *testing.T) {
	ws := &fakeWindowServer{
		snap:       testWindowServerSnapshot(),
		dividerWID: 902,
	}
	drv := &fakeDriver{
		caps: Capabilities{Supported: true, Accessibility: true, ControlActive: true, OwnPID: 500},
		ws:   ws,
	}
	initial := testDefaultSettings()
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "dismiss.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.Start(initial)
	if _, err := eng.Action("expand"); err != nil {
		t.Fatalf("expand failed: %v", err)
	}

	drv.mu.Lock()
	armedBefore := drv.rehideArmed
	drv.mu.Unlock()

	eng.HandleUIEvent(UIEvent{Kind: "panel-dismissed"})

	drv.mu.Lock()
	armedAfter := drv.rehideArmed
	drv.mu.Unlock()
	if armedAfter <= armedBefore {
		t.Fatalf("R3-P2-09: dismissing search panel while bar is expanded must re-arm rehide (before=%d after=%d)", armedBefore, armedAfter)
	}

	if _, err := eng.Action("collapse"); err != nil {
		t.Fatalf("collapse failed: %v", err)
	}
	drv.mu.Lock()
	armedCollapsedBefore := drv.rehideArmed
	cancelCollapsedBefore := drv.rehideCancelled
	drv.mu.Unlock()

	eng.HandleUIEvent(UIEvent{Kind: "panel-dismissed"})

	drv.mu.Lock()
	armedCollapsedAfter := drv.rehideArmed
	cancelCollapsedAfter := drv.rehideCancelled
	drv.mu.Unlock()
	if armedCollapsedAfter != armedCollapsedBefore || cancelCollapsedAfter <= cancelCollapsedBefore {
		t.Fatalf("R3-P2-09: dismissing panel while collapsed must cancel rehide, armed %d->%d cancelled %d->%d",
			armedCollapsedBefore, armedCollapsedAfter, cancelCollapsedBefore, cancelCollapsedAfter)
	}
}

func TestMenuBarStopOverridesHigherInteractionUIGen(t *testing.T) {
	ws := &fakeWindowServer{snap: testWindowServerSnapshot(), dividerWID: 902}
	drv := &fakeDriver{
		caps: Capabilities{Supported: true, Accessibility: true, ControlActive: true, OwnPID: 500},
		ws:   ws,
	}
	initial := testDefaultSettings()
	initial.HideAppMenus = true
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "stop-uigen.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.Start(initial)

	// Run several expand/collapse actions so interaction uiGeneration climbs far ahead of lifecycleGeneration.
	for i := 0; i < 6; i++ {
		if _, err := eng.Action("expand"); err != nil {
			t.Fatalf("expand %d failed: %v", i, err)
		}
		if _, err := eng.Action("collapse"); err != nil {
			t.Fatalf("collapse %d failed: %v", i, err)
		}
	}
	if _, err := eng.Action("expand"); err != nil {
		t.Fatalf("final expand failed: %v", err)
	}
	drv.mu.Lock()
	if !drv.menusHidden {
		drv.mu.Unlock()
		t.Fatal("expected menusHidden=true after expand")
	}
	oldLifecycle := drv.lifecycleGen
	oldAction := drv.uiGen
	drv.mu.Unlock()

	// Stop() must unconditionally override regardless of how high interaction uiGeneration grew.
	eng.Stop()

	drv.mu.Lock()
	if drv.menusHidden || drv.caps.ControlActive || drv.stopCalls == 0 {
		t.Fatalf("R3-P1-01: Stop() failed to tear down UI: menusHidden=%v control=%v stopCalls=%d",
			drv.menusHidden, drv.caps.ControlActive, drv.stopCalls)
	}
	drv.mu.Unlock()

	// A late interaction token from the previous lifecycle (even with a massive Action number) must be ignored.
	drv.SetMenusHidden(true, UIToken{Lifecycle: oldLifecycle, Action: oldAction + 500})
	drv.mu.Lock()
	if drv.menusHidden {
		drv.mu.Unlock()
		t.Fatal("R3-P1-01: stale lifecycle token with higher Action hid menus after Stop")
	}
	drv.mu.Unlock()
}

func TestMenuBarSaveSettingsRollbackDoesNotResurrectAfterStop(t *testing.T) {
	ws := &fakeWindowServer{snap: testWindowServerSnapshot(), dividerWID: 902}
	drv := &fakeDriver{
		caps: Capabilities{Supported: true, Accessibility: true, ControlActive: true, OwnPID: 500},
		ws:   ws,
	}
	// Make settingsPath a directory so Save() fails deterministically after ApplyUI succeeds.
	badPath := filepath.Join(t.TempDir(), "dir-as-settings")
	if err := os.MkdirAll(badPath, 0o755); err != nil {
		t.Fatal(err)
	}
	initial := testDefaultSettings()
	eng := NewEngine(initial, badPath, drv, &fakeLayoutStore{}, newFakeHotkeys())
	// Seed enabled state directly without disk Load failing.
	eng.mu.Lock()
	eng.settings = initial
	eng.mu.Unlock()
	if _, _, err := eng.applySettings(initial, initial, false, false); err != nil {
		t.Fatalf("seed applySettings failed: %v", err)
	}

	enteredApply := make(chan struct{})
	releaseApply := make(chan struct{})
	var once sync.Once
	drv.mu.Lock()
	drv.applyHook = func(Settings) error {
		once.Do(func() {
			close(enteredApply)
			<-releaseApply
		})
		return nil
	}
	drv.mu.Unlock()

	saveDone := make(chan error, 1)
	go func() {
		next := initial
		next.Divider = "dot"
		saveDone <- eng.SaveSettings(next)
	}()

	<-enteredApply
	// Stop() arrives while SaveSettings is mid-flight; SaveSettings will then fail Save() on disk.
	eng.Stop()
	close(releaseApply)

	if err := <-saveDone; err == nil {
		t.Fatal("expected SaveSettings to fail when settings path is a directory or stopped")
	}
	drv.mu.Lock()
	controlAfter := drv.caps.ControlActive
	applyCount := len(drv.applyCalls)
	drv.mu.Unlock()
	if controlAfter {
		t.Fatalf("R4-P1-01: SaveSettings rollback resurrected native UI after Stop() (applyCalls=%d)", applyCount)
	}
}

func TestMenuBarTemporaryRevealPublishWindowSupersededRollback(t *testing.T) {
	agent := &fakeAgent{
		snap: AgentSnapshot{
			OwnPID:      100,
			OwnBundleID: "com.rockshin.ops",
			Slots: []RawAgentSlot{
				{PID: 51, Bundle: "com.example.hidden", Owner: "Hidden", Identifier: "h1", ElementHandle: 11, Rect: Rect{X: 1100, Y: 0, Width: 24, Height: 24}},
				{PID: 52, Bundle: "com.example.hidden2", Owner: "Hidden2", Identifier: "h2", ElementHandle: 12, Rect: Rect{X: 1060, Y: 0, Width: 24, Height: 24}},
			},
			RunningApps: []RunningApp{
				{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 51, BundleID: "com.example.hidden", LocalizedName: "Hidden"},
				{PID: 52, BundleID: "com.example.hidden2", LocalizedName: "Hidden2"},
			},
		},
		pressOK: true,
	}
	drv := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	store := &fakeLayoutStore{data: LayoutData{Sections: map[string]string{
		"app:com.example.hidden":  "hidden",
		"app:com.example.hidden2": "hidden",
	}}}
	initial := testDefaultSettings()
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "temp-publish.json"), drv, store, newFakeHotkeys())
	eng.Start(initial)

	st, _ := eng.Action("state")
	var target Item
	for _, it := range st.Items {
		if it.PID == 51 {
			target = it
			break
		}
	}
	if target.ID == 0 {
		t.Fatal("missing hidden target item")
	}

	// Simulate an async workspace-settled assessment firing AFTER e.temporary is published
	// (during VisibleWindowIDs) and BEFORE showAgentItem calls syncAgentAssessment — exposing the hidden bundle!
	var callNum atomic.Int32
	agent.mu.Lock()
	agent.assessments = nil
	agent.assessErrFn = func(plan AssessmentPlan) error {
		n := callNum.Add(1)
		if n == 1 {
			// Concurrent workspace-settled commits the temporary reveal filter!
			return nil
		}
		if n == 2 {
			// showAgentItem's own reveal sync fails!
			return errors.New("reveal activation denied")
		}
		// Compensating restore succeeds!
		return nil
	}
	agent.mu.Unlock()

	var firedOnce sync.Once
	drv.mu.Lock()
	drv.visibleWinsHook = func(int) {
		firedOnce.Do(func() {
			_, _ = eng.syncAgentAssessment(false, true)
		})
	}
	drv.mu.Unlock()

	_, actErr := eng.ActivateItem(target.ID, target.PID)
	if actErr == nil {
		t.Fatal("expected ActivateItem to fail when reveal assessment is denied")
	}

	agent.mu.Lock()
	plans := append([]AssessmentPlan(nil), agent.assessments...)
	agent.mu.Unlock()
	if len(plans) < 3 {
		t.Fatalf("R3-P1-02: expected compensating rollback assessment after concurrent publish-window commit, got %d plans", len(plans))
	}
	lastPlan := plans[len(plans)-1]
	for _, b := range lastPlan.AllowedBundles {
		if b == "com.example.hidden" {
			t.Fatalf("R3-P1-02: hidden bundle remained exposed after compensating rollback: %+v", lastPlan.AllowedBundles)
		}
	}
}

func TestMenuBarActivateRejectsDisableDuringTempMenuCheck(t *testing.T) {
	ws := &fakeWindowServer{snap: testWindowServerSnapshot(), dividerWID: 902, clickOK: true}
	drv := &fakeDriver{
		caps: Capabilities{Supported: true, Accessibility: true, ControlActive: true, OwnPID: 500},
		ws:   ws,
	}
	initial := testDefaultSettings()
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "act-disable.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.Start(initial)

	// Plant a temporary state so showWindowServerItem enters TemporaryMenuVisible() between the two locks.
	eng.mu.Lock()
	eng.temporary = &TemporaryState{ID: 100, PID: 10, Section: "hidden"}
	eng.mu.Unlock()

	enteredCheck := make(chan struct{})
	releaseCheck := make(chan struct{})
	var once sync.Once
	drv.mu.Lock()
	drv.tempMenuHook = func() {
		once.Do(func() {
			close(enteredCheck)
			<-releaseCheck
		})
	}
	drv.mu.Unlock()

	actDone := make(chan error, 1)
	go func() {
		_, err := eng.ActivateItem(100, 10)
		actDone <- err
	}()

	<-enteredCheck
	// Clear temporary so SaveSettings(disable) completes cleanly while ActivateItem is paused between locks!
	eng.mu.Lock()
	eng.temporary = nil
	eng.mu.Unlock()
	disabled := initial
	disabled.Enabled = false
	if err := eng.SaveSettings(disabled); err != nil {
		t.Fatalf("SaveSettings(disable) failed: %v", err)
	}
	close(releaseCheck)

	actErr := <-actDone
	if actErr == nil {
		t.Fatal("R3-P2-02: ActivateItem must fail after disable completes between its two locks")
	}
	ws.mu.Lock()
	clicks := len(ws.clickCalls)
	ws.mu.Unlock()
	if clicks != 0 {
		t.Fatalf("R3-P2-02: disabled engine must NOT click status item, got %d click(s)", clicks)
	}
}

func TestMenuBarConcurrentErrorIsolationAndBusyAction(t *testing.T) {
	ws := &fakeWindowServer{snap: testWindowServerSnapshot(), dividerWID: 902}
	drv := &fakeDriver{
		caps: Capabilities{Supported: true, Accessibility: true, ControlActive: true, OwnPID: 500},
		ws:   ws,
	}
	initial := testDefaultSettings()
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "rpc-err.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.Start(initial)

	// Part A (R4-P2-03): Action("expand") while SaveSettings is mid-flight must return a non-nil error.
	enteredApply := make(chan struct{})
	releaseApply := make(chan struct{})
	var once sync.Once
	drv.mu.Lock()
	drv.applyHook = func(Settings) error {
		once.Do(func() {
			close(enteredApply)
			<-releaseApply
		})
		return nil
	}
	drv.mu.Unlock()

	saveDone := make(chan error, 1)
	go func() {
		next := initial
		next.Divider = "dot"
		saveDone <- eng.SaveSettings(next)
	}()
	<-enteredApply

	_, busyErr := eng.Action("expand")
	close(releaseApply)
	if err := <-saveDone; err != nil {
		t.Fatalf("SaveSettings failed: %v", err)
	}
	if busyErr == nil {
		t.Fatal("R4-P2-03: Action(expand) rejected by in-flight SaveSettings must return non-nil error")
	}

	// Part B (R3-P2-03): Another operation's shared e.assertionError must NOT fail a succeeding mutating Action!
	eng.mu.Lock()
	eng.assertionError = "unrelated background error"
	eng.mu.Unlock()
	st, err := eng.Action("collapse")
	if err != nil {
		t.Fatalf("R3-P2-03: succeeding Action(collapse) inherited unrelated assertionError: %v", err)
	}
	if st.Error != "unrelated background error" {
		t.Fatalf("expected State.Error to preserve display banner, got %q", st.Error)
	}
}

func TestMenuBarEmptyLiveSetBlocksLateCaptureAndStaleFallbackScan(t *testing.T) {
	// Part A (R3-P2-08): When a scan succeeds with ZERO items (empty live set), a late capture must NOT resurrect an evicted item!
	captureEntered := make(chan struct{})
	releaseCapture := make(chan struct{})
	var once sync.Once
	ws := &fakeWindowServer{
		snap:       testWindowServerSnapshot(),
		dividerWID: 902,
		captureFn: func(wid uint32, pid int) (string, error) {
			if wid == 100 && pid == 10 {
				once.Do(func() {
					close(captureEntered)
					<-releaseCapture
				})
				return "data:image/png;base64,LATE_EMPTY", nil
			}
			return "data:image/png;base64,OK", nil
		},
	}
	drv := &fakeDriver{
		caps: Capabilities{Supported: true, Accessibility: true, ScreenRecording: true, ControlActive: true, AlwaysDividerActive: true, OwnPID: 500},
		ws:   ws,
	}
	initial := testDefaultSettings()
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "empty-live.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.Start(initial)

	_, _ = eng.Action("refresh")
	<-captureEntered

	// Replace snapshot with ZERO windows (empty live set, hasLiveSnapshot=true).
	ws.mu.Lock()
	ws.snap.Windows = nil
	ws.mu.Unlock()
	if _, err := eng.Action("state"); err != nil {
		t.Fatalf("Action(state) with empty windows failed: %v", err)
	}
	close(releaseCapture)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		eng.mu.Lock()
		busy := eng.capturing
		eng.mu.Unlock()
		if !busy {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	eng.mu.Lock()
	_, resurrected := eng.images[ItemIdentity{ID: 100, PID: 10}]
	eng.mu.Unlock()
	if resurrected {
		t.Fatal("R3-P2-08: late capture resurrected evicted item when liveIdentities became empty")
	}

	// Part B (R3-P2-07): Stale Agent scan finishing EnsureFallbackIcon after a newer scan must NOT overwrite e.lastItems!
	fbEntered := make(chan struct{})
	releaseFB := make(chan struct{})
	var fbOnce sync.Once
	agent := &fakeAgent{
		snap: AgentSnapshot{
			OwnPID:      100,
			OwnBundleID: "com.rockshin.ops",
			Slots: []RawAgentSlot{
				{PID: 51, Bundle: "com.example.old", Owner: "OldApp", Identifier: "old", Rect: Rect{X: 1100, Y: 0, Width: 24, Height: 24}},
			},
			RunningApps: []RunningApp{
				{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 51, BundleID: "com.example.old", LocalizedName: "OldApp"},
			},
		},
	}
	agent.fallbackFn = func(req FallbackIconRequest) string {
		if req.Bundle == "com.example.old" {
			fbOnce.Do(func() {
				close(fbEntered)
				<-releaseFB
			})
		}
		return "data:image/png;base64,FB_" + req.Bundle
	}
	drv2 := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	eng2 := NewEngine(initial, filepath.Join(t.TempDir(), "stale-fb.json"), drv2, &fakeLayoutStore{}, newFakeHotkeys())

	oldScanDone := make(chan []Item, 1)
	go func() {
		items, _, _, _ := eng2.scanItemsWithVersion()
		oldScanDone <- items
	}()
	<-fbEntered

	// Newer scan replaces OldApp with NewApp while older scan is paused in EnsureFallbackIcon!
	agent.mu.Lock()
	agent.snap.Slots = []RawAgentSlot{
		{PID: 52, Bundle: "com.example.new", Owner: "NewApp", Identifier: "new", Rect: Rect{X: 1080, Y: 0, Width: 24, Height: 24}},
	}
	agent.snap.RunningApps = []RunningApp{
		{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
		{PID: 52, BundleID: "com.example.new", LocalizedName: "NewApp"},
	}
	agent.mu.Unlock()
	if _, _, _, err := eng2.scanItemsWithVersion(); err != nil {
		t.Fatalf("newer scan failed: %v", err)
	}
	close(releaseFB)
	<-oldScanDone

	eng2.mu.Lock()
	last := append([]Item(nil), eng2.lastItems...)
	eng2.mu.Unlock()
	for _, it := range last {
		if it.PID == 51 {
			t.Fatalf("R3-P2-07: stale EnsureFallbackIcon scan overwrote e.lastItems with evicted OldApp: %+v", last)
		}
	}
}

func TestMenuBarPanelDismissedDuringSaveSettingsRearmsAfterSave(t *testing.T) {
	ws := &fakeWindowServer{snap: testWindowServerSnapshot(), dividerWID: 902}
	drv := &fakeDriver{
		caps: Capabilities{Supported: true, Accessibility: true, ControlActive: true, OwnPID: 500},
		ws:   ws,
	}
	initial := testDefaultSettings()
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "rehide-save.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.Start(initial)
	if _, err := eng.Action("expand"); err != nil {
		t.Fatalf("expand failed: %v", err)
	}

	enteredApply := make(chan struct{})
	releaseApply := make(chan struct{})
	var once sync.Once
	drv.mu.Lock()
	drv.applyHook = func(Settings) error {
		once.Do(func() {
			close(enteredApply)
			<-releaseApply
		})
		return nil
	}
	drv.mu.Unlock()

	saveDone := make(chan error, 1)
	go func() {
		next := initial
		next.Divider = "dot"
		saveDone <- eng.SaveSettings(next)
	}()
	<-enteredApply

	drv.mu.Lock()
	armedBefore := drv.rehideArmed
	drv.mu.Unlock()

	// panel-dismissed arrives while savingSettings == true; SaveSettings defer must re-arm rehide!
	eng.HandleUIEvent(UIEvent{Kind: "panel-dismissed"})
	close(releaseApply)
	if err := <-saveDone; err != nil {
		t.Fatalf("SaveSettings failed: %v", err)
	}

	drv.mu.Lock()
	armedAfter := drv.rehideArmed
	drv.mu.Unlock()
	if armedAfter <= armedBefore {
		t.Fatalf("R3-P2-09: expected SaveSettings defer to re-arm rehide when expanded, before=%d after=%d", armedBefore, armedAfter)
	}
}

func TestMenuBarAgentDisableSucceedsWhenTempPresentAndScanFails(t *testing.T) {
	agent := &fakeAgent{
		snap: AgentSnapshot{
			OwnPID:      100,
			OwnBundleID: "com.rockshin.ops",
			OwnItems:    []OwnStatusItem{{AutosaveName: "RockshinOps.Metrics", Visible: true}},
			RunningApps: []RunningApp{{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"}},
		},
	}
	drv := &fakeDriver{
		caps:         Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent:        agent,
		tempMenuOpen: true, // Even if a temporary menu appears open, Agent disable must succeed cleanly!
	}
	initial := testDefaultSettings()
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "agent-disable.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.Start(initial)

	// Simulate an active temporary reveal AND MenuBarAgent AX scan completely failing.
	eng.mu.Lock()
	eng.temporary = &TemporaryState{ID: 51, PID: 51, GroupKey: "app:com.example.hidden", Section: "hidden"}
	eng.mu.Unlock()
	agent.mu.Lock()
	agent.scanErr = errors.New("AX MenuBarAgent unavailable")
	scansBefore := agent.scanCount
	clearsBefore := agent.clearCount
	restoresBefore := agent.restoreOwnCalls
	agent.mu.Unlock()

	disabled := initial
	disabled.Enabled = false
	if err := eng.SaveSettings(disabled); err != nil {
		t.Fatalf("R3-P2-12: Agent disable must succeed even when temporary is active and ScanSlots fails: %v", err)
	}

	agent.mu.Lock()
	scansAfter := agent.scanCount
	clearsAfter := agent.clearCount
	restoresAfter := agent.restoreOwnCalls
	agent.mu.Unlock()
	if scansAfter != scansBefore {
		t.Fatalf("R3-P2-12: Agent disable must not invoke ScanSlots, before=%d after=%d", scansBefore, scansAfter)
	}
	if clearsAfter <= clearsBefore || restoresAfter <= restoresBefore {
		t.Fatalf("R3-P2-12: Agent disable must clear assessment and restore own items, clears %d->%d restores %d->%d",
			clearsBefore, clearsAfter, restoresBefore, restoresAfter)
	}
}

func TestMenuBarAgentMoveRollbackNotSuppressedBySubsequentScanError(t *testing.T) {
	agent := &fakeAgent{
		snap: AgentSnapshot{
			OwnPID:      100,
			OwnBundleID: "com.rockshin.ops",
			Slots: []RawAgentSlot{
				{PID: 51, Bundle: "com.example.hidden", Owner: "Hidden", Identifier: "h1", ElementHandle: 1, Rect: Rect{X: 1180, Y: 0, Width: 24, Height: 24}},
				{PID: 52, Bundle: "com.example.vis", Owner: "Vis", Identifier: "v1", ElementHandle: 2, Rect: Rect{X: 1100, Y: 0, Width: 24, Height: 24}},
			},
			RunningApps: []RunningApp{
				{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 51, BundleID: "com.example.hidden", LocalizedName: "Hidden"},
				{PID: 52, BundleID: "com.example.vis", LocalizedName: "Vis"},
			},
		},
	}
	drv := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	store := &fakeLayoutStore{data: LayoutData{Sections: map[string]string{"app:com.example.hidden": "hidden"}}}
	initial := testDefaultSettings()
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "move-rb.json"), drv, store, newFakeHotkeys())
	eng.moveTimeout = 30 * time.Millisecond
	eng.pollInterval = 5 * time.Millisecond
	eng.Start(initial)

	st, _ := eng.Action("state")
	var hiddenIt, visIt Item
	for _, it := range st.Items {
		if it.PID == 51 {
			hiddenIt = it
		}
		if it.PID == 52 {
			visIt = it
		}
	}
	if hiddenIt.ID == 0 || visIt.ID == 0 {
		t.Fatal("missing test items")
	}

	// Move hidden -> visible before vis:
	// 1. syncAgentAssessment commits (ClearAssessment / ApplyAssessment -> lastCommittedAssertionGen advances).
	// 2. Inside DragItem (which fails), simulate a concurrent failed scan that sets e.assertionError != "".
	// 3. Rollback MUST STILL call syncAgentAssessment to restore the hidden filter!
	agent.mu.Lock()
	agent.assessments = nil
	agent.clearCount = 0
	agent.dragFn = func(Rect, int, Point) bool {
		// Simulate a concurrent failed scan setting e.assertionError while move is rolling back.
		eng.mu.Lock()
		eng.assertionGeneration++
		eng.assertionError = "transient scan error"
		eng.mu.Unlock()
		return false
	}
	agent.mu.Unlock()

	_, moveErr := eng.MoveItem(MoveRequest{
		ID:        hiddenIt.ID,
		PID:       hiddenIt.PID,
		Section:   "visible",
		Before:    visIt.ID,
		BeforePID: visIt.PID,
	})
	if moveErr == nil {
		t.Fatal("expected MoveItem to fail when DragItem returns false")
	}

	agent.mu.Lock()
	plans := append([]AssessmentPlan(nil), agent.assessments...)
	agent.mu.Unlock()
	if len(plans) == 0 {
		t.Fatal("R4-P2-01: expected rollback syncAgentAssessment to re-apply hidden filter even after concurrent scan error")
	}
	lastPlan := plans[len(plans)-1]
	for _, b := range lastPlan.AllowedBundles {
		if b == "com.example.hidden" {
			t.Fatalf("R4-P2-01: rolled-back hidden item remained visible in native filter: %+v", lastPlan.AllowedBundles)
		}
	}
}

func TestMenuBarAgentShowPinsHandleBeforePress(t *testing.T) {
	agent := &fakeAgent{
		snap: AgentSnapshot{
			OwnPID:      100,
			OwnBundleID: "com.rockshin.ops",
			Slots: []RawAgentSlot{
				{PID: 51, Bundle: "com.example.vis", Owner: "Vis", Identifier: "v1", ElementHandle: 42, Rect: Rect{X: 1100, Y: 0, Width: 24, Height: 24}},
			},
			RunningApps: []RunningApp{
				{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 51, BundleID: "com.example.vis", LocalizedName: "Vis"},
			},
		},
		pressOK: true,
	}
	// First PinElementHandle returns false (simulating concurrent eviction), second scan supplies fresh handle 43 which pins!
	var pinAttempt atomic.Int32
	agent.pinFn = func(handle uint64) bool {
		if pinAttempt.Add(1) == 1 {
			agent.mu.Lock()
			agent.snap.Slots[0].ElementHandle = 43
			agent.mu.Unlock()
			return false
		}
		return handle == 43
	}
	drv := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	initial := testDefaultSettings()
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "pin-ax.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.agentWait = 200 * time.Millisecond
	eng.pollInterval = 2 * time.Millisecond
	eng.Start(initial)

	st, _ := eng.Action("state")
	var item Item
	for _, it := range st.Items {
		if it.PID == 51 {
			item = it
			break
		}
	}
	if item.ID == 0 {
		t.Fatal("missing target item")
	}
	// Force needsReveal=true by marking it hidden so retry loop has agentWait window.
	eng.mu.Lock()
	eng.layout.Sections["app:com.example.vis"] = "hidden"
	eng.mu.Unlock()

	if _, err := eng.ActivateItem(item.ID, item.PID); err != nil {
		t.Fatalf("R3-P2-13: ActivateItem with pin retry failed: %v", err)
	}

	agent.mu.Lock()
	order := append([]string(nil), agent.pinOrder...)
	remainingPinned := len(agent.pinnedHandles)
	agent.mu.Unlock()
	expected := "pin-miss:42,pin:43,press:43,unpin:43"
	if strings.Join(order, ",") != expected {
		t.Fatalf("R3-P2-13: expected pin/press/unpin sequence %q, got %q", expected, strings.Join(order, ","))
	}
	if remainingPinned != 0 {
		t.Fatalf("R3-P2-13: handle remained pinned after ActivateItem returned: %d", remainingPinned)
	}
}

func TestMenuBarDriverNeverCalledWhileHoldingEngineLock(t *testing.T) {
	// R5 P1-01 & R6 P2-11: NO Driver method (not only Agent()) may EVER be invoked while e.mu is held.
	initial := testSettings()
	initial.Enabled = true
	initial.RehideDelay = 5
	agent := &fakeAgent{
		pressOK: true,
		snap: AgentSnapshot{
			Slots: []RawAgentSlot{
				{PID: 51, Bundle: "com.example.vis", Owner: "VisApp", Identifier: "vis", Rect: Rect{X: 1080, Y: 0, Width: 24, Height: 24}, ElementHandle: 1},
			},
			RunningApps: []RunningApp{
				{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 51, BundleID: "com.example.vis", LocalizedName: "VisApp"},
			},
		},
	}
	drv := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ScreenRecording: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	agent.barWindows = []AgentBarWindow{{WID: 99, Bounds: Rect{X: 0, Y: 0, Width: 1440, Height: 24}}}
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "lock-order.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.mu.trackOwner.Store(true)
	var violMu sync.Mutex
	var violations []string
	methodCounts := map[string]int{}
	checkLock := func(method string) {
		violMu.Lock()
		methodCounts[method]++
		violMu.Unlock()
		if eng.mu.heldByCurrentGoroutine() {
			violMu.Lock()
			violations = append(violations, method)
			violMu.Unlock()
		}
	}
	// R8-P2-09 self-check: verify heldByCurrentGoroutine catches same-goroutine lock AND does NOT
	// false-positive when another goroutine legally holds eng.mu!
	eng.mu.Lock()
	if !eng.mu.heldByCurrentGoroutine() {
		eng.mu.Unlock()
		t.Fatal("R8-P2-09: heldByCurrentGoroutine failed to detect same-goroutine lock")
	}
	otherGoroutineFalsePositive := make(chan bool, 1)
	go func() {
		otherGoroutineFalsePositive <- eng.mu.heldByCurrentGoroutine()
	}()
	if <-otherGoroutineFalsePositive {
		eng.mu.Unlock()
		t.Fatal("R8-P2-09: heldByCurrentGoroutine false-positived for a different goroutine")
	}
	eng.mu.Unlock()
	drv.mu.Lock()
	drv.onDriverCall = checkLock
	drv.mu.Unlock()
	agent.mu.Lock()
	agent.onCall = checkLock
	agent.mu.Unlock()

	eng.Start(initial)
	eng.Localize()
	st, _ := eng.readState(true, false)
	eng.captureWG.Wait()
	_, _ = eng.Action("expand")
	eng.captureWG.Wait()
	_, _ = eng.Action("collapse")
	eng.captureWG.Wait()
	_, _ = eng.Action("panel")
	eng.captureWG.Wait()
	if len(st.Items) > 0 {
		_, _ = eng.MoveItem(MoveRequest{ID: st.Items[0].ID, PID: st.Items[0].PID, Section: "hidden"})
		eng.captureWG.Wait()
		_, _ = eng.ActivateItem(st.Items[0].ID, st.Items[0].PID)
		eng.captureWG.Wait()
	}
	eng.HandleUIEvent(UIEvent{Kind: "workspace-settled"})
	eng.captureWG.Wait()
	eng.HandleUIEvent(UIEvent{Kind: "rehide"})
	eng.captureWG.Wait()
	// R8-P2-09: Force the temporary reveal to actually expire so CheckTemporaryExpiryForToken
	// executes its full restore + Agent() + tooltip + ArmRehide path under lock-order verification!
	var tempTok uint64
	var tempLife uint64
	eng.mu.Lock()
	if eng.temporary != nil {
		eng.temporary.Deadline = eng.now().Add(-time.Second)
		tempTok = eng.temporary.Token
		tempLife = eng.lifecycleGeneration
	}
	eng.mu.Unlock()
	if tempTok == 0 {
		t.Fatal("R8-P2-09: expected active temporary item after ActivateItem on hidden item")
	}
	eng.HandleUIEvent(UIEvent{Kind: "temporary-check", Lifecycle: tempLife, Action: tempTok})
	eng.mu.Lock()
	tempStillActive := eng.temporary != nil
	eng.mu.Unlock()
	if tempStillActive {
		t.Fatal("R8-P2-09: expected expired temporary item to restore during temporary-check")
	}
	next := initial
	next.AlwaysHidden = true
	_ = eng.SaveSettings(next)
	eng.Stop()
	eng.captureWG.Wait()

	// R7-P2-08 & R8-P2-09: Verify WindowServerPort lock-order including macOS 26 Control Center ScanAXExtras!
	ws := &fakeWindowServer{
		dividerWID: 10,
		clickOK:    true,
		axExtras: []AXExtra{
			{X: 992, Y: 12, PID: 300, Owner: "ThirdParty", Title: "Extra"},
		},
		snap: WindowServerSnapshot{
			PrimaryScreenMaxY:  900,
			Screens:            []Rect{{X: 0, Y: 0, Width: 1440, Height: 900}},
			DividerWindowID:    10,
			DividerScreenIndex: 0,
			OwnPID:             100,
			HasControl:         true,
			IsMacOS26:          true,
			StatusWindowLevel:  25,
			Windows: []RawWindow{
				{ID: 10, PID: 100, Layer: 25, OwnerName: "RockshinOps", RawName: "RockshinOps.MenuBar.Hidden", HasRawName: true, Bounds: Rect{X: 900, Y: 0, Width: 12, Height: 24}},
				{ID: 20, PID: 200, Layer: 25, OwnerName: "AppA", RawName: "A", HasRawName: true, Bounds: Rect{X: 960, Y: 0, Width: 24, Height: 24}},
				{ID: 21, PID: 300, Layer: 25, OwnerName: "Control Center", BundleID: "com.apple.controlcenter", RawName: "", HasRawName: true, Bounds: Rect{X: 980, Y: 0, Width: 24, Height: 24}},
			},
		},
	}
	wsDrv := &fakeDriver{
		caps: Capabilities{Supported: true, Accessibility: true, ScreenRecording: false, ControlActive: true, OwnPID: 100},
		ws:   ws,
	}
	wsEng := NewEngine(initial, filepath.Join(t.TempDir(), "lock-order-ws.json"), wsDrv, &fakeLayoutStore{}, newFakeHotkeys())
	wsEng.mu.trackOwner.Store(true)
	checkWSLock := func(method string) {
		violMu.Lock()
		methodCounts[method]++
		violMu.Unlock()
		if wsEng.mu.heldByCurrentGoroutine() {
			violMu.Lock()
			violations = append(violations, method)
			violMu.Unlock()
		}
	}
	wsDrv.mu.Lock()
	wsDrv.onDriverCall = checkWSLock
	wsDrv.mu.Unlock()
	ws.mu.Lock()
	ws.onCall = checkWSLock
	ws.mu.Unlock()

	wsEng.Start(initial)
	wsEng.Localize()
	wsState, _ := wsEng.readState(false, false)
	if len(wsState.Items) == 0 {
		t.Fatal("R7-P2-08: expected non-empty WS items for lock-order test")
	}
	_, _ = wsEng.Action("expand")
	_, _ = wsEng.Action("collapse")
	_, _ = wsEng.ActivateItem(20, 200)
	_, _ = wsEng.MoveItem(MoveRequest{ID: 20, PID: 200, Section: "hidden"})

	wsDrv.mu.Lock()
	wsDrv.caps.ScreenRecording = true
	wsDrv.mu.Unlock()
	wsEng.startCapture(wsState.Items, false)
	wsEng.captureWG.Wait()
	wsEng.Stop()

	// R8-P2-09: Assert per-method coverage across Driver, AgentPort (incl. CaptureAgentIcon), and WindowServerPort (incl. ScanAXExtras + CaptureWindowIcon)!
	requiredMethods := []string{
		"ApplyUI", "RevokeInput", "StopUI", "CollapseUI", "ShowPanel",
		"Agent.ScanSlots", "Agent.SyncOwnItems", "Agent.ApplyAssessment", "Agent.CaptureAgentIcon",
		"WS.ScanWindows", "WS.ScanAXExtras", "WS.DeliverMoveGesture", "WS.ClickPoint", "WS.CaptureWindowIcon",
	}
	violMu.Lock()
	for _, m := range requiredMethods {
		if methodCounts[m] == 0 {
			t.Errorf("R8-P2-09: lock-order test did not cover method %s (counts=%v)", m, methodCounts)
		}
	}
	gotViolations := append([]string(nil), violations...)
	violMu.Unlock()
	if len(gotViolations) > 0 {
		t.Fatalf("R5-P1-01/R7-P2-08: Port method(s) invoked while holding e.mu: %v", gotViolations)
	}
}

func TestMenuBarStopDoesNotDeadlockWhileSaveSettingsBlocksOnMainThread(t *testing.T) {
	// R6 P2-11: Deterministic lock-order proof — SaveSettings holds writeMu while blocking inside
	// UpdateNativeUI (simulating main-thread dispatch); concurrent Stop() on the main thread MUST
	// complete immediately without waiting for writeMu.
	initial := testSettings()
	initial.Enabled = true
	drv := &fakeDriver{
		caps: Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent: &fakeAgent{
			snap: AgentSnapshot{
				RunningApps: []RunningApp{{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"}},
			},
		},
	}
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "stop-vs-save.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.Start(initial)

	inUpdateUI := make(chan struct{})
	releaseUpdateUI := make(chan struct{})
	var blockedOnce sync.Once
	drv.mu.Lock()
	drv.onDriverCall = func(method string) {
		if method == "ApplyUI" {
			blockedOnce.Do(func() {
				close(inUpdateUI)
				<-releaseUpdateUI
			})
		}
	}
	drv.mu.Unlock()

	saveDone := make(chan error, 1)
	go func() {
		next := initial
		next.AlwaysHidden = true
		saveDone <- eng.SaveSettings(next)
	}()

	select {
	case <-inUpdateUI:
	case <-time.After(3 * time.Second):
		t.Fatal("SaveSettings never reached UpdateNativeUI")
	}

	stopDone := make(chan struct{})
	go func() {
		eng.Stop()
		close(stopDone)
	}()

	select {
	case <-stopDone:
	case <-time.After(3 * time.Second):
		close(releaseUpdateUI)
		t.Fatal("R6-P2-11: Stop() deadlocked waiting on writeMu while SaveSettings blocked in UpdateNativeUI")
	}

	close(releaseUpdateUI)
	select {
	case <-saveDone:
	case <-time.After(3 * time.Second):
		t.Fatal("SaveSettings never completed after releasing UpdateNativeUI")
	}

	drv.mu.Lock()
	stopCalls := drv.stopCalls
	drv.mu.Unlock()
	if stopCalls == 0 {
		t.Fatal("expected StopUI to be called")
	}
}

func TestMenuBarPreInputLifecycleGuardsAbortAfterStop(t *testing.T) {
	// R5 P1-02 & R6 P2-11: Positive control + strict non-nil error + zero synthetic input after Stop()
	// across ALL FOUR input primitives: DeliverMoveGesture, ClickPoint, DragItem, PressItem.
	t.Run("WindowServerMoveAndClick", func(t *testing.T) {
		initial := testSettings()
		initial.Enabled = true
		var moveMu sync.Mutex
		var moveCalls, clickCalls int
		ws := &fakeWindowServer{
			dividerWID: 10,
			clickOK:    true,
			snap: WindowServerSnapshot{
				PrimaryScreenMaxY:  900,
				Screens:            []Rect{{X: 0, Y: 0, Width: 1440, Height: 900}},
				DividerWindowID:    10,
				DividerScreenIndex: 0,
				OwnPID:             100,
				HasControl:         true,
				StatusWindowLevel:  25,
				Windows: []RawWindow{
					{ID: 10, PID: 100, Layer: 25, OwnerName: "RockshinOps", RawName: "RockshinOps.MenuBar.Hidden", HasRawName: true, Bounds: Rect{X: 900, Y: 0, Width: 12, Height: 24}},
					{ID: 20, PID: 200, Layer: 25, OwnerName: "TargetApp", RawName: "Target", HasRawName: true, Bounds: Rect{X: 960, Y: 0, Width: 24, Height: 24}},
				},
			},
		}
		ws.moveFn = func(plan WindowMovePlan) bool {
			moveMu.Lock()
			moveCalls++
			moveMu.Unlock()
			ws.mu.Lock()
			for i := range ws.snap.Windows {
				if ws.snap.Windows[i].ID == 20 {
					ws.snap.Windows[i].Bounds.X = plan.Target.X - 12
				}
			}
			ws.mu.Unlock()
			return true
		}
		drv := &fakeDriver{
			caps: Capabilities{Supported: true, Accessibility: true, ControlActive: true, OwnPID: 100},
			ws:   ws,
		}
		eng := NewEngine(initial, filepath.Join(t.TempDir(), "preinput-ws.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
		eng.Start(initial)

		// Positive baseline 1: ClickPoint runs when active.
		if _, err := eng.ActivateItem(20, 200); err != nil {
			t.Fatalf("baseline WS ActivateItem failed: %v", err)
		}
		ws.mu.Lock()
		clickCalls = len(ws.clickCalls)
		ws.mu.Unlock()
		if clickCalls != 1 {
			t.Fatalf("expected baseline ClickPoint count=1, got %d", clickCalls)
		}

		// Positive baseline 2 (R7-P2-08): DeliverMoveGesture runs and succeeds under the exact same fixture!
		if _, err := eng.MoveItem(MoveRequest{ID: 20, PID: 200, Section: "hidden"}); err != nil {
			t.Fatalf("R7-P2-08: baseline WS MoveItem failed: %v", err)
		}
		moveMu.Lock()
		baselineMoves := moveCalls
		moveMu.Unlock()
		if baselineMoves != 1 {
			t.Fatalf("R7-P2-08: expected baseline DeliverMoveGesture count=1, got %d", baselineMoves)
		}

		// Pause right before DeliverMoveGesture on the next move (hidden -> visible), then Stop()!
		scanEntered := make(chan struct{}, 1)
		releaseScan := make(chan struct{})
		var scanOnce sync.Once
		ws.mu.Lock()
		ws.scanHook = func() {
			scanOnce.Do(func() {
				scanEntered <- struct{}{}
				<-releaseScan
			})
		}
		ws.mu.Unlock()

		errCh := make(chan error, 1)
		go func() {
			_, err := eng.MoveItem(MoveRequest{ID: 20, PID: 200, Section: "visible"})
			errCh <- err
		}()
		<-scanEntered
		eng.Stop()
		close(releaseScan)
		if err := <-errCh; err == nil {
			t.Fatal("R6-P2-11: MoveItem aborted by Stop() MUST return non-nil error")
		}
		moveMu.Lock()
		afterMoves := moveCalls
		moveMu.Unlock()
		if afterMoves != baselineMoves {
			t.Fatalf("R5-P1-02: DeliverMoveGesture invoked after Stop (%d -> %d)", baselineMoves, afterMoves)
		}
		// Post-Stop ClickPoint must also be blocked with explicit error.
		if _, err := eng.ActivateItem(20, 200); err == nil {
			t.Fatal("R6-P2-11: post-Stop ActivateItem MUST return non-nil error")
		}
		ws.mu.Lock()
		clickAfter := len(ws.clickCalls)
		ws.mu.Unlock()
		if clickAfter != clickCalls {
			t.Fatalf("R5-P1-02: ClickPoint invoked after Stop (%d -> %d)", clickCalls, clickAfter)
		}
	})

	t.Run("AgentDragAndPress", func(t *testing.T) {
		initial := testSettings()
		initial.Enabled = true
		agent := &fakeAgent{
			pressOK: true,
			snap: AgentSnapshot{
				Slots: []RawAgentSlot{
					{PID: 51, Bundle: "com.example.a", Owner: "AppA", Identifier: "a", Rect: Rect{X: 1080, Y: 0, Width: 24, Height: 24}, ElementHandle: 1},
					{PID: 52, Bundle: "com.example.b", Owner: "AppB", Identifier: "b", Rect: Rect{X: 1120, Y: 0, Width: 24, Height: 24}, ElementHandle: 2},
				},
				RunningApps: []RunningApp{
					{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
					{PID: 51, BundleID: "com.example.a", LocalizedName: "AppA"},
					{PID: 52, BundleID: "com.example.b", LocalizedName: "AppB"},
				},
			},
		}
		agent.dragFn = func(frame Rect, pid int, to Point) bool {
			agent.mu.Lock()
			for i := range agent.snap.Slots {
				if agent.snap.Slots[i].PID == pid {
					agent.snap.Slots[i].Rect.X = to.X - 30
				}
			}
			agent.mu.Unlock()
			return true
		}
		drv := &fakeDriver{
			caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
			agent: agent,
		}
		eng := NewEngine(initial, filepath.Join(t.TempDir(), "preinput-agent.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
		eng.Start(initial)
		st, _ := eng.readState(false, false)
		if len(st.Items) < 2 {
			t.Fatalf("expected >=2 items, got %d", len(st.Items))
		}
		itemA, itemB := st.Items[0], st.Items[1]

		// Positive baseline 1: PressItem works before Stop.
		if _, err := eng.ActivateItem(itemA.ID, itemA.PID); err != nil {
			t.Fatalf("baseline Agent ActivateItem failed: %v", err)
		}
		if agent.pressCalls != 1 {
			t.Fatalf("expected baseline PressItem count=1, got %d", agent.pressCalls)
		}

		// Positive baseline 2 (R7-P2-08): DragItem works and succeeds under the exact same fixture!
		if _, err := eng.MoveItem(MoveRequest{ID: itemB.ID, PID: itemB.PID, Section: "visible", Before: itemA.ID, BeforePID: itemA.PID}); err != nil {
			t.Fatalf("R7-P2-08: baseline Agent visible reorder failed: %v", err)
		}
		agent.mu.Lock()
		baselineDrags := agent.dragCalls
		agent.mu.Unlock()
		if baselineDrags != 1 {
			t.Fatalf("R7-P2-08: expected baseline DragItem count=1, got %d", baselineDrags)
		}

		// Pause inside ScanSlots during the next visible reorder (itemA before itemB), then Stop()!
		scanEntered := make(chan struct{}, 1)
		releaseScan := make(chan struct{})
		var scanOnce sync.Once
		agent.mu.Lock()
		agent.scanHook = func() {
			scanOnce.Do(func() {
				scanEntered <- struct{}{}
				<-releaseScan
			})
		}
		agent.mu.Unlock()

		errCh := make(chan error, 1)
		go func() {
			_, err := eng.MoveItem(MoveRequest{ID: itemA.ID, PID: itemA.PID, Section: "visible", Before: itemB.ID, BeforePID: itemB.PID})
			errCh <- err
		}()
		<-scanEntered
		eng.Stop()
		close(releaseScan)
		if err := <-errCh; err == nil {
			t.Fatal("R6-P2-11: Agent MoveItem aborted by Stop() MUST return non-nil error")
		}
		agent.mu.Lock()
		afterDrags := agent.dragCalls
		agent.mu.Unlock()
		if afterDrags != baselineDrags {
			t.Fatalf("R5-P1-02: DragItem invoked after Stop (%d -> %d)", baselineDrags, afterDrags)
		}
		if _, err := eng.ActivateItem(itemA.ID, itemA.PID); err == nil {
			t.Fatal("R6-P2-11: post-Stop Agent ActivateItem MUST return non-nil error")
		}
		if agent.pressCalls != 1 {
			t.Fatalf("R5-P1-02: PressItem invoked after Stop (%d)", agent.pressCalls)
		}
	})
}

func TestMenuBarCollapseUsesAtomicCollapseUIAndRehideDefersWhileBusy(t *testing.T) {
	// R5 P1-03 & P2-06: Collapse uses atomic CollapseUI; rehide event defers & re-arms while busy.
	initial := testSettings()
	initial.Enabled = true
	initial.RehideDelay = 5
	ws := &fakeWindowServer{dividerWID: 10}
	drv := &fakeDriver{
		caps: Capabilities{Supported: true, Accessibility: true, ControlActive: true, OwnPID: 100},
		ws:   ws,
	}
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "rehide-defer.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.Start(initial)

	if _, err := eng.Action("expand"); err != nil {
		t.Fatalf("expand failed: %v", err)
	}
	drv.mu.Lock()
	rehideBefore := drv.rehideArmed
	collapseBefore := drv.collapseCalls
	drv.mu.Unlock()

	// Mark moving=true and send rehide event: MUST defer (re-arm rehide) and NOT collapse!
	eng.mu.Lock()
	eng.moving = true
	lifecycle := eng.lifecycleGeneration
	eng.mu.Unlock()

	eng.HandleUIEvent(UIEvent{Kind: "rehide", Lifecycle: lifecycle})

	eng.mu.Lock()
	stillExpanded := eng.expanded
	eng.moving = false
	eng.mu.Unlock()
	drv.mu.Lock()
	rehideAfterDefer := drv.rehideArmed
	collapseAfterDefer := drv.collapseCalls
	drv.mu.Unlock()
	if !stillExpanded || collapseAfterDefer != collapseBefore {
		t.Fatalf("R5-P2-06: rehide collapsed mid-move (expanded=%v collapseCalls=%d)", stillExpanded, collapseAfterDefer)
	}
	if rehideAfterDefer != rehideBefore+1 {
		t.Fatalf("R5-P2-06: deferred rehide did not re-arm timer (before=%d after=%d)", rehideBefore, rehideAfterDefer)
	}

	// Now not busy: rehide collapses atomically via CollapseUI!
	eng.HandleUIEvent(UIEvent{Kind: "rehide", Lifecycle: lifecycle})
	drv.mu.Lock()
	collapseAfterIdle := drv.collapseCalls
	drv.mu.Unlock()
	if collapseAfterIdle != collapseBefore+1 {
		t.Fatalf("R5-P1-03: expected atomic CollapseUI call count %d, got %d", collapseBefore+1, collapseAfterIdle)
	}
}

func TestMenuBarMoveDefersWorkspaceSettledAndBusyMoveSkipsTempRestore(t *testing.T) {
	// R5 P2-01 & P2-04: MoveItem defers workspace-settled assessment until move finishes,
	// AND a busy MoveItem rejects immediately WITHOUT restoring/clearing e.temporary!
	initial := testSettings()
	initial.Enabled = true
	dragEntered := make(chan struct{}, 1)
	releaseDrag := make(chan struct{})
	agent := &fakeAgent{
		snap: AgentSnapshot{
			Slots: []RawAgentSlot{
				{PID: 51, Bundle: "com.example.a", Owner: "AppA", Identifier: "a", Rect: Rect{X: 1080, Y: 0, Width: 24, Height: 24}},
				{PID: 52, Bundle: "com.example.b", Owner: "AppB", Identifier: "b", Rect: Rect{X: 1120, Y: 0, Width: 24, Height: 24}},
			},
			RunningApps: []RunningApp{
				{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 51, BundleID: "com.example.a", LocalizedName: "AppA"},
				{PID: 52, BundleID: "com.example.b", LocalizedName: "AppB"},
			},
		},
	}
	var dragOnce sync.Once
	agent.dragFn = func(Rect, int, Point) bool {
		dragOnce.Do(func() {
			dragEntered <- struct{}{}
			<-releaseDrag
		})
		return true
	}
	drv := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "defer-ws.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.moveTimeout = 50 * time.Millisecond
	eng.Start(initial)
	st, err := eng.Action("state")
	if err != nil {
		t.Fatal(err)
	}
	var itemA, itemB Item
	for _, it := range st.Items {
		if it.PID == 51 {
			itemA = it
		}
		if it.PID == 52 {
			itemB = it
		}
	}

	// Part A (R5 P2-04): While activating=true with e.temporary set, a busy MoveItem MUST NOT restore/clear e.temporary!
	eng.mu.Lock()
	eng.activating = true
	eng.temporary = &TemporaryState{ID: itemA.ID, PID: itemA.PID, GroupKey: "app:com.example.a", Section: "hidden"}
	eng.mu.Unlock()
	agent.mu.Lock()
	assessBeforeBusy := len(agent.assessments)
	agent.mu.Unlock()

	busyState, err := eng.MoveItem(MoveRequest{ID: itemB.ID, PID: itemB.PID, Section: "hidden"})
	if err == nil || busyState.Error == "" {
		t.Fatalf("R5-P2-04: expected busy error from MoveItem while activating, err=%v state.Error=%q", err, busyState.Error)
	}
	eng.mu.Lock()
	tempStillSet := eng.temporary != nil
	eng.activating = false
	eng.temporary = nil
	eng.mu.Unlock()
	agent.mu.Lock()
	assessAfterBusy := len(agent.assessments)
	agent.mu.Unlock()
	if !tempStillSet || assessAfterBusy != assessBeforeBusy {
		t.Fatalf("R5-P2-04: busy MoveItem triggered temporary restore side effect (temp=%v assess %d->%d)", tempStillSet, assessBeforeBusy, assessAfterBusy)
	}

	// Part B (R5 P2-01): While MoveItem is in flight inside DragItem, workspace-settled is deferred and flushed AFTER move!
	moveDone := make(chan struct{})
	go func() {
		defer close(moveDone)
		_, _ = eng.MoveItem(MoveRequest{ID: itemB.ID, PID: itemB.PID, Section: "visible", Before: itemA.ID, BeforePID: itemA.PID})
	}()
	<-dragEntered

	agent.mu.Lock()
	assessMidMove := len(agent.assessments)
	clearMidMove := agent.clearCount
	agent.mu.Unlock()

	eng.HandleUIEvent(UIEvent{Kind: "workspace-settled"})

	eng.mu.Lock()
	pendingFlag := eng.pendingWorkspaceSync
	eng.mu.Unlock()
	agent.mu.Lock()
	assessAfterWS := len(agent.assessments)
	clearAfterWS := agent.clearCount
	agent.mu.Unlock()
	if !pendingFlag || assessAfterWS != assessMidMove || clearAfterWS != clearMidMove {
		t.Fatalf("R5-P2-01: workspace-settled ran mid-move instead of deferring (pending=%v assess %d->%d clear %d->%d)",
			pendingFlag, assessMidMove, assessAfterWS, clearMidMove, clearAfterWS)
	}

	close(releaseDrag)
	<-moveDone

	eng.mu.Lock()
	pendingAfter := eng.pendingWorkspaceSync
	eng.mu.Unlock()
	if pendingAfter {
		t.Fatal("R5-P2-01: pendingWorkspaceSync was not flushed after MoveItem finished")
	}
}

func TestMenuBarExpandAndCollapseRollbackOnAgentAssessmentFailure(t *testing.T) {
	// R5 P2-07: expand/collapse must roll back Go state (and re-arm rehide on collapse failure)
	// when Agent assessment returns an error.
	initial := testSettings()
	initial.Enabled = true
	initial.HideAppMenus = true
	initial.RehideDelay = 10
	failAssess := false
	agent := &fakeAgent{
		snap: AgentSnapshot{
			Slots: []RawAgentSlot{
				{PID: 51, Bundle: "com.example.a", Owner: "AppA", Identifier: "a", Rect: Rect{X: 1080, Y: 0, Width: 24, Height: 24}},
			},
			RunningApps: []RunningApp{
				{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 51, BundleID: "com.example.a", LocalizedName: "AppA"},
			},
		},
		assessErrFn: func(AssessmentPlan) error {
			if failAssess {
				return errors.New("assessment denied")
			}
			return nil
		},
	}
	drv := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "assess-rb.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.Start(initial)
	// Put AppA in hidden so assessment is active on collapse.
	eng.mu.Lock()
	eng.layout.Sections["app:com.example.a"] = "hidden"
	eng.mu.Unlock()

	// Expand works when assessment succeeds (actually expand clears assessment since all shown,
	// so test expand(false) with an alwaysHidden item so assessment IS active during expand!).
	eng.mu.Lock()
	eng.settings.AlwaysHidden = true
	eng.layout.Sections["app:com.example.a"] = "alwaysHidden"
	eng.mu.Unlock()

	failAssess = true
	st, err := eng.Action("expand")
	if err == nil || st.Error == "" || st.Expanded {
		t.Fatalf("R5-P2-07: expand must fail and roll back expanded=false on assessment error, got err=%v st.Error=%q expanded=%v", err, st.Error, st.Expanded)
	}

	// Now succeed expand, then fail collapse assessment -> MUST roll back expanded=true and re-arm rehide!
	failAssess = false
	st, err = eng.Action("expand")
	if err != nil || !st.Expanded {
		t.Fatalf("expected expand to succeed, err=%v st=%+v", err, st)
	}
	drv.mu.Lock()
	rehideBefore := drv.rehideArmed
	drv.mu.Unlock()

	failAssess = true
	st, err = eng.Action("collapse")
	drv.mu.Lock()
	rehideAfter := drv.rehideArmed
	drv.mu.Unlock()
	if err == nil || st.Error == "" || !st.Expanded || rehideAfter <= rehideBefore {
		t.Fatalf("R5-P2-07: collapse failure must roll back expanded=true and re-arm rehide (err=%v st.Error=%q expanded=%v rehide %d->%d)",
			err, st.Error, st.Expanded, rehideBefore, rehideAfter)
	}
}

func TestMenuBarTemporaryRestoreFailureRearmsRetryAndHonorsLifecycle(t *testing.T) {
	// R5 P2-05 & P2-08: Failed temporary restore keeps e.temporary alive and re-arms ScheduleTemporaryCheck
	// with current lifecycle; stale lifecycle after Stop() blocks async UI calls.
	initial := testSettings()
	initial.Enabled = true
	initial.RevealCheckInterval = 1.0
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	agent := &fakeAgent{
		snap: AgentSnapshot{
			Slots: []RawAgentSlot{
				{PID: 51, Bundle: "com.example.a", Owner: "AppA", Identifier: "a", Rect: Rect{X: 1080, Y: 0, Width: 24, Height: 24}},
			},
			RunningApps: []RunningApp{
				{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 51, BundleID: "com.example.a", LocalizedName: "AppA"},
			},
		},
		assessErrFn: func(AssessmentPlan) error {
			return errors.New("temporary restore denied")
		},
	}
	drv := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "temp-retry.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.now = func() time.Time { return now }
	eng.Start(initial)

	eng.mu.Lock()
	eng.layout.Sections["app:com.example.a"] = "hidden"
	eng.temporary = &TemporaryState{
		GroupKey: "app:com.example.a",
		Section:  "hidden",
		Deadline: now.Add(-time.Second),
	}
	lifecycle := eng.lifecycleGeneration
	eng.mu.Unlock()

	eng.CheckTemporaryExpiry()

	eng.mu.Lock()
	stillTemp := eng.temporary != nil
	eng.mu.Unlock()
	drv.mu.Lock()
	retryCalls := drv.tempCheckCalls
	retryLifecycle := drv.tempCheckLifecycle
	drv.mu.Unlock()
	if !stillTemp || retryCalls == 0 || retryLifecycle != lifecycle {
		t.Fatalf("R5-P2-05/P2-08: expected temporary kept & retry scheduled at lifecycle %d (stillTemp=%v calls=%d lc=%d)",
			lifecycle, stillTemp, retryCalls, retryLifecycle)
	}

	// Stale lifecycle alert / temp check after Stop() must be dropped by lifecycle guard!
	eng.Stop()
	drv.ShowAlert("stale alert", lifecycle)
	drv.ScheduleTemporaryCheck(time.Second, lifecycle, 1)
	drv.mu.Lock()
	alerts := len(drv.alerts)
	callsAfterStop := drv.tempCheckCalls
	drv.mu.Unlock()
	if alerts != 0 || callsAfterStop != retryCalls {
		t.Fatalf("R5-P2-08: stale lifecycle async UI calls were not dropped after Stop (alerts=%d calls %d->%d)",
			alerts, retryCalls, callsAfterStop)
	}
}

func TestMenuBarPreScanGenerationAndThemeFallbackGuard(t *testing.T) {
	// R5 P2-09 & P2-10: Pre-scan scanReqGen rejects out-of-order scans AND theme change rejects stale fallback icon!
	initial := testSettings()
	initial.Enabled = true
	fbEntered := make(chan struct{}, 1)
	releaseFB := make(chan struct{})
	var lightOnce sync.Once
	agent := &fakeAgent{
		snap: AgentSnapshot{
			BarDark: false,
			Slots: []RawAgentSlot{
				{PID: 51, Bundle: "com.example.app", Owner: "App", Identifier: "a", Rect: Rect{X: 1080, Y: 0, Width: 24, Height: 24}},
			},
			RunningApps: []RunningApp{
				{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 51, BundleID: "com.example.app", LocalizedName: "App"},
			},
		},
		fallbackFn: func(req FallbackIconRequest) string {
			if !req.Dark {
				lightOnce.Do(func() {
					fbEntered <- struct{}{}
					<-releaseFB
				})
				return "data:image/png;base64,LIGHT_STALE"
			}
			return "data:image/png;base64,DARK_FRESH"
		},
	}
	drv := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "theme-fb.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())

	oldDone := make(chan []Item, 1)
	go func() {
		items, _, _, _ := eng.scanItemsWithVersion()
		oldDone <- items
	}()
	<-fbEntered

	// Switch theme to dark and run a newer scan while the light fallback scan is still paused!
	agent.mu.Lock()
	agent.snap.BarDark = true
	agent.mu.Unlock()
	freshItems, _, freshSnapVer, err := eng.scanItemsWithVersion()
	if err != nil {
		t.Fatalf("dark scan failed: %v", err)
	}
	if len(freshItems) == 0 || freshItems[0].Image != "data:image/png;base64,DARK_FRESH" {
		t.Fatalf("expected dark fallback icon, got %+v", freshItems)
	}

	close(releaseFB)
	returnedFromOld := <-oldDone
	if len(returnedFromOld) == 0 || returnedFromOld[0].Image != "data:image/png;base64,DARK_FRESH" {
		t.Fatalf("R5-P2-10: stale light fallback returned old image instead of latest dark snapshot: %+v", returnedFromOld)
	}

	eng.mu.Lock()
	committedSnapVer := eng.lastItemsSnapVer
	committedImg := eng.images[ItemIdentity{ID: freshItems[0].ID, PID: freshItems[0].PID}]
	eng.mu.Unlock()
	if committedSnapVer != freshSnapVer || committedImg != "data:image/png;base64,DARK_FRESH" {
		t.Fatalf("R5-P2-09/P2-10: stale scan clobbered snapshotVer (%d vs %d) or image (%q)",
			committedSnapVer, freshSnapVer, committedImg)
	}
}

func TestMenuBarSaveSettingsRejectedWhileMovingAndLostOwnershipRevertsMove(t *testing.T) {
	// R6 P1-02: Any SaveSettings (even non-layout fields like RehideDelay) MUST be rejected while MoveItem
	// or ActivateItem is active; and if moveAgent loses lifecycle ownership before commit, it MUST revert
	// in-memory layout and return an error rather than succeeding silently without persisting.
	initial := testSettings()
	initial.Enabled = true
	scanEntered := make(chan struct{}, 1)
	releaseScan := make(chan struct{})
	var pauseOnce sync.Once
	agent := &fakeAgent{
		snap: AgentSnapshot{
			Slots: []RawAgentSlot{
				{PID: 51, Bundle: "com.example.a", Owner: "AppA", Identifier: "a", Rect: Rect{X: 1080, Y: 0, Width: 24, Height: 24}, ElementHandle: 1},
			},
			RunningApps: []RunningApp{
				{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 51, BundleID: "com.example.a", LocalizedName: "AppA"},
			},
		},
	}
	store := &fakeLayoutStore{}
	drv := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "save-vs-move.json"), drv, store, newFakeHotkeys())
	eng.Start(initial)
	st, _ := eng.readState(false, false)
	item := st.Items[0]

	agent.mu.Lock()
	agent.scanHook = func() {
		pauseOnce.Do(func() {
			scanEntered <- struct{}{}
			<-releaseScan
		})
	}
	agent.mu.Unlock()

	moveErrCh := make(chan error, 1)
	go func() {
		_, err := eng.MoveItem(MoveRequest{ID: item.ID, PID: item.PID, Section: "hidden"})
		moveErrCh <- err
	}()
	<-scanEntered

	// Non-layout SaveSettings MUST be rejected while MoveItem is in flight!
	nonLayout := initial
	nonLayout.RehideDelay = 12
	if err := eng.SaveSettings(nonLayout); err == nil {
		t.Fatal("R6-P1-02: non-layout SaveSettings succeeded concurrently with in-flight MoveItem")
	}

	close(releaseScan)
	if err := <-moveErrCh; err != nil {
		t.Fatalf("MoveItem should succeed cleanly once released: %v", err)
	}
	if store.saves == 0 {
		t.Fatal("expected layout save after MoveItem")
	}
	// After MoveItem finishes, SaveSettings succeeds.
	if err := eng.SaveSettings(nonLayout); err != nil {
		t.Fatalf("SaveSettings after MoveItem failed: %v", err)
	}

	// Second part: if lifecycle advances right before moveAgent durable commit (e.g., via Stop() inside ClearAssessment),
	// moveAgent MUST revert in-memory e.layout.Sections, skip layoutStore.Save, and return an error!
	savesBefore := store.saves
	var stopped atomic.Bool
	agent.mu.Lock()
	agent.clearHook = func() {
		if stopped.CompareAndSwap(false, true) {
			eng.Stop()
		}
	}
	agent.mu.Unlock()
	if _, err := eng.MoveItem(MoveRequest{ID: item.ID, PID: item.PID, Section: "visible"}); err == nil {
		t.Fatal("R6-P1-02: moveAgent losing lifecycle ownership before commit returned nil error")
	}
	eng.mu.Lock()
	sec := eng.layout.Sections["app:com.example.a"]
	eng.mu.Unlock()
	if sec != "hidden" {
		t.Fatalf("R6-P1-02: lost-ownership moveAgent did not revert layout.Sections (got %q, want hidden)", sec)
	}
	if store.saves != savesBefore {
		t.Fatalf("R6-P1-02: lost-ownership moveAgent persisted layout unexpectedly (%d -> %d)", savesBefore, store.saves)
	}
}

func TestMenuBarExpandAndCollapseWaitForAssessmentAndRestoreMenusOnRollback(t *testing.T) {
	// R6 P1-04: expand() and collapse() MUST invoke ApplyAssessment with wait=true; collapse() failure
	// when menusHidden was true MUST restore expanded=true, menusHidden=true, SetMenusHidden(true),
	// SyncOwnItems, and re-arm rehide.
	initial := testSettings()
	initial.Enabled = true
	initial.HideAppMenus = true
	initial.RehideDelay = 5
	agent := &fakeAgent{
		snap: AgentSnapshot{
			Slots: []RawAgentSlot{
				{PID: 51, Bundle: "com.example.a", Owner: "AppA", Identifier: "a", Rect: Rect{X: 1080, Y: 0, Width: 24, Height: 24}},
			},
			OwnItems: []OwnStatusItem{
				{Toggle: true, AutosaveName: "rockshin.toggle"},
				{AutosaveName: "rockshin.cpu"},
			},
			RunningApps: []RunningApp{
				{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 51, BundleID: "com.example.a", LocalizedName: "AppA"},
			},
		},
	}
	drv := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "wait-rollback.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.Start(initial)
	eng.mu.Lock()
	eng.layout.Sections["app:com.example.a"] = "hidden"
	eng.mu.Unlock()

	// Expand with wait=true.
	agent.mu.Lock()
	waitsBefore := len(agent.assessWaits)
	agent.mu.Unlock()
	if _, err := eng.Action("expand"); err != nil {
		t.Fatalf("expand failed: %v", err)
	}
	drv.mu.Lock()
	if !drv.menusHidden {
		drv.mu.Unlock()
		t.Fatal("expected menusHidden=true after expand with HideMenus=true")
	}
	drv.mu.Unlock()

	// Collapse fails asynchronously (via wait=true returning error) -> must restore expanded, menusHidden, own items, rehide.
	agent.mu.Lock()
	ownGensBefore := len(agent.ownGens)
	agent.assessErrFn = func(AssessmentPlan) error {
		return errors.New("async macOS denial")
	}
	agent.mu.Unlock()
	drv.mu.Lock()
	rehideBefore := drv.rehideArmed
	drv.mu.Unlock()

	st, err := eng.Action("collapse")
	if err == nil || st.Error == "" {
		t.Fatalf("R6-P1-04: expected collapse failure to surface error, got err=%v st.Error=%q", err, st.Error)
	}
	agent.mu.Lock()
	waitsAfter := append([]bool(nil), agent.assessWaits[waitsBefore:]...)
	ownGensAfter := len(agent.ownGens)
	agent.mu.Unlock()
	drv.mu.Lock()
	menusHiddenAfter := drv.menusHidden
	rehideAfter := drv.rehideArmed
	drv.mu.Unlock()
	eng.mu.Lock()
	engExpanded := eng.expanded
	engMenusHidden := eng.menusHidden
	eng.mu.Unlock()

	if len(waitsAfter) == 0 || !waitsAfter[len(waitsAfter)-1] {
		t.Fatalf("R6-P1-04: collapse did not call ApplyAssessment with wait=true (waits=%v)", waitsAfter)
	}
	if !engExpanded || !engMenusHidden || !menusHiddenAfter || ownGensAfter <= ownGensBefore || rehideAfter <= rehideBefore {
		t.Fatalf("R6-P1-04: collapse rollback incomplete (expanded=%v engMenus=%v drvMenus=%v ownGens %d->%d rehide %d->%d)",
			engExpanded, engMenusHidden, menusHiddenAfter, ownGensBefore, ownGensAfter, rehideBefore, rehideAfter)
	}
}

func TestMenuBarRehideIgnoresStaleActionGeneration(t *testing.T) {
	// R6 P2-02: A stale rehide event carrying an older Action generation MUST NOT collapse a newer expand.
	initial := testSettings()
	initial.Enabled = true
	initial.RehideDelay = 5
	ws := &fakeWindowServer{dividerWID: 10}
	drv := &fakeDriver{
		caps: Capabilities{Supported: true, Accessibility: true, ControlActive: true, OwnPID: 100},
		ws:   ws,
	}
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "rehide-gen.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.Start(initial)

	if _, err := eng.Action("expand"); err != nil {
		t.Fatalf("first expand failed: %v", err)
	}
	eng.mu.Lock()
	lc := eng.lifecycleGeneration
	staleAction := eng.uiGeneration
	eng.mu.Unlock()

	if _, err := eng.Action("collapse"); err != nil {
		t.Fatalf("collapse failed: %v", err)
	}
	if _, err := eng.Action("expand"); err != nil {
		t.Fatalf("second expand failed: %v", err)
	}
	eng.mu.Lock()
	currentAction := eng.uiGeneration
	eng.mu.Unlock()
	if currentAction <= staleAction {
		t.Fatalf("expected advancing uiGeneration (%d <= %d)", currentAction, staleAction)
	}

	drv.mu.Lock()
	collapseBefore := drv.collapseCalls
	drv.mu.Unlock()

	// Stale rehide must be ignored!
	eng.HandleUIEvent(UIEvent{Kind: "rehide", Lifecycle: lc, Action: staleAction})
	eng.mu.Lock()
	stillExpanded := eng.expanded
	eng.mu.Unlock()
	drv.mu.Lock()
	collapseAfterStale := drv.collapseCalls
	drv.mu.Unlock()
	if !stillExpanded || collapseAfterStale != collapseBefore {
		t.Fatalf("R6-P2-02: stale rehide (action=%d vs current=%d) collapsed newer expand!", staleAction, currentAction)
	}

	// Current action generation collapses cleanly!
	eng.HandleUIEvent(UIEvent{Kind: "rehide", Lifecycle: lc, Action: currentAction})
	eng.mu.Lock()
	expandedAfterCurrent := eng.expanded
	eng.mu.Unlock()
	if expandedAfterCurrent {
		t.Fatal("R6-P2-02: current rehide did not collapse expanded bar")
	}
}

func TestMenuBarTemporaryTokenGuardsStaleTimerAndAsyncClear(t *testing.T) {
	// R6 P2-03 & P2-08: Stale temporary-check token MUST NOT expire a newer temporary reveal,
	// and a late HandleAssessmentResult for an older returningTempToken MUST NOT clear a newer temporary reveal.
	initial := testSettings()
	initial.Enabled = true
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	agent := &fakeAgent{
		snap: AgentSnapshot{
			Slots: []RawAgentSlot{
				{PID: 51, Bundle: "com.example.a", Owner: "AppA", Identifier: "a", Rect: Rect{X: 1080, Y: 0, Width: 24, Height: 24}},
			},
			RunningApps: []RunningApp{
				{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 51, BundleID: "com.example.a", LocalizedName: "AppA"},
			},
		},
	}
	drv := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "temp-token.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.now = func() time.Time { return now }
	eng.Start(initial)

	eng.mu.Lock()
	lc := eng.lifecycleGeneration
	eng.layout.Sections["app:com.example.a"] = "hidden"
	eng.temporary = &TemporaryState{
		Token:    2,
		GroupKey: "app:com.example.a",
		Section:  "hidden",
		Deadline: now.Add(-time.Second),
	}
	eng.returningTemporary = true
	eng.returningTempToken = 1 // older token!
	curGen := eng.assertionGeneration
	eng.mu.Unlock()

	// Late HandleAssessmentResult carrying returningTempToken=1 MUST NOT wipe temporary with Token=2!
	eng.HandleAssessmentResult(curGen, true)
	eng.mu.Lock()
	if eng.temporary == nil || eng.temporary.Token != 2 {
		eng.mu.Unlock()
		t.Fatal("R6-P2-03: late HandleAssessmentResult cleared newer temporary reveal with different token")
	}
	eng.returningTemporary = false
	eng.returningTempToken = 0
	eng.mu.Unlock()

	// Stale temporary-check with Action=1 MUST NOT trigger restore for Token=2!
	eng.HandleUIEvent(UIEvent{Kind: "temporary-check", Lifecycle: lc, Action: 1})
	eng.mu.Lock()
	stillPresent := eng.temporary != nil && eng.temporary.Token == 2
	eng.mu.Unlock()
	if !stillPresent {
		t.Fatal("R6-P2-08: stale temporary-check token expired newer temporary reveal")
	}

	// Matching temporary-check with Action=2 restores and clears temporary!
	eng.HandleUIEvent(UIEvent{Kind: "temporary-check", Lifecycle: lc, Action: 2})
	eng.mu.Lock()
	cleared := eng.temporary == nil
	eng.mu.Unlock()
	if !cleared {
		t.Fatal("R6-P2-08: matching temporary-check token did not restore temporary reveal")
	}
}

func TestMenuBarWindowServerTempRollbackErrorReturnedToCaller(t *testing.T) {
	// R6 P2-04: When showWindowServerItem fails after moving a hidden item to visible AND rollback restore
	// also fails, the returned error MUST include BOTH the primary failure and the rollback failure.
	initial := testSettings()
	initial.Enabled = true
	moveAttempt := 0
	ws := &fakeWindowServer{
		dividerWID: 10,
		clickOK:    false, // Force ClickPoint failure after temporary reveal!
		snap: WindowServerSnapshot{
			PrimaryScreenMaxY:  900,
			Screens:            []Rect{{X: 0, Y: 0, Width: 1440, Height: 900}},
			DividerWindowID:    10,
			DividerScreenIndex: 0,
			OwnPID:             100,
			HasControl:         true,
			StatusWindowLevel:  25,
			Windows: []RawWindow{
				{ID: 10, PID: 100, Layer: 25, OwnerName: "RockshinOps", RawName: "RockshinOps.MenuBar.Hidden", HasRawName: true, Bounds: Rect{X: 900, Y: 0, Width: 12, Height: 24}},
				{ID: 20, PID: 200, Layer: 25, OwnerName: "HidApp", RawName: "Hid", HasRawName: true, Bounds: Rect{X: 840, Y: 0, Width: 24, Height: 24}},
			},
		},
	}
	ws.moveFn = func(WindowMovePlan) bool {
		moveAttempt++
		if moveAttempt == 1 {
			// Move hidden -> visible succeeds.
			ws.mu.Lock()
			ws.snap.Windows[1].Bounds.X = 960
			ws.mu.Unlock()
			return true
		}
		// Rollback move visible -> hidden fails!
		return false
	}
	drv := &fakeDriver{
		caps: Capabilities{Supported: true, Accessibility: true, ControlActive: true, OwnPID: 100},
		ws:   ws,
	}
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "ws-rollback-err.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.moveTimeout = 10 * time.Millisecond
	eng.pollInterval = 2 * time.Millisecond
	eng.Start(initial)

	_, err := eng.ActivateItem(20, 200)
	if err == nil {
		t.Fatal("expected ActivateItem failure when ClickPoint fails")
	}
	if !strings.Contains(err.Error(), "·") {
		t.Fatalf("R6-P2-04: expected combined primary + rollback error, got %q", err.Error())
	}
}

func TestMenuBarStopBlocksNewAndFollowUpCapture(t *testing.T) {
	// R6 P2-05, R7 P2-04 & R7 P2-08: Valid WS window fixture (StatusWindowLevel=25, PrimaryScreenMaxY=900)
	// with positive pre-Stop capture baseline (channel barrier, zero time.Sleep), in-flight capture
	// interrupted by Stop() (zero panel/image publish), and post-Stop zero-capture verification.
	initial := testSettings()
	initial.Enabled = true
	var captureCalls int32
	publishedCh := make(chan ImageUpdate, 4)
	inFlightEntered := make(chan struct{}, 1)
	releaseInFlight := make(chan struct{})
	blockSecond := int32(0)

	ws := &fakeWindowServer{
		dividerWID: 10,
		snap: WindowServerSnapshot{
			PrimaryScreenMaxY:  900,
			Screens:            []Rect{{X: 0, Y: 0, Width: 1440, Height: 900}},
			DividerWindowID:    10,
			DividerScreenIndex: 0,
			OwnPID:             100,
			HasControl:         true,
			StatusWindowLevel:  25,
			Windows: []RawWindow{
				{ID: 10, PID: 100, Layer: 25, OwnerName: "RockshinOps", RawName: "RockshinOps.MenuBar.Hidden", HasRawName: true, Bounds: Rect{X: 900, Y: 0, Width: 12, Height: 24}},
				{ID: 20, PID: 200, Layer: 25, OwnerName: "AppA", RawName: "A", HasRawName: true, Bounds: Rect{X: 960, Y: 0, Width: 24, Height: 24}},
			},
		},
		captureFn: func(wid uint32, pid int) (string, error) {
			n := atomic.AddInt32(&captureCalls, 1)
			if atomic.LoadInt32(&blockSecond) == 1 && n == 2 {
				inFlightEntered <- struct{}{}
				<-releaseInFlight
			}
			return fmt.Sprintf("data:image/png;base64,CAP_%d", n), nil
		},
	}
	drv := &fakeDriver{
		caps: Capabilities{Supported: true, ScreenRecording: true, Accessibility: true, ControlActive: true, OwnPID: 100},
		ws:   ws,
	}
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "stop-capture.json"), drv, &fakeLayoutStore{}, newFakeHotkeys(), WithImageCallback(func(u ImageUpdate) {
		publishedCh <- u
	}))
	eng.Start(initial)

	// Positive baseline: valid fixture classifies non-empty items and executes CaptureWindowIcon!
	baselineItems := eng.scanItems()
	if len(baselineItems) == 0 {
		t.Fatal("R7-P2-08: expected non-empty classified items for valid WS fixture")
	}
	eng.startCapture(baselineItems, false)
	select {
	case u := <-publishedCh:
		if u.ID != 20 || u.PID != 200 {
			t.Fatalf("unexpected baseline image update: %+v", u)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("R7-P2-08: positive baseline CaptureWindowIcon never published")
	}
	if atomic.LoadInt32(&captureCalls) != 1 {
		t.Fatalf("expected baseline captureCalls=1, got %d", atomic.LoadInt32(&captureCalls))
	}

	// R7-P2-04: Interrupt an in-flight capture with Stop(); verify ZERO post-Stop panel/image publish!
	atomic.StoreInt32(&blockSecond, 1)
	eng.mu.Lock()
	delete(eng.captureAttempts, 20)
	eng.mu.Unlock()
	eng.startCapture(baselineItems, false)
	select {
	case <-inFlightEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for in-flight CaptureWindowIcon")
	}
	drv.mu.Lock()
	panelUpdatesBeforeStop := len(drv.panelImageUpdates)
	drv.mu.Unlock()
	eng.Stop()
	close(releaseInFlight)
	// R8-P2-09: Wait deterministically for the real in-flight capture worker goroutine to exit!
	workersDone := make(chan struct{})
	go func() {
		eng.captureWG.Wait()
		close(workersDone)
	}()
	select {
	case <-workersDone:
	case <-time.After(2 * time.Second):
		t.Fatal("R8-P2-09: timed out waiting for stopped capture worker to exit")
	}

	// Post-Stop readState/startCapture with the exact same valid non-empty items MUST NOT start capture.
	_, _ = eng.readState(true, false)
	eng.startCapture(baselineItems, false)
	eng.captureWG.Wait()
	eng.mu.Lock()
	capturingAfterStop := eng.capturing
	eng.mu.Unlock()
	if capturingAfterStop {
		t.Fatal("R7-P2-04: eng.capturing became true after Stop()")
	}
	if got := atomic.LoadInt32(&captureCalls); got != 2 {
		t.Fatalf("R7-P2-04: expected exactly 2 total captures (1 baseline + 1 in-flight), got %d", got)
	}
	drv.mu.Lock()
	panelUpdatesAfterStop := len(drv.panelImageUpdates)
	drv.mu.Unlock()
	if panelUpdatesAfterStop != panelUpdatesBeforeStop {
		t.Fatalf("R7-P2-04: UpdatePanelButtonImage called after Stop (%d -> %d)", panelUpdatesBeforeStop, panelUpdatesAfterStop)
	}
	select {
	case u := <-publishedCh:
		t.Fatalf("R7-P2-04: publishImage emitted after Stop: %+v", u)
	default:
	}
}

func TestMenuBarThemeFallbackRetriesPerIdentityAfterEmptyGeneration(t *testing.T) {
	// R6 P2-06: If EnsureFallbackIcon returns empty during a dark-mode switch, per-identity fallbackTheme
	// MUST NOT record dark=true so a subsequent dark-mode scan retries instead of stranding the light icon!
	initial := testSettings()
	initial.Enabled = true
	darkCalls := 0
	agent := &fakeAgent{
		snap: AgentSnapshot{
			BarDark: false,
			Slots: []RawAgentSlot{
				{PID: 51, Bundle: "com.example.app", Owner: "App", Identifier: "a", Rect: Rect{X: 1080, Y: 0, Width: 24, Height: 24}},
			},
			RunningApps: []RunningApp{
				{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 51, BundleID: "com.example.app", LocalizedName: "App"},
			},
		},
		fallbackFn: func(req FallbackIconRequest) string {
			if !req.Dark {
				return "data:image/png;base64,LIGHT_ICON"
			}
			darkCalls++
			if darkCalls == 1 {
				return "" // Transient failure on first dark scan!
			}
			return "data:image/png;base64,DARK_ICON"
		},
	}
	drv := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "theme-retry.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())

	items1, _, _, err := eng.scanItemsWithVersion()
	if err != nil || len(items1) == 0 || items1[0].Image != "data:image/png;base64,LIGHT_ICON" {
		t.Fatalf("light scan failed: err=%v items=%+v", err, items1)
	}

	// Switch to dark mode; first attempt returns empty -> light icon remains, dark NOT marked committed.
	agent.mu.Lock()
	agent.snap.BarDark = true
	agent.mu.Unlock()
	_, _, _, _ = eng.scanItemsWithVersion()
	if darkCalls != 1 {
		t.Fatalf("expected 1 dark fallback call, got %d", darkCalls)
	}

	// Second dark scan MUST retry and replace the stale light fallback icon with DARK_ICON!
	items3, _, _, err := eng.scanItemsWithVersion()
	if err != nil || len(items3) == 0 || items3[0].Image != "data:image/png;base64,DARK_ICON" {
		t.Fatalf("R6-P2-06: second dark scan did not retry dark fallback icon (calls=%d items=%+v)", darkCalls, items3)
	}
}

func TestMenuBarStopUnregistersCommittedHotkeys(t *testing.T) {
	// R6 P2-13: Stop() MUST explicitly unregister all committed hotkeys even without a preceding disable SaveSettings.
	initial := testSettings()
	initial.Enabled = true
	initial.ToggleHotkey = "F18"
	initial.SearchHotkey = "F19"
	hk := newFakeHotkeys()
	drv := &fakeDriver{
		caps: Capabilities{Supported: true, Accessibility: true, ControlActive: true, OwnPID: 100},
		ws:   &fakeWindowServer{dividerWID: 10},
	}
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "stop-hotkeys.json"), drv, &fakeLayoutStore{}, hk)
	eng.Start(initial)

	hk.mu.Lock()
	boundBefore := len(hk.bound)
	hk.mu.Unlock()
	if boundBefore != 2 {
		t.Fatalf("expected 2 hotkeys registered after Start, got %d", boundBefore)
	}

	eng.Stop()

	hk.mu.Lock()
	boundAfter := len(hk.bound)
	hk.mu.Unlock()
	if boundAfter != 0 {
		t.Fatalf("R6-P2-13: Stop() leaked %d committed hotkey(s): %v", boundAfter, hk.bound)
	}
}

func TestMenuBarStopHandsOffInFlightWindowServerTempRestore(t *testing.T) {
	// R7 P1-02: Stop() racing while activateWindowServerItem holds e.moving + e.temporary in
	// confirmWindowServerMove MUST return immediately (no main-thread deadlock), keep divider alive
	// for the exiting transaction to restore the icon back to hidden, and ONLY THEN tear down StopUI!
	initial := testSettings()
	initial.Enabled = true
	var seqMu sync.Mutex
	var events []string
	confirmEntered := make(chan struct{}, 1)
	releaseConfirm := make(chan struct{})
	var confirmBlocked int32

	ws := &fakeWindowServer{
		dividerWID: 10,
		clickOK:    true,
		snap: WindowServerSnapshot{
			PrimaryScreenMaxY:  900,
			Screens:            []Rect{{X: 0, Y: 0, Width: 1440, Height: 900}},
			DividerWindowID:    10,
			DividerScreenIndex: 0,
			OwnPID:             100,
			HasControl:         true,
			StatusWindowLevel:  25,
			Windows: []RawWindow{
				{ID: 20, PID: 200, Layer: 25, OwnerName: "HiddenApp", RawName: "Hidden", HasRawName: true, Bounds: Rect{X: 830, Y: 0, Width: 24, Height: 24}},
				{ID: 21, PID: 201, Layer: 25, OwnerName: "HiddenSibling", RawName: "Sibling", HasRawName: true, Bounds: Rect{X: 860, Y: 0, Width: 24, Height: 24}},
				{ID: 10, PID: 100, Layer: 25, OwnerName: "RockshinOps", RawName: "RockshinOps.MenuBar.Hidden", HasRawName: true, Bounds: Rect{X: 900, Y: 0, Width: 12, Height: 24}},
				{ID: 30, PID: 300, Layer: 25, OwnerName: "VisApp", RawName: "Vis", HasRawName: true, Bounds: Rect{X: 960, Y: 0, Width: 24, Height: 24}},
			},
		},
	}
	ws.moveFn = func(plan WindowMovePlan) bool {
		ws.mu.Lock()
		for i := range ws.snap.Windows {
			if ws.snap.Windows[i].ID == 20 {
				ws.snap.Windows[i].Bounds.X = plan.Target.X - 12
			}
		}
		movedX := ws.snap.Windows[0].Bounds.X
		ws.mu.Unlock()
		dir := "to-visible"
		if movedX < 900 {
			dir = "restore-hidden"
		}
		seqMu.Lock()
		events = append(events, dir)
		seqMu.Unlock()
		if dir == "to-visible" {
			atomic.StoreInt32(&confirmBlocked, 1)
		}
		return true
	}
	ws.scanHook = func() {
		if atomic.CompareAndSwapInt32(&confirmBlocked, 1, 2) {
			confirmEntered <- struct{}{}
			<-releaseConfirm
		}
	}

	drv := &fakeDriver{
		caps: Capabilities{Supported: true, Accessibility: true, ControlActive: true, OwnPID: 100},
		ws:   ws,
		stopUIHook: func(uint64) {
			seqMu.Lock()
			events = append(events, "stop-ui")
			seqMu.Unlock()
		},
	}
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "r7-p1-02.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.Start(initial)

	actDone := make(chan error, 1)
	go func() {
		_, err := eng.ActivateItem(20, 200)
		actDone <- err
	}()

	select {
	case <-confirmEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for confirmWindowServerMove scan")
	}

	// Stop() MUST return immediately on the main thread without deadlocking on the blocked goroutine!
	stopDone := make(chan struct{})
	go func() {
		eng.Stop()
		close(stopDone)
	}()
	select {
	case <-stopDone:
	case <-time.After(2 * time.Second):
		t.Fatal("R7-P1-02: Stop() blocked waiting on in-flight WindowServer temporary move")
	}

	// Divider must still be alive until handed-off restoration finishes.
	drv.mu.Lock()
	stopsWhileBlocked := drv.stopCalls
	drv.mu.Unlock()
	if stopsWhileBlocked != 0 {
		t.Fatalf("R7-P1-02: StopUI tore down divider prematurely before handed-off temp restore (stopCalls=%d)", stopsWhileBlocked)
	}

	close(releaseConfirm)
	select {
	case err := <-actDone:
		if err == nil {
			t.Fatal("R7-P1-02: ActivateItem interrupted by Stop() must return non-nil error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ActivateItem exit")
	}

	ws.mu.Lock()
	finalX := ws.snap.Windows[0].Bounds.X
	ws.mu.Unlock()
	if finalX >= 900 {
		t.Fatalf("R7-P1-02: temporary icon stranded in visible section after Stop (final X=%.1f, divider=900)", finalX)
	}
	seqMu.Lock()
	gotEvents := append([]string(nil), events...)
	seqMu.Unlock()
	if len(gotEvents) != 3 || gotEvents[0] != "to-visible" || gotEvents[1] != "restore-hidden" || gotEvents[2] != "stop-ui" {
		t.Fatalf("R7-P1-02: expected exact handoff order [to-visible restore-hidden stop-ui], got %v", gotEvents)
	}
	eng.mu.Lock()
	tempLeft := eng.temporary
	stopped := eng.stopped
	pending := eng.stopState != stopPhaseDone
	eng.mu.Unlock()
	if !stopped || pending || tempLeft != nil {
		t.Fatalf("R7-P1-02: unclean final stop state stopped=%v pending=%v temp=%+v", stopped, pending, tempLeft)
	}
}

func TestMenuBarUserToggleAssessmentBlockedFromWorkspaceSettledPreemption(t *testing.T) {
	// R7 P1-06: While user collapse waits on real async Assessment (wait=true), concurrent
	// workspace-settled MUST defer (never steal assertionGeneration), so Assessment failure
	// cleanly rolls back expanded/menusHidden/ownItems/ArmRehide and only then flushes workspace sync.
	initial := testSettings()
	initial.Enabled = true
	initial.AlwaysHidden = true
	initial.HideAppMenus = true
	initial.RehideDelay = 5

	collapseEntered := make(chan struct{}, 1)
	releaseCollapse := make(chan struct{})
	var collapseCallSeen int32
	var workspaceFlushed atomic.Int32

	agent := &fakeAgent{
		snap: AgentSnapshot{
			Slots: []RawAgentSlot{
				{PID: 51, Bundle: "com.example.always", Owner: "AlwaysApp", Identifier: "a", Rect: Rect{X: 1080, Y: 0, Width: 24, Height: 24}},
				{PID: 52, Bundle: "com.example.hid", Owner: "HidApp", Identifier: "h", Rect: Rect{X: 1120, Y: 0, Width: 24, Height: 24}},
			},
			OwnItems: []OwnStatusItem{
				{AutosaveName: "RockshinOps.MenuBar.Toggle", Toggle: true},
				{AutosaveName: "RockshinOps.MenuBar.Metric", Toggle: false},
			},
			RunningApps: []RunningApp{
				{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 51, BundleID: "com.example.always", LocalizedName: "AlwaysApp"},
				{PID: 52, BundleID: "com.example.hid", LocalizedName: "HidApp"},
			},
		},
	}
	layout := &fakeLayoutStore{data: LayoutData{
		Sections: map[string]string{
			"app:com.example.always": "alwaysHidden",
			"app:com.example.hid":    "hidden",
		},
	}}
	drv := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "r7-p1-06.json"), drv, layout, newFakeHotkeys())
	eng.Start(initial)

	// Expand first (succeeds — AlwaysApp stays hidden so ApplyAssessment runs with wait=true!).
	if _, err := eng.Action("expand"); err != nil {
		t.Fatalf("initial expand failed: %v", err)
	}
	agent.mu.Lock()
	expandWaits := append([]bool(nil), agent.assessWaits...)
	expandTimeout := agent.assessTimeouts[len(agent.assessTimeouts)-1]
	agent.mu.Unlock()
	if len(expandWaits) < 2 || !expandWaits[len(expandWaits)-1] {
		t.Fatalf("R7-P1-06: expected expand ApplyAssessment with wait=true, waits=%v", expandWaits)
	}
	// A slow macOS reply must not be treated as rejection after the short item-move timeout.
	if expandTimeout != eng.assessmentTimeout || expandTimeout <= eng.moveTimeout {
		t.Fatalf("expand assessment timeout = %v, want assessmentTimeout %v (> moveTimeout %v)", expandTimeout, eng.assessmentTimeout, eng.moveTimeout)
	}

	// Next ApplyAssessment (user collapse) blocks and then fails; any post-rollback flush succeeds.
	agent.mu.Lock()
	agent.assessErrFn = func(plan AssessmentPlan) error {
		if atomic.CompareAndSwapInt32(&collapseCallSeen, 0, 1) {
			collapseEntered <- struct{}{}
			<-releaseCollapse
			return errors.New("assessment denied")
		}
		workspaceFlushed.Add(1)
		return nil
	}
	agent.mu.Unlock()

	drv.mu.Lock()
	rehideBefore := drv.rehideArmed
	drv.mu.Unlock()

	collapseDone := make(chan error, 1)
	go func() {
		_, err := eng.Action("collapse")
		collapseDone <- err
	}()

	select {
	case <-collapseEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for collapse ApplyAssessment")
	}

	agent.mu.Lock()
	gensBeforeWS := len(agent.assessGens)
	agent.mu.Unlock()

	// Inject concurrent workspace-settled while user collapse is waiting on Assessment!
	eng.HandleUIEvent(UIEvent{Kind: "workspace-settled"})

	agent.mu.Lock()
	gensDuringCollapse := len(agent.assessGens)
	agent.mu.Unlock()
	if gensDuringCollapse != gensBeforeWS {
		t.Fatalf("R7-P1-06: workspace-settled preempted in-flight user collapse Assessment (%d -> %d)", gensBeforeWS, gensDuringCollapse)
	}

	close(releaseCollapse)
	select {
	case err := <-collapseDone:
		if err == nil {
			t.Fatal("R7-P1-06: denied collapse MUST return non-nil error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for collapse return")
	}

	eng.mu.Lock()
	expanded := eng.expanded
	menusHidden := eng.menusHidden
	eng.mu.Unlock()
	drv.mu.Lock()
	rehideAfter := drv.rehideArmed
	drvMenus := drv.menusHidden
	drv.mu.Unlock()
	if !expanded || !menusHidden || !drvMenus || rehideAfter <= rehideBefore {
		t.Fatalf("R7-P1-06: collapse rollback incomplete (expanded=%v menus=%v drvMenus=%v rehide=%d->%d)",
			expanded, menusHidden, drvMenus, rehideBefore, rehideAfter)
	}
	if workspaceFlushed.Load() == 0 {
		t.Fatal("R7-P1-06: deferred workspace-settled was not flushed after collapse completed")
	}
}

func TestMenuBarSaveSettingsRearmsActiveTemporaryTimerPreservingDeadline(t *testing.T) {
	// R7 P2-01: SaveSettings (both success and conflict rollback) advances lifecycleGeneration and
	// MUST re-register the active temporary reveal timer on the new lifecycle with original token & Deadline.
	now := time.Date(2026, 4, 18, 12, 0, 0, 0, time.UTC)
	initial := testSettings()
	initial.Enabled = true
	initial.TemporaryRevealSeconds = 10
	initial.RevealCheckInterval = 0.25
	initial.ToggleHotkey = "F18"

	agent := &fakeAgent{
		pressOK: true,
		snap: AgentSnapshot{
			Slots: []RawAgentSlot{
				{PID: 51, Bundle: "com.example.hid", Owner: "HidApp", Identifier: "h", Rect: Rect{X: 1080, Y: 0, Width: 24, Height: 24}, ElementHandle: 1},
			},
			RunningApps: []RunningApp{
				{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 51, BundleID: "com.example.hid", LocalizedName: "HidApp"},
			},
		},
	}
	layout := &fakeLayoutStore{data: LayoutData{Sections: map[string]string{"app:com.example.hid": "hidden"}}}
	hk := newFakeHotkeys()
	drv := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "r7-p2-01.json"), drv, layout, hk, WithClock(func() time.Time { return now }))
	eng.Start(initial)

	if _, err := eng.ActivateItem(1, 51); err != nil {
		// Use classified ID from state!
		st, _ := eng.readState(false, false)
		if len(st.Items) == 0 {
			t.Fatal("expected classified hidden item")
		}
		if _, err := eng.ActivateItem(st.Items[0].ID, st.Items[0].PID); err != nil {
			t.Fatalf("ActivateItem failed: %v", err)
		}
	}
	eng.mu.Lock()
	if eng.temporary == nil {
		eng.mu.Unlock()
		t.Fatal("expected active temporary state after revealing hidden icon")
	}
	origToken := eng.temporary.Token
	origDeadline := eng.temporary.Deadline
	origLifecycle := eng.lifecycleGeneration
	eng.mu.Unlock()

	// Advance clock by 4s, then save a normal setting!
	now = now.Add(4 * time.Second)
	updated := initial
	updated.RehideDelay = 12
	if err := eng.SaveSettings(updated); err != nil {
		t.Fatalf("SaveSettings failed: %v", err)
	}
	eng.mu.Lock()
	newLifecycle := eng.lifecycleGeneration
	deadlineAfterSave := eng.temporary.Deadline
	tokenAfterSave := eng.temporary.Token
	eng.mu.Unlock()
	drv.mu.Lock()
	scheduledLC := drv.tempCheckLifecycle
	scheduledTok := drv.tempCheckToken
	scheduledIV := drv.tempCheckInterval
	drv.mu.Unlock()

	if newLifecycle <= origLifecycle {
		t.Fatalf("expected lifecycleGeneration to advance (%d -> %d)", origLifecycle, newLifecycle)
	}
	if scheduledLC != newLifecycle || scheduledTok != origToken || scheduledIV <= 0 {
		t.Fatalf("R7-P2-01: SaveSettings did not rearm temp timer for new lifecycle (got lc=%d tok=%d iv=%v; want lc=%d tok=%d)",
			scheduledLC, scheduledTok, scheduledIV, newLifecycle, origToken)
	}
	if !deadlineAfterSave.Equal(origDeadline) || tokenAfterSave != origToken {
		t.Fatalf("R7-P2-01: SaveSettings mutated temporary Deadline/Token (%v/%d -> %v/%d)",
			origDeadline, origToken, deadlineAfterSave, tokenAfterSave)
	}

	// Now force a SaveSettings failure (hotkey conflict) -> rollback MUST also rearm temp timer on rolled-back lifecycle!
	hk.mu.Lock()
	hk.failKey = "F19"
	hk.mu.Unlock()
	conflict := updated
	conflict.ToggleHotkey = "F19"
	if err := eng.SaveSettings(conflict); err == nil {
		t.Fatal("expected hotkey conflict error")
	}
	eng.mu.Lock()
	rbLifecycle := eng.lifecycleGeneration
	deadlineAfterRB := eng.temporary.Deadline
	eng.mu.Unlock()
	drv.mu.Lock()
	rbScheduledLC := drv.tempCheckLifecycle
	rbScheduledTok := drv.tempCheckToken
	rbScheduledIV := drv.tempCheckInterval
	drv.mu.Unlock()
	if rbScheduledLC != rbLifecycle || rbScheduledTok != origToken || rbScheduledIV <= 0 {
		t.Fatalf("R7-P2-01: SaveSettings rollback did not rearm temp timer (got lc=%d tok=%d iv=%v; want lc=%d tok=%d)",
			rbScheduledLC, rbScheduledTok, rbScheduledIV, rbLifecycle, origToken)
	}
	if !deadlineAfterRB.Equal(origDeadline) {
		t.Fatalf("R7-P2-01: SaveSettings rollback extended Deadline (%v -> %v)", origDeadline, deadlineAfterRB)
	}
}

func TestMenuBarBackgroundAssessmentCallbackCannotClearReturningTemporary(t *testing.T) {
	// R7 P2-02: Background workspace-settled async Assessment G1 completing while restoreTemporaryItem
	// is blocked inside CancelTemporaryCheck MUST NOT clear e.temporary via global returningTempToken!
	initial := testSettings()
	initial.Enabled = true
	initial.AlwaysHidden = true
	initial.RevealCheckInterval = 0.25

	agent := &fakeAgent{
		pressOK: true,
		snap: AgentSnapshot{
			Slots: []RawAgentSlot{
				{PID: 51, Bundle: "com.example.hid", Owner: "HidApp", Identifier: "h", Rect: Rect{X: 1080, Y: 0, Width: 24, Height: 24}, ElementHandle: 1},
				{PID: 52, Bundle: "com.example.other", Owner: "OtherApp", Identifier: "o", Rect: Rect{X: 1120, Y: 0, Width: 24, Height: 24}, ElementHandle: 2},
			},
			RunningApps: []RunningApp{
				{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 51, BundleID: "com.example.hid", LocalizedName: "HidApp"},
				{PID: 52, BundleID: "com.example.other", LocalizedName: "OtherApp"},
			},
		},
	}
	layout := &fakeLayoutStore{data: LayoutData{
		Sections: map[string]string{
			"app:com.example.hid":   "hidden",
			"app:com.example.other": "hidden",
		},
	}}
	drv := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "r7-p2-02.json"), drv, layout, newFakeHotkeys())
	eng.Start(initial)

	st, _ := eng.readState(false, false)
	var hid Item
	for _, it := range st.Items {
		if it.PID == 51 {
			hid = it
		}
	}
	if hid.ID == 0 {
		t.Fatal("missing hidden item 51")
	}
	if _, err := eng.ActivateItem(hid.ID, hid.PID); err != nil {
		t.Fatalf("ActivateItem failed: %v", err)
	}

	// Step 1: Background workspace-settled submits async Assessment G1 while e.temporary is active!
	eng.HandleUIEvent(UIEvent{Kind: "workspace-settled"})
	agent.mu.Lock()
	if len(agent.assessGens) == 0 {
		agent.mu.Unlock()
		t.Fatal("expected workspace-settled Assessment generation")
	}
	bgGen := agent.assessGens[len(agent.assessGens)-1]
	agent.mu.Unlock()

	// Step 2: Fail the real restore Assessment G2, and while restoreTemporaryItem is inside
	// CancelTemporaryCheck (before allocating G2), fire HandleAssessmentResult(bgGen, true)!
	cancelEntered := make(chan struct{}, 1)
	releaseCancel := make(chan struct{})
	var cancelOnce sync.Once
	drv.mu.Lock()
	drv.cancelTempHook = func(tok uint64) {
		if tok != 0 {
			cancelOnce.Do(func() {
				cancelEntered <- struct{}{}
				<-releaseCancel
			})
		}
	}
	drv.mu.Unlock()
	agent.mu.Lock()
	agent.assessErrFn = func(AssessmentPlan) error {
		return errors.New("restore assessment denied")
	}
	agent.mu.Unlock()

	restoreDone := make(chan string, 1)
	go func() {
		restoreDone <- eng.restoreTemporaryItem(false)
	}()
	select {
	case <-cancelEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for CancelTemporaryCheck")
	}

	// Fire background Assessment G1 callback while returningTemporary==true and before G2 is allocated!
	eng.HandleAssessmentResult(bgGen, true)

	eng.mu.Lock()
	tempDuringCancel := eng.temporary
	eng.mu.Unlock()
	if tempDuringCancel == nil {
		close(releaseCancel)
		t.Fatal("R7-P2-02: unrelated background Assessment G1 callback cleared e.temporary!")
	}

	close(releaseCancel)
	if errText := <-restoreDone; errText == "" {
		t.Fatal("expected failed restore error text")
	}
	eng.mu.Lock()
	tempAfterFail := eng.temporary
	returningAfterFail := eng.returningTemporary
	eng.mu.Unlock()
	drv.mu.Lock()
	retryIV := drv.tempCheckInterval
	drv.mu.Unlock()
	if tempAfterFail == nil || returningAfterFail || retryIV <= 0 {
		t.Fatalf("R7-P2-02: failed restore lost temporary retry state (temp=%+v returning=%v retryIV=%v)",
			tempAfterFail, returningAfterFail, retryIV)
	}
}

func TestMenuBarMenusToggleAndFailedShowAllPreserveActiveRehide(t *testing.T) {
	// R7 P2-03: Toggling "menus" while expanded and failing "all" (ScanSlots error) while already
	// expanded MUST both leave an active, token-matching auto-rehide timer intact.
	t.Run("MenusToggleRearmsRehide", func(t *testing.T) {
		initial := testSettings()
		initial.Enabled = true
		initial.RehideDelay = 5
		ws := &fakeWindowServer{dividerWID: 10}
		drv := &fakeDriver{
			caps: Capabilities{Supported: true, Accessibility: true, ControlActive: true, OwnPID: 100},
			ws:   ws,
		}
		eng := NewEngine(initial, filepath.Join(t.TempDir(), "r7-p2-03-menus.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
		eng.Start(initial)
		if _, err := eng.Action("expand"); err != nil {
			t.Fatalf("expand failed: %v", err)
		}
		if _, err := eng.Action("menus"); err != nil {
			t.Fatalf("menus action failed: %v", err)
		}
		drv.mu.Lock()
		tok := drv.lastRehideToken
		drv.mu.Unlock()
		eng.mu.Lock()
		uiGen := eng.uiGeneration
		eng.mu.Unlock()
		if tok.Action != uiGen {
			t.Fatalf("R7-P2-03: menus toggle left stale rehide token (armed=%d current uiGen=%d)", tok.Action, uiGen)
		}
		// Firing rehide with the armed token MUST collapse the expanded bar!
		eng.HandleUIEvent(UIEvent{Kind: "rehide", Lifecycle: tok.Lifecycle, Action: tok.Action})
		eng.mu.Lock()
		stillExpanded := eng.expanded
		eng.mu.Unlock()
		if stillExpanded {
			t.Fatal("R7-P2-03: valid rehide after menus toggle failed to collapse menu bar")
		}
	})

	t.Run("FailedShowAllRollbackRestoresRehide", func(t *testing.T) {
		initial := testSettings()
		initial.Enabled = true
		initial.AlwaysHidden = true
		initial.HideAppMenus = true
		initial.RehideDelay = 5
		agent := &fakeAgent{
			snap: AgentSnapshot{
				Slots: []RawAgentSlot{
					{PID: 51, Bundle: "com.example.always", Owner: "AlwaysApp", Identifier: "a", Rect: Rect{X: 1080, Y: 0, Width: 24, Height: 24}},
				},
				RunningApps: []RunningApp{
					{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
					{PID: 51, BundleID: "com.example.always", LocalizedName: "AlwaysApp"},
				},
			},
		}
		layout := &fakeLayoutStore{data: LayoutData{Sections: map[string]string{"app:com.example.always": "alwaysHidden"}}}
		drv := &fakeDriver{
			caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
			agent: agent,
		}
		eng := NewEngine(initial, filepath.Join(t.TempDir(), "r7-p2-03-all.json"), drv, layout, newFakeHotkeys())
		eng.Start(initial)
		if _, err := eng.Action("expand"); err != nil {
			t.Fatalf("expand failed: %v", err)
		}
		agent.mu.Lock()
		agent.scanErr = errors.New("scan temporarily unavailable")
		agent.mu.Unlock()
		if _, err := eng.Action("all"); err == nil {
			t.Fatal("expected Action(all) error on ScanSlots failure")
		}
		agent.mu.Lock()
		agent.scanErr = nil
		agent.mu.Unlock()

		eng.mu.Lock()
		expanded := eng.expanded
		showingAll := eng.showingAll
		uiGen := eng.uiGeneration
		eng.mu.Unlock()
		drv.mu.Lock()
		tok := drv.lastRehideToken
		drv.mu.Unlock()
		if !expanded || showingAll {
			t.Fatalf("R7-P2-03: failed ShowAll did not restore expanded=true showingAll=false (got %v/%v)", expanded, showingAll)
		}
		if tok.Action != uiGen {
			t.Fatalf("R7-P2-03: failed ShowAll rollback left stale rehide token (armed=%d uiGen=%d)", tok.Action, uiGen)
		}
		// Firing rehide with the restored token MUST collapse cleanly!
		eng.HandleUIEvent(UIEvent{Kind: "rehide", Lifecycle: tok.Lifecycle, Action: tok.Action})
		eng.mu.Lock()
		afterRehide := eng.expanded
		eng.mu.Unlock()
		if afterRehide {
			t.Fatal("R7-P2-03: restored rehide after failed ShowAll did not collapse menu bar")
		}
	})
}

func TestMenuBarSaveSettingsHotkeyRollbackStopDoesNotLeakShortcut(t *testing.T) {
	// R7 P2-07: Old shortcut F18 active -> SaveSettings changes to conflicting F19 -> rollback
	// starts Register("F18") -> concurrent Stop() fires mid-rollback -> F18 MUST be immediately
	// unregistered after rollback Register returns (zero leaked global shortcuts!).
	initial := testSettings()
	initial.Enabled = true
	initial.ToggleHotkey = "F18"

	hk := newFakeHotkeys()
	drv := &fakeDriver{
		caps: Capabilities{Supported: true, Accessibility: true, ControlActive: true, OwnPID: 100},
		ws:   &fakeWindowServer{dividerWID: 10},
	}
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "r7-p2-07.json"), drv, &fakeLayoutStore{}, hk)
	eng.Start(initial)

	hk.mu.Lock()
	hk.failKey = "F19"
	var rollbackOnce sync.Once
	hk.registerHook = func(key string) {
		if key == "F18" {
			rollbackOnce.Do(func() {
				// Simulate Stop() arriving right while registerHotkeys(old) is executing!
				eng.Stop()
			})
		}
	}
	hk.mu.Unlock()

	next := initial
	next.ToggleHotkey = "F19"
	if err := eng.SaveSettings(next); err == nil {
		t.Fatal("expected hotkey conflict error")
	}

	hk.mu.Lock()
	bound := len(hk.bound)
	boundCopy := fmt.Sprintf("%v", hk.bound)
	hk.mu.Unlock()
	if bound != 0 {
		t.Fatalf("R7-P2-07: rollback hotkey registration raced with Stop() and leaked shortcuts: %s", boundCopy)
	}
}

func TestMenuBarR8P1_02StopImmediatelyRevokesNormalClickWhileAllowingOnlyRestoreToken(t *testing.T) {
	// R8-P1-02: Deferred StopForQuit MUST revoke normal synthetic input immediately (rejecting an
	// in-flight ClickPoint carrying the old lifecycleGen), authorize ONLY a unique high-bit restore
	// token for the handed-off restoration, and revoke even that restore token immediately afterward.
	settingsPath := filepath.Join(t.TempDir(), "r8-p1-02.json")
	ws := &fakeWindowServer{
		dividerWID: 10,
		snap: WindowServerSnapshot{
			PrimaryScreenMaxY:  900,
			Screens:            []Rect{{X: 0, Y: 0, Width: 1440, Height: 900}},
			DividerWindowID:    10,
			ToggleWindowID:     12,
			DividerScreenIndex: 0,
			OwnPID:             500,
			HasControl:         true,
			StatusWindowLevel:  25,
			Windows: []RawWindow{
				{ID: 101, PID: 10, Layer: 25, OwnerName: "HiddenApp", Bounds: Rect{X: 850, Y: 0, Width: 24, Height: 24}},
				{ID: 10, PID: 500, Layer: 25, HasRawName: true, RawName: "RockshinOps.MenuBar.Hidden", Bounds: Rect{X: 900, Y: 0, Width: 12, Height: 24}},
				{ID: 12, PID: 500, Layer: 25, HasRawName: true, RawName: "RockshinOps.MenuBar.Control", Bounds: Rect{X: 1100, Y: 0, Width: 24, Height: 24}},
				{ID: 102, PID: 20, Layer: 25, OwnerName: "VisApp", Bounds: Rect{X: 1000, Y: 0, Width: 24, Height: 24}},
			},
		},
	}
	drv := &fakeDriver{
		caps: Capabilities{Supported: true, Accessibility: true, ControlActive: true, OwnPID: 500},
		ws:   ws,
	}
	eng := NewEngine(testDefaultSettings(), settingsPath, drv, &fakeLayoutStore{}, newFakeHotkeys(),
		WithTimings(250*time.Millisecond, time.Millisecond, 10*time.Millisecond, 0))
	eng.Start(testDefaultSettings())

	clickReached := make(chan struct{}, 1)
	releaseClick := make(chan struct{})
	var clickAllowed atomic.Bool
	var deliveredMoveTokens []uint64
	var tokMu sync.Mutex

	ws.moveTokenFn = func(plan WindowMovePlan, token uint64) bool {
		if !drv.inputTokenAllowed(token) {
			return false
		}
		tokMu.Lock()
		deliveredMoveTokens = append(deliveredMoveTokens, token)
		tokMu.Unlock()
		ws.mu.Lock()
		for i := range ws.snap.Windows {
			if ws.snap.Windows[i].ID == plan.WID {
				ws.snap.Windows[i].Bounds.X = plan.Target.X - 12
			}
		}
		ws.mu.Unlock()
		return true
	}
	ws.clickFn = func(p Point, token uint64) bool {
		clickReached <- struct{}{}
		<-releaseClick
		// Native gate check runs AFTER StopForQuit has already revoked normal lifecycle input!
		ok := drv.inputTokenAllowed(token)
		clickAllowed.Store(ok)
		return ok
	}

	actDone := make(chan error, 1)
	go func() {
		_, err := eng.ActivateItem(101, 10)
		actDone <- err
	}()

	select {
	case <-clickReached:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ClickPoint entry")
	}

	// Deferred StopForQuit arrives right after ActivateItem passed Go's check and entered ClickPoint!
	restoreDone := make(chan string, 1)
	pending, _ := eng.StopForQuit(false, func(errText string) { restoreDone <- errText })
	if !pending {
		t.Fatal("expected deferred StopForQuit to return pending=true while WindowServer ActivateItem holds temporary")
	}

	// Immediately after StopForQuit returns, normal lifecycle input MUST already be revoked!
	drv.mu.Lock()
	activeAfterStop := drv.inputGateActive
	restoreTokAfterStop := drv.inputGateRestoreToken
	capStoppedAfterStop := drv.captureStopped
	drv.mu.Unlock()
	if activeAfterStop || restoreTokAfterStop == 0 || !capStoppedAfterStop {
		t.Fatalf("R8-P1-02: StopForQuit did not immediately revoke normal input/capture while authorizing restore token: active=%v restoreTok=%d capStopped=%v",
			activeAfterStop, restoreTokAfterStop, capStoppedAfterStop)
	}

	// Release ClickPoint: its old lifecycleGen MUST be rejected by the native gate, then defer restores via restoreToken!
	close(releaseClick)
	select {
	case errText := <-restoreDone:
		if errText != "" {
			t.Fatalf("deferred restore failed unexpectedly: %s", errText)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for deferred restore completion")
	}
	<-actDone

	if clickAllowed.Load() {
		t.Fatal("R8-P1-02: in-flight normal ClickPoint passed the input gate after StopForQuit!")
	}
	tokMu.Lock()
	tokens := append([]uint64(nil), deliveredMoveTokens...)
	tokMu.Unlock()
	if len(tokens) != 2 || tokens[1] != restoreTokAfterStop {
		t.Fatalf("R8-P1-02: expected restore move to use exact authorized restoreToken=%d, got %v", restoreTokAfterStop, tokens)
	}
	drv.mu.Lock()
	finalRestoreTok := drv.inputGateRestoreToken
	drv.mu.Unlock()
	if finalRestoreTok != 0 {
		t.Fatalf("R8-P1-02: restoreToken must be revoked after restoration completes, got %d", finalRestoreTok)
	}
}

func TestMenuBarR8P1_01FailedStopRestorePreservesAndPersistsMetadata(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "r8-p1-01-fail.json")
	ws := &fakeWindowServer{
		dividerWID: 10,
		snap: WindowServerSnapshot{
			PrimaryScreenMaxY:  900,
			Screens:            []Rect{{X: 0, Y: 0, Width: 1440, Height: 900}},
			DividerWindowID:    10,
			ToggleWindowID:     12,
			DividerScreenIndex: 0,
			OwnPID:             500,
			HasControl:         true,
			StatusWindowLevel:  25,
			Windows: []RawWindow{
				{ID: 101, PID: 10, Layer: 25, OwnerName: "HiddenApp", Bounds: Rect{X: 850, Y: 0, Width: 24, Height: 24}},
				{ID: 10, PID: 500, Layer: 25, HasRawName: true, RawName: "RockshinOps.MenuBar.Hidden", Bounds: Rect{X: 900, Y: 0, Width: 12, Height: 24}},
				{ID: 12, PID: 500, Layer: 25, HasRawName: true, RawName: "RockshinOps.MenuBar.Control", Bounds: Rect{X: 1100, Y: 0, Width: 24, Height: 24}},
				{ID: 102, PID: 20, Layer: 25, OwnerName: "VisApp", Bounds: Rect{X: 1000, Y: 0, Width: 24, Height: 24}},
			},
		},
	}
	drv := &fakeDriver{
		caps: Capabilities{Supported: true, Accessibility: true, ControlActive: true, OwnPID: 500},
		ws:   ws,
	}
	ws.moveTokenFn = func(plan WindowMovePlan, token uint64) bool {
		if !drv.inputTokenAllowed(token) {
			return false
		}
		ws.mu.Lock()
		for i := range ws.snap.Windows {
			if ws.snap.Windows[i].ID == plan.WID {
				ws.snap.Windows[i].Bounds.X = plan.Target.X - 12
			}
		}
		ws.mu.Unlock()
		return true
	}
	ws.clickOK = true
	eng := NewEngine(testDefaultSettings(), settingsPath, drv, &fakeLayoutStore{}, newFakeHotkeys(),
		WithTimings(250*time.Millisecond, time.Millisecond, 10*time.Millisecond, 0))
	eng.Start(testDefaultSettings())

	if _, err := eng.ActivateItem(101, 10); err != nil {
		t.Fatalf("ActivateItem failed: %v", err)
	}
	// Simulate user holding mouse button during Stop so restore cannot move the icon back.
	drv.mu.Lock()
	drv.pressedMouse = true
	drv.mu.Unlock()

	pending, restoreErr := eng.StopForQuit(false, nil)
	if pending {
		t.Fatal("expected synchronous StopForQuit when no move is in flight")
	}
	if restoreErr == "" || eng.LastStopRestoreError() == "" {
		t.Fatal("R8-P1-01: failed restore during Stop must report explicit restore error")
	}
	unrec := eng.UnrecoveredTemporary()
	if unrec == nil || unrec.ID != 101 || unrec.Section != "hidden" {
		t.Fatalf("R8-P1-01: failed Stop restore must preserve UnrecoveredTemporary metadata, got %+v", unrec)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "menu-bar-pending-restore.json"))
	if err != nil || !strings.Contains(string(raw), `"Section":"hidden"`) {
		t.Fatalf("R8-P1-01: failed Stop restore must persist recovery file, raw=%q err=%v", string(raw), err)
	}

	// The next launch still recovers the icon when a menu bar shortcut is already taken.
	relaunchSettings := testDefaultSettings()
	relaunchSettings.ToggleHotkey = "Control+Option+F18"
	hotkeys := newFakeHotkeys()
	hotkeys.failKey = relaunchSettings.ToggleHotkey
	relaunchDrv := &fakeDriver{caps: drv.caps, ws: ws}
	relaunched := NewEngine(relaunchSettings, filepath.Join(dir, "relaunch.json"), relaunchDrv, &fakeLayoutStore{}, hotkeys,
		WithTimings(250*time.Millisecond, time.Millisecond, 10*time.Millisecond, 0))
	relaunched.Start(relaunchSettings)
	defer relaunched.Stop()
	relaunched.mu.Lock()
	startupErr, recovered := relaunched.startupError, relaunched.unrecoveredTemporary
	relaunched.mu.Unlock()
	if startupErr == "" || recovered == nil || recovered.ID != 101 {
		t.Fatalf("shortcut conflict skipped pending icon recovery: startupError=%q recovered=%+v", startupErr, recovered)
	}
}

func TestMenuBarR8P1_03MenusToggleDoesNotSuppressCollapseRollbackOrClobberMenusChoice(t *testing.T) {
	// R8-P1-03: While user collapse waits on Agent Assessment, concurrent Action("menus") advances
	// uiGeneration + menusGeneration ONLY (NOT layoutGeneration). When collapse Assessment fails,
	// collapse MUST still roll back e.expanded=true and re-arm rehide while preserving the user's
	// independent menusHidden choice!
	initial := testSettings()
	initial.Enabled = true
	initial.AlwaysHidden = true
	initial.HideAppMenus = true
	initial.RehideDelay = 5

	collapseEntered := make(chan struct{}, 1)
	releaseCollapse := make(chan struct{})
	var callNum atomic.Int32

	agent := &fakeAgent{
		snap: AgentSnapshot{
			Slots: []RawAgentSlot{
				{PID: 51, Bundle: "com.example.always", Owner: "AlwaysApp", Identifier: "a", Rect: Rect{X: 1080, Y: 0, Width: 24, Height: 24}},
				{PID: 52, Bundle: "com.example.hid", Owner: "HidApp", Identifier: "h", Rect: Rect{X: 1120, Y: 0, Width: 24, Height: 24}},
			},
			OwnItems: []OwnStatusItem{
				{AutosaveName: "RockshinOps.MenuBar.Toggle", Toggle: true},
				{AutosaveName: "RockshinOps.MenuBar.Metric", Toggle: false},
			},
			RunningApps: []RunningApp{
				{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 51, BundleID: "com.example.always", LocalizedName: "AlwaysApp"},
				{PID: 52, BundleID: "com.example.hid", LocalizedName: "HidApp"},
			},
		},
	}
	layout := &fakeLayoutStore{data: LayoutData{
		Sections: map[string]string{
			"app:com.example.always": "alwaysHidden",
			"app:com.example.hid":    "hidden",
		},
	}}
	drv := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "r8-p1-03.json"), drv, layout, newFakeHotkeys())
	eng.Start(initial)

	if _, err := eng.Action("expand"); err != nil {
		t.Fatalf("expand failed: %v", err)
	}
	agent.mu.Lock()
	agent.assessErrFn = func(AssessmentPlan) error {
		if callNum.Add(1) == 1 {
			collapseEntered <- struct{}{}
			<-releaseCollapse
			return errors.New("assessment denied")
		}
		return nil
	}
	agent.mu.Unlock()

	drv.mu.Lock()
	rehideBefore := drv.rehideArmed
	drv.mu.Unlock()

	collapseDone := make(chan error, 1)
	go func() {
		_, err := eng.Action("collapse")
		collapseDone <- err
	}()
	select {
	case <-collapseEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for collapse Assessment")
	}

	// Concurrent independent "menus" toggle while collapse is in flight: flips menusHidden to true!
	if _, err := eng.Action("menus"); err != nil {
		t.Fatalf("concurrent menus toggle failed: %v", err)
	}

	close(releaseCollapse)
	if err := <-collapseDone; err == nil {
		t.Fatal("expected collapse to return Assessment denial error")
	}

	eng.mu.Lock()
	expanded := eng.expanded
	menusHidden := eng.menusHidden
	eng.mu.Unlock()
	drv.mu.Lock()
	rehideAfter := drv.rehideArmed
	drv.mu.Unlock()
	if !expanded {
		t.Fatal("R8-P1-03: concurrent Action(\"menus\") suppressed collapse rollback — e.expanded stayed false!")
	}
	if !menusHidden {
		t.Fatal("R8-P1-03: collapse rollback clobbered user's independent menusHidden=true choice")
	}
	if rehideAfter <= rehideBefore {
		t.Fatalf("R8-P1-03: collapse rollback failed to re-arm rehide (before=%d after=%d)", rehideBefore, rehideAfter)
	}
}

func TestMenuBarR8P2_01SaveSettingsCancelsInFlightCaptureAndAllowsSubsequentRefresh(t *testing.T) {
	// R8-P2-01 & N-P2-04: Ordinary SaveSettings advances lifecycleGeneration; it MUST cancel any running capture
	// batch atomically so e.capturing is never wedged true when the stale capture goroutine exits, MUST drop STALE,
	// MUST publish & cache FRESH, and an independent subsequent Action("refresh") MUST commit THIRD!
	capEntered := make(chan struct{}, 2)
	releaseFirstCap := make(chan struct{})
	var firstCapCount atomic.Int32
	secondCapDone := make(chan struct{}, 2)
	thirdCapDone := make(chan struct{}, 2)

	ws := &fakeWindowServer{
		dividerWID: 10,
		snap: WindowServerSnapshot{
			PrimaryScreenMaxY:  900,
			Screens:            []Rect{{X: 0, Y: 0, Width: 1440, Height: 900}},
			DividerWindowID:    10,
			ToggleWindowID:     12,
			DividerScreenIndex: 0,
			OwnPID:             500,
			HasControl:         true,
			StatusWindowLevel:  25,
			Windows: []RawWindow{
				{ID: 101, PID: 10, Layer: 25, OwnerName: "AppA", Bounds: Rect{X: 1000, Y: 0, Width: 24, Height: 24}},
				{ID: 10, PID: 500, Layer: 25, HasRawName: true, RawName: "RockshinOps.MenuBar.Hidden", Bounds: Rect{X: 900, Y: 0, Width: 12, Height: 24}},
				{ID: 12, PID: 500, Layer: 25, HasRawName: true, RawName: "RockshinOps.MenuBar.Control", Bounds: Rect{X: 1100, Y: 0, Width: 24, Height: 24}},
			},
		},
	}
	ws.captureFn = func(wid uint32, pid int) (string, error) {
		n := firstCapCount.Add(1)
		switch n {
		case 1:
			capEntered <- struct{}{}
			<-releaseFirstCap
			return "data:image/png;base64,STALE", nil
		case 2:
			select {
			case secondCapDone <- struct{}{}:
			default:
			}
			return "data:image/png;base64,FRESH", nil
		default:
			select {
			case thirdCapDone <- struct{}{}:
			default:
			}
			return "data:image/png;base64,THIRD", nil
		}
	}
	drv := &fakeDriver{
		caps: Capabilities{Supported: true, Accessibility: true, ScreenRecording: true, ControlActive: true, OwnPID: 500},
		ws:   ws,
	}
	var pubMu sync.Mutex
	var publishedImages []string
	eng := NewEngine(testDefaultSettings(), filepath.Join(t.TempDir(), "r8-p2-01.json"), drv, &fakeLayoutStore{}, newFakeHotkeys(),
		WithImageCallback(func(img ImageUpdate) {
			pubMu.Lock()
			publishedImages = append(publishedImages, img.Image)
			pubMu.Unlock()
		}))
	eng.Start(testDefaultSettings())

	// Start initial capture batch via Action("refresh").
	if _, err := eng.Action("refresh"); err != nil {
		t.Fatalf("initial refresh failed: %v", err)
	}
	select {
	case <-capEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first capture worker")
	}

	// Ordinary SaveSettings advances lifecycleGeneration while first capture is blocked!
	updated := testDefaultSettings()
	updated.RehideDelay = 8
	if err := eng.SaveSettings(updated); err != nil {
		t.Fatalf("SaveSettings failed: %v", err)
	}

	// Unblock stale first capture and wait for follow-up / new refresh capture to succeed!
	close(releaseFirstCap)
	select {
	case <-secondCapDone:
	case <-time.After(2 * time.Second):
		t.Fatal("R8-P2-01: capture never resumed after SaveSettings advanced lifecycleGeneration")
	}

	// Wait until capture worker finishes committing FRESH and clears e.capturing.
	eng.captureWG.Wait()
	eng.mu.Lock()
	stuck := eng.capturing
	eng.mu.Unlock()
	if stuck {
		t.Fatal("R8-P2-01: e.capturing remained wedged true after stale capture exited")
	}

	// N-P2-04: Prove STALE was dropped and FRESH was actually published AND cached!
	pubMu.Lock()
	gotPub := append([]string(nil), publishedImages...)
	pubMu.Unlock()
	hasFresh := false
	for _, img := range gotPub {
		if img == "data:image/png;base64,STALE" {
			t.Fatalf("N-P2-04: stale pre-SaveSettings capture leaked into published images: %v", gotPub)
		}
		if img == "data:image/png;base64,FRESH" {
			hasFresh = true
		}
	}
	if !hasFresh {
		t.Fatalf("N-P2-04: expected FRESH image published, got %v", gotPub)
	}
	stAfterFresh, err := eng.readState(false, false)
	if err != nil {
		t.Fatalf("readState after FRESH failed: %v", err)
	}
	if len(stAfterFresh.Items) == 0 || stAfterFresh.Items[0].Image != "data:image/png;base64,FRESH" {
		t.Fatalf("N-P2-04: expected FRESH image committed to cache, got items=%+v", stAfterFresh.Items)
	}

	// N-P2-04: An independent subsequent Action("refresh") must run a 3rd capture and commit THIRD!
	if _, err := eng.Action("refresh"); err != nil {
		t.Fatalf("third refresh failed: %v", err)
	}
	select {
	case <-thirdCapDone:
	case <-time.After(2 * time.Second):
		t.Fatal("N-P2-04: independent follow-up Action(refresh) never triggered 3rd capture")
	}
	eng.captureWG.Wait()
	stAfterThird, err := eng.readState(false, false)
	if err != nil {
		t.Fatalf("readState after THIRD failed: %v", err)
	}
	if len(stAfterThird.Items) == 0 || stAfterThird.Items[0].Image != "data:image/png;base64,THIRD" {
		t.Fatalf("N-P2-04: expected THIRD image committed after independent refresh, got items=%+v", stAfterThird.Items)
	}
}

func TestMenuBarR8P2_02StopDrainsInFlightImageBroadcastAndPassesCaptureLifecycleGen(t *testing.T) {
	// R8-P2-02: Capture passes lifecycleGen to native adapter, and StopForQuit waits for any
	// in-flight publishImage callback to return before Stop returns, guaranteeing zero post-Stop broadcasts.
	imgEntered := make(chan struct{}, 1)
	releaseImg := make(chan struct{})
	var postStopCallbacks atomic.Int32
	var stopReturned atomic.Bool

	ws := &fakeWindowServer{
		dividerWID: 10,
		snap: WindowServerSnapshot{
			PrimaryScreenMaxY:  900,
			Screens:            []Rect{{X: 0, Y: 0, Width: 1440, Height: 900}},
			DividerWindowID:    10,
			ToggleWindowID:     12,
			DividerScreenIndex: 0,
			OwnPID:             500,
			HasControl:         true,
			StatusWindowLevel:  25,
			Windows: []RawWindow{
				{ID: 101, PID: 10, Layer: 25, OwnerName: "AppA", Bounds: Rect{X: 1000, Y: 0, Width: 24, Height: 24}},
				{ID: 10, PID: 500, Layer: 25, HasRawName: true, RawName: "RockshinOps.MenuBar.Hidden", Bounds: Rect{X: 900, Y: 0, Width: 12, Height: 24}},
				{ID: 12, PID: 500, Layer: 25, HasRawName: true, RawName: "RockshinOps.MenuBar.Control", Bounds: Rect{X: 1100, Y: 0, Width: 24, Height: 24}},
			},
		},
	}
	drv := &fakeDriver{
		caps: Capabilities{Supported: true, Accessibility: true, ScreenRecording: true, ControlActive: true, OwnPID: 500},
		ws:   ws,
	}
	eng := NewEngine(testDefaultSettings(), filepath.Join(t.TempDir(), "r8-p2-02.json"), drv, &fakeLayoutStore{}, newFakeHotkeys(),
		WithImageCallback(func(ImageUpdate) {
			if stopReturned.Load() {
				postStopCallbacks.Add(1)
			}
			select {
			case imgEntered <- struct{}{}:
				<-releaseImg
			default:
			}
		}))
	eng.Start(testDefaultSettings())

	if _, err := eng.Action("refresh"); err != nil {
		t.Fatalf("refresh failed: %v", err)
	}
	select {
	case <-imgEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for image callback")
	}

	stopDone := make(chan struct{})
	go func() {
		eng.Stop()
		stopReturned.Store(true)
		close(stopDone)
	}()

	// Stop MUST wait for the in-flight publishImage callback to finish!
	select {
	case <-stopDone:
		t.Fatal("R8-P2-02: Stop returned while publishImage callback was still executing!")
	case <-time.After(40 * time.Millisecond):
	}

	close(releaseImg)
	select {
	case <-stopDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not finish after image callback exited")
	}

	if postStopCallbacks.Load() != 0 {
		t.Fatalf("R8-P2-02: observed %d image callbacks after Stop returned", postStopCallbacks.Load())
	}
	ws.mu.Lock()
	gens := append([]uint64(nil), ws.captureGens...)
	ws.mu.Unlock()
	if len(gens) == 0 || gens[0] == 0 {
		t.Fatalf("R8-P2-02: CaptureWindowIcon did not receive non-zero lifecycleGen: %v", gens)
	}
}

func TestMenuBarR8P2_03PreemptedClearAssessmentDoesNotStrandReturningTemporary(t *testing.T) {
	// R8-P2-03: In Agent mode where restoring a temporary icon transitions !plan.Active (ClearAssessment):
	// 1) Workspace-settled sync defers while returningTemporary is active.
	// 2) Even if another strict transaction preempts ClearAssessment mid-flight, restoreTemporaryItem
	//    MUST reset returningTemporary=false and schedule a retry timer instead of stranding!
	initial := testSettings()
	initial.Enabled = true
	initial.AlwaysHidden = false

	clearEntered := make(chan struct{}, 1)
	releaseClear := make(chan struct{})
	var clearHookFired atomic.Int32

	agent := &fakeAgent{
		snap: AgentSnapshot{
			Slots: []RawAgentSlot{
				{PID: 52, Bundle: "com.example.hid", Owner: "HidApp", Identifier: "h", Rect: Rect{X: 1120, Y: 0, Width: 24, Height: 24}},
			},
			OwnItems: []OwnStatusItem{
				{AutosaveName: "RockshinOps.MenuBar.Toggle", Toggle: true},
				{AutosaveName: "RockshinOps.MenuBar.Metric", Toggle: false},
			},
			RunningApps: []RunningApp{
				{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 52, BundleID: "com.example.hid", LocalizedName: "HidApp"},
			},
		},
	}
	// Only RockshinOps' own metric item is hidden — so plan.Active is FALSE (uses ClearAssessment)!
	layout := &fakeLayoutStore{data: LayoutData{
		Sections: map[string]string{
			"own:RockshinOps.MenuBar.Metric": "hidden",
		},
	}}
	drv := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "r8-p2-03.json"), drv, layout, newFakeHotkeys())
	eng.Start(initial)

	// Install temporary state for RockshinOps' own hidden item, then block ClearAssessment during restore.
	eng.mu.Lock()
	eng.temporary = &TemporaryState{
		Token:    77,
		GroupKey: "own:RockshinOps.MenuBar.Metric",
		ItemKey:  "own:RockshinOps.MenuBar.Metric",
		Section:  "hidden",
		Deadline: time.Now().Add(-time.Second),
	}
	eng.mu.Unlock()

	agent.mu.Lock()
	agent.clearHook = func() {
		if clearHookFired.CompareAndSwap(0, 1) {
			clearEntered <- struct{}{}
			<-releaseClear
		}
	}
	agent.mu.Unlock()

	restoreDone := make(chan struct{})
	go func() {
		eng.CheckTemporaryExpiryForToken(77)
		close(restoreDone)
	}()

	select {
	case <-clearEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ClearAssessment")
	}

	// 1. Concurrent workspace-settled MUST defer while returningTemporary is active!
	eng.mu.Lock()
	genBeforeWS := eng.assertionGeneration
	eng.mu.Unlock()
	eng.HandleUIEvent(UIEvent{Kind: "workspace-settled"})
	eng.mu.Lock()
	genAfterWS := eng.assertionGeneration
	pendingWS := eng.pendingWorkspaceSync
	eng.mu.Unlock()
	if genAfterWS != genBeforeWS || !pendingWS {
		t.Fatalf("R8-P2-03: workspace-settled must defer during returningTemporary (gen %d->%d pendingWS=%v)", genBeforeWS, genAfterWS, pendingWS)
	}

	// 2. Simulate an external strict preemption advancing assertionGeneration during ClearAssessment!
	eng.mu.Lock()
	eng.assertionGeneration++
	eng.mu.Unlock()

	close(releaseClear)
	select {
	case <-restoreDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for CheckTemporaryExpiryForToken exit")
	}

	eng.mu.Lock()
	returning := eng.returningTemporary
	tempStillPresent := eng.temporary != nil
	eng.mu.Unlock()
	drv.mu.Lock()
	retryScheduled := drv.tempCheckCalls
	drv.mu.Unlock()
	if returning {
		t.Fatal("R8-P2-03: preempted ClearAssessment left returningTemporary stranded true!")
	}
	if !tempStillPresent || retryScheduled == 0 {
		t.Fatalf("R8-P2-03: preempted ClearAssessment must preserve temporary and schedule retry (temp=%v retries=%d)", tempStillPresent, retryScheduled)
	}
}

func TestMenuBarR8P2_04AgentPressAlreadyVisibleWhileExpandedRearmsRehide(t *testing.T) {
	// R8-P2-04: In Agent mode while expanded with RehideDelay > 0, activating an already-visible icon
	// dismisses the panel (advancing uiGeneration), presses the icon, and MUST re-arm rehide!
	initial := testSettings()
	initial.Enabled = true
	initial.RehideDelay = 5

	agent := &fakeAgent{
		snap: AgentSnapshot{
			Slots: []RawAgentSlot{
				{PID: 51, Bundle: "com.example.vis", Owner: "VisApp", Identifier: "v", Rect: Rect{X: 1120, Y: 0, Width: 24, Height: 24}},
				{PID: 52, Bundle: "com.example.hid", Owner: "HidApp", Identifier: "h", Rect: Rect{X: 1080, Y: 0, Width: 24, Height: 24}},
			},
			OwnItems: []OwnStatusItem{
				{AutosaveName: "RockshinOps.MenuBar.Toggle", Toggle: true},
			},
			RunningApps: []RunningApp{
				{PID: 100, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 51, BundleID: "com.example.vis", LocalizedName: "VisApp"},
				{PID: 52, BundleID: "com.example.hid", LocalizedName: "HidApp"},
			},
		},
		pressOK: true,
	}
	layout := &fakeLayoutStore{data: LayoutData{
		Sections: map[string]string{
			"app:com.example.vis": "visible",
			"app:com.example.hid": "hidden",
		},
	}}
	drv := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "r8-p2-04.json"), drv, layout, newFakeHotkeys())
	eng.Start(initial)

	state, err := eng.Action("expand")
	if err != nil {
		t.Fatalf("expand failed: %v", err)
	}
	var visItem Item
	for _, it := range state.Items {
		if it.Owner == "VisApp" {
			visItem = it
			break
		}
	}
	if visItem.ID == 0 {
		t.Fatalf("could not find VisApp in state items: %+v", state.Items)
	}

	drv.mu.Lock()
	rehideBefore := drv.rehideArmed
	drv.mu.Unlock()

	if _, err := eng.ActivateItem(visItem.ID, visItem.PID); err != nil {
		t.Fatalf("ActivateItem on visible item failed: %v", err)
	}

	drv.mu.Lock()
	rehideAfter := drv.rehideArmed
	uiGenNow := drv.uiGen
	lastRehideTok := drv.lastRehideToken
	drv.mu.Unlock()
	if rehideAfter <= rehideBefore || lastRehideTok.Action != uiGenNow {
		t.Fatalf("R8-P2-04: activating already-visible icon while expanded must re-arm rehide with fresh token (before=%d after=%d lastTok=%+v uiGen=%d)",
			rehideBefore, rehideAfter, lastRehideTok, uiGenNow)
	}
}

func TestMenuBarR8P1_03ConcurrentCollapseRollbackUsesCommittedBaseline(t *testing.T) {
	// R8-P1-03: While bar is committed expanded=true (with HideAppMenus=true), two concurrent collapse
	// attempts both fail assessment. The second collapse MUST capture rollback baseline from committedExpanded
	// (true), NOT from the first collapse's uncommitted optimistic expanded=false!
	cfg := testDefaultSettings()
	cfg.HideAppMenus = true
	cfg.RehideDelay = 12
	var assessCalls atomic.Int32
	firstEntered := make(chan struct{}, 1)
	releaseFirst := make(chan struct{})
	secondEntered := make(chan struct{}, 1)
	releaseSecond := make(chan struct{})

	agent := &fakeAgent{
		snap: AgentSnapshot{
			Slots: []RawAgentSlot{
				{PID: 51, Bundle: "com.test.a", Owner: "AppA", Identifier: "a", Rect: Rect{X: 1000, Y: 0, Width: 24, Height: 24}},
			},
			OwnItems: []OwnStatusItem{
				{AutosaveName: "RockshinOps.MenuBar.Toggle", Toggle: true},
			},
			RunningApps: []RunningApp{
				{PID: 500, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 51, BundleID: "com.test.a", LocalizedName: "AppA"},
			},
		},
	}
	drv := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 500, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	layout := &fakeLayoutStore{data: LayoutData{
		Sections: map[string]string{"app:com.test.a": "hidden"},
	}}
	eng := NewEngine(cfg, filepath.Join(t.TempDir(), "r8-p1-03-concurrent-collapse.json"), drv, layout, newFakeHotkeys())
	eng.Start(cfg)

	if _, err := eng.Action("expand"); err != nil {
		t.Fatalf("expand failed: %v", err)
	}
	eng.mu.Lock()
	if !eng.expanded || !eng.committedExpanded || !eng.committedMenusHidden {
		eng.mu.Unlock()
		t.Fatalf("expected committed expanded+menusHidden after expand, got exp=%v/%v menus=%v/%v",
			eng.expanded, eng.committedExpanded, eng.menusHidden, eng.committedMenusHidden)
	}
	eng.mu.Unlock()

	// Make both concurrent collapse assessments block and then fail!
	agent.mu.Lock()
	agent.assessErrFn = func(AssessmentPlan) error {
		n := assessCalls.Add(1)
		if n == 1 {
			firstEntered <- struct{}{}
			<-releaseFirst
		} else if n == 2 {
			secondEntered <- struct{}{}
			<-releaseSecond
		}
		return errors.New("agent busy")
	}
	agent.mu.Unlock()

	done1 := make(chan error, 1)
	done2 := make(chan error, 1)
	go func() {
		_, err := eng.Action("collapse")
		done1 <- err
	}()
	select {
	case <-firstEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first collapse assessment")
	}

	// Start second concurrent collapse while first is blocked in assessment (e.expanded is optimistically false!).
	go func() {
		_, err := eng.Action("collapse")
		done2 <- err
	}()
	select {
	case <-secondEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for second collapse assessment")
	}

	close(releaseFirst)
	close(releaseSecond)
	<-done1
	<-done2

	eng.mu.Lock()
	gotExpanded := eng.expanded
	gotMenusHidden := eng.menusHidden
	eng.mu.Unlock()
	if !gotExpanded || !gotMenusHidden {
		t.Fatalf("R8-P1-03: concurrent failed collapses corrupted rollback state! want expanded=true menusHidden=true, got expanded=%v menusHidden=%v",
			gotExpanded, gotMenusHidden)
	}
	drv.mu.Lock()
	rehideArmed := drv.rehideArmed
	drv.mu.Unlock()
	if rehideArmed < 2 {
		t.Fatalf("R8-P1-03: expected rollback to re-arm rehide after failed concurrent collapse, got rehideArmed=%d", rehideArmed)
	}
}

func TestMenuBarR8P2_04ShowingAllAlwaysHiddenNoTemporaryAndTempExpiryRearmsRehide(t *testing.T) {
	// R8-P2-04:
	// 1) When expanded with showingAll=true, alwaysHidden icons are already visible -> ActivateItem MUST NOT
	//    create a temporary reveal and MUST keep rehide armed.
	// 2) When expanded with showingAll=false and AlwaysHidden=true, ActivateItem on an alwaysHidden icon
	//    creates a temporary reveal -> when that temporary reveal expires while still expanded,
	//    CheckTemporaryExpiryForToken MUST re-arm rehide so the expanded bar never stays stuck open!
	cfg := testDefaultSettings()
	cfg.AlwaysHidden = true
	cfg.RehideDelay = 10
	agent := &fakeAgent{
		pressOK: true,
		snap: AgentSnapshot{
			Slots: []RawAgentSlot{
				{PID: 30, Bundle: "com.test.ah", Owner: "AHApp", Identifier: "ah", Rect: Rect{X: 980, Y: 0, Width: 24, Height: 24}},
			},
			OwnItems: []OwnStatusItem{
				{AutosaveName: "RockshinOps.MenuBar.Toggle", Toggle: true},
			},
			RunningApps: []RunningApp{
				{PID: 500, BundleID: "com.rockshin.ops", LocalizedName: "RockshinOps"},
				{PID: 30, BundleID: "com.test.ah", LocalizedName: "AHApp"},
			},
		},
	}
	drv := &fakeDriver{
		caps:  Capabilities{Supported: true, AgentLayout: true, Accessibility: true, ControlActive: true, OwnPID: 500, OwnBundleID: "com.rockshin.ops"},
		agent: agent,
	}
	store := &fakeLayoutStore{
		data: LayoutData{
			Sections: map[string]string{"app:com.test.ah": "alwaysHidden"},
		},
	}
	eng := NewEngine(cfg, filepath.Join(t.TempDir(), "r8-p2-04-showingall.json"), drv, store, newFakeHotkeys())
	eng.Start(cfg)

	st, err := eng.Action("all")
	if err != nil {
		t.Fatalf("Action(all) failed: %v", err)
	}
	var ahItem Item
	for _, it := range st.Items {
		if it.PID == 30 {
			ahItem = it
			break
		}
	}
	if ahItem.ID == 0 {
		t.Fatalf("could not find AHApp in items: %+v", st.Items)
	}

	drv.mu.Lock()
	rehideBeforeAllClick := drv.rehideArmed
	drv.mu.Unlock()

	if _, err := eng.ActivateItem(ahItem.ID, ahItem.PID); err != nil {
		t.Fatalf("ActivateItem(AHApp) during showingAll failed: %v", err)
	}
	eng.mu.Lock()
	tempDuringShowingAll := eng.temporary != nil
	eng.mu.Unlock()
	if tempDuringShowingAll {
		t.Fatal("R8-P2-04: ActivateItem on alwaysHidden icon while showingAll=true erroneously created temporary reveal")
	}
	drv.mu.Lock()
	rehideAfterAllClick := drv.rehideArmed
	drv.mu.Unlock()
	if rehideAfterAllClick <= rehideBeforeAllClick {
		t.Fatalf("R8-P2-04: expected rehide re-armed after clicking already-visible alwaysHidden icon in showingAll (before=%d after=%d)",
			rehideBeforeAllClick, rehideAfterAllClick)
	}

	// Part 2: Collapse, then expand WITHOUT showingAll -> activating alwaysHidden enters temporary reveal,
	// and when temporary reveal expires while still expanded, CheckTemporaryExpiryForToken MUST re-arm rehide!
	if _, err := eng.Action("collapse"); err != nil {
		t.Fatalf("collapse failed: %v", err)
	}
	if _, err := eng.Action("expand"); err != nil {
		t.Fatalf("expand failed: %v", err)
	}
	if _, err := eng.ActivateItem(ahItem.ID, ahItem.PID); err != nil {
		t.Fatalf("ActivateItem(AHApp) while expanded (showingAll=false) failed: %v", err)
	}
	var tok, life uint64
	eng.mu.Lock()
	if eng.temporary == nil {
		eng.mu.Unlock()
		t.Fatal("expected temporary reveal when activating alwaysHidden while expanded without showingAll")
	}
	eng.temporary.Deadline = eng.now().Add(-time.Second)
	tok = eng.temporary.Token
	life = eng.lifecycleGeneration
	eng.mu.Unlock()

	drv.mu.Lock()
	rehideBeforeExpiry := drv.rehideArmed
	drv.mu.Unlock()

	eng.HandleUIEvent(UIEvent{Kind: "temporary-check", Lifecycle: life, Action: tok})

	eng.mu.Lock()
	stillTemp := eng.temporary != nil
	stillExpanded := eng.expanded
	eng.mu.Unlock()
	if stillTemp || !stillExpanded {
		t.Fatalf("expected temporary cleared while remaining expanded, got temp=%v expanded=%v", stillTemp, stillExpanded)
	}
	drv.mu.Lock()
	rehideAfterExpiry := drv.rehideArmed
	drv.mu.Unlock()
	if rehideAfterExpiry <= rehideBeforeExpiry {
		t.Fatalf("R8-P2-04: temporary expiry while expanded failed to re-arm rehide (before=%d after=%d)",
			rehideBeforeExpiry, rehideAfterExpiry)
	}
}

func TestMenuBarStopSessionEndingRaceNeverDeletesPersistedTempRestore(t *testing.T) {
	// R11-P1-4: If SessionEnding preempts an in-flight restore (either async finalizePendingStopTeardown
	// OR synchronous StopForQuit) and writes menu-bar-pending-restore.json, the superseded restore path
	// finishing later MUST NOT delete the freshly persisted record!
	for _, tc := range []struct {
		name  string
		async bool
	}{
		{"async_finalizePendingStopTeardown", true},
		{"sync_StopForQuit", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settingsPath := filepath.Join(t.TempDir(), "menubar.json")
			restoreEntered := make(chan struct{})
			releaseRestore := make(chan struct{})
			moveEntered := make(chan struct{})
			releaseMove := make(chan struct{})
			moveCalls := 0
			var ws *fakeWindowServer
			ws = &fakeWindowServer{
				dividerWID: 10,
				clickOK:    true,
				snap: WindowServerSnapshot{
					PrimaryScreenMaxY:  900,
					Screens:            []Rect{{X: 0, Y: 0, Width: 1440, Height: 900}},
					DividerWindowID:    10,
					ToggleWindowID:     12,
					DividerScreenIndex: 0,
					OwnPID:             100,
					HasControl:         true,
					StatusWindowLevel:  25,
					Windows: []RawWindow{
						{ID: 10, PID: 100, Layer: 25, OwnerName: "RockshinOps", RawName: "RockshinOps.MenuBar.Hidden", HasRawName: true, Bounds: Rect{X: 900, Y: 0, Width: 12, Height: 24}},
						{ID: 12, PID: 100, Layer: 25, OwnerName: "RockshinOps", RawName: "RockshinOps.MenuBar.Control", HasRawName: true, Bounds: Rect{X: 1100, Y: 0, Width: 24, Height: 24}},
						{ID: 201, PID: 201, Layer: 25, OwnerName: "VisApp", RawName: "Vis", HasRawName: true, Bounds: Rect{X: 1000, Y: 0, Width: 24, Height: 24}},
						{ID: 202, PID: 202, Layer: 25, OwnerName: "HidApp", RawName: "Hid", HasRawName: true, Bounds: Rect{X: 850, Y: 0, Width: 24, Height: 24}},
					},
				},
				moveFn: func(plan WindowMovePlan) bool {
					moveCalls++
					ws.mu.Lock()
					for i := range ws.snap.Windows {
						if ws.snap.Windows[i].ID == plan.WID {
							ws.snap.Windows[i].Bounds.X = plan.Target.X - 12
						}
					}
					ws.mu.Unlock()
					if tc.async && moveCalls == 1 {
						// ActivateItem is revealing 202 temporarily; pause here so StopForQuit(false) defers!
						close(moveEntered)
						<-releaseMove
						return true
					}
					// Restore move (stopPhaseRestoring): pause inside DeliverMoveGesture so SessionEnding preempts us!
					close(restoreEntered)
					<-releaseRestore
					return true
				},
			}
			drv := &fakeDriver{
				caps: Capabilities{Supported: true, Accessibility: true, ScreenRecording: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
				ws:   ws,
			}
			initial := testSettings()
			initial.Enabled = true
			eng := NewEngine(initial, settingsPath, drv, &fakeLayoutStore{}, newFakeHotkeys())
			eng.Start(initial)

			var bgDone chan struct{}
			if tc.async {
				bgDone = make(chan struct{})
				actErrCh := make(chan error, 1)
				go func() {
					defer close(bgDone)
					_, err := eng.ActivateItem(202, 202)
					actErrCh <- err
				}()
				select {
				case <-moveEntered:
				case err := <-actErrCh:
					t.Fatalf("ActivateItem exited before entering DeliverMoveGesture: err=%v", err)
				case <-time.After(2 * time.Second):
					t.Fatal("timed out waiting for ActivateItem to enter DeliverMoveGesture")
				}
				pending, _ := eng.StopForQuit(false, nil)
				if !pending {
					t.Fatal("expected pending=true while activation is in-flight")
				}
				close(releaseMove)
			} else {
				// Plant 202 temporarily revealed in visible area for synchronous StopForQuit(false) restore!
				ws.mu.Lock()
				ws.snap.Windows[3].Bounds.X = 1040
				ws.mu.Unlock()
				eng.mu.Lock()
				eng.temporary = &TemporaryState{ID: 202, PID: 202, Section: "hidden", Token: 1, Deadline: time.Now().Add(time.Minute)}
				eng.mu.Unlock()
				bgDone = make(chan struct{})
				go func() {
					defer close(bgDone)
					_, _ = eng.StopForQuit(false, nil)
				}()
			}

			// Wait until the background restore is inside DeliverMove (stopPhaseRestoring), BEFORE clearing file!
			select {
			case <-restoreEntered:
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for restore to enter DeliverMoveGesture")
			}

			// Now OS SessionEnding arrives on the main thread, persists menu-bar-pending-restore.json, and tears down!
			pending, restoreErr := eng.StopForQuit(true, nil)
			if pending || restoreErr == "" {
				t.Fatalf("expected SessionEnding to finish synchronously with unrecovered error, got pending=%v err=%q", pending, restoreErr)
			}
			pendingPath := eng.temporaryRestorePath()
			if _, err := os.Stat(pendingPath); err != nil {
				t.Fatalf("expected SessionEnding to persist %s, err=%v", pendingPath, err)
			}

			// Release the preempted background restore (which returns success!).
			// It MUST NOT delete SessionEnding's freshly persisted menu-bar-pending-restore.json!
			close(releaseRestore)
			<-bgDone

			raw, err := os.ReadFile(pendingPath)
			if err != nil {
				t.Fatalf("R11-P1-4: preempted restore deleted SessionEnding's menu-bar-pending-restore.json! err=%v", err)
			}
			if !strings.Contains(string(raw), `"ID":202`) {
				t.Fatalf("R11-P1-4: unexpected pending restore content: %q", string(raw))
			}
		})
	}
}

func TestMenuBarStartConcurrentWithBlockedStopTeardownIsolatedByEpoch(t *testing.T) {
	// R11-P2-2: Start() called while an earlier StopForQuit is still blocked inside native StopUI
	// MUST isolate the new lifecycle by stopSeq/lifecycleGeneration so old completeStopTeardown
	// cannot corrupt the new lifecycle into stopPhaseDone or steal its waiters!
	stopUIEntered := make(chan struct{})
	releaseOldStopUI := make(chan struct{})
	var stopMu sync.Mutex
	stopCalls := 0
	drv := &fakeDriver{
		caps: Capabilities{Supported: true, Accessibility: true, ScreenRecording: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		ws:   &fakeWindowServer{dividerWID: 10, clickOK: true},
		stopUIHook: func(uint64) {
			stopMu.Lock()
			stopCalls++
			call := stopCalls
			stopMu.Unlock()
			if call == 1 {
				close(stopUIEntered)
				<-releaseOldStopUI
			}
		},
	}
	initial := testSettings()
	initial.Enabled = true
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "epoch.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.Start(initial)

	// Trigger Stop #1 in a goroutine — blocks inside StopUI (stopPhaseTearingDown).
	oldStopDone := make(chan struct{})
	go func() {
		defer close(oldStopDone)
		_, _ = eng.StopForQuit(false, nil)
	}()
	<-stopUIEntered

	// Register an ordinary waiter on Stop #1 while it is tearing down.
	oldWaiterFired := make(chan string, 1)
	pending, _ := eng.StopForQuit(false, func(err string) { oldWaiterFired <- err })
	if !pending {
		t.Fatal("expected pending=true while Stop #1 is inside StopUI")
	}

	// Concurrently start Lifecycle #2 while Stop #1 is STILL blocked inside StopUI!
	eng.Start(initial)

	// Now release Stop #1's blocked StopUI!
	close(releaseOldStopUI)
	<-oldStopDone

	// 1) Old waiter from Stop #1 must fire cleanly once old StopUI returns.
	select {
	case <-oldWaiterFired:
	case <-time.After(time.Second):
		t.Fatal("R11-P2-2: retired waiter from Stop #1 did not fire after old StopUI completed")
	}

	// 2) Lifecycle #2 MUST remain running (stopped==false, stopState==stopPhaseNone) — NOT corrupted!
	eng.mu.Lock()
	stoppedAfterOld := eng.stopped
	phaseAfterOld := eng.stopState
	eng.mu.Unlock()
	if stoppedAfterOld || phaseAfterOld != stopPhaseNone {
		t.Fatalf("R11-P2-2: stale Stop #1 teardown corrupted Lifecycle #2! stopped=%v stopState=%v", stoppedAfterOld, phaseAfterOld)
	}

	// 3) Stopping Lifecycle #2 MUST execute a fresh StopUI teardown (stopCalls == 2)!
	if pending2, err2 := eng.StopForQuit(false, nil); pending2 || err2 != "" {
		t.Fatalf("R11-P2-2: Stop #2 failed: pending=%v err=%q", pending2, err2)
	}
	stopMu.Lock()
	finalCalls := stopCalls
	stopMu.Unlock()
	if finalCalls != 2 {
		t.Fatalf("R11-P2-2: expected fresh StopUI teardown on Lifecycle #2 (2 calls), got %d", finalCalls)
	}
}

func TestMenuBarRestoreScanShortCircuitRaceNeverDeletesSessionEndingRecord(t *testing.T) {
	// R12-P1-B: If a background StopForQuit restore scans a snapshot where the temporary icon is
	// transiently absent and pauses inside/after Scan(), and SessionEnding preempts and persists
	// menu-bar-pending-restore.json, the stale short-circuit branch MUST NOT delete the file or
	// clear eng.unrecoveredTemporary!
	scanEntered := make(chan struct{})
	releaseScan := make(chan struct{})
	var hookArmed atomic.Bool
	var hookFired atomic.Bool
	ws := &fakeWindowServer{
		dividerWID: 10,
		clickOK:    true,
		snap: WindowServerSnapshot{
			PrimaryScreenMaxY:  900,
			Screens:            []Rect{{X: 0, Y: 0, Width: 1440, Height: 900}},
			DividerWindowID:    10,
			ToggleWindowID:     12,
			DividerScreenIndex: 0,
			OwnPID:             100,
			HasControl:         true,
			StatusWindowLevel:  25,
			Windows: []RawWindow{
				{ID: 10, PID: 100, Layer: 25, OwnerName: "RockshinOps", RawName: "RockshinOps.MenuBar.Hidden", HasRawName: true, Bounds: Rect{X: 900, Y: 0, Width: 12, Height: 24}},
				{ID: 12, PID: 100, Layer: 25, OwnerName: "RockshinOps", RawName: "RockshinOps.MenuBar.Control", HasRawName: true, Bounds: Rect{X: 1100, Y: 0, Width: 24, Height: 24}},
				{ID: 201, PID: 201, Layer: 25, OwnerName: "VisApp", RawName: "Vis", HasRawName: true, Bounds: Rect{X: 1000, Y: 0, Width: 24, Height: 24}},
			},
		},
		scanHook: func() {
			if hookArmed.Load() && hookFired.CompareAndSwap(false, true) {
				close(scanEntered)
				<-releaseScan
			}
		},
	}
	drv := &fakeDriver{
		caps: Capabilities{Supported: true, Accessibility: true, ScreenRecording: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		ws:   ws,
	}
	settingsPath := filepath.Join(t.TempDir(), "menubar-r12-p1-b.json")
	initial := testSettings()
	initial.Enabled = true
	eng := NewEngine(initial, settingsPath, drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.Start(initial)

	// Plant an active temporary hidden icon 202 (absent from the transient Scan snapshot above!).
	eng.mu.Lock()
	eng.temporary = &TemporaryState{ID: 202, PID: 202, Section: "hidden", Token: 7, Deadline: time.Now().Add(time.Minute)}
	eng.mu.Unlock()
	hookArmed.Store(true)

	bgDone := make(chan struct{})
	go func() {
		defer close(bgDone)
		_, _ = eng.StopForQuit(false, nil)
	}()
	select {
	case <-scanEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for restore Scan")
	}

	// SessionEnding preempts on the main thread and writes menu-bar-pending-restore.json!
	pending, restoreErr := eng.StopForQuit(true, nil)
	if pending || restoreErr == "" {
		t.Fatalf("expected SessionEnding sync failure error, got pending=%v err=%q", pending, restoreErr)
	}
	pendingPath := eng.temporaryRestorePath()
	if _, err := os.Stat(pendingPath); err != nil {
		t.Fatalf("expected SessionEnding to write %s: %v", pendingPath, err)
	}

	// Release the stale Scan returning !exists (short-circuit path in restoreTemporaryItemOpts).
	close(releaseScan)
	<-bgDone

	raw, err := os.ReadFile(pendingPath)
	if err != nil {
		t.Fatalf("R12-P1-B: stale scan short-circuit deleted SessionEnding's menu-bar-pending-restore.json! err=%v", err)
	}
	if !strings.Contains(string(raw), `"ID":202`) {
		t.Fatalf("R12-P1-B: unexpected pending restore content: %q", string(raw))
	}
	eng.mu.Lock()
	unrec := eng.unrecoveredTemporary
	eng.mu.Unlock()
	if unrec == nil || unrec.ID != 202 {
		t.Fatalf("R12-P1-B: stale scan short-circuit cleared eng.unrecoveredTemporary! got %+v", unrec)
	}
}

func TestMenuBarStartSupersedesWaitingOpAndRestoringWaiters(t *testing.T) {
	// R12-P2-C: When Start() supersedes a StopForQuit in stopPhaseWaitingOp OR stopPhaseRestoring,
	// registered Stop waiters MUST still fire exactly once after the old op/restore finishes,
	// while the newly started Lifecycle #2 remains active and uncorrupted.
	for _, phase := range []string{"waitingOp", "restoring"} {
		t.Run(phase, func(t *testing.T) {
			entered := make(chan struct{})
			release := make(chan struct{})
			var ws *fakeWindowServer
			ws = &fakeWindowServer{
				dividerWID: 10,
				clickOK:    true,
				snap: WindowServerSnapshot{
					PrimaryScreenMaxY:  900,
					Screens:            []Rect{{X: 0, Y: 0, Width: 1440, Height: 900}},
					DividerWindowID:    10,
					ToggleWindowID:     12,
					DividerScreenIndex: 0,
					OwnPID:             100,
					HasControl:         true,
					StatusWindowLevel:  25,
					Windows: []RawWindow{
						{ID: 10, PID: 100, Layer: 25, OwnerName: "RockshinOps", RawName: "RockshinOps.MenuBar.Hidden", HasRawName: true, Bounds: Rect{X: 900, Y: 0, Width: 12, Height: 24}},
						{ID: 12, PID: 100, Layer: 25, OwnerName: "RockshinOps", RawName: "RockshinOps.MenuBar.Control", HasRawName: true, Bounds: Rect{X: 1100, Y: 0, Width: 24, Height: 24}},
						{ID: 201, PID: 201, Layer: 25, OwnerName: "VisApp", RawName: "Vis", HasRawName: true, Bounds: Rect{X: 1000, Y: 0, Width: 24, Height: 24}},
						{ID: 202, PID: 202, Layer: 25, OwnerName: "HidApp", RawName: "Hid", HasRawName: true, Bounds: Rect{X: 850, Y: 0, Width: 24, Height: 24}},
					},
				},
				moveFn: func(plan WindowMovePlan) bool {
					close(entered)
					<-release
					ws.mu.Lock()
					for i := range ws.snap.Windows {
						if ws.snap.Windows[i].ID == plan.WID {
							ws.snap.Windows[i].Bounds.X = plan.Target.X - 12
						}
					}
					ws.mu.Unlock()
					return true
				},
			}
			drv := &fakeDriver{
				caps: Capabilities{Supported: true, Accessibility: true, ScreenRecording: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
				ws:   ws,
			}
			initial := testSettings()
			initial.Enabled = true
			eng := NewEngine(initial, filepath.Join(t.TempDir(), "waiters.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
			eng.Start(initial)

			oldDone := make(chan struct{})
			waiterCh := make(chan string, 2)
			if phase == "waitingOp" {
				go func() {
					defer close(oldDone)
					_, _ = eng.ActivateItem(202, 202)
				}()
				<-entered
				pending, _ := eng.StopForQuit(false, func(err string) { waiterCh <- err })
				if !pending {
					t.Fatal("expected pending=true in stopPhaseWaitingOp")
				}
			} else {
				ws.mu.Lock()
				ws.snap.Windows[3].Bounds.X = 1040
				ws.mu.Unlock()
				eng.mu.Lock()
				eng.temporary = &TemporaryState{ID: 202, PID: 202, Section: "hidden", Token: 1, Deadline: time.Now().Add(time.Minute)}
				eng.mu.Unlock()
				go func() {
					defer close(oldDone)
					_, _ = eng.StopForQuit(false, nil)
				}()
				<-entered
				pending, _ := eng.StopForQuit(false, func(err string) { waiterCh <- err })
				if !pending {
					t.Fatal("expected pending=true in stopPhaseRestoring")
				}
			}

			// Start Lifecycle #2 while Lifecycle #1 is still in waitingOp / restoring!
			eng.Start(initial)
			select {
			case <-waiterCh:
				t.Fatalf("R12-P2-C (%s): waiter fired prematurely before old op/restore exited!", phase)
			case <-time.After(30 * time.Millisecond):
			}

			// Release old op/restore: retired waiter MUST fire exactly once, and Lifecycle #2 MUST remain running!
			close(release)
			<-oldDone
			select {
			case <-waiterCh:
			case <-time.After(time.Second):
				t.Fatalf("R12-P2-C (%s): retired waiter was lost when Start() superseded Stop!", phase)
			}
			select {
			case <-waiterCh:
				t.Fatalf("R12-P2-C (%s): retired waiter fired more than once!", phase)
			case <-time.After(30 * time.Millisecond):
			}
			eng.mu.Lock()
			stopped := eng.stopped
			stPhase := eng.stopState
			eng.mu.Unlock()
			if stopped || stPhase != stopPhaseNone {
				t.Fatalf("R12-P2-C (%s): Lifecycle #2 corrupted! stopped=%v phase=%v", phase, stopped, stPhase)
			}
		})
	}
}

func TestMenuBarRetiredWaitingOpWaiterNotDelayedByNewLifecycleMove(t *testing.T) {
	// R13-P2-2: When Start() retires a stopPhaseWaitingOp waiter from Lifecycle #1 and Lifecycle #2
	// immediately starts and blocks a new MoveItem (re-acquiring e.moving=true) as soon as Lifecycle #1
	// releases e.mu, Lifecycle #1's retired waiter MUST fire immediately without waiting for Lifecycle #2!
	oldEntered := make(chan struct{})
	oldRelease := make(chan struct{})
	newEntered := make(chan struct{})
	newRelease := make(chan struct{})
	var moveCalls int32
	var ws *fakeWindowServer
	ws = &fakeWindowServer{
		dividerWID: 10,
		clickOK:    true,
		snap: WindowServerSnapshot{
			PrimaryScreenMaxY:  900,
			Screens:            []Rect{{X: 0, Y: 0, Width: 1440, Height: 900}},
			DividerWindowID:    10,
			ToggleWindowID:     12,
			DividerScreenIndex: 0,
			OwnPID:             100,
			HasControl:         true,
			StatusWindowLevel:  25,
			Windows: []RawWindow{
				{ID: 10, PID: 100, Layer: 25, OwnerName: "RockshinOps", RawName: "RockshinOps.MenuBar.Hidden", HasRawName: true, Bounds: Rect{X: 900, Y: 0, Width: 12, Height: 24}},
				{ID: 12, PID: 100, Layer: 25, OwnerName: "RockshinOps", RawName: "RockshinOps.MenuBar.Control", HasRawName: true, Bounds: Rect{X: 1100, Y: 0, Width: 24, Height: 24}},
				{ID: 201, PID: 201, Layer: 25, OwnerName: "VisApp", RawName: "Vis", HasRawName: true, Bounds: Rect{X: 1000, Y: 0, Width: 24, Height: 24}},
				{ID: 202, PID: 202, Layer: 25, OwnerName: "HidApp", RawName: "Hid", HasRawName: true, Bounds: Rect{X: 850, Y: 0, Width: 24, Height: 24}},
			},
		},
		moveFn: func(plan WindowMovePlan) bool {
			n := atomic.AddInt32(&moveCalls, 1)
			if n == 1 {
				close(oldEntered)
				<-oldRelease
			} else if n == 2 {
				close(newEntered)
				<-newRelease
			}
			ws.mu.Lock()
			for i := range ws.snap.Windows {
				if ws.snap.Windows[i].ID == plan.WID {
					ws.snap.Windows[i].Bounds.X = plan.Target.X - 12
				}
			}
			ws.mu.Unlock()
			return true
		},
	}
	drv := &fakeDriver{
		caps: Capabilities{Supported: true, Accessibility: true, ScreenRecording: true, ControlActive: true, OwnPID: 100, OwnBundleID: "com.rockshin.ops"},
		ws:   ws,
	}
	initial := testSettings()
	initial.Enabled = true
	eng := NewEngine(initial, filepath.Join(t.TempDir(), "r13-p2-2.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.Start(initial)

	// 1) Lifecycle #1 enters MoveItem and blocks in moveFn #1.
	oldDone := make(chan struct{})
	go func() {
		defer close(oldDone)
		_, _ = eng.MoveItem(MoveRequest{ID: 202, PID: 202, Section: "visible"})
	}()
	<-oldEntered

	// 2) StopForQuit enters stopPhaseWaitingOp and registers waiter, then Start() opens Lifecycle #2.
	waiterCh := make(chan string, 2)
	pending, _ := eng.StopForQuit(false, func(err string) { waiterCh <- err })
	if !pending {
		t.Fatal("expected pending=true in stopPhaseWaitingOp")
	}
	eng.Start(initial)

	// 3) Launch a contending Lifecycle #2 MoveItem that acquires e.moving=true immediately when #1 exits and stays blocked!
	newDone := make(chan struct{})
	go func() {
		defer close(newDone)
		for {
			_, _ = eng.MoveItem(MoveRequest{ID: 201, PID: 201, Section: "hidden"})
			if atomic.LoadInt32(&moveCalls) >= 2 {
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()

	// 4) Release Lifecycle #1's moveFn -> Lifecycle #2 immediately grabs e.moving=true and blocks in moveFn #2!
	close(oldRelease)
	<-oldDone
	select {
	case <-newEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("R13-P2-2: Lifecycle #2 MoveItem did not acquire e.moving")
	}

	// 5) WHILE Lifecycle #2 is STILL blocked holding e.moving=true, Lifecycle #1's retired waiter MUST ALREADY have fired!
	select {
	case <-waiterCh:
	case <-time.After(time.Second):
		close(newRelease)
		t.Fatal("R13-P2-2: retired Lifecycle #1 waiter was blocked by Lifecycle #2's MoveItem!")
	}

	// 6) Release Lifecycle #2 and verify waiter fired strictly once and Lifecycle #2 remains healthy.
	close(newRelease)
	<-newDone
	select {
	case <-waiterCh:
		t.Fatal("R13-P2-2: retired waiter fired more than once!")
	case <-time.After(30 * time.Millisecond):
	}
	eng.mu.Lock()
	stopped := eng.stopped
	stPhase := eng.stopState
	eng.mu.Unlock()
	if stopped || stPhase != stopPhaseNone {
		t.Fatalf("R13-P2-2: Lifecycle #2 corrupted! stopped=%v phase=%v", stopped, stPhase)
	}
}
