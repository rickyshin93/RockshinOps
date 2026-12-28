package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"rockshinops/internal/battery"
	"rockshinops/internal/menubar"
	"rockshinops/internal/metrics"
)

type quitTestWindowServer struct {
	mu       sync.Mutex
	snap     menubar.WindowServerSnapshot
	scanHook func()
	moveFn   func(menubar.WindowMovePlan, uint64) bool
	clickFn  func(menubar.Point, uint64) bool
}

func (w *quitTestWindowServer) ScanWindows() (menubar.WindowServerSnapshot, error) {
	w.mu.Lock()
	hook := w.scanHook
	w.mu.Unlock()
	if hook != nil {
		hook()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	cp := w.snap
	cp.Windows = append([]menubar.RawWindow(nil), w.snap.Windows...)
	cp.Screens = append([]menubar.Rect(nil), w.snap.Screens...)
	return cp, nil
}
func (w *quitTestWindowServer) ScanAXExtras() []menubar.AXExtra { return nil }
func (w *quitTestWindowServer) WindowFrame(wid uint32, _ int) (menubar.Rect, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, win := range w.snap.Windows {
		if win.ID == wid {
			return win.Bounds, true
		}
	}
	return menubar.Rect{}, false
}
func (w *quitTestWindowServer) WaitForFrameChange(uint32, menubar.Rect, time.Duration) bool {
	return true
}
func (w *quitTestWindowServer) DeliverMoveGesture(plan menubar.WindowMovePlan, token uint64) bool {
	if w.moveFn != nil {
		return w.moveFn(plan, token)
	}
	return true
}
func (w *quitTestWindowServer) ClickPoint(p menubar.Point, token uint64) bool {
	if w.clickFn != nil {
		return w.clickFn(p, token)
	}
	return true
}
func (w *quitTestWindowServer) PointVisibleOnAnyScreen(menubar.Point) bool            { return true }
func (w *quitTestWindowServer) SetDividerLengths(bool, bool, menubar.UIToken)         {}
func (w *quitTestWindowServer) DividerWindowID() uint32                               { return 10 }
func (w *quitTestWindowServer) CaptureWindowIcon(uint32, int, uint64) (string, error) { return "", nil }

type quitTestDriver struct {
	mu           sync.Mutex
	ws           *quitTestWindowServer
	pressed      bool
	activeGate   bool
	gateLC       uint64
	restoreToken uint64
	stopCalls    int
	stopUIHook   func()
}

func (d *quitTestDriver) Capabilities() menubar.Capabilities {
	return menubar.Capabilities{Supported: true, Accessibility: true, ControlActive: true, OwnPID: 500}
}
func (d *quitTestDriver) ApplyUI(s menubar.Settings, _ map[string]string, tok menubar.UIToken) error {
	d.mu.Lock()
	d.gateLC = tok.Lifecycle
	d.activeGate = s.Enabled
	d.restoreToken = 0
	d.mu.Unlock()
	return nil
}
func (d *quitTestDriver) RevokeInput(lc uint64, restoreToken uint64, _ bool) {
	d.mu.Lock()
	if lc >= d.gateLC {
		d.gateLC = lc
	}
	d.activeGate = false
	d.restoreToken = restoreToken
	d.mu.Unlock()
}
func (d *quitTestDriver) allowed(token uint64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return token != 0 && ((d.activeGate && d.gateLC == token) || (d.restoreToken != 0 && d.restoreToken == token))
}
func (d *quitTestDriver) StopUI(uint64) {
	d.mu.Lock()
	hook := d.stopUIHook
	d.stopCalls++
	d.activeGate = false
	d.restoreToken = 0
	d.mu.Unlock()
	if hook != nil {
		hook()
	}
}
func (d *quitTestDriver) LocalizeUI(map[string]string)                                            {}
func (d *quitTestDriver) RequestPermission(string) error                                          { return nil }
func (d *quitTestDriver) SetMenusHidden(bool, menubar.UIToken)                                    {}
func (d *quitTestDriver) CollapseUI(menubar.UIToken)                                              {}
func (d *quitTestDriver) ShowPanel(bool, []menubar.Item, string, uint64, uint64, menubar.UIToken) {}
func (d *quitTestDriver) ReconcilePanel([]menubar.Item, string, uint64, uint64, uint64)           {}
func (d *quitTestDriver) DismissPanel(menubar.UIToken)                                            {}
func (d *quitTestDriver) ArmRehide(menubar.UIToken)                                               {}
func (d *quitTestDriver) CancelRehide(menubar.UIToken)                                            {}
func (d *quitTestDriver) ScheduleTemporaryCheck(time.Duration, uint64, uint64)                    {}
func (d *quitTestDriver) CancelTemporaryCheck(uint64)                                             {}
func (d *quitTestDriver) SetToggleTooltip(string)                                                 {}
func (d *quitTestDriver) ShowAlert(string, uint64)                                                {}
func (d *quitTestDriver) PressedMouseButtons() bool                                               { return d.pressed }
func (d *quitTestDriver) VisibleWindowIDs(int) map[uint32]bool                                    { return nil }
func (d *quitTestDriver) TemporaryMenuVisible(int, menubar.Rect, map[uint32]bool, bool, bool) bool {
	return false
}
func (d *quitTestDriver) UpdatePanelButtonImage(uint32, int, string, uint64, uint64) {}
func (d *quitTestDriver) PruneCachedImages([]menubar.ItemIdentity, uint64)           {}
func (d *quitTestDriver) WindowServer() menubar.WindowServerPort                     { return d.ws }
func (d *quitTestDriver) Agent() menubar.AgentPort                                   { return nil }

type quitTestLayoutStore struct{}

func (quitTestLayoutStore) Load() menubar.LayoutData {
	return menubar.LayoutData{Sections: map[string]string{}}
}
func (quitTestLayoutStore) Save(menubar.LayoutData) {}

type quitTestHotkeys struct{}

func (quitTestHotkeys) Register(string, func()) error { return nil }
func (quitTestHotkeys) Unregister(string)             {}

func newQuitWindowServerFixture(t *testing.T, settingsPath string) (*menubar.Engine, *quitTestDriver, *quitTestWindowServer) {
	t.Helper()
	ws := &quitTestWindowServer{
		snap: menubar.WindowServerSnapshot{
			PrimaryScreenMaxY:  900,
			Screens:            []menubar.Rect{{X: 0, Y: 0, Width: 1440, Height: 900}},
			DividerWindowID:    10,
			ToggleWindowID:     12,
			DividerScreenIndex: 0,
			OwnPID:             500,
			HasControl:         true,
			StatusWindowLevel:  25,
			Windows: []menubar.RawWindow{
				{ID: 101, PID: 10, Layer: 25, OwnerName: "HiddenApp", Bounds: menubar.Rect{X: 850, Y: 0, Width: 24, Height: 24}},
				{ID: 10, PID: 500, Layer: 25, HasRawName: true, RawName: "RockshinOps.MenuBar.Hidden", Bounds: menubar.Rect{X: 900, Y: 0, Width: 12, Height: 24}},
				{ID: 12, PID: 500, Layer: 25, HasRawName: true, RawName: "RockshinOps.MenuBar.Control", Bounds: menubar.Rect{X: 1100, Y: 0, Width: 24, Height: 24}},
				{ID: 102, PID: 20, Layer: 25, OwnerName: "VisApp", Bounds: menubar.Rect{X: 1000, Y: 0, Width: 24, Height: 24}},
			},
		},
	}
	drv := &quitTestDriver{ws: ws}
	ws.moveFn = func(plan menubar.WindowMovePlan, token uint64) bool {
		if !drv.allowed(token) {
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
	defaults := menubar.Settings{
		Enabled:                true,
		RehideDelay:            5,
		RevealCheckInterval:    0.25,
		TemporaryRevealSeconds: 10,
		CaptureTimeoutSeconds:  1,
		Divider:                "line",
		Light:                  menubar.Appearance{Tint: "none", Color: "#000000", Shape: "none"},
		Dark:                   menubar.Appearance{Tint: "none", Color: "#ffffff", Shape: "none"},
	}
	eng := menubar.NewEngine(defaults, settingsPath, drv, quitTestLayoutStore{}, quitTestHotkeys{},
		menubar.WithTimings(250*time.Millisecond, time.Millisecond, 10*time.Millisecond, 0))
	eng.Start(defaults)
	return eng, drv, ws
}

func TestRunBeforeQuitDefersUntilWindowServerTempRestoreAndHandlesSessionEnding(t *testing.T) {
	t.Run("ordinary quit calls PreventDefault, waits for background restore, then retriggers Quit cleanly", func(t *testing.T) {
		settingsPath := filepath.Join(t.TempDir(), "menu-bar.json")
		eng, drv, ws := newQuitWindowServerFixture(t, settingsPath)

		confirmBlocked := make(chan struct{}, 1)
		releaseConfirm := make(chan struct{})
		moveCount := 0
		var moveTokens []uint64
		var seqMu sync.Mutex

		origMove := ws.moveFn
		ws.moveFn = func(plan menubar.WindowMovePlan, token uint64) bool {
			ok := origMove(plan, token)
			seqMu.Lock()
			moveCount++
			moveTokens = append(moveTokens, token)
			if moveCount == 1 {
				ws.mu.Lock()
				ws.scanHook = func() {
					ws.mu.Lock()
					ws.scanHook = nil
					ws.mu.Unlock()
					confirmBlocked <- struct{}{}
					<-releaseConfirm
				}
				ws.mu.Unlock()
			}
			seqMu.Unlock()
			return ok
		}

		actDone := make(chan error, 1)
		go func() {
			_, err := eng.ActivateItem(101, 10)
			actDone <- err
		}()

		select {
		case <-confirmBlocked:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for in-flight WindowServer activation")
		}

		prevented := 0
		shutdowns := 0
		retriggered := make(chan struct{}, 2)
		coord := &quitCoordinator{}
		hooks := beforeQuitHooks{
			menuBarStopTimeout: time.Hour,
			stopMenuBar:        eng.StopForQuit,
			retriggerQuit: func() {
				retriggered <- struct{}{}
			},
			finishShutdown: func() {
				shutdowns++
			},
		}

		// First OnBeforeQuit: MUST call PreventDefault() and MUST NOT tear down app before icon restores!
		runBeforeQuit(coord, hooks, false, func() { prevented++ })
		if prevented != 1 || shutdowns != 0 {
			t.Fatalf("R8-P1-01: expected PreventDefault=1 shutdowns=0 while temp restore pending, got prevented=%d shutdowns=%d", prevented, shutdowns)
		}

		// Unblock background activation: it must restore the icon using ONLY the dedicated restore token and retrigger Quit!
		close(releaseConfirm)
		select {
		case <-retriggered:
		case <-time.After(2 * time.Second):
			t.Fatal("R8-P1-01: retriggerQuit was never invoked after deferred temp restore finished")
		}
		<-actDone

		ws.mu.Lock()
		finalX := ws.snap.Windows[0].Bounds.X
		ws.mu.Unlock()
		if finalX >= 900 {
			t.Fatalf("R8-P1-01: icon remained in visible section after deferred quit restore (X=%.1f)", finalX)
		}
		seqMu.Lock()
		tokens := append([]uint64(nil), moveTokens...)
		seqMu.Unlock()
		if len(tokens) != 2 || tokens[0] == tokens[1] || tokens[1]&(1<<63) == 0 {
			t.Fatalf("R8-P1-02: expected normal lifecycle token then high-bit restore token, got %v", tokens)
		}
		drv.mu.Lock()
		stops := drv.stopCalls
		drv.mu.Unlock()
		if stops != 1 {
			t.Fatalf("expected StopUI once after deferred restore, got %d", stops)
		}

		// Second OnBeforeQuit (re-triggered by mygo.App.Quit): MUST proceed immediately without PreventDefault
		// and MUST NOT trigger another retriggerQuit synchronously (N-P1-02)!
		runBeforeQuit(coord, hooks, false, func() { prevented++ })
		if prevented != 1 || shutdowns != 1 {
			t.Fatalf("R8-P1-01: second OnBeforeQuit must complete shutdown cleanly, got prevented=%d shutdowns=%d", prevented, shutdowns)
		}
		select {
		case <-retriggered:
			t.Fatal("N-P1-02: synchronous StopForQuit invoked onDone / retriggerQuit a second time!")
		default:
		}
	})

	t.Run("R8-P1-01 second Quit during restoring phase stays pending and next launch Start consumes persisted restore file", func(t *testing.T) {
		dir := t.TempDir()
		settingsPath := filepath.Join(dir, "menu-bar.json")
		eng, _, ws := newQuitWindowServerFixture(t, settingsPath)

		confirmBlocked := make(chan struct{}, 1)
		releaseConfirm := make(chan struct{})
		restoreMoveEntered := make(chan struct{}, 1)
		releaseRestoreMove := make(chan struct{})
		moveCount := 0
		var seqMu sync.Mutex
		origMove := ws.moveFn
		ws.moveFn = func(plan menubar.WindowMovePlan, token uint64) bool {
			seqMu.Lock()
			moveCount++
			call := moveCount
			seqMu.Unlock()
			if call == 2 {
				restoreMoveEntered <- struct{}{}
				<-releaseRestoreMove
			}
			ok := origMove(plan, token)
			if call == 1 {
				ws.mu.Lock()
				ws.scanHook = func() {
					ws.mu.Lock()
					ws.scanHook = nil
					ws.mu.Unlock()
					confirmBlocked <- struct{}{}
					<-releaseConfirm
				}
				ws.mu.Unlock()
			}
			return ok
		}

		actDone := make(chan error, 1)
		go func() {
			_, err := eng.ActivateItem(101, 10)
			actDone <- err
		}()
		<-confirmBlocked

		coord := &quitCoordinator{}
		prevented := 0
		shutdowns := 0
		retriggered := make(chan struct{}, 2)
		hooks := beforeQuitHooks{
			menuBarStopTimeout: time.Hour,
			stopMenuBar:        eng.StopForQuit,
			retriggerQuit:      func() { retriggered <- struct{}{} },
			finishShutdown:     func() { shutdowns++ },
		}
		runBeforeQuit(coord, hooks, false, func() { prevented++ })
		close(releaseConfirm)

		// Wait until finalizePendingStopTeardown is actively inside stopPhaseRestoring!
		<-restoreMoveEntered
		// A second ordinary Quit during stopPhaseRestoring MUST still call PreventDefault and NOT finishShutdown!
		runBeforeQuit(coord, hooks, false, func() { prevented++ })
		if prevented != 2 || shutdowns != 0 {
			t.Fatalf("R8-P1-01: second Quit bypassed stopPhaseRestoring! prevented=%d shutdowns=%d", prevented, shutdowns)
		}

		close(releaseRestoreMove)
		select {
		case <-retriggered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for retrigger after restoring phase completed")
		}
		<-actDone
		// Even with two pending StopForQuit callers, coordinator must retrigger Quit only once.
		select {
		case <-retriggered:
			t.Fatal("quitCoordinator retriggered Quit more than once!")
		case <-time.After(30 * time.Millisecond):
		}

		// Now verify startup consumption of menu-bar-pending-restore.json (R8-P1-01):
		// Put icon 101 in visible section (X=950 >= divider 900) and write pending restore file.
		ws.mu.Lock()
		ws.snap.Windows[0].Bounds.X = 950
		ws.mu.Unlock()
		ws.moveFn = origMove
		pendingPath := filepath.Join(dir, "menu-bar-pending-restore.json")
		eng2, drv2, ws2 := newQuitWindowServerFixture(t, settingsPath)
		ws2.mu.Lock()
		ws2.snap.Windows[0].Bounds.X = 950
		ws2.mu.Unlock()
		eng2.Stop()
		// Write only after eng2 stops, so its startup cannot consume eng3's recovery file.
		if err := os.WriteFile(pendingPath, []byte(`{"ID":101,"PID":10,"Section":"hidden"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		defaults := menubar.Settings{
			Enabled:                true,
			RehideDelay:            5,
			RevealCheckInterval:    0.25,
			TemporaryRevealSeconds: 10,
			CaptureTimeoutSeconds:  1,
			Divider:                "line",
			Light:                  menubar.Appearance{Tint: "none", Color: "#000000", Shape: "none"},
			Dark:                   menubar.Appearance{Tint: "none", Color: "#ffffff", Shape: "none"},
		}
		eng3 := menubar.NewEngine(defaults, settingsPath, drv2, quitTestLayoutStore{}, quitTestHotkeys{},
			menubar.WithTimings(250*time.Millisecond, time.Millisecond, 10*time.Millisecond, 0))
		eng3.Start(defaults)
		defer eng3.Stop()

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			ws2.mu.Lock()
			x := ws2.snap.Windows[0].Bounds.X
			ws2.mu.Unlock()
			_, statErr := os.Stat(pendingPath)
			if x < 900 && os.IsNotExist(statErr) && eng3.UnrecoveredTemporary() == nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		ws2.mu.Lock()
		x := ws2.snap.Windows[0].Bounds.X
		ws2.mu.Unlock()
		_, statErr := os.Stat(pendingPath)
		t.Fatalf("R8-P1-01: Start() did not consume menu-bar-pending-restore.json! x=%.1f statErr=%v unrecovered=%+v", x, statErr, eng3.UnrecoveredTemporary())
	})

	t.Run("N-P1-01 & N-P1-02 deferred Quit preserves update Relaunch intent and runs charge confirmation only once", func(t *testing.T) {
		settingsPath := filepath.Join(t.TempDir(), "menu-bar-relaunch.json")
		eng, _, ws := newQuitWindowServerFixture(t, settingsPath)

		confirmBlocked := make(chan struct{}, 1)
		releaseConfirm := make(chan struct{})
		origMove := ws.moveFn
		first := true
		ws.moveFn = func(plan menubar.WindowMovePlan, token uint64) bool {
			ok := origMove(plan, token)
			if first {
				first = false
				ws.mu.Lock()
				ws.scanHook = func() {
					ws.mu.Lock()
					ws.scanHook = nil
					ws.mu.Unlock()
					confirmBlocked <- struct{}{}
					<-releaseConfirm
				}
				ws.mu.Unlock()
			}
			return ok
		}

		actDone := make(chan error, 1)
		go func() {
			_, err := eng.ActivateItem(101, 10)
			actDone <- err
		}()
		<-confirmBlocked

		coord := &quitCoordinator{}
		chargeCalls := 0
		confirmCalls := 0
		quitCalls := 0
		relaunchCh := make(chan struct{}, 2)
		prevented := 0
		shutdowns := 0
		hooks := beforeQuitHooks{
			finishCharge: func() error {
				chargeCalls++
				return os.ErrPermission
			},
			confirmChargeQuit: func(error) bool {
				confirmCalls++
				return true // user confirms quitting despite battery restore error
			},
			menuBarStopTimeout: time.Hour,
			stopMenuBar:        eng.StopForQuit,
			retriggerQuit:      func() { quitCalls++ },
			retriggerRelaunch:  func() { relaunchCh <- struct{}{} },
			finishShutdown:     func() { shutdowns++ },
		}

		// Update manager triggers Relaunch -> enters OnBeforeQuit!
		coord.requestRelaunch(func() {
			runBeforeQuit(coord, hooks, false, func() { prevented++ })
		})
		if prevented != 1 || shutdowns != 0 || chargeCalls != 1 || confirmCalls != 1 {
			t.Fatalf("unexpected first Relaunch beforeQuit state: prevented=%d shutdowns=%d charge=%d confirm=%d", prevented, shutdowns, chargeCalls, confirmCalls)
		}

		close(releaseConfirm)
		select {
		case <-relaunchCh:
		case <-time.After(2 * time.Second):
			t.Fatal("N-P1-01: deferred teardown downgraded Relaunch to Quit or never retriggered Relaunch!")
		}
		<-actDone
		if quitCalls != 0 {
			t.Fatalf("N-P1-01: expected retriggerRelaunch instead of retriggerQuit (quitCalls=%d)", quitCalls)
		}

		// Second OnBeforeQuit triggered by retriggerRelaunch: MUST NOT re-prompt confirmChargeQuit!
		runBeforeQuit(coord, hooks, false, func() { prevented++ })
		if chargeCalls != 1 || confirmCalls != 1 || shutdowns != 1 || prevented != 1 {
			t.Fatalf("N-P1-02: retriggered Quit re-ran charge confirmation or failed shutdown! charge=%d confirm=%d shutdowns=%d prevented=%d",
				chargeCalls, confirmCalls, shutdowns, prevented)
		}
	})

	t.Run("N-P1-03 ordinary Quit waits for non-temporary in-flight click input compensation before exiting", func(t *testing.T) {
		settingsPath := filepath.Join(t.TempDir(), "menu-bar-click-wait.json")
		eng, drv, ws := newQuitWindowServerFixture(t, settingsPath)

		clickEntered := make(chan struct{}, 1)
		releaseClick := make(chan struct{})
		clickDone := make(chan struct{})
		ws.clickFn = func(p menubar.Point, token uint64) bool {
			clickEntered <- struct{}{}
			<-releaseClick
			close(clickDone)
			return false
		}

		// Activate already-visible item 102 (NO e.temporary created, only in-flight ClickPoint!).
		actDone := make(chan error, 1)
		go func() {
			_, err := eng.ActivateItem(102, 20)
			actDone <- err
		}()
		<-clickEntered

		coord := &quitCoordinator{}
		prevented := 0
		shutdowns := 0
		retriggered := make(chan struct{}, 1)
		hooks := beforeQuitHooks{
			menuBarStopTimeout: time.Hour,
			stopMenuBar:        eng.StopForQuit,
			retriggerQuit:      func() { retriggered <- struct{}{} },
			finishShutdown:     func() { shutdowns++ },
		}

		runBeforeQuit(coord, hooks, false, func() { prevented++ })
		if prevented != 1 || shutdowns != 0 {
			t.Fatalf("N-P1-03: Quit did not wait for in-flight non-temp ClickPoint! prevented=%d shutdowns=%d", prevented, shutdowns)
		}
		drv.mu.Lock()
		if drv.activeGate || drv.restoreToken != 0 {
			t.Fatalf("N-P1-03: expected all input tokens revoked (no temp restore needed): active=%v restore=%d", drv.activeGate, drv.restoreToken)
		}
		drv.mu.Unlock()

		close(releaseClick)
		<-clickDone
		select {
		case <-retriggered:
		case <-time.After(2 * time.Second):
			t.Fatal("N-P1-03: retriggerQuit was never invoked after in-flight ClickPoint exited")
		}
		<-actDone

		runBeforeQuit(coord, hooks, false, func() { prevented++ })
		if shutdowns != 1 {
			t.Fatalf("N-P1-03: final Quit did not complete shutdown: shutdowns=%d", shutdowns)
		}
	})

	t.Run("SessionEnding persists unrecovered temporary metadata synchronously without waiting on background goroutine", func(t *testing.T) {
		dir := t.TempDir()
		settingsPath := filepath.Join(dir, "menu-bar.json")
		eng, drv, ws := newQuitWindowServerFixture(t, settingsPath)

		confirmBlocked := make(chan struct{}, 1)
		releaseConfirm := make(chan struct{})
		origMove := ws.moveFn
		ws.moveFn = func(plan menubar.WindowMovePlan, token uint64) bool {
			ok := origMove(plan, token)
			ws.mu.Lock()
			ws.scanHook = func() {
				ws.mu.Lock()
				ws.scanHook = nil
				ws.mu.Unlock()
				confirmBlocked <- struct{}{}
				<-releaseConfirm
			}
			ws.mu.Unlock()
			return ok
		}

		actDone := make(chan error, 1)
		go func() {
			_, err := eng.ActivateItem(101, 10)
			actDone <- err
		}()
		select {
		case <-confirmBlocked:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for in-flight WindowServer activation")
		}

		prevented := 0
		shutdowns := 0
		persistedCharge := 0
		runBeforeQuit(&quitCoordinator{}, beforeQuitHooks{
			finishCharge:         func() error { return os.ErrDeadlineExceeded },
			persistPendingCharge: func() error { persistedCharge++; return nil },
			menuBarStopTimeout:   time.Hour,
			stopMenuBar:          eng.StopForQuit,
			finishShutdown:       func() { shutdowns++ },
		}, true, func() { prevented++ })

		if prevented != 0 || shutdowns != 1 || persistedCharge != 1 {
			t.Fatalf("R8-P1-01: SessionEnding must never PreventDefault, must persist pending charge, and finish synchronously: prevented=%d shutdowns=%d persistedCharge=%d",
				prevented, shutdowns, persistedCharge)
		}
		if eng.UnrecoveredTemporary() == nil || eng.UnrecoveredTemporary().Section != "hidden" {
			t.Fatalf("R8-P1-01: SessionEnding discarded unrecovered temporary metadata: %+v", eng.UnrecoveredTemporary())
		}
		raw, err := os.ReadFile(filepath.Join(dir, "menu-bar-pending-restore.json"))
		if err != nil || !strings.Contains(string(raw), `"Section":"hidden"`) {
			t.Fatalf("R8-P1-01: SessionEnding failed to persist pending restore record: raw=%q err=%v", string(raw), err)
		}
		drv.mu.Lock()
		if drv.activeGate || drv.restoreToken != 0 {
			t.Fatalf("R8-P1-02: SessionEnding must revoke all input tokens immediately: active=%v restore=%d", drv.activeGate, drv.restoreToken)
		}
		drv.mu.Unlock()

		close(releaseConfirm)
		<-actDone
	})

	t.Run("R10-P1-3 second Quit and SessionEnding during blocked StopUI teardown never complete early", func(t *testing.T) {
		settingsPath := filepath.Join(t.TempDir(), "menu-bar-teardown-block.json")
		eng, drv, ws := newQuitWindowServerFixture(t, settingsPath)

		confirmBlocked := make(chan struct{}, 1)
		releaseConfirm := make(chan struct{})
		origMove := ws.moveFn
		first := true
		ws.moveFn = func(plan menubar.WindowMovePlan, token uint64) bool {
			ok := origMove(plan, token)
			if first {
				first = false
				confirmBlocked <- struct{}{}
				<-releaseConfirm
			}
			return ok
		}

		stopUIEntered := make(chan struct{}, 1)
		releaseStopUI := make(chan struct{})
		drv.mu.Lock()
		drv.stopUIHook = func() {
			stopUIEntered <- struct{}{}
			<-releaseStopUI
		}
		drv.mu.Unlock()

		actDone := make(chan struct{})
		go func() {
			defer close(actDone)
			_, _ = eng.ActivateItem(101, 10)
		}()
		<-confirmBlocked

		coord := &quitCoordinator{}
		prevented := 0
		shutdowns := 0
		retriggered := make(chan struct{}, 2)
		hooks := beforeQuitHooks{
			menuBarStopTimeout: time.Hour,
			stopMenuBar:        eng.StopForQuit,
			retriggerQuit:      func() { retriggered <- struct{}{} },
			finishShutdown:     func() { shutdowns++ },
		}
		runBeforeQuit(coord, hooks, false, func() { prevented++ })
		close(releaseConfirm)

		// Wait until finalizePendingStopTeardown is actively blocked inside native StopUI teardown!
		<-stopUIEntered

		// 1) A second ordinary Quit during stopPhaseTearingDown MUST still PreventDefault and NOT finishShutdown!
		runBeforeQuit(coord, hooks, false, func() { prevented++ })
		if prevented != 2 || shutdowns != 0 {
			t.Fatalf("R10-P1-3: second Quit bypassed stopPhaseTearingDown while StopUI was still running! prevented=%d shutdowns=%d", prevented, shutdowns)
		}

		// 2) R11-P1-3: Simulate AppKit main-thread SessionEnding while the background goroutine is
		// parked inside StopUI (waiting on the main queue via MBMain). SessionEnding MUST NOT
		// deadlock waiting for the background goroutine — it executes monotonic StopUI synchronously
		// on the caller thread (non-blocking MBMain on main thread!), marks stopPhaseDone, and notifies
		// waiters exactly once!
		var sessionStopCalls int
		drv.mu.Lock()
		drv.stopUIHook = func() {
			sessionStopCalls++
		}
		drv.mu.Unlock()
		// Note: the first StopUI call already entered the original stopUIHook above; verify SessionEnding
		// runs our monotonic main-thread teardown immediately WITHOUT waiting for releaseStopUI!
		sessionDone := make(chan struct{})
		go func() {
			defer close(sessionDone)
			pending, _ := eng.StopForQuit(true, nil)
			if pending {
				t.Errorf("SessionEnding must never return pending=true")
			}
		}()
		select {
		case <-sessionDone:
		case <-time.After(1 * time.Second):
			t.Fatal("R11-P1-3: SessionEnding deadlocked waiting on background StopUI teardown!")
		}
		if sessionStopCalls != 1 {
			t.Fatalf("R11-P1-3: expected SessionEnding to run synchronous main-thread StopUI once, got %d", sessionStopCalls)
		}
		select {
		case <-retriggered:
		case <-time.After(1 * time.Second):
			t.Fatal("timed out waiting for retrigger after main-thread SessionEnding teardown completed")
		}

		// Now release the old background StopUI — it must exit cleanly without double-notifying waiters!
		close(releaseStopUI)
		<-actDone
		select {
		case <-retriggered:
			t.Fatal("R11-P1-3: stale background teardown double-notified stop waiters!")
		case <-time.After(25 * time.Millisecond):
		}
	})

	t.Run("R10-P1-1 & R11-P1-1 ordinary Quit confirmed 'Quit Anyway' persists in-flight charge and blocks silent exit on disk write error", func(t *testing.T) {
		limitPath := filepath.Join(t.TempDir(), "forced-exit-err.json")
		_, base := batteryTestFixture(100)
		base.state.Backend = battery.BackendSMCFirmware
		base.state.CustomMin = 50
		base.state.Helper = ""
		d := &quitInFlightBatteryAdapter{
			fakeBatteryAdapter: base,
			helperReg:          "enabled",
			probeFn:            func(int) bool { return false },
		}
		c := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c.LoadLimit(limitPath)
		b := metrics.Battery{Present: true, ExternalPower: true, Percent: 55}
		d.writeErr = errors.Join(battery.ErrHelperOffline, battery.ErrWriteInFlight, battery.ErrWriteUncertain)
		if err := c.ControlCharge("limit", 75, 100, b); !errors.Is(err, battery.ErrWriteInFlight) {
			t.Fatalf("expected ErrWriteInFlight, got %v", err)
		}
		d.writeErr = nil

		// A directory at the destination forces PersistPendingOnForcedExit to fail on rename.
		if err := os.Mkdir(limitPath, 0700); err != nil {
			t.Fatal(err)
		}

		// 1) User clicks "Quit Anyway" on first prompt, then sees persistence failure on second prompt
		// and chooses Cancel -> Quit MUST be prevented (never silently exit past write error)!
		coord := &quitCoordinator{}
		prevented := 0
		shutdowns := 0
		canceled := 0
		var confirmReasons []error
		runBeforeQuit(coord, beforeQuitHooks{
			finishCharge:         func() error { return c.Finish(nil) },
			persistPendingCharge: c.PersistPendingOnForcedExit,
			confirmChargeQuit: func(err error) bool {
				confirmReasons = append(confirmReasons, err)
				return len(confirmReasons) == 1 // confirm first prompt, cancel on persistence error!
			},
			onQuitCanceled: func() { canceled++ },
			finishShutdown: func() { shutdowns++ },
		}, false, func() { prevented++ })
		if prevented != 1 || shutdowns != 0 || canceled != 1 || len(confirmReasons) != 2 {
			t.Fatalf("R11-P1-1: failed persistence during Quit Anyway must surface error & allow Cancel! prevented=%d shutdowns=%d canceled=%d prompts=%d",
				prevented, shutdowns, canceled, len(confirmReasons))
		}

		// 2) OS SessionEnding cannot cancel, so it logs persistence error and completes shutdown without prompting.
		sessionShutdowns := 0
		sessionPrompts := 0
		runBeforeQuit(&quitCoordinator{}, beforeQuitHooks{
			finishCharge:         func() error { return c.Finish(nil) },
			persistPendingCharge: c.PersistPendingOnForcedExit,
			confirmChargeQuit:    func(error) bool { sessionPrompts++; return false },
			finishShutdown:       func() { sessionShutdowns++ },
		}, true, func() { t.Fatal("SessionEnding must not call preventDefault") })
		if sessionShutdowns != 1 || sessionPrompts != 0 {
			t.Fatalf("R11-P1-1: SessionEnding must finish without prompting, got shutdowns=%d prompts=%d", sessionShutdowns, sessionPrompts)
		}

		// 3) Once disk is writable again, user-confirmed Quit Anyway persists InFlight+Partial cleanly and exits!
		if err := os.Remove(limitPath); err != nil {
			t.Fatal(err)
		}
		coordOK := &quitCoordinator{}
		okPrevented := 0
		okShutdowns := 0
		okConfirmed := 0
		runBeforeQuit(coordOK, beforeQuitHooks{
			finishCharge:         func() error { return c.Finish(nil) },
			persistPendingCharge: c.PersistPendingOnForcedExit,
			confirmChargeQuit:    func(error) bool { okConfirmed++; return true },
			finishShutdown:       func() { okShutdowns++ },
		}, false, func() { okPrevented++ })
		if okPrevented != 0 || okConfirmed != 1 || okShutdowns != 1 {
			t.Fatalf("R10-P1-1: writable Quit Anyway failed! prevented=%d confirmed=%d shutdowns=%d", okPrevented, okConfirmed, okShutdowns)
		}
		raw, err := os.ReadFile(limitPath)
		if err != nil || !strings.Contains(string(raw), `"inFlight":true`) {
			t.Fatalf("R10-P1-1: expected persisted inFlight record after Quit Anyway, got %q err=%v", string(raw), err)
		}
	})

	t.Run("R11-P1-6 canceled update Relaunch clears relaunchToken so subsequent manual Quit restores hardware cleanly", func(t *testing.T) {
		dir := t.TempDir()
		u := &updateManager{
			file:      filepath.Join(dir, "updater.json"),
			version:   func() string { return "0.5.20" },
			installed: &availableUpdate{Version: "0.5.21"},
			relaunch:  func() {},
		}
		u.requestRelaunch()
		if len(u.relaunchArgs()) != 1 {
			t.Fatalf("expected relaunch token after requestRelaunch, got %v", u.relaunchArgs())
		}

		// First Quit (Relaunch) is canceled by user after charge handoff/finish error -> onQuitCanceled clears token!
		coord := &quitCoordinator{relaunch: true}
		prevented := 0
		runBeforeQuit(coord, beforeQuitHooks{
			finishCharge:      func() error { return os.ErrPermission },
			confirmChargeQuit: func(error) bool { return false },
			onQuitCanceled:    u.cancelRelaunch,
			finishShutdown:    func() { t.Fatal("canceled relaunch must not shut down") },
		}, false, func() { prevented++ })
		if prevented != 1 || len(u.relaunchArgs()) != 0 || u.chargeHandoff() != nil {
			t.Fatalf("R11-P1-6: canceled relaunch leaked relaunchToken! prevented=%d args=%v handoff=%v",
				prevented, u.relaunchArgs(), u.chargeHandoff() != nil)
		}
	})

	t.Run("R12-P2-A external OnQuitCanceled rolls back Relaunch handoff, reopens Charge, and ignores self-deferring PreventDefault", func(t *testing.T) {
		dir := t.TempDir()
		u := &updateManager{
			file:      filepath.Join(dir, "updater.json"),
			version:   func() string { return "0.5.20" },
			installed: &availableUpdate{Version: "0.5.21"},
			relaunch:  func() {},
		}
		c, d := batteryTestFixture(95)
		c.LoadLimit(filepath.Join(dir, "charge-limit.json"))
		if err := c.ControlCharge("limit", 80, 95, metrics.Battery{Present: true, ExternalPower: true, Percent: 60}); err != nil {
			t.Fatalf("set 80 failed: %v", err)
		}

		// 1) Self-initiated PreventDefault (waiting for async menu-bar teardown) MUST NOT be rolled back by OnQuitCanceled!
		u.requestRelaunch()
		coord := &quitCoordinator{relaunch: true}
		var finishStop func(string)
		retriggeredRelaunch := 0
		runBeforeQuit(coord, beforeQuitHooks{
			finishCharge:       func() error { return c.Finish(u.chargeHandoff()) },
			menuBarStopTimeout: time.Hour,
			stopMenuBar: func(_ bool, done func(string)) (bool, string) {
				finishStop = done
				return true, ""
			},
			retriggerQuit:     func() { t.Fatal("expected relaunch retrigger") },
			retriggerRelaunch: func() { retriggeredRelaunch++ },
		}, false, func() {})
		runQuitCanceled(coord, func() { t.Fatal("R12-P2-A: OnQuitCanceled fired rollback during self-deferring PreventDefault!") })
		if !coord.isConfirmed() || !u.isRelaunching() || len(u.relaunchArgs()) != 1 {
			t.Fatalf("R12-P2-A: self-deferring OnQuitCanceled cleared Relaunch state! confirmed=%v relaunching=%v", coord.isConfirmed(), u.isRelaunching())
		}

		// 2) Now menu-bar teardown finishes and second OnBeforeQuit completes,
		//    followed by an external window / OnWillQuit canceling Quit -> OnQuitCanceled MUST roll back everything!
		finishStop("")
		markedQuitting := false
		runBeforeQuit(coord, beforeQuitHooks{
			finishCharge:   func() error { t.Fatal("already confirmed"); return nil },
			stopMenuBar:    func(bool, func(string)) (bool, string) { return false, "" },
			finishShutdown: func() { markedQuitting = true },
		}, false, func() { t.Fatal("unexpected preventDefault") })
		if retriggeredRelaunch != 1 || !markedQuitting {
			t.Fatalf("expected retriggered relaunch & markedQuitting, got retriggered=%d quitting=%v", retriggeredRelaunch, markedQuitting)
		}

		// External cancel fires OnQuitCanceled!
		restartedMenuBar := false
		runQuitCanceled(coord, func() {
			markedQuitting = false
			u.cancelRelaunch()
			c.Reopen()
			restartedMenuBar = true
		})
		if markedQuitting || !restartedMenuBar || coord.isConfirmed() || u.isRelaunching() || len(u.relaunchArgs()) != 0 {
			t.Fatalf("R12-P2-A: external OnQuitCanceled failed to roll back state! quitting=%v restarted=%v confirmed=%v relaunching=%v",
				markedQuitting, restartedMenuBar, coord.isConfirmed(), u.isRelaunching())
		}
		rawUpdater, err := os.ReadFile(u.file)
		if err == nil && strings.Contains(string(rawUpdater), `"original":95`) {
			t.Fatalf("R12-P2-A: canceled relaunch left stale Charge handoff in updater.json: %q", string(rawUpdater))
		}
		// 3) Subsequent manual Quit MUST restore hardware back to Original 95%!
		if err := c.Finish(u.chargeHandoff()); err != nil || d.state.Limit != 95 {
			t.Fatalf("R12-P2-A: subsequent manual Quit after canceled Relaunch failed to restore Original 95%%! err=%v hw=%d", err, d.state.Limit)
		}
	})

	t.Run("R13-P2-1 external OnWillQuit PreventDefault never runs irreversible OnQuit cleanup and rolls back cleanly", func(t *testing.T) {
		dir := t.TempDir()
		u := &updateManager{
			file:      filepath.Join(dir, "updater.json"),
			version:   func() string { return "0.5.20" },
			installed: &availableUpdate{Version: "0.5.21"},
			relaunch:  func() {},
		}
		c, d := batteryTestFixture(95)
		c.LoadLimit(filepath.Join(dir, "charge-limit.json"))
		if err := c.ControlCharge("limit", 80, 95, metrics.Battery{Present: true, ExternalPower: true, Percent: 60}); err != nil {
			t.Fatalf("set 80 failed: %v", err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		trayShutdown, displaysStopped, devicesStopped, clipboardStopped := false, false, false, false
		markedQuitting, menuBarStopped, menuBarRestarts, finalQuitCalls := false, false, 0, 0
		coord := &quitCoordinator{}
		app := &fakeQuitApp{}
		registerQuitLifecycle(app, coord, beforeQuitHooks{
			finishCharge: func() error { return c.Finish(u.chargeHandoff()) },
			stopMenuBar: func(bool, func(string)) (bool, string) {
				menuBarStopped = true
				return false, ""
			},
			finishShutdown: func() { markedQuitting = true },
		}, func() {
			markedQuitting = false
			u.cancelRelaunch()
			c.Reopen()
			if menuBarStopped {
				menuBarStopped = false
				menuBarRestarts++
			}
		}, func() {
			finalQuitCalls++
			trayShutdown = true
			displaysStopped = true
			devicesStopped = true
			clipboardStopped = true
			cancel()
		})

		// Register a downstream OnWillQuit listener that cancels the first Quit (mirroring mygo/app.go:278-284)!
		cancelInWillQuit := true
		app.OnWillQuit(func(e *mygo.QuitEvent) {
			if cancelInWillQuit && !e.SessionEnding {
				e.PreventDefault()
			}
		})

		// 1) Relaunch canceled by downstream OnWillQuit: OnQuit MUST NOT run, irreversible services stay alive,
		//    and OnQuitCanceled MUST roll back Relaunch handoff, charge.Reopen, quitting flag, and menu bar!
		u.requestRelaunch()
		coord.requestRelaunch(nil)
		if app.runQuit(false) {
			t.Fatal("R13-P2-1: expected downstream OnWillQuit listener to cancel Quit")
		}
		if ctx.Err() != nil || trayShutdown || displaysStopped || devicesStopped || clipboardStopped || finalQuitCalls != 0 {
			t.Fatalf("R13-P2-1: canceled OnWillQuit executed irreversible cleanup! ctxErr=%v tray=%v displays=%v devices=%v clip=%v final=%d",
				ctx.Err(), trayShutdown, displaysStopped, devicesStopped, clipboardStopped, finalQuitCalls)
		}
		if markedQuitting || menuBarStopped || menuBarRestarts != 1 || u.isRelaunching() || len(u.relaunchArgs()) != 0 {
			t.Fatalf("R13-P2-1: external OnWillQuit cancel failed to roll back state! quitting=%v mbStopped=%v mbRestarts=%d relaunching=%v",
				markedQuitting, menuBarStopped, menuBarRestarts, u.isRelaunching())
		}

		// 2) Subsequent manual Quit (not canceled) MUST restore hardware to 95% and run OnQuit exactly once!
		cancelInWillQuit = false
		if !app.runQuit(false) {
			t.Fatal("R13-P2-1: expected second Quit to succeed")
		}
		if d.state.Limit != 95 {
			t.Fatalf("R13-P2-1: subsequent manual Quit after OnWillQuit cancel did not restore Original 95%%! hw=%d", d.state.Limit)
		}
		if ctx.Err() == nil || !trayShutdown || !displaysStopped || !devicesStopped || !clipboardStopped || finalQuitCalls != 1 {
			t.Fatalf("R13-P2-1: final OnQuit did not tear down services! ctxErr=%v tray=%v displays=%v devices=%v clip=%v final=%d",
				ctx.Err(), trayShutdown, displaysStopped, devicesStopped, clipboardStopped, finalQuitCalls)
		}

		// 3) SessionEnding (uncancelable) MUST also run OnQuit once even if an OnWillQuit listener calls PreventDefault!
		sessionQuitCalls := 0
		sessionApp := &fakeQuitApp{}
		registerQuitLifecycle(sessionApp, &quitCoordinator{}, beforeQuitHooks{}, func() {
			t.Fatal("SessionEnding must not fire OnQuitCanceled")
		}, func() {
			sessionQuitCalls++
		})
		sessionApp.OnWillQuit(func(e *mygo.QuitEvent) { e.PreventDefault() })
		if !sessionApp.runQuit(true) || sessionQuitCalls != 1 {
			t.Fatalf("R13-P2-1: SessionEnding did not execute OnQuit once! calls=%d", sessionQuitCalls)
		}
	})

	t.Run("R14-P2-2 & R15-P2-1..4 canceled Quit preserves Keep Awake untouched until OnQuit and reports stopped lid override", func(t *testing.T) {
		origTake := awakeTakeAssertion
		origRelease := awakeReleaseAssertion
		t.Cleanup(func() {
			awakeTakeAssertion = origTake
			awakeReleaseAssertion = origRelease
		})

		nextID := uint32(100)
		activeAssertions := map[uint32]bool{}
		releaseCalls := 0
		awakeTakeAssertion = func(d time.Duration, display bool) (uint32, error) {
			nextID++
			activeAssertions[nextID] = display
			return nextID, nil
		}
		awakeReleaseAssertion = func(id uint32) error {
			releaseCalls++
			if _, ok := activeAssertions[id]; !ok {
				return errors.New("releasing unknown assertion")
			}
			delete(activeAssertions, id)
			return nil
		}

		awake := newKeepAwake([]int{30}, 15)
		awake.matched = awakeMatch(1)
		wantDeadline := awakeClock() + 30*time.Minute
		if err := awake.replace(wantDeadline, true, false); err != nil {
			t.Fatalf("start keepAwake failed: %v", err)
		}
		origIdleID, origDisplayID := awake.assertion, awake.displayID
		if len(activeAssertions) != 2 {
			t.Fatalf("expected 2 assertions (idle+display), got %d", len(activeAssertions))
		}

		app := &fakeQuitApp{}
		coord := &quitCoordinator{}
		failCharge := false
		cancelInWillQuit := true
		deferMenuBar := false
		var menuBarDone func(string)
		var lidNotices []error
		notifyAwake := func() {
			if err := awake.consumeCanceledQuitNotice(); err != nil {
				lidNotices = append(lidNotices, err)
			}
		}
		registerQuitLifecycle(app, coord, beforeQuitHooks{
			endAwake: awake.releaseLidForQuit,
			finishCharge: func() error {
				if failCharge {
					return errors.New("charge restore failed")
				}
				return nil
			},
			confirmChargeQuit:  func(error) bool { return false },
			onQuitCanceled:     notifyAwake,
			menuBarStopTimeout: time.Hour,
			stopMenuBar: func(sessionEnding bool, onDone func(string)) (bool, string) {
				if deferMenuBar && !sessionEnding {
					menuBarDone = onDone
					return true, ""
				}
				return false, ""
			},
			retriggerQuit: func() {
				deferMenuBar = false
				app.runQuit(false)
			},
		}, notifyAwake, func() {
			if err := awake.endSessionOnFinalQuit(); err != nil {
				t.Fatalf("endSessionOnFinalQuit failed: %v", err)
			}
		})
		app.OnWillQuit(func(e *mygo.QuitEvent) {
			if cancelInWillQuit && !e.SessionEnding {
				e.PreventDefault()
			}
		})

		// Case 1 (R15-P2-3 & R15-P2-4): Async stopMenuBar pending + automatic rule firing mid-wait +
		// external OnWillQuit PreventDefault -> original assertions NEVER released, manual session NEVER overwritten!
		deferMenuBar = true
		if app.runQuit(false) {
			t.Fatal("expected deferred quit")
		}
		awake.applyMatch(awakeMatch(2)) // Automatic rule matches during async wait — must NOT replace manual session!
		if menuBarDone == nil {
			t.Fatal("expected stopMenuBar pending callback")
		}
		menuBarDone("") // Re-triggers Quit -> canceled by OnWillQuit!
		if releaseCalls != 0 || awake.assertion != origIdleID || awake.displayID != origDisplayID ||
			awake.deadline != wantDeadline || !awake.displayAwake || awake.automatic || awake.paused != 0 {
			t.Fatalf("R15-P2-3/4: canceled Quit mutated Keep Awake! releases=%d lease=%+v deadline=%v display=%v auto=%v paused=%v",
				releaseCalls, awake.awakeLease, awake.deadline, awake.displayAwake, awake.automatic, awake.paused)
		}

		// Case 2 (R15-P2-1): Active lid override released during OnBeforeQuit, then charge cancel ->
		// idle/display assertions remain untouched AND explicit lid notice fires exactly once (idempotent)!
		lidCtx, lidCancel := context.WithCancel(context.Background())
		lidDone := make(chan struct{})
		go func() {
			<-lidCtx.Done()
			close(lidDone)
		}()
		awake.lid = &lidSession{cancel: lidCancel, active: true, done: lidDone}
		failCharge = true
		cancelInWillQuit = false
		if app.runQuit(false) {
			t.Fatal("expected charge cancel to abort Quit")
		}
		if awake.lid != nil {
			t.Fatal("R15-P2-1: expected active lid session to be released during OnBeforeQuit")
		}
		if len(lidNotices) != 1 {
			t.Fatalf("R15-P2-1: expected exactly 1 explicit lid-stopped notice on cancel, got %d (%v)", len(lidNotices), lidNotices)
		}
		if releaseCalls != 0 || awake.assertion != origIdleID || awake.displayID != origDisplayID {
			t.Fatalf("R15-P2-1: lid release touched idle/display assertions: releases=%d lease=%+v", releaseCalls, awake.awakeLease)
		}

		// Case 3 (R15-P2-2): With assertion==0, matched!=0, paused==0, BOTH canceled Quit AND final OnQuit must NOT mutate paused!
		idleAwake := newKeepAwake([]int{30}, 15)
		idleAwake.matched = awakeMatch(1)
		idleApp := &fakeQuitApp{}
		cancelIdle := true
		registerQuitLifecycle(idleApp, &quitCoordinator{}, beforeQuitHooks{
			endAwake: idleAwake.releaseLidForQuit,
		}, func() { _ = idleAwake.consumeCanceledQuitNotice() }, func() { _ = idleAwake.endSessionOnFinalQuit() })
		idleApp.OnWillQuit(func(e *mygo.QuitEvent) {
			if cancelIdle {
				e.PreventDefault()
			}
		})
		if idleApp.runQuit(false) {
			t.Fatal("expected canceled quit")
		}
		if idleAwake.paused != 0 {
			t.Fatalf("R15-P2-2: canceled Quit mutated paused with no active assertion: paused=%v", idleAwake.paused)
		}
		cancelIdle = false
		if !idleApp.runQuit(false) || idleAwake.paused != 0 {
			t.Fatalf("R15-P2-2: final OnQuit mutated paused with no active assertion: paused=%v", idleAwake.paused)
		}

		// Case 4 (R16-P1-2 & R16-P2-1): During async stopMenuBar wait:
		// (a) a failed/canceled lid re-request must NOT clear lidReleasedForQuit;
		// (b) a newly active lid started mid-wait whose restore fails MUST prevent the re-triggered Quit!
		t.Run("R16-P1-2 & R16-P2-1 async wait lid re-enable failure and notice preservation", func(t *testing.T) {
			a2 := newKeepAwake([]int{30}, 15)
			a2.dispatch = func(fn func()) { fn() }
			if err := a2.replace(0, false, false); err != nil {
				t.Fatalf("start keepAwake failed: %v", err)
			}

			// Start with an active lid that succeeds releasing on first Quit pass!
			lid1Ctx, lid1Cancel := context.WithCancel(context.Background())
			lid1Done := make(chan struct{})
			go func() { <-lid1Ctx.Done(); close(lid1Done) }()
			a2.lid = &lidSession{cancel: lid1Cancel, active: true, done: lid1Done}

			app2 := &fakeQuitApp{}
			coord2 := &quitCoordinator{}
			deferMB := true
			cancelWillQuit2 := true
			var mbDone2 func(string)
			var awakeErrs []error
			var notices2 []error
			var finalQuit2 int
			var externalCancel2 int
			registerQuitLifecycle(app2, coord2, beforeQuitHooks{
				endAwake:     a2.releaseLidForQuit,
				onAwakeError: func(err error) { awakeErrs = append(awakeErrs, err) },
				onQuitCanceled: func() {
					if err := a2.consumeCanceledQuitNotice(); err != nil {
						notices2 = append(notices2, err)
					}
				},
				menuBarStopTimeout: time.Hour,
				stopMenuBar: func(sessionEnding bool, onDone func(string)) (bool, string) {
					if deferMB && !sessionEnding {
						mbDone2 = onDone
						return true, ""
					}
					return false, ""
				},
				retriggerQuit: func() {
					deferMB = false
					app2.runQuit(false)
				},
			}, func() {
				externalCancel2++
				if err := a2.consumeCanceledQuitNotice(); err != nil {
					notices2 = append(notices2, err)
				}
			}, func() {
				finalQuit2++
				_ = a2.endSessionOnFinalQuit()
			})
			app2.OnWillQuit(func(e *mygo.QuitEvent) {
				if cancelWillQuit2 && !e.SessionEnding {
					e.PreventDefault()
				}
			})

			// 4a (R16-P2-1): First Quit releases lid1 (lidReleasedForQuit=true), defers on stopMenuBar.
			// User tries requestLid but cancels auth (ready never called) -> lidReleasedForQuit MUST stay true!
			if app2.runQuit(false) {
				t.Fatal("expected deferred quit")
			}
			reqDispatched := make(chan struct{})
			a2.dispatch = func(fn func()) {
				fn()
				close(reqDispatched)
			}
			a2.requestLid(func(ctx context.Context, engage func() bool, ready func()) error {
				return nil // user canceled prompt without calling engage() or ready()
			})
			<-reqDispatched
			a2.dispatch = func(fn func()) { fn() }
			mbDone2("") // Re-triggers Quit -> canceled by OnWillQuit!
			if len(notices2) != 1 || finalQuit2 != 0 {
				t.Fatalf("R16-P2-1: canceled lid re-request cleared lid-stopped notice! notices=%v finalQuit=%d", notices2, finalQuit2)
			}

			// 4b (R16-P1-2): Next Quit defers on stopMenuBar; user enables a NEW active lid during wait
			// whose sleep restoration fails -> re-triggered Quit MUST be prevented and report error!
			cancelWillQuit2 = false
			deferMB = true
			mbDone2 = nil
			if app2.runQuit(false) {
				t.Fatal("expected second deferred quit")
			}
			lid2Ctx, lid2Cancel := context.WithCancel(context.Background())
			lid2Done := make(chan struct{})
			lid2 := &lidSession{cancel: lid2Cancel, active: true, done: lid2Done}
			go func() {
				<-lid2Ctx.Done()
				lid2.err = errors.New("pmset disablesleep 0 failed")
				close(lid2Done)
			}()
			a2.lid = lid2
			mbDone2("") // Re-triggers Quit -> MUST run endAwake again, fail, prevent Quit, fire OnQuitCanceled!
			if finalQuit2 != 0 || len(awakeErrs) != 1 || externalCancel2 < 2 {
				t.Fatalf("R16-P1-2: mid-wait lid restore failure did not prevent re-triggered Quit! finalQuit=%d awakeErrs=%v externalCancel=%d",
					finalQuit2, awakeErrs, externalCancel2)
			}

			// 4c (R17-P1 + R18-P1-1): During async stopMenuBar wait, lid helper has ALREADY engaged and
			// called ready(), using a SYNCHRONOUS RunOnMain-equivalent dispatcher while the main thread has
			// not yet drained the queue (lid.active == false!). Re-triggered Quit MUST NOT deadlock, MUST
			// wait for lid.done, receive the restore error, prevent Quit, and report onAwakeError!
			deferMB = true
			mbDone2 = nil
			if app2.runQuit(false) {
				t.Fatal("expected third deferred quit")
			}
			syncDispatch := make(chan func(), 4)
			a2.dispatch = func(fn func()) {
				done := make(chan struct{})
				syncDispatch <- func() {
					defer close(done)
					fn()
				}
				<-done // synchronous mygo.RunOnMain semantics
			}
			engagedCh := make(chan struct{})
			a2.requestLid(func(ctx context.Context, engage func() bool, ready func()) error {
				if !engage() {
					return nil
				}
				ready()
				close(engagedCh)
				<-ctx.Done()
				return errors.New("pmset disablesleep 0 failed before active dispatch")
			})
			<-engagedCh
			if a2.lid == nil || a2.lid.active || !a2.lid.isEngaged() {
				t.Fatalf("R17-P1: expected lid engaged=true with active=false while dispatch paused, got lid=%+v", a2.lid)
			}
			mbDone2("") // Re-triggers Quit BEFORE synchronous RunOnMain queue drains — must NOT deadlock!
			if finalQuit2 != 0 || len(awakeErrs) != 2 || externalCancel2 < 3 {
				t.Fatalf("R17-P1/R18-P1: engaged-but-undispatched lid restore failure was not caught by re-triggered Quit! finalQuit=%d awakeErrs=%v externalCancel=%d",
					finalQuit2, awakeErrs, externalCancel2)
			}
			// Drain paused main-thread dispatch callbacks cleanly (must unblock both RunOnMain callers and not resurrect lid).
			for range 2 {
				(<-syncDispatch)()
			}
			if a2.lid != nil {
				t.Fatalf("R17-P1: draining paused dispatch resurrected released lid: %+v", a2.lid)
			}
			_ = a2.endSessionOnFinalQuit()
		})

		// Case 5: Final irreversible Quit releases all assertions cleanly!
		failCharge = false
		if !app.runQuit(false) {
			t.Fatal("expected final Quit to succeed")
		}
		if len(activeAssertions) != 0 || awake.assertion != 0 || awake.displayID != 0 || awake.lidReleasedForQuit {
			t.Fatalf("R14-P2-2: final Quit leaked Keep Awake state: active=%v lease=%+v lidNotice=%v",
				activeAssertions, awake.awakeLease, awake.lidReleasedForQuit)
		}
	})
}

func TestDeferredQuitKeepsRelaunchWhenTeardownFinishesBeforeCancelNotification(t *testing.T) {
	app := &fakeQuitApp{}
	coord := &quitCoordinator{relaunch: true}
	var done func(string)
	var relaunches, cancellations, finishes int
	registerQuitLifecycle(app, coord, beforeQuitHooks{
		finishCharge:       func() error { finishes++; return nil },
		menuBarStopTimeout: time.Hour,
		stopMenuBar: func(_ bool, onDone func(string)) (bool, string) {
			if done != nil {
				return false, ""
			}
			done = onDone
			return true, ""
		},
		retriggerRelaunch: func() { relaunches++ },
	}, func() { cancellations++ }, nil)
	// The worker completes after PreventDefault but before MyGo calls OnQuitCanceled.
	app.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if e.DefaultPrevented() {
			done("")
		}
	})
	if app.runQuit(false) || relaunches != 1 || cancellations != 0 || !coord.isConfirmed() {
		t.Fatalf("deferred relaunch rolled back: relaunches=%d cancellations=%d confirmed=%v", relaunches, cancellations, coord.isConfirmed())
	}
	if !app.runQuit(false) || finishes != 1 {
		t.Fatalf("relaunch repeated charge finalization %d times", finishes)
	}
}

func TestDeferredQuitIgnoresTeardownFromCanceledAttempt(t *testing.T) {
	app := &fakeQuitApp{}
	var callbacks []func(string)
	var retriggers int
	var lidError error
	registerQuitLifecycle(app, &quitCoordinator{}, beforeQuitHooks{
		endAwake:           func() error { return lidError },
		menuBarStopTimeout: time.Hour,
		stopMenuBar: func(_ bool, done func(string)) (bool, string) {
			callbacks = append(callbacks, done)
			return true, ""
		},
		retriggerQuit: func() { retriggers++ },
	}, nil, nil)
	app.runQuit(false)
	lidError = errors.New("cannot restore sleep")
	app.runQuit(false)
	lidError = nil
	app.runQuit(false)
	if len(callbacks) != 2 {
		t.Fatalf("expected two deferred attempts, got %d", len(callbacks))
	}
	callbacks[0]("")
	if retriggers != 0 {
		t.Fatal("a canceled attempt requested another quit")
	}
	callbacks[1]("")
	if retriggers != 1 {
		t.Fatalf("current attempt retriggered %d times", retriggers)
	}
}

func TestDeferredQuitForcesMenuBarTeardownAfterTimeout(t *testing.T) {
	app := &fakeQuitApp{}
	var forced []bool
	retriggered := make(chan struct{}, 1)
	registerQuitLifecycle(app, &quitCoordinator{}, beforeQuitHooks{
		stopMenuBar: func(force bool, _ func(string)) (bool, string) {
			forced = append(forced, force)
			return !force, ""
		},
		menuBarStopTimeout: 10 * time.Millisecond,
		retriggerQuit:      func() { retriggered <- struct{}{} },
	}, nil, nil)
	if app.runQuit(false) {
		t.Fatal("quit did not wait for asynchronous menu-bar teardown")
	}
	select {
	case <-retriggered:
	case <-time.After(time.Second):
		t.Fatal("a menu-bar teardown that never completes blocked quit")
	}
	if !app.runQuit(false) || len(forced) != 2 || forced[0] || !forced[1] {
		t.Fatalf("retriggered quit did not force menu-bar teardown: forced=%v", forced)
	}
}

// fakeQuitApp mirrors mygo.Application's prepareQuit / endSession / finish lifecycle (app.go:260-337).
type fakeQuitApp struct {
	beforeQuit   []func(*mygo.QuitEvent)
	willQuit     []func(*mygo.QuitEvent)
	quitCanceled []func()
	quit         []func()
}

func (a *fakeQuitApp) OnBeforeQuit(fn func(*mygo.QuitEvent)) func() {
	a.beforeQuit = append(a.beforeQuit, fn)
	return func() {}
}
func (a *fakeQuitApp) OnWillQuit(fn func(*mygo.QuitEvent)) func() {
	a.willQuit = append(a.willQuit, fn)
	return func() {}
}
func (a *fakeQuitApp) OnQuitCanceled(fn func()) func() {
	a.quitCanceled = append(a.quitCanceled, fn)
	return func() {}
}
func (a *fakeQuitApp) OnQuit(fn func()) func() {
	a.quit = append(a.quit, fn)
	return func() {}
}
func (a *fakeQuitApp) runQuit(sessionEnding bool) bool {
	before := &mygo.QuitEvent{SessionEnding: sessionEnding}
	for _, fn := range a.beforeQuit {
		fn(before)
	}
	if !sessionEnding && before.DefaultPrevented() {
		for _, fn := range a.quitCanceled {
			fn()
		}
		return false
	}
	will := &mygo.QuitEvent{SessionEnding: sessionEnding}
	for _, fn := range a.willQuit {
		fn(will)
	}
	if !sessionEnding && will.DefaultPrevented() {
		for _, fn := range a.quitCanceled {
			fn()
		}
		return false
	}
	for _, fn := range a.quit {
		fn()
	}
	return true
}

type quitInFlightBatteryAdapter struct {
	*fakeBatteryAdapter
	helperReg string
	writeErr  error
	probeFn   func(int) bool
}

func (a *quitInFlightBatteryAdapter) WriteCharge(st battery.Care, n int, temporary bool) error {
	if a.writeErr != nil {
		return a.writeErr
	}
	return a.fakeBatteryAdapter.WriteCharge(st, n, temporary)
}
func (a *quitInFlightBatteryAdapter) WriteInhibit(st battery.Care, inhibit bool) error {
	if a.writeErr != nil {
		return a.writeErr
	}
	return a.fakeBatteryAdapter.WriteInhibit(st, inhibit)
}
func (a *quitInFlightBatteryAdapter) HelperRegistration(int) string { return a.helperReg }
func (a *quitInFlightBatteryAdapter) ProbeHelper(timeout int) bool {
	if a.probeFn != nil {
		return a.probeFn(timeout)
	}
	return true
}
