package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
	"rockshinops/internal/localization"
	"rockshinops/internal/menubar"
	"rockshinops/internal/metrics"
	"rockshinops/internal/storage"
)

// Only used inside the isolated AppKit child. Fail even if a callback panic
// would otherwise be recovered by the event loop.
func requireNative(ok bool, format string, args ...any) {
	if !ok {
		fmt.Fprintf(os.Stderr, "native: "+format+"\n", args...)
		os.Exit(2)
	}
}

func showInactive(w *mygo.Window, _ bool) {
	w.SetOpacity(0)
	w.SetHasShadow(false)
	w.SetIgnoreMouseEvents(true)
	w.ShowInactive()
	requireNative(w.IsVisible() && !w.IsFocused() && w.Opacity() == 0, "expected an invisible, non-key window")
}

func waitNative(name string, ready func() bool) {
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		var ok bool
		mygo.RunOnMain(func() { ok = ready() })
		if ok {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	requireNative(false, "timed out waiting for %s", name)
}

func nativeText(obj objc.ID, field string) string {
	str := obj.Send(objc.RegisterName(field))
	if str == 0 {
		return ""
	}
	return objc.Send[string](str, objc.RegisterName("UTF8String"))
}

// Locate only our own NSStatusItem and take it out of the visible menu bar
// before yielding to AppKit. Its actual NSMenu still dispatches target/actions.
func nativeStatusItem() objc.ID {
	sel := objc.RegisterName
	app := objc.ID(objc.GetClass("NSApplication")).Send(sel("sharedApplication"))
	windows := app.Send(sel("windows"))
	for i := 0; i < objc.Send[int](windows, sel("count")); i++ {
		w := windows.Send(sel("objectAtIndex:"), i)
		if !objc.Send[bool](w, sel("respondsToSelector:"), sel("statusItem")) {
			continue
		}
		item := w.Send(sel("statusItem"))
		if item != 0 && nativeText(item, "autosaveName") == "rockshinops.storage" {
			item.Send(sel("setVisible:"), false)
			requireNative(!objc.Send[bool](item, sel("isVisible")), "status item remained visible")
			return item
		}
	}
	requireNative(false, "RockshinOps NSStatusItem missing")
	return 0
}

func menuLabel(menu objc.ID, index int) string {
	return nativeText(menu.Send(objc.RegisterName("itemAtIndex:"), index), "title")
}

func chargeMenuVisible(menu objc.ID) bool {
	for i := 0; i < objc.Send[int](menu, objc.RegisterName("numberOfItems")); i++ {
		if menuLabel(menu, i) == localization.T("充电管理…") {
			return !objc.Send[bool](menu.Send(objc.RegisterName("itemAtIndex:"), i), objc.RegisterName("isHidden"))
		}
	}
	return false
}

func performMenuAction(menu objc.ID, label string) {
	for i := 0; i < objc.Send[int](menu, objc.RegisterName("numberOfItems")); i++ {
		if menuLabel(menu, i) == localization.T(label) {
			menu.Send(objc.RegisterName("performActionForItemAtIndex:"), i)
			return
		}
	}
	requireNative(false, "missing menu action %q", label)
}

func runNativeVerification() {
	mygo.App.SetName("RockshinOps Native Verification")
	mygo.App.SetLanguages("en", "zh")
	mygo.App.Dock.Hide()
	mygo.App.OnWindowAllClosed(func() {})
	var completed bool
	mygo.App.WhenReady(func() {
		applyLanguage("en")
		localization.SetLanguage(mygo.App.Locale())
		s := &System{
			preferences:     Preferences{Language: "en", MenuBarItems: []string{"disk"}, BatteryIcon: testBatteryIcon},
			preferencesPath: filepath.Join(os.Getenv("HOME"), "preferences.json"),
			awake:           newKeepAwake([]int{15, 60}, 15),
			monitor: metrics.NewMonitor(metrics.Options{Interval: time.Second, DiskInterval: time.Second,
				ProcessInterval: time.Second, HistorySeconds: 60, PowerAssertionInterval: time.Second})}
		s.monitor.SetSensorsDetailed(false)
		s.setMainVisible(false)
		d := &desktop{service: s, dock: func(bool) {}, present: showInactive}
		d.installTray(&mygo.MenuItem{Label: "检查更新…"})
		item := nativeStatusItem()
		ctx, cancel := context.WithCancel(context.Background())
		mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { d.beginQuit(); cancel() })
		go func() {
			verifyDesktop(ctx, d, item)
			mygo.RunOnMain(func() {
				completed = true
				performMenuAction(item.Send(objc.RegisterName("menu")), "退出 RockshinOps")
			})
		}()
	})
	err := mygo.App.Run()
	requireNative(err == nil && completed, "unexpected app exit: %v", err)
	fmt.Println("native: explicit quit complete")
}

func verifyDesktop(ctx context.Context, d *desktop, item objc.ID) {
	s := d.service
	snapshot := s.refresh(true)
	var menu, button objc.ID
	var first *mygo.Window
	var timer *time.Timer
	mygo.RunOnMain(func() {
		menu = item.Send(objc.RegisterName("menu"))
		button = item.Send(objc.RegisterName("button"))
		requireNative(button != 0 && menu != 0, "missing status menu or button")
		requireNative(!chargeMenuVisible(menu), "charging menu visible by default")
		capacity, tip := menuLabel(menu, 0), nativeText(button, "toolTip")
		fmt.Printf("native: %s | %s | %s | %s\n", capacity, menuLabel(menu, 1), menuLabel(menu, 2), tip)
		volume := snapshot.Disk.Volume
		requireNative(volume.Total > 0 && strings.HasPrefix(capacity, "Available ") &&
			strings.Contains(capacity, storage.FormatCapacity(volume.Available)) &&
			strings.Contains(capacity, storage.FormatCapacity(volume.Total)), "incorrect disk capacity: %s", snapshot.Disk.CapacityError)
		image := button.Send(objc.RegisterName("image"))
		requireNative(tip == "RockshinOps · "+menuBarTitle(s.Preferences(), snapshot) &&
			image != 0 && objc.Send[bool](image, objc.RegisterName("isTemplate")) &&
			nativeText(button, "title") == "", "wrong status button image or tooltip")
		postMenuNotificationObject("NSMenuDidBeginTrackingNotification", menu)
		s.mu.Lock()
		older, publish := s.trayFrameLocked(snapshot)
		s.mu.Unlock()
		prefs := s.Preferences()
		prefs.MenuBarItems = []string{"cpu"}
		prefs.Language = "zh"
		prefs.ChargeManagement = true
		_, err := s.SavePreferences(prefs)
		requireNative(err == nil, "save tray settings: %v", err)
		publish(older) // A sample taken before SavePreferences can arrive after it.
		requireNative(nativeText(button, "toolTip") == tip, "menu updated while tracking")
		postMenuNotificationObject("NSMenuDidEndTrackingNotification", menu)
	})
	waitNative("deferred menu update", func() bool {
		menu = item.Send(objc.RegisterName("menu"))
		return chargeMenuVisible(menu) && nativeText(button, "toolTip") == "RockshinOps · "+menuBarTitle(s.Preferences(), snapshot) &&
			strings.HasPrefix(menuLabel(menu, 0), "剩余 ") && strings.HasPrefix(menuLabel(menu, 2), "更新于 ")
	})
	prefs := s.Preferences()
	prefs.ChargeManagement = false
	_, err := s.SavePreferences(prefs)
	requireNative(err == nil, "disable charging controls: %v", err)
	waitNative("hide charging controls", func() bool {
		menu = item.Send(objc.RegisterName("menu"))
		return !chargeMenuVisible(menu)
	})
	fmt.Println("native: charging menu hidden by default, shown on enable and hidden on disable")
	mygo.RunOnMain(func() { performMenuAction(menu, "打开 RockshinOps") })
	waitNative("first open", func() bool { return d.mainWin != nil && d.mainWin.IsVisible() && s.mainVisible.Load() })
	mygo.RunOnMain(func() {
		first = d.mainWin
		s.flushPendingOpen()
		objc.ID(first.NativeHandle()).Send(objc.RegisterName("performClose:"), objc.ID(0))
		timer = d.reclaimTimer
		requireNative(!first.IsVisible() && !s.mainVisible.Load() && d.mainWin == first && timer != nil, "close did not hide and retain main window")
	})
	before := s.monitor.Current().UpdatedAt
	go s.sampleUntil(ctx, time.Second, false)
	last := before
	// Require two distinct menu updates while hidden. An in-flight refresh
	// from the initial Open action cannot by itself satisfy this check.
	for range 2 {
		waitNative("background samples and tray timestamp", func() bool {
			current := s.monitor.Current()
			stamp := current.UpdatedAt.Local().Format("15:04:05")
			if !current.UpdatedAt.After(last) || stamp == last.Local().Format("15:04:05") ||
				!strings.HasSuffix(menuLabel(menu, 2), stamp) {
				return false
			}
			last = current.UpdatedAt
			return true
		})
	}
	mygo.RunOnMain(func() {
		fmt.Printf("native: hidden since %s | %s | %s\n", before.Local().Format("15:04:05"), menuLabel(menu, 2), menuLabel(menu, 1))
		requireNative(!first.IsVisible() && !s.mainVisible.Load(), "sampling reopened the window")
		performMenuAction(menu, "打开 RockshinOps")
	})
	waitNative("reuse on reopen", func() bool {
		return d.mainWin == first && first.IsVisible() && s.mainVisible.Load() && d.reclaimTimer == nil
	})
	mygo.RunOnMain(func() {
		first.Close()
		d.reclaim(timer)
		requireNative(d.mainWin == first && d.reclaimTimer != nil, "stale timer reclaimed main window")
		d.reclaimTimer.Stop()
		d.reclaim(d.reclaimTimer)
		requireNative(d.mainWin == nil && !s.mainInitialized && len(mygo.Windows()) == 0, "idle window was not destroyed")
		performMenuAction(menu, "设置…")
	})
	waitNative("new window after reclamation", func() bool {
		return d.mainWin != nil && d.mainWin != first && d.mainWin.IsVisible() && s.mainVisible.Load() && len(mygo.Windows()) == 1
	})
	mygo.RunOnMain(func() {
		requireNative(s.pendingPage == "settings", "settings action lost on recreation")
		recreated := d.mainWin
		recreated.Close()
		d.activate(false)
		requireNative(d.mainWin == recreated && recreated.IsVisible() && d.reclaimTimer == nil, "activation did not restore hidden window")
		// A visible main window can still be behind a key Launcher panel.
		focusRequested := false
		d.present = func(w *mygo.Window, focus bool) {
			focusRequested = w == recreated && focus
			showInactive(w, focus)
		}
		d.activate(true)
		requireNative(focusRequested, "reactivation left the visible main window without keyboard focus")
		recreated.Close()
		fmt.Println("native: menu tracking, close, reopen, stale timer, idle reclamation, settings and activation passed")
		verifyShortcuts()
	})
}

// Deliver kEventHotKeyPressed to this application's Carbon target only. MyGo
// assigns sequential IDs starting at 1 in a fresh process. No keyboard injection.
func sendLauncherEvent(registration uint32) {
	var target func() uintptr
	var create func(uintptr, uint32, uint32, float64, uint32, *uintptr) int32
	var set func(uintptr, uint32, uint32, uintptr, *[2]uint32) int32
	var send func(uintptr, uintptr) int32
	var release func(uintptr)
	lib, err := purego.Dlopen("/System/Library/Frameworks/Carbon.framework/Carbon", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	requireNative(err == nil, "Carbon: %v", err)
	defer purego.Dlclose(lib)
	purego.RegisterLibFunc(&target, lib, "GetApplicationEventTarget")
	purego.RegisterLibFunc(&create, lib, "CreateEvent")
	purego.RegisterLibFunc(&set, lib, "SetEventParameter")
	purego.RegisterLibFunc(&send, lib, "SendEventToEventTarget")
	purego.RegisterLibFunc(&release, lib, "ReleaseEvent")
	var event uintptr
	status := create(0, 0x6B657962, 5, 0, 0, &event)
	requireNative(status == 0, "CreateEvent: %d", status)
	defer release(event)
	id := [2]uint32{0x4D79476F, registration} // 'MyGo'
	status = set(event, 0x2D2D2D2D, 0x686B6964, 8, &id)
	requireNative(status == 0, "SetEventParameter: %d", status)
	status = send(event, target())
	requireNative(status == 0, "SendEventToEventTarget: %d", status)
}

func verifyShortcuts() {
	const key = "Ctrl+Alt+Shift+F18"
	const other = "Ctrl+Alt+Shift+F19"
	prefs := launcherPrefs{Enabled: true, Shortcut: key}
	l, err := newLauncher(filepath.Join(os.Getenv("HOME"), "launcher.json"), prefs, "", LauncherConfig{})
	requireNative(err == nil, "launcher: %v", err)
	l.present = showInactive
	l.start()
	registered := mygo.GlobalShortcut.IsRegistered
	requireNative(l.lastError == "" && registered(key) && l.panel.Load() == nil, "register %s: %s", key, l.lastError)
	reordered := prefs
	reordered.Shortcut = "Shift+Ctrl+Alt+F18"
	_, err = l.set(reordered)
	requireNative(err == nil && registered(key), "saving the same shortcut in another modifier order: %v", err)
	sendLauncherEvent(1)
	panel := l.panel.Load()
	requireNative(panel != nil && panel.IsVisible() && l.panelVisible.Load(), "hotkey did not show Launcher")
	sendLauncherEvent(1)
	requireNative(!panel.IsVisible() && !l.panelVisible.Load(), "second hotkey did not hide Launcher")

	prefs.Shortcut = other
	_, err = l.set(prefs)
	requireNative(err == nil && !registered(key) && registered(other), "switch shortcut: %v", err)
	sendLauncherEvent(1)
	requireNative(!panel.IsVisible(), "old binding opened Launcher after rebind")

	owner := menubar.Settings{Enabled: true, ToggleHotkey: key}
	err = registerMenuBarHotkeys(owner)
	requireNative(err == nil, "claim menu shortcut: %v", err)
	current, err := l.set(reordered)
	requireNative(err != nil && current.Shortcut == other && registered(key) && registered(other), "failed rebind lost the active shortcut")
	unregisterMenuBarHotkeys(owner)
	err = registerMenuBarHotkeys(menubar.Settings{Enabled: true, ToggleHotkey: key, SearchHotkey: key})
	requireNative(err != nil && !registered(key), "duplicate menu keys left a partial registration")
	conflict := menubar.Settings{Enabled: true, ToggleHotkey: key, SearchHotkey: other}
	err = registerMenuBarHotkeys(conflict)
	requireNative(err != nil && !registered(key) && registered(other), "conflicting registration leaked or lost a shortcut: %v", err)
	sendLauncherEvent(2)
	requireNative(panel.IsVisible(), "rebound shortcut lost after conflict")
	panel.Close()
	requireNative(!panel.IsVisible(), "Launcher close did not hide the panel")

	prefs.Enabled = false
	_, err = l.set(prefs)
	requireNative(err == nil && !registered(other), "disable shortcut: %v", err)
	sendLauncherEvent(2)
	requireNative(!panel.IsVisible(), "stale shortcut opened Launcher")
	err = registerMenuBarHotkeys(conflict)
	requireNative(err == nil && registered(key) && registered(other), "menu hotkeys: %v", err)
	unregisterMenuBarHotkeys(conflict)
	requireNative(!registered(key) && !registered(other), "leaked menu hotkeys")
	fmt.Println("native: Carbon F18 → F19, conflict rollback, launcher toggle, disable and menu rebind passed")
}
