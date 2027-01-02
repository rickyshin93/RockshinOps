package main

import (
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
	"rockshinops/internal/battery"
	"rockshinops/internal/calculator"
	"rockshinops/internal/clipboard"
	"rockshinops/internal/devices"
	"rockshinops/internal/diskops"
	"rockshinops/internal/displays"
	"rockshinops/internal/inputsource"
	"rockshinops/internal/launcher"
	"rockshinops/internal/localization"
	"rockshinops/internal/menubar"
	"rockshinops/internal/metrics"
	"rockshinops/internal/prefs"
	"rockshinops/internal/screenshot"
	"rockshinops/internal/tray"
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
	screenshot        *screenshot.Engine
	devices           *devices.Monitor
	displays          *displays.Controller
	configDir         string
	prefs             *prefs.Store
	startup           *prefs.Startup
	mu                sync.Mutex
	refreshMu         sync.Mutex
	monitor           *metrics.Monitor
	alerts            alertMonitor
	charge            *battery.Controller
	menuBar           *menubar.Manager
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
	pendingCalculator []string
	checkingUpdates   atomic.Bool
	updates           *updateManager
	publishTray       func(tray.Frame)
	traySequence      uint64
	launcher          *launcher.Service
	awake             *keepAwake
	clipboard         *clipboard.Service
	calculator        *calculator.Engine
	openMainWindow    func()
}

func (s *System) initPrefsStore(path string, initial prefs.Preferences, startup *prefs.Startup) {
	s.startup = startup
	var charge prefs.ChargeRestorer
	if s.charge != nil {
		charge = s.charge
	}
	s.prefs = prefs.NewStore(path, initial, startup, charge, prefs.Hooks{
		CurrentSnapshot: func() metrics.Snapshot {
			if s.monitor == nil {
				return metrics.Snapshot{}
			}
			return s.monitor.Current()
		},
		OnChanged: func(prev, next prefs.Preferences) {
			if next.DisplayKeys != prev.DisplayKeys && s.displays != nil {
				s.displays.Enable(next.DisplayKeys)
			}
			if next.Alerts != prev.Alerts {
				if s.monitor != nil {
					s.monitor.SetBackgroundProcesses(next.Alerts.CPU)
				}
				s.mu.Lock()
				s.alerts.resetDisabled(next.Alerts)
				s.mu.Unlock()
			}
			s.mu.Lock()
			var snap metrics.Snapshot
			if s.monitor != nil {
				snap = s.monitor.Current()
			}
			frame, publish := s.trayFrameLocked(snap, next)
			s.mu.Unlock()
			if publish != nil {
				publish(frame)
			}
		},
	})
}

func (s *System) currentPrefs() prefs.Preferences {
	if s.prefs == nil {
		return prefs.Preferences{}
	}
	return s.prefs.Current()
}

func (s *System) trayFrameLocked(snapshot metrics.Snapshot, p prefs.Preferences) (tray.Frame, func(tray.Frame)) {
	s.traySequence++
	return tray.Frame{
		Sequence:         s.traySequence,
		Language:         p.Language,
		MenuBarItems:     slices.Clone(p.MenuBarItems),
		ChargeManagement: p.ChargeManagement,
		BatteryIcon: tray.BatteryIconConfig{
			Style:         p.BatteryIcon.Style,
			ShowPercent:   p.BatteryIcon.ShowPercent,
			LowPowerColor: p.BatteryIcon.LowPowerColor,
		},
		Snapshot: snapshot,
	}, s.publishTray
}

func (s *System) setMainVisible(visible bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mainVisible.Store(visible)
	if s.monitor != nil {
		s.monitor.SetActive(visible)
	}
	if s.devices != nil {
		s.devices.SetActive(visible && s.activePage == "devices")
	}
}

func (s *System) SetActivePage(page string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.activePage
	s.activePage = page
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
		return calculator.Opened.Broadcast(expression)
	}
	s.pendingPage = ""
	s.pendingCalculator = append(s.pendingCalculator, expression)
	return nil
}

func (s *System) flushPendingOpen(window *mygo.Window) {
	if window == nil || window.IsDestroyed() {
		return
	}
	s.mainInitialized = true
	page, expressions := s.pendingPage, s.pendingCalculator
	s.pendingPage, s.pendingCalculator = "", nil
	for _, expression := range expressions {
		if err := calculator.Opened.Broadcast(expression); err != nil {
			log.Printf("open calculator: %v", err)
		}
	}
	if page != "" {
		s.broadcastPage(page)
	}
}

func (s *System) Initialize(ctx context.Context) Bootstrap {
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
	mygo.RunOnMain(func() {
		if ctx.Err() == nil {
			s.flushPendingOpen(mygo.CallerWindow(ctx))
		}
	})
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
	p := s.currentPrefs()
	goal := 0
	if s.charge != nil {
		goal = s.charge.Sample(snapshot.Battery, p.Alerts.Charged)
	}
	s.mu.Lock()
	p = s.currentPrefs()
	frame, publish := s.trayFrameLocked(snapshot, p)
	if enabled := p.Alerts; enabled != (prefs.AlertPreferences{}) {
		s.alerts.goal = goal
		for _, notice := range s.alerts.check(enabled, &s.config, snapshot, s.monitor.Processes()) {
			ctx := s.alerts.begin(s.alertContext, notice.ID)
			go s.deliverAlert(ctx, notice)
		}
	}
	s.mu.Unlock()
	if s.chargeVisible.Load() {
		if err := battery.ChargePanelChanged.Broadcast(true); err != nil {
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

func (s *System) sampleUntil(ctx context.Context, interval time.Duration, initialForce bool) {
	powerChanges, stop := battery.WatchPowerSource()
	defer stop()
	s.refresh(initialForce)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-powerChanges:
			ticker.Reset(interval)
		case <-ticker.C:
		}
		s.refresh(false)
	}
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
	configDir, err = prefs.MigrateConfigDirectory(configDir)
	if err != nil {
		log.Fatal(err)
	}
	preferencesPath := filepath.Join(configDir, "preferences.json")
	preferences, err := prefs.Read(preferencesPath, cfg.defaultPreferences())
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
	service := &System{devices: devices.NewMonitor(time.Duration(cfg.DeviceRefreshSeconds) * time.Second), configDir: configDir, config: cfg, machineReady: machineReady, monitor: metrics.NewMonitor(metrics.Options{
		Interval:               time.Duration(cfg.MetricsIntervalSeconds) * time.Second,
		DiskInterval:           time.Duration(cfg.SampleIntervalSeconds) * time.Second,
		ProcessInterval:        time.Duration(cfg.ProcessIntervalSeconds) * time.Second,
		HistorySeconds:         cfg.HistorySeconds,
		PowerAssertionInterval: time.Duration(cfg.PowerAssertionIntervalSeconds) * time.Second,
	}), info: AppInfo{Version: mygo.App.Version(), LocalUpdates: usesLocalUpdates(), RefreshSeconds: cfg.MetricsIntervalSeconds,
		DiskRefreshSeconds: cfg.SampleIntervalSeconds, ProcessRefreshSeconds: cfg.ProcessIntervalSeconds,
		HistorySeconds: cfg.HistorySeconds, ScanTargets: targets, PowerAssertionRefreshSeconds: cfg.PowerAssertionIntervalSeconds}}
	quitCoord := &quitCoordinator{}
	if !service.info.LocalUpdates {
		service.updates = newUpdateManager(filepath.Join(configDir, "updater.json"), nil, func() {
			quitCoord.requestRelaunch(func() { mygo.App.Relaunch(service.updates.relaunchArgs()...) })
		})
		service.updates.setCheckInterval(time.Duration(cfg.UpdateIntervalSeconds) * time.Second)
	}
	batteryCfg := cfg.batteryConfig()
	service.charge = battery.NewController(battery.NewNativeAdapter(batteryCfg, awakeAppRunning), batteryCfg, preferences.ChargeManagement)
	service.displays = displays.New(cfg.DisplayStepPercent, time.Duration(cfg.DeviceRefreshSeconds)*time.Second)
	service.calculator = calculator.NewEngine(configDir, cfg.CalculatorFormat)
	service.initPrefsStore(preferencesPath, preferences, prefs.NewStartup(configDir))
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
	service.clipboard = clipboard.NewService(filepath.Join(configDir, "clipboard"), cfg.ClipboardHistory, clipboard.Hooks{
		MenuTrackingActive: menuTrackingActive,
		PanelVersion:       func() uint64 { return service.launcher.PanelVersion() },
		IsLauncherPanel:    func(w *mygo.Window) bool { return w == service.launcher.Panel() },
	})
	service.launcher, err = launcher.New(filepath.Join(configDir, "launcher.json"),
		launcher.Prefs{Enabled: cfg.Launcher.DefaultEnabled, Files: cfg.Launcher.DefaultFiles, Shortcut: cfg.Launcher.DefaultShortcut[runtime.GOOS], Appearance: cfg.Launcher.DefaultAppearance},
		home, cfg.Launcher, launcher.Deps{
			ConnectionTimeoutSeconds: cfg.ConnectionTimeoutSeconds,
			Present:                  presentWindow,
			Clipboard:                service.clipboard,
			Calculator:               service.calculator,
			Devices:                  service.devices,
			AwakeRunning: func() (bool, bool) {
				if service.awake == nil {
					return false, false
				}
				var running bool
				mygo.RunOnMain(func() { running = service.awake.assertion != 0 })
				return true, running
			},
			AwakeToggle: func(expectRunning bool) error {
				if service.awake == nil {
					return errors.New(localization.T("无法保持唤醒"))
				}
				var err error
				mygo.RunOnMain(func() {
					switch {
					case expectRunning != (service.awake.assertion != 0):
						err = errors.New(localization.T("操作已变化，请重新搜索。"))
					case expectRunning:
						err = service.awake.endSession()
					default:
						err = service.awake.start(0)
					}
				})
				return err
			},
			TerminateProcess:     service.TerminateProcess,
			TerminatePortProcess: service.TerminatePortProcess,
			OpenCalculator: func(expression string) error {
				if service.openMainWindow != nil {
					service.openMainWindow()
				}
				return service.sendCalculatorOpened(expression)
			},
		})
	if err != nil {
		log.Fatal(err)
	}
	service.launcher.LoadUsage(configDir)
	service.screenshot = screenshot.New(cfg.Screenshot, configDir, home, mygo.GlobalShortcut, screenshot.Hooks{
		OnMain: mygo.RunOnMain, Tracking: menuTrackingActive,
		HideLauncher: func() uintptr {
			if panel := service.launcher.Panel(); panel != nil {
				handle := panel.NativeHandle()
				if panel.IsVisible() {
					service.launcher.Hide()
				}
				return handle
			}
			return 0
		},
	})
	if runtime.GOOS == "darwin" {
		service.charge.LoadPowerMode(filepath.Join(configDir, "battery-power-mode.json"))
		if h := service.clipboard.Handler(); h != nil {
			if err := mygo.Protocol.Handle(clipboard.PreviewScheme, h); err != nil {
				log.Fatal(err)
			}
		}
	}
	service.menuBar = menubar.NewManager(cfg.MenuBarManager, configDir)
	menuBarIPC := service.menuBar.IPC()
	batteryIPC := battery.NewService(service.charge, battery.ServiceDeps{
		CurrentBattery:  func() metrics.Battery { return service.monitor.Current().Battery },
		EnergyThreshold: func() int { return service.prefs.Current().EnergyThreshold },
		TriggerRefresh:  func() { service.refresh(false) },
		OpenChargeSettings: func() {
			if service.openMainWindow != nil {
				service.openMainWindow()
			}
			service.queueOrBroadcastPage("energy")
		},
	})
	devicesIPC := devices.NewService(service.devices, service.displays, func() error {
		_, err := menuBarIPC.MenuBarPermission("accessibility")
		return err
	})
	storageIPC := diskops.NewService(diskops.Config{
		ScanTargets:             targets,
		CleanupIdleDays:         cfg.CleanupIdleDays,
		CleanupDownloadMinBytes: cfg.CleanupDownloadMinBytes,
	})
	mygo.Bind(service)
	mygo.BindAs("Preferences", service.prefs.IPC())
	mygo.BindAs("Battery", batteryIPC)
	mygo.BindAs("Devices", devicesIPC)
	mygo.BindAs("MenuBar", menuBarIPC)
	mygo.BindAs("Calculator", service.calculator.IPC())
	mygo.BindAs("Storage", storageIPC)
	mygo.BindAs("Clipboard", service.clipboard.IPC())
	mygo.BindAs("Launcher", service.launcher.IPC())
	mygo.BindAs("Screenshot", service.screenshot.IPC())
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
				service.updates.resumeCharge(service.charge, func() error {
					p := service.prefs.Current()
					p.ChargeManagement = true
					_, err := service.prefs.Save(p)
					return err
				})
			}
			service.updates.start()
		}
		service.charge.LoadLimit(filepath.Join(configDir, "charge-limit.json"))
		ctx, cancel := context.WithCancel(context.Background())
		service.alertContext = ctx
		service.clipboard.ObservePasteTargets()
		if preferences.DisplayKeys {
			service.displays.Enable(true)
		}
		openedAtLogin := mygo.App.WasOpenedAtLogin() || prefs.HasLoginLaunchEvent()
		prefs.ApplyLanguage(preferences.Language)
		localization.SetLanguage(mygo.App.Locale())
		service.startup.Initialize(cfg.DefaultOpenAtLogin)
		service.clipboard.SetRecording(true)
		service.calculator.SetKeyboardSelector(inputsource.UseSystemKeyboard)
		desk := &desktop{service: service, dock: setDockVisible, present: presentWindow}
		observeAppHide(func() {
			if desk.quitting || desk.mainWin == nil || !desk.mainWin.IsVisible() {
				return
			}
			desk.mainWin.Hide()
			unhideAppWithoutActivation()
		})
		if openedAtLogin {
			service.setMainVisible(false)
		} else {
			desk.show(false)
		}
		openWindow := desk.open
		service.openMainWindow = openWindow
		updateItem := func() *mygo.MenuItem {
			return &mygo.MenuItem{Label: "检查更新…", Click: func(*mygo.MenuItem, *mygo.Window) { service.CheckForUpdates() }}
		}
		menubar.SetActionHandler(func(action string) {
			mygo.RunOnMain(func() {
				switch action {
				case "open":
					openWindow()
				case "settings":
					desk.openSettings(nil, nil)
				case "menuBarSettings":
					openWindow()
					service.queueOrBroadcastPage("menubar")
				case "quit":
					mygo.App.Quit()
				}
			})
		})
		service.menuBar.Start(cfg.MenuBarManager)
		service.launcher.Start()
		service.screenshot.Start()
		mygo.App.SetMenu(localizedMenu([]*mygo.MenuItem{
			{Role: mygo.RoleAppMenu, Submenu: []*mygo.MenuItem{
				{Role: mygo.RoleAbout},
				updateItem(), mygo.Separator(),
				{Label: "设置…", Accelerator: "CmdOrCtrl+,", Click: desk.openSettings}, mygo.Separator(),
				{Role: mygo.RoleServices}, mygo.Separator(), {Role: mygo.RoleHide}, {Role: mygo.RoleHideOthers}, {Role: mygo.RoleUnhide}, mygo.Separator(), {Role: mygo.RoleQuit},
			}},
			{Role: mygo.RoleEditMenu}, viewMenu(mygo.IsDev()), {Role: mygo.RoleWindowMenu},
		}))
		var awake *keepAwake
		if runtime.GOOS == "darwin" {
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
		}
		desk.installTray(updateItem())
		service.menuBar.RefreshOwnItems()
		mygo.App.OnLocaleChanged(func(language string) {
			localization.SetLanguage(language)
			service.menuBar.Localize()
			service.screenshot.Localize()
			if awake != nil {
				awake.localize()
			}
			go service.refresh(true)
		})
		notifyAwakeQuitCanceled := func() {
			if awake != nil {
				awakeMenuError("合盖保持唤醒已停止", awake.consumeCanceledQuitNotice())
			}
		}
		mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { service.screenshot.Pause(true) })
		registerQuitLifecycle(mygo.App, quitCoord, beforeQuitHooks{
			endAwake: func() error {
				if awake == nil {
					return nil
				}
				return awake.releaseLidForQuit()
			},
			onAwakeError: func(err error) { awakeMenuError("无法结束保持唤醒", err) },
			finishCharge: func() error {
				return service.charge.Finish(service.updates.chargeHandoff())
			},
			persistPendingCharge: service.charge.PersistPendingOnForcedExit,
			confirmChargeQuit:    service.confirmChargeQuit,
			onQuitCanceled: func() {
				service.updates.cancelRelaunch()
				notifyAwakeQuitCanceled()
			},
			stopMenuBar:        service.menuBar.StopForQuit,
			menuBarStopTimeout: time.Duration(cfg.MenuBarQuitTimeoutSeconds) * time.Second,
			retriggerQuit:      mygo.App.Quit,
			retriggerRelaunch:  func() { mygo.App.Relaunch(service.updates.relaunchArgs()...) },
			finishShutdown:     desk.markQuitting,
		}, func() {
			service.screenshot.Pause(false)
			desk.cancelQuit()
			service.updates.cancelRelaunch()
			service.charge.Reopen()
			if service.menuBar.Stopped() {
				service.menuBar.Start(cfg.MenuBarManager)
			}
			notifyAwakeQuitCanceled()
		}, func() {
			if awake != nil {
				if err := awake.endSessionOnFinalQuit(); err != nil {
					log.Printf("stop keeping awake on quit: %v", err)
				}
			}
			service.screenshot.Stop()
			desk.beginQuit()
			service.displays.Stop()
			service.devices.Stop()
			service.clipboard.SetRecording(false)
			cancel()
		})
		mygo.App.OnActivate(desk.activate)
		verifyAwake := func() {
			if awake != nil && !desk.quitting {
				awakeMenuError("无法保持唤醒", awake.verify())
			}
		}
		mygo.Power.OnLockScreen(verifyAwake)
		mygo.Power.OnUnlockScreen(verifyAwake)
		mygo.Power.OnResume(func() {
			service.launcher.ResumeIndexing()
			service.displays.Invalidate()
			verifyAwake()
			go service.refresh(true)
		})
		service.launcher.PrewarmPanel()
		go service.sampleUntil(ctx, time.Duration(cfg.MetricsIntervalSeconds)*time.Second, !openedAtLogin)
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

type quitCoordinator struct {
	mu          sync.Mutex
	attempt     uint64
	relaunch    bool
	confirmed   bool
	deferring   bool
	retriggered bool
	// forceMenuBarStop makes the retriggered quit tear the menu bar down synchronously after the
	// asynchronous stop missed menuBarQuitTimeoutSeconds.
	forceMenuBarStop bool
}

func (q *quitCoordinator) requestRelaunch(relaunchFn func()) {
	q.mu.Lock()
	q.relaunch = true
	q.mu.Unlock()
	if relaunchFn != nil {
		relaunchFn()
	}
}

func (q *quitCoordinator) isConfirmed() bool {
	if q == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.confirmed
}

func (q *quitCoordinator) markConfirmed() {
	if q == nil {
		return
	}
	q.mu.Lock()
	q.confirmed = true
	q.mu.Unlock()
}

func (q *quitCoordinator) setDeferring(deferring bool) {
	if q == nil {
		return
	}
	q.mu.Lock()
	q.deferring = deferring
	q.mu.Unlock()
}

func (q *quitCoordinator) consumeDeferral() bool {
	if q == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	deferred := q.deferring
	q.deferring = false
	return deferred
}

func (q *quitCoordinator) cancel() {
	if q == nil {
		return
	}
	q.mu.Lock()
	q.attempt++
	q.relaunch = false
	q.confirmed = false
	q.deferring = false
	q.retriggered = false
	q.forceMenuBarStop = false
	q.mu.Unlock()
}

func (q *quitCoordinator) currentAttempt() uint64 {
	if q == nil {
		return 0
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.attempt
}

func (q *quitCoordinator) consumeForceMenuBarStop() bool {
	if q == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	force := q.forceMenuBarStop
	q.forceMenuBarStop = false
	return force
}

func (q *quitCoordinator) onMenuBarStopped(quitFn, relaunchFn func()) func(string) {
	attempt := q.currentAttempt()
	return func(restoreErr string) {
		if restoreErr != "" {
			log.Printf("restore menu bar temporary item on quit: %s", restoreErr)
		}
		q.retriggerAfterMenuBar(attempt, false, quitFn, relaunchFn)
	}
}

// armMenuBarStopTimeout retriggers a deferred quit with forced menu-bar teardown when the
// asynchronous stop has not completed within timeout.
func (q *quitCoordinator) armMenuBarStopTimeout(timeout time.Duration, quitFn, relaunchFn func()) {
	attempt := q.currentAttempt()
	time.AfterFunc(timeout, func() {
		q.retriggerAfterMenuBar(attempt, true, quitFn, relaunchFn)
	})
}

func (q *quitCoordinator) retriggerAfterMenuBar(attempt uint64, force bool, quitFn, relaunchFn func()) {
	retry := quitFn
	if q != nil {
		q.mu.Lock()
		if q.attempt != attempt || q.retriggered {
			q.mu.Unlock()
			return
		}
		// Only MyGo's matching OnQuitCanceled consumes our PreventDefault.
		q.retriggered = true
		q.forceMenuBarStop = force
		if q.relaunch && relaunchFn != nil {
			retry = relaunchFn
		}
		q.mu.Unlock()
	}
	if force {
		log.Printf("menu bar stop did not finish before quit timeout; forcing teardown")
	}
	if retry != nil {
		retry()
	}
}

// runQuitCanceled rolls back quit/relaunch transaction state when MyGo aborts Quit (for example
// because another listener or window OnClose prevented exit), while ignoring the self-initiated
// PreventDefault used to wait for asynchronous menu-bar restoration.
func runQuitCanceled(coord *quitCoordinator, onCanceled func()) {
	if coord.consumeDeferral() {
		return
	}
	coord.cancel()
	if onCanceled != nil {
		onCanceled()
	}
}

type beforeQuitHooks struct {
	endAwake             func() error
	onAwakeError         func(error)
	finishCharge         func() error
	persistPendingCharge func() error
	confirmChargeQuit    func(error) bool
	onQuitCanceled       func()
	stopMenuBar          func(sessionEnding bool, onDone func(restoreErr string)) (pending bool, restoreErr string)
	menuBarStopTimeout   time.Duration
	retriggerQuit        func()
	retriggerRelaunch    func()
	finishShutdown       func()
}

// runBeforeQuit executes the app's pre-quit transaction.
//   - All cancelable checks (Keep Awake, Battery Charge restoration & confirmation) run once
//     BEFORE irreversible MenuBar teardown begins (N-P1-02).
//   - On ordinary quit (!sessionEnding), if menu-bar temporary-icon restoration or in-flight
//     synthetic-input compensation is still running off the main thread, it calls preventDefault()
//     so the AppKit run loop stays alive and re-triggers Quit (or Relaunch if an update relaunch
//     initiated the quit, N-P1-01) once teardown finishes.
type quitLifecycleRegistrar interface {
	OnBeforeQuit(func(*mygo.QuitEvent)) func()
	OnQuitCanceled(func()) func()
	OnQuit(func()) func()
}

// registerQuitLifecycle binds cancelable quit preparation to OnBeforeQuit, rollback of external
// cancellations to OnQuitCanceled, and irreversible service/tray/context shutdown exclusively to
// OnQuit (which runs once after all cancelable OnBeforeQuit/OnClose/OnWillQuit hooks succeed, or
// after SessionEnding).
func registerQuitLifecycle(app quitLifecycleRegistrar, coord *quitCoordinator, before beforeQuitHooks, onExternalCancel, onFinalQuit func()) {
	app.OnBeforeQuit(func(event *mygo.QuitEvent) {
		runBeforeQuit(coord, before, event.SessionEnding, event.PreventDefault)
	})
	app.OnQuitCanceled(func() {
		runQuitCanceled(coord, onExternalCancel)
	})
	app.OnQuit(func() {
		if onFinalQuit != nil {
			onFinalQuit()
		}
	})
}

func runBeforeQuit(coord *quitCoordinator, h beforeQuitHooks, sessionEnding bool, preventDefault func()) {
	// R16-P1-2: Always guard elevated lid override release on EVERY OnBeforeQuit pass (including
	// re-triggered Quit after async stopMenuBar wait), so if a new lid session was authorized during
	// the async wait and fails to restore system sleep, Quit is still safely prevented and alerted!
	if h.endAwake != nil {
		if err := h.endAwake(); err != nil {
			if !sessionEnding {
				coord.cancel()
				if h.onQuitCanceled != nil {
					h.onQuitCanceled()
				}
				preventDefault()
				if h.onAwakeError != nil {
					h.onAwakeError(err)
				}
				return
			}
			log.Printf("stop keeping awake on quit: %v", err)
		}
	}
	if !coord.isConfirmed() {
		if h.finishCharge != nil {
			if err := h.finishCharge(); err != nil {
				log.Printf("finish battery charge session: %v", err)
				if !sessionEnding && (h.confirmChargeQuit == nil || !h.confirmChargeQuit(err)) {
					coord.cancel()
					if h.onQuitCanceled != nil {
						h.onQuitCanceled()
					}
					preventDefault()
					return
				}
				// Persist any unresolved in-flight helper write on BOTH OS session end AND user-confirmed
				// "Quit Anyway" so the next launch probes the helper queue and preserves Original recovery.
				if h.persistPendingCharge != nil {
					if persistErr := h.persistPendingCharge(); persistErr != nil {
						log.Printf("persist pending battery charge on forced exit: %v", persistErr)
						// R11-P1-1: On user-confirmed Quit Anyway, never silently proceed past a disk
						// persistence failure — surface the error explicitly and allow cancelling Quit!
						if !sessionEnding && (h.confirmChargeQuit == nil || !h.confirmChargeQuit(persistErr)) {
							coord.cancel()
							if h.onQuitCanceled != nil {
								h.onQuitCanceled()
							}
							preventDefault()
							return
						}
					}
				}
			}
		}
		coord.markConfirmed()
	}
	if h.stopMenuBar != nil {
		// A forced stop uses the synchronous session-ending teardown, which persists unrecovered items.
		forceStop := sessionEnding || coord.consumeForceMenuBarStop()
		pending, restoreErr := h.stopMenuBar(forceStop, coord.onMenuBarStopped(h.retriggerQuit, h.retriggerRelaunch))
		if restoreErr != "" {
			log.Printf("restore menu bar temporary item on quit: %s", restoreErr)
		}
		if pending && !forceStop {
			coord.setDeferring(true)
			preventDefault()
			coord.armMenuBarStopTimeout(h.menuBarStopTimeout, h.retriggerQuit, h.retriggerRelaunch)
			return
		}
		coord.setDeferring(false)
	}
	if h.finishShutdown != nil {
		h.finishShutdown()
	}
}
