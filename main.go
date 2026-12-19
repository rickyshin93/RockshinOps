package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	"rockshinops/internal/appicon"
	"rockshinops/internal/devices"
	"rockshinops/internal/displays"
	"rockshinops/internal/inputsource"
	"rockshinops/internal/localization"
	"rockshinops/internal/menubar"
	"rockshinops/internal/metrics"
	"rockshinops/internal/storage"
	"rockshinops/internal/trayimage"
	"rockshinops/internal/windowchrome"
)

var MetricsChanged = mygo.NewEvent[metrics.Snapshot]("metricsChanged")
var AlertErrorChanged = mygo.NewEvent[string]("alertErrorChanged")
var SettingsOpened = mygo.NewEvent[bool]("settingsOpened")
var ChargeSettingsOpened = mygo.NewEvent[bool]("chargeSettingsOpened")
var MenuBarSettingsOpened = mygo.NewEvent[bool]("menuBarSettingsOpened")

const localUpdateInstructions = "本机签名版请运行 bun run upgrade:local 更新。"

func usesLocalUpdates() bool {
	if runtime.GOOS != "darwin" || mygo.IsDev() {
		return false
	}
	resources, err := mygo.App.Path(mygo.PathResources)
	if err != nil {
		log.Fatal(err)
	}
	_, err = os.Stat(filepath.Join(resources, "rockshinops-local-signing"))
	return !errors.Is(err, os.ErrNotExist)
}

func (s *System) CheckForUpdates() {
	if !s.info.LocalUpdates {
		if s.updates != nil {
			s.updates.begin(true)
		}
		return
	}
	if s.checkingUpdates.CompareAndSwap(false, true) {
		go s.checkLocalUpdates()
	}
}

func (s *System) checkLocalUpdates() {
	defer s.checkingUpdates.Store(false)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	update, err := mygo.Updater.Check(ctx)
	if err != nil {
		mygo.Dialog.Error(localization.T("检查更新失败"), err.Error())
		return
	}
	message := mygo.MessageOptions{
		Type:    mygo.MessageInfo,
		Message: localization.T("已是最新版本"),
		Detail:  fmt.Sprintf(localization.T("当前版本为 %s。"), mygo.App.Version()),
	}
	if update != nil {
		message.Message = fmt.Sprintf(localization.T("发现新版 %s"), update.Version)
		message.Detail = localization.T(localUpdateInstructions)
	}
	if _, err := mygo.Dialog.Message(message); err != nil {
		log.Printf("show update result: %v", err)
	}
}

type AppInfo struct {
	Machine                      metrics.Machine      `json:"machine"`
	Displays                     []DisplayInfo        `json:"displays"`
	GoVersion                    string               `json:"goVersion"`
	Version                      string               `json:"version"`
	LocalUpdates                 bool                 `json:"localUpdates"`
	RefreshSeconds               int                  `json:"refreshSeconds"`
	DiskRefreshSeconds           int                  `json:"diskRefreshSeconds"`
	ProcessRefreshSeconds        int                  `json:"processRefreshSeconds"`
	HistorySeconds               int                  `json:"historySeconds"`
	PowerAssertionRefreshSeconds int                  `json:"powerAssertionRefreshSeconds"`
	ScanTargets                  []metrics.ScanTarget `json:"scanTargets"`
}

type DisplayInfo struct {
	Name    string  `json:"name"`
	Width   int     `json:"width"`
	Height  int     `json:"height"`
	Scale   float64 `json:"scale"`
	Primary bool    `json:"primary"`
}

type Bootstrap struct {
	Info     AppInfo          `json:"info"`
	Snapshot metrics.Snapshot `json:"snapshot"`
	History  []metrics.Trend  `json:"history"`
}

type System struct {
	devices           *devices.Monitor
	displays          *displays.Controller
	startup           *startupSettings
	preferences       Preferences
	preferencesPath   string
	mu                sync.Mutex
	refreshMu         sync.Mutex
	monitor           *metrics.Monitor
	alerts            alertMonitor
	charge            chargeController
	capacity          capacityCache
	appEnergy         appEnergyCache
	alertContext      context.Context
	alertError        string
	config            Config
	info              AppInfo
	machineReady      chan struct{}
	mainVisible       atomic.Bool
	chargeVisible     atomic.Bool
	activePage        string
	mainInitialized   bool // Main-thread state, together with the pending navigation below.
	pendingPage       string
	pendingCalculator string
	checkingUpdates   atomic.Bool
	updates           *updateManager
	publishTray       func(trayFrame)
	traySequence      uint64
	files             fileOperations
	launcher          *launcher
	awake             *keepAwake
	clipboard         *clipboardHistory
	calculatorMu      sync.Mutex
	calculatorInput   calculatorInput
	openMainWindow    func()
}

func (s *System) setMainVisible(visible bool) {
	s.mainVisible.Store(visible)
	s.mu.Lock()
	page := s.activePage
	s.mu.Unlock()
	if s.monitor != nil {
		s.monitor.SetActive(visible || s.chargeVisible.Load())
	}
	if s.devices != nil {
		s.devices.SetActive(visible && page == "devices")
	}
}

func (s *System) SetActivePage(page string) {
	s.mu.Lock()
	prev := s.activePage
	s.activePage = page
	s.mu.Unlock()
	visible := s.mainVisible.Load()
	if s.monitor != nil {
		s.monitor.SetSensorsDetailed(page == "sensors")
		if page == "sensors" && prev != "sensors" && visible {
			go s.refresh(false)
		}
	}
	if s.devices != nil {
		s.devices.SetActive(visible && page == "devices")
	}
}

func (s *System) queueOrBroadcastPage(page string) {
	if s.mainInitialized {
		s.broadcastPage(page)
		return
	}
	s.pendingPage = page
}

func (s *System) broadcastPage(page string) {
	switch page {
	case "energy":
		if err := ChargeSettingsOpened.Broadcast(true); err != nil {
			log.Printf("open charge settings: %v", err)
		}
	case "settings":
		if err := SettingsOpened.Broadcast(true); err != nil {
			log.Printf("open settings: %v", err)
		}
	case "menubar":
		if err := MenuBarSettingsOpened.Broadcast(true); err != nil {
			log.Printf("open menu bar settings: %v", err)
		}
	}
}

func (s *System) sendCalculatorOpened(expression string) error {
	if s.mainInitialized {
		return CalculatorOpened.Broadcast(expression)
	}
	s.pendingCalculator = expression
	return nil
}

func (s *System) flushPendingOpen() {
	s.mainInitialized = true
	page, calc := s.pendingPage, s.pendingCalculator
	s.pendingPage, s.pendingCalculator = "", ""
	if page != "" {
		s.broadcastPage(page)
	}
	if calc != "" {
		if err := CalculatorOpened.Broadcast(calc); err != nil {
			log.Printf("open calculator: %v", err)
		}
	}
}

func (s *System) Initialize() Bootstrap {
	if s.machineReady != nil {
		<-s.machineReady
	}
	snapshot := s.monitor.Current()
	if snapshot.UpdatedAt.IsZero() {
		snapshot = s.refresh(true)
	}
	s.mu.Lock()
	info := s.info
	s.mu.Unlock()
	info.GoVersion = runtime.Version()
	info.Displays = []DisplayInfo{}
	for _, display := range mygo.Screen.Displays() {
		info.Displays = append(info.Displays, DisplayInfo{Name: display.Label, Width: display.Bounds.Width, Height: display.Bounds.Height, Scale: display.ScaleFactor, Primary: display.Primary})
	}
	mygo.RunOnMain(s.flushPendingOpen)
	return Bootstrap{Info: info, Snapshot: snapshot, History: s.monitor.History()}
}
func (s *System) Refresh() metrics.Snapshot { return s.refresh(true) }
func (s *System) History() []metrics.Trend  { return s.monitor.History() }
func (s *System) HistorySince(after string) ([]metrics.Trend, error) {
	at, err := time.Parse(time.RFC3339Nano, after)
	if err != nil {
		return nil, fmt.Errorf("invalid history timestamp: %w", err)
	}
	return s.monitor.HistorySince(at), nil
}
func (s *System) Processes() metrics.ProcessList { return s.monitor.Processes() }
func (s *System) Connections(ctx context.Context) (metrics.Connections, error) {
	before := s.monitor.Processes()
	connections, err := metrics.ReadConnections(ctx, time.Duration(s.config.ConnectionTimeoutSeconds)*time.Second, time.Duration(s.config.ConnectionSampleIntervalSeconds)*time.Second)
	connections.BindProcesses(before)
	return connections, err
}

func (s *System) OpenFullDiskAccessSettings() error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("Full Disk Access settings are available on macOS only")
	}
	return mygo.Shell.OpenExternal("x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?Privacy_AllFiles")
}
func (s *System) HideWindow(ctx context.Context) { mygo.CallerWindow(ctx).Hide() }
func (s *System) refresh(force bool) metrics.Snapshot {
	s.refreshMu.Lock()
	snapshot := s.monitor.Refresh(force)
	s.mu.Lock()
	notifyCharge := s.preferences.Alerts.Charged
	s.mu.Unlock()
	goal := s.charge.sample(snapshot.Battery, notifyCharge)
	s.mu.Lock()
	frame, publish := s.trayFrameLocked(snapshot)
	if enabled := s.preferences.Alerts; enabled != (AlertPreferences{}) {
		s.alerts.goal = goal
		for _, notice := range s.alerts.check(enabled, &s.config, snapshot, s.monitor.Processes()) {
			ctx := s.alerts.begin(s.alertContext, notice.ID)
			go s.deliverAlert(ctx, notice)
		}
	}
	s.mu.Unlock()
	if s.chargeVisible.Load() {
		if err := ChargePanelChanged.Broadcast(true); err != nil {
			log.Printf("update charge panel: %v", err)
		}
	}
	if s.mainVisible.Load() {
		if err := MetricsChanged.Broadcast(snapshot); err != nil {
			log.Printf("publish metrics: %v", err)
		}
	}
	s.refreshMu.Unlock()
	if publish != nil {
		publish(frame)
	}
	return snapshot
}

func main() {
	cfg, err := parseConfig(configJSON)
	if err != nil {
		log.Fatal(err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		log.Fatal(err)
	}
	configDir, err := os.UserConfigDir()
	if err != nil {
		log.Fatal(err)
	}
	configDir, err = migrateConfigDirectory(configDir)
	if err != nil {
		log.Fatal(err)
	}
	preferencesPath := filepath.Join(configDir, "preferences.json")
	preferences, err := readPreferences(preferencesPath, cfg.defaultPreferences())
	if err != nil {
		log.Fatal(err)
	}
	platformTargets := cfg.ScanTargets[runtime.GOOS]
	targets := make([]metrics.ScanTarget, len(platformTargets))
	for i, target := range platformTargets {
		if suffix, found := strings.CutPrefix(target.Path, "~/"); found {
			target.Path = filepath.Join(home, suffix)
		}
		targets[i] = target
	}
	machineReady := make(chan struct{})
	service := &System{devices: devices.NewMonitor(time.Duration(cfg.DeviceRefreshSeconds) * time.Second), config: cfg, preferences: preferences, preferencesPath: preferencesPath, machineReady: machineReady, monitor: metrics.NewMonitor(metrics.Options{
		Interval:               time.Duration(cfg.MetricsIntervalSeconds) * time.Second,
		DiskInterval:           time.Duration(cfg.SampleIntervalSeconds) * time.Second,
		ProcessInterval:        time.Duration(cfg.ProcessIntervalSeconds) * time.Second,
		HistorySeconds:         cfg.HistorySeconds,
		PowerAssertionInterval: time.Duration(cfg.PowerAssertionIntervalSeconds) * time.Second,
	}), info: AppInfo{Version: mygo.App.Version(), LocalUpdates: usesLocalUpdates(), RefreshSeconds: cfg.MetricsIntervalSeconds,
		DiskRefreshSeconds: cfg.SampleIntervalSeconds, ProcessRefreshSeconds: cfg.ProcessIntervalSeconds,
		HistorySeconds: cfg.HistorySeconds, ScanTargets: targets, PowerAssertionRefreshSeconds: cfg.PowerAssertionIntervalSeconds}}
	if !service.info.LocalUpdates {
		service.updates = newUpdateManager(filepath.Join(configDir, "updater.json"), nil, func() { mygo.App.Relaunch() })
		service.updates.setCheckInterval(time.Duration(cfg.UpdateIntervalSeconds) * time.Second)
	}
	service.charge.device = nativeChargeDevice{min: cfg.CustomChargeMinimum, helperCheckSeconds: cfg.PowerAssertionIntervalSeconds}
	service.monitor.SetBackgroundProcesses(preferences.Alerts.CPU)
	service.monitor.SetSensorsDetailed(false)
	service.devices.SetActive(false)
	go func() {
		machine := metrics.ReadMachine(time.Duration(cfg.MachineInfoTimeoutSeconds) * time.Second)
		service.mu.Lock()
		service.info.Machine = machine
		service.mu.Unlock()
		close(machineReady)
	}()
	configureUpdateClient(service)
	service.displays = displays.New(cfg.DisplayStepPercent, time.Duration(cfg.DeviceRefreshSeconds)*time.Second)
	service.startup = newStartupSettings(configDir)
	service.launcher, err = newLauncher(filepath.Join(configDir, "launcher.json"),
		launcherPrefs{Enabled: cfg.Launcher.DefaultEnabled, Files: cfg.Launcher.DefaultFiles, Shortcut: cfg.Launcher.DefaultShortcut[runtime.GOOS], Appearance: cfg.Launcher.DefaultAppearance},
		home, cfg.Launcher.Files[runtime.GOOS], cfg.Launcher.WeChatPaths, time.Duration(cfg.Launcher.FileRebuildMinutes)*time.Minute)
	if err != nil {
		log.Fatal(err)
	}
	service.launcher.usage = loadLauncherUsage(configDir, cfg.Launcher)
	var btWarming atomic.Bool
	service.launcher.prewarmBluetooth = func() {
		if service.devices == nil || !btWarming.CompareAndSwap(false, true) {
			return
		}
		defer btWarming.Store(false)
		bt, err := service.devices.PairedBluetooth()
		if err != nil {
			return
		}
		service.launcher.bluetooth.Store(&bt)
	}
	if runtime.GOOS == "darwin" {
		store := clipboardStore{dir: filepath.Join(configDir, "clipboard"), config: cfg.ClipboardHistory}
		service.clipboard = &clipboardHistory{store: store}
		if err := mygo.Protocol.Handle(clipboardPreviewScheme, store); err != nil {
			log.Fatal(err)
		}
	}
	mygo.Bind(service)
	if err := mygo.Protocol.Handle(appicon.Scheme, appicon.Handler()); err != nil {
		log.Fatal(err)
	}

	mygo.App.SetLanguages("en", "zh")
	mygo.App.OnWindowAllClosed(func() {})
	// Start as a menu bar app until the launch event tells us to show a window.
	mygo.App.Dock.Hide()
	mygo.App.WhenReady(func() {
		if service.updates != nil {
			if !mygo.IsDev() {
				service.updates.resumeCharge(&service.charge)
			}
			service.updates.start()
		}
		ctx, cancel := context.WithCancel(context.Background())
		service.alertContext = ctx
		observePasteTargets()
		if preferences.DisplayKeys {
			service.displays.Enable(true)
		}
		openedAtLogin := mygo.App.WasOpenedAtLogin() || hasLoginLaunchEvent()
		applyLanguage(preferences.Language)
		localization.SetLanguage(mygo.App.Locale())
		service.startup.initialize(cfg.DefaultOpenAtLogin)
		if service.clipboard != nil {
			service.clipboard.setRecording(true)
		}
		service.calculatorInput.selectKeyboard = inputsource.UseSystemKeyboard
		setCalculatorFocus := func(focused bool) {
			service.calculatorInput.focused = focused
			if err := service.calculatorInput.sync(); err != nil {
				log.Printf("calculator input source: %v", err)
			}
		}
		quitting := false
		var mainWin *mygo.Window
		var reclaimTimer *time.Timer
		const mainIdleReclaim = 5 * time.Minute
		cancelReclaim := func() {
			if reclaimTimer != nil {
				reclaimTimer.Stop()
				reclaimTimer = nil
			}
		}
		scheduleReclaim := func() {
			cancelReclaim()
			if quitting {
				return
			}
			var timer *time.Timer
			timer = time.AfterFunc(mainIdleReclaim, func() {
				mygo.RunOnMain(func() {
					if reclaimTimer != timer {
						return
					}
					reclaimTimer = nil
					if quitting || mainWin == nil || mainWin.IsVisible() {
						return
					}
					w := mainWin
					mainWin = nil
					service.mainInitialized = false
					service.setMainVisible(false)
					w.Destroy()
				})
			})
			reclaimTimer = timer
		}
		ensureMainWindow := func() *mygo.Window {
			if mainWin != nil {
				return mainWin
			}
			win := mygo.NewWindow(mygo.WindowOptions{
				Title: "RockshinOps", URL: "/", Width: 1250, Height: 820,
				MinWidth: 900, MinHeight: 600, StateKey: "main", Hidden: true,
				TitleBarStyle:        mygo.TitleBarHiddenInset,
				TrafficLightPosition: &mygo.Point{X: 18, Y: 20},
				Transparent:          true,
				Vibrancy:             mygo.VibrancySidebar,
			})
			windowchrome.InstallTopDrag(win.NativeHandle())
			win.OnShow(func() {
				cancelReclaim()
				service.setMainVisible(true)
				setDockVisible(true)
			})
			win.OnFocus(func() {
				setCalculatorFocus(true)
				cancelReclaim()
				service.setMainVisible(true)
			})
			win.OnBlur(func() { setCalculatorFocus(false) })
			win.OnHide(func() {
				setCalculatorFocus(false)
				service.setMainVisible(false)
				if !quitting {
					setDockVisible(false)
				}
				scheduleReclaim()
			})
			win.OnClose(func(e *mygo.CloseEvent) {
				if !quitting {
					e.PreventDefault()
					win.Hide()
				}
			})
			mainWin = win
			return win
		}
		showMainWindow := func() *mygo.Window {
			cancelReclaim()
			win := ensureMainWindow()
			service.setMainVisible(true)
			setDockVisible(true)
			win.Show()
			return win
		}
		observeAppHide(func() {
			if quitting || mainWin == nil || !mainWin.IsVisible() {
				return
			}
			mainWin.Hide()
			unhideAppWithoutActivation()
		})
		if openedAtLogin {
			service.setMainVisible(false)
		} else {
			showMainWindow()
		}
		openWindow := func() {
			showMainWindow().Focus()
			go service.refresh(true)
		}
		service.openMainWindow = openWindow
		openSettings := func(*mygo.MenuItem, *mygo.Window) {
			openWindow()
			service.queueOrBroadcastPage("settings")
		}
		updateItem := func() *mygo.MenuItem {
			return &mygo.MenuItem{Label: "检查更新…", Click: func(*mygo.MenuItem, *mygo.Window) { service.CheckForUpdates() }}
		}
		menubar.SetActionHandler(func(action string) {
			mygo.RunOnMain(func() {
				switch action {
				case "open":
					openWindow()
				case "settings":
					openSettings(nil, nil)
				case "menuBarSettings":
					openWindow()
					service.queueOrBroadcastPage("menubar")
				case "quit":
					mygo.App.Quit()
				}
			})
		})
		startMenuBar(cfg.MenuBarManager, filepath.Dir(preferencesPath))
		service.launcher.start()
		mygo.App.SetMenu(localizedMenu([]*mygo.MenuItem{
			{Role: mygo.RoleAppMenu, Submenu: []*mygo.MenuItem{
				{Role: mygo.RoleAbout},
				updateItem(), mygo.Separator(),
				{Label: "设置…", Accelerator: "CmdOrCtrl+,", Click: openSettings}, mygo.Separator(),
				{Role: mygo.RoleServices}, mygo.Separator(), {Role: mygo.RoleHide}, {Role: mygo.RoleHideOthers}, {Role: mygo.RoleUnhide}, mygo.Separator(), {Role: mygo.RoleQuit},
			}},
			{Role: mygo.RoleEditMenu}, viewMenu(mygo.IsDev()), {Role: mygo.RoleWindowMenu},
		}))
		capacityItem := &mygo.MenuItem{Label: "正在读取磁盘容量…", Disabled: true}
		updatedItem := &mygo.MenuItem{Label: "RockshinOps · 本机监控", Disabled: true}
		activityItem := &mygo.MenuItem{Label: "正在采样…", Disabled: true}
		trayItems := []*mygo.MenuItem{capacityItem, activityItem, updatedItem, mygo.Separator()}
		var awake *keepAwake
		batteryTray := chargeTray{service: service}
		if runtime.GOOS == "darwin" {
			trayItems = append(trayItems, &mygo.MenuItem{Label: "充电管理…", Click: func(*mygo.MenuItem, *mygo.Window) { batteryTray.toggle() }})
			awake = newKeepAwake(cfg.KeepAwakeMinutes, cfg.KeepAwakeExtendMinutes)
			service.awake = awake
			awake.dispatch = mygo.RunOnMain
			awake.menuOpen = menuTracking
			awake.menuActive = menuTrackingActive
			awake.path = filepath.Join(configDir, "keep-awake.json")
			awake.rules, err = readAwakeRules(awake.path, cfg.DefaultAwakeRules)
			if err != nil {
				awake.rules = cfg.DefaultAwakeRules
				awakeMenuError("无法读取自动唤醒设置", err)
			}
			awake.syncWatching()
			trayItems = append(trayItems, awake.menu, awake.stopItem, &mygo.MenuItem{Label: "剪贴板历史", Click: func(*mygo.MenuItem, *mygo.Window) {
				service.launcher.show(true)
			}}, mygo.Separator())
		}
		trayItems = append(trayItems,
			&mygo.MenuItem{Label: "打开 RockshinOps", Click: func(*mygo.MenuItem, *mygo.Window) { openWindow() }},
			&mygo.MenuItem{Label: "设置…", Click: openSettings},
			updateItem(),
			&mygo.MenuItem{Label: "立即刷新", Click: func(*mygo.MenuItem, *mygo.Window) { go service.refresh(true) }},
			mygo.Separator(), &mygo.MenuItem{Role: mygo.RoleQuit, Label: "退出 RockshinOps"},
		)
		tray, err := mygo.NewTray(mygo.TrayOptions{
			ID: "rockshinops.storage", Icon: diskIcon(), IconIsTemplate: true,
			Title: "—", ToolTip: localization.T("RockshinOps · 剩余可写空间"),
			Menu: localizedMenu(trayItems),
		})
		if err != nil {
			log.Fatalf("create RockshinOps tray: %v", err)
		}
		if awake != nil {
			awake.localize()
		}
		batteryTray.fallback = tray
		refreshOwnMenuBarItems()
		lastTitle := "—"
		var lastImage []byte
		var lastCapacityLabel, lastActivityLabel, lastUpdatedLabel, lastToolTip string
		language := preferences.Language
		var latest trayFrame
		paintIcon := func(frame trayFrame) {
			if runtime.GOOS == "darwin" {
				frame.preferences.MenuBarItems = batteryTray.paint(frame)
			}
			selectedTitle := menuBarTitle(frame.preferences, frame.snapshot)
			active := awake != nil && awake.assertion != 0
			if active {
				selectedTitle = strings.TrimPrefix(selectedTitle+" · "+awake.menu.Label, " · ")
			}
			// macOS shows icons with values as one template image; elsewhere, or if drawing fails, the labeled text title.
			image := menuBarImage(frame.preferences.MenuBarItems, frame.snapshot, active, trayimage.Battery{})
			if image != nil && !bytes.Equal(image, lastImage) {
				if err := tray.SetIcon(image, true); err != nil {
					log.Printf("set menu bar image: %v", err)
					image = nil
				} else {
					if lastTitle != "" {
						tray.SetTitle("")
					}
					lastImage, lastTitle = image, ""
				}
			}
			if image == nil && (selectedTitle != lastTitle || lastImage != nil) {
				if lastImage != nil {
					if err := tray.SetIcon(diskIcon(), true); err != nil {
						log.Printf("restore menu bar icon: %v", err)
					}
				}
				tray.SetTitle(selectedTitle)
				lastImage, lastTitle = nil, selectedTitle
			}
			toolTip := "RockshinOps" + localization.T(" · 本机监控")
			if selectedTitle != "" {
				toolTip = "RockshinOps · " + selectedTitle
			}
			if toolTip != lastToolTip {
				tray.SetToolTip(toolTip)
				lastToolTip = toolTip
			}
		}
		// Keep the status button and its menu stable throughout nested tracking.
		paintLatest := func() {
			if quitting || latest.sequence == 0 || menuTracking() {
				return
			}
			paintIcon(latest)
			s := latest.snapshot
			var capacityLabel string
			if s.Disk.CapacityError == "" {
				title := storage.FormatCapacity(s.Disk.Volume.Available)
				capacityLabel = localization.T("剩余 ") + title + localization.T(" / 共 ") + storage.FormatCapacity(s.Disk.Volume.Total)
			} else {
				capacityLabel = localization.T("容量读取失败")
			}
			if capacityLabel != lastCapacityLabel {
				capacityItem.SetLabel(capacityLabel)
				lastCapacityLabel = capacityLabel
			}
			var activityLabel string
			if s.CPU.Ready && s.Memory.Error == "" {
				activityLabel = fmt.Sprintf(localization.T("CPU %.0f%% · 内存 %s"), s.CPU.Usage, storage.FormatCapacity(s.Memory.Used))
			} else {
				activityLabel = localization.T("CPU / 内存采样中或不可用")
			}
			if activityLabel != lastActivityLabel {
				activityItem.SetLabel(activityLabel)
				lastActivityLabel = activityLabel
			}
			updatedLabel := localization.T("更新于 ") + s.UpdatedAt.Local().Format("15:04:05")
			if updatedLabel != lastUpdatedLabel {
				updatedItem.SetLabel(updatedLabel)
				lastUpdatedLabel = updatedLabel
			}
		}
		if awake != nil {
			awake.onChange = paintLatest
		}
		if runtime.GOOS == "darwin" {
			tray.OnAppearanceChange(paintLatest)
		}
		var dispatchMu sync.Mutex
		var lastDispatchedTitle, lastDispatchedLang, lastDispatchedCapErr, lastDispatchedBatErr string
		var lastDispatchedMenuBar []string
		var lastDispatchedExternal, lastDispatchedPresent, lastDispatchedCharging bool
		var lastDispatchedIcon BatteryIconPreferences
		var lastDispatchedAt time.Time
		var pendingFrame trayFrame
		var hasPendingFrame bool
		applyFrame := func(frame trayFrame) {
			if quitting || frame.sequence <= latest.sequence {
				return
			}
			if language != frame.preferences.Language {
				language = frame.preferences.Language
				applyLanguage(language)
			}
			s := frame.snapshot
			latest = frame
			if awake != nil {
				awake.evaluate(s.Battery)
			}
			paintLatest()
		}
		observeMenuTracking(func() {
			if quitting {
				return
			}
			var pending trayFrame
			var hasPending bool
			dispatchMu.Lock()
			if hasPendingFrame {
				pending, hasPending, hasPendingFrame = pendingFrame, true, false
			}
			dispatchMu.Unlock()
			if hasPending {
				applyFrame(pending)
			}
			if awake != nil {
				awake.refresh()
			}
			paintLatest()
		})
		publishMain := newTrayPublisher(mygo.RunOnMain, applyFrame)
		publish := func(frame trayFrame) {
			title := menuBarTitle(frame.preferences, frame.snapshot)
			now := time.Now()
			awakeWatching := awake != nil && awake.watching.Load()
			dispatchMu.Lock()
			skip := !service.mainVisible.Load() &&
				!awakeWatching &&
				!lastDispatchedAt.IsZero() &&
				now.Sub(lastDispatchedAt) < 10*time.Second &&
				!frame.snapshot.Disk.CapacityFresh &&
				title == lastDispatchedTitle &&
				slices.Equal(frame.preferences.MenuBarItems, lastDispatchedMenuBar) &&
				frame.preferences.Language == lastDispatchedLang &&
				frame.snapshot.Disk.CapacityError == lastDispatchedCapErr &&
				frame.preferences.BatteryIcon == lastDispatchedIcon &&
				frame.snapshot.Battery.Charging == lastDispatchedCharging &&
				frame.snapshot.Battery.ExternalPower == lastDispatchedExternal &&
				frame.snapshot.Battery.Present == lastDispatchedPresent &&
				frame.snapshot.Battery.Error == lastDispatchedBatErr
			deferred := false
			if !skip {
				lastDispatchedTitle = title
				lastDispatchedMenuBar = slices.Clone(frame.preferences.MenuBarItems)
				lastDispatchedLang = frame.preferences.Language
				lastDispatchedCapErr = frame.snapshot.Disk.CapacityError
				lastDispatchedIcon = frame.preferences.BatteryIcon
				lastDispatchedCharging = frame.snapshot.Battery.Charging
				lastDispatchedExternal = frame.snapshot.Battery.ExternalPower
				lastDispatchedPresent = frame.snapshot.Battery.Present
				lastDispatchedBatErr = frame.snapshot.Battery.Error
				lastDispatchedAt = now
				if menuTrackingActive() {
					pendingFrame = frame
					hasPendingFrame = true
					deferred = true
				} else {
					hasPendingFrame = false
				}
			}
			dispatchMu.Unlock()
			if skip || deferred {
				return
			}
			publishMain(frame)
		}
		service.mu.Lock()
		service.publishTray = publish
		service.mu.Unlock()
		mygo.App.OnLocaleChanged(func(language string) {
			localization.SetLanguage(language)
			if runtime.GOOS == "darwin" {
				if _, err := menubar.Native("localize", menuBarStrings()); err != nil {
					log.Printf("localize menu bar: %v", err)
				}
			}
			if awake != nil {
				awake.localize()
			}
			go service.refresh(true)
		})
		mygo.App.OnBeforeQuit(func(event *mygo.QuitEvent) {
			if awake != nil {
				if err := awake.endSession(); err != nil {
					if !event.SessionEnding {
						event.PreventDefault()
						awakeMenuError("无法结束保持唤醒", err)
						return
					}
					log.Printf("stop keeping awake on quit: %v", err)
				}
			}
			if err := service.charge.finish(service.updates); err != nil {
				log.Printf("finish battery charge session: %v", err)
				if !event.SessionEnding && !service.confirmChargeQuit(err) {
					event.PreventDefault()
					return
				}
			}
			quitting = true
			cancelReclaim()
			service.calculatorInput.page = false
			setCalculatorFocus(false)
			service.displays.Stop()
			service.devices.Stop()
			if service.clipboard != nil {
				service.clipboard.setRecording(false)
			}
			cancel()
			_, _ = menubar.Native("stop", nil)
		})
		mygo.App.OnActivate(func(visible bool) {
			if service.chargeVisible.Load() {
				return
			}
			if mainWin == nil || !mainWin.IsVisible() {
				openWindow()
			} else {
				setDockVisible(true)
			}
		})
		verifyAwake := func() {
			if awake != nil && !quitting {
				awakeMenuError("无法保持唤醒", awake.verify())
			}
		}
		mygo.Power.OnLockScreen(verifyAwake)
		mygo.Power.OnUnlockScreen(verifyAwake)
		mygo.Power.OnResume(func() {
			service.displays.Invalidate()
			verifyAwake()
			go service.refresh(true)
		})
		go func() {
			service.refresh(!openedAtLogin)
			ticker := time.NewTicker(time.Duration(cfg.MetricsIntervalSeconds) * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					service.refresh(false)
				}
			}
		}()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func viewMenu(dev bool) *mygo.MenuItem {
	if dev {
		return &mygo.MenuItem{Role: mygo.RoleViewMenu}
	}
	// MyGo's default View menu includes reload shortcuts even in production.
	return &mygo.MenuItem{Role: mygo.RoleViewMenu, Submenu: []*mygo.MenuItem{
		{Role: mygo.RoleResetZoom}, {Role: mygo.RoleZoomIn}, {Role: mygo.RoleZoomOut},
		mygo.Separator(), {Role: mygo.RoleToggleFullScreen},
	}}
}

func localizedMenu(items []*mygo.MenuItem) *mygo.Menu {
	var bind func([]*mygo.MenuItem)
	bind = func(items []*mygo.MenuItem) {
		for _, item := range items {
			if item.Label != "" {
				key := item.Label
				item.Label = localization.T(key)
				mygo.App.OnLocaleChanged(func(language string) {
					localization.SetLanguage(language)
					item.SetLabel(localization.T(key))
				})
			}
			bind(item.Submenu)
		}
	}
	bind(items)
	return mygo.NewMenu(items)
}
