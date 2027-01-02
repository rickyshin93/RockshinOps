package main

import (
	"fmt"
	"log"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"rockshinops/internal/localization"
	"rockshinops/internal/metrics"
	"rockshinops/internal/prefs"
	"rockshinops/internal/screenshot"
	"rockshinops/internal/storage"
	"rockshinops/internal/tray"
	"rockshinops/internal/trayimage"
)

type mygoMainTray struct {
	tray         *mygo.Tray
	capacityItem *mygo.MenuItem
	activityItem *mygo.MenuItem
	updatedItem  *mygo.MenuItem
	chargeItem   *mygo.MenuItem
}

func (m *mygoMainTray) SetIcon(png []byte, template bool) error { return m.tray.SetIcon(png, template) }
func (m *mygoMainTray) RestoreDefaultIcon() error               { return m.tray.SetIcon(diskIcon(), true) }
func (m *mygoMainTray) SetTitle(title string)                   { m.tray.SetTitle(title) }
func (m *mygoMainTray) SetToolTip(tip string)                   { m.tray.SetToolTip(tip) }
func (m *mygoMainTray) SetCapacityLabel(label string)           { m.capacityItem.SetLabel(label) }
func (m *mygoMainTray) SetActivityLabel(label string)           { m.activityItem.SetLabel(label) }
func (m *mygoMainTray) SetUpdatedLabel(label string)            { m.updatedItem.SetLabel(label) }
func (m *mygoMainTray) SetChargeVisible(visible bool) {
	if m.chargeItem != nil && m.chargeItem.IsVisible() != visible {
		m.chargeItem.SetVisible(visible)
	}
}
func (m *mygoMainTray) Dark() bool { return m.tray.Dark() }

func (d *desktop) installTray(updateItem *mygo.MenuItem) {
	service := d.service
	capacityItem := &mygo.MenuItem{Label: "正在读取磁盘容量…", Disabled: true}
	updatedItem := &mygo.MenuItem{Label: "RockshinOps · 本机监控", Disabled: true}
	activityItem := &mygo.MenuItem{Label: "正在采样…", Disabled: true}
	trayItems := []*mygo.MenuItem{capacityItem, activityItem, updatedItem, mygo.Separator()}
	if shots := service.screenshot; shots != nil && runtime.GOOS == "darwin" {
		modes := []screenshot.Mode{screenshot.Screenshot, screenshot.Record, screenshot.Scroll}
		var captureItems []*mygo.MenuItem
		for i, label := range []string{"截取屏幕…", "录屏…", "滚动截图…"} {
			item := &mygo.MenuItem{Label: label, Hidden: true, Click: func(*mygo.MenuItem, *mygo.Window) {
				if screenshot.ShiftPressed() && d.mainWin != nil && d.mainWin.IsVisible() {
					d.mainWin.Hide()
				}
				shots.CaptureMode(true, modes[i])
			}}
			captureItems = append(captureItems, item)
		}
		trayItems = append(trayItems, captureItems...)
		shots.BindTrayVisibility(func(show bool) {
			for _, item := range captureItems {
				item.SetVisible(show)
			}
		})
	}
	awake := service.awake
	batteryTray := &chargeTray{service: service}
	chargeItem := &mygo.MenuItem{Label: "充电管理…", Hidden: !service.currentPrefs().ChargeManagement, Click: func(*mygo.MenuItem, *mygo.Window) { batteryTray.toggle() }}
	if awake != nil {
		trayItems = append(trayItems, chargeItem)
		trayItems = append(trayItems, awake.menu, awake.stopItem, &mygo.MenuItem{Label: "剪贴板历史", Click: func(*mygo.MenuItem, *mygo.Window) {
			service.launcher.Show(true)
		}}, mygo.Separator())
	}
	trayItems = append(trayItems,
		&mygo.MenuItem{Label: "打开 RockshinOps", Click: func(*mygo.MenuItem, *mygo.Window) { d.open() }},
		&mygo.MenuItem{Label: "设置…", Click: d.openSettings},
		updateItem,
		&mygo.MenuItem{Label: "立即刷新", Click: func(*mygo.MenuItem, *mygo.Window) { go service.refresh(true) }},
		mygo.Separator(), &mygo.MenuItem{Role: mygo.RoleQuit, Label: "退出 RockshinOps"},
	)
	statusItem, err := mygo.NewTray(mygo.TrayOptions{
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
	batteryTray.fallback = statusItem

	var companion tray.BatteryTray
	if runtime.GOOS == "darwin" {
		companion = batteryTray
	}
	presenter := tray.NewPresenter(
		service.currentPrefs().Language,
		&mygoMainTray{
			tray:         statusItem,
			capacityItem: capacityItem,
			activityItem: activityItem,
			updatedItem:  updatedItem,
			chargeItem:   chargeItem,
		},
		companion,
		tray.Hooks{
			DispatchMain:       mygo.RunOnMain,
			MenuTrackingActive: menuTrackingActive,
			MenuTrackingMain:   menuTracking,
			LowPowerMode:       trayimage.LowPowerMode,
			MainVisible:        service.mainVisible.Load,
			AwakeWatching: func() bool {
				return awake != nil && awake.watching.Load()
			},
			AwakeActive: func() (bool, string) {
				if awake == nil || awake.assertion == 0 {
					return false, ""
				}
				return true, awake.menu.Label
			},
			EvaluateAwake: func(b metrics.Battery) {
				if awake != nil {
					awake.evaluate(b)
				}
			},
			RefreshAwake: func() {
				if awake != nil {
					awake.refresh()
				}
			},
			ApplyLanguage: prefs.ApplyLanguage,
			Title: func(frame tray.Frame) string {
				return prefs.MenuBarReadings(frame.MenuBarItems, frame.Snapshot).Title()
			},
			ProjectBattery: func(frame tray.Frame, dark bool) tray.BatteryPlan {
				return projectBatteryPlan(frame, dark)
			},
			ProjectMain: func(frame tray.Frame, items []string, awakeActive bool, awakeLabel string) tray.MainView {
				return projectMainTray(frame, items, awake != nil, awakeActive, awakeLabel)
			},
			LogError: func(op string, err error) {
				log.Printf("%s: %v", op, err)
			},
		},
	)
	d.tray = presenter

	if awake != nil {
		awake.onChange = presenter.Repaint
	}
	if runtime.GOOS == "darwin" {
		statusItem.OnAppearanceChange(presenter.Repaint)
	}
	observeMenuTracking(func() {
		presenter.MenuTrackingEnded()
		if service.screenshot != nil {
			service.screenshot.MenuEnded()
		}
	})

	service.mu.Lock()
	service.publishTray = presenter.Publish
	service.mu.Unlock()
}

func projectBatteryPlan(frame tray.Frame, dark bool) tray.BatteryPlan {
	items := frame.MenuBarItems
	iconPrefs := prefs.BatteryIconPreferences{
		Style:         frame.BatteryIcon.Style,
		ShowPercent:   frame.BatteryIcon.ShowPercent,
		LowPowerColor: frame.BatteryIcon.LowPowerColor,
	}
	index := slices.Index(items, "battery")
	if index >= 0 && iconPrefs.Hidden() {
		items = slices.Delete(slices.Clone(items), index, index+1)
		index = -1
	}
	if index < 0 || !frame.Snapshot.Battery.Present {
		return tray.BatteryPlan{WantItem: false, FallbackItems: items}
	}
	battery := prefs.MenuBarReadings([]string{"battery"}, frame.Snapshot)
	reading := battery[0]
	rest := slices.Delete(slices.Clone(items), index, index+1)
	appearance := prefs.BatteryAppearance(iconPrefs, frame.Snapshot.Battery)
	if !appearance.Template() {
		appearance.Dark = dark
	}
	tip := reading.Label + reading.Value
	if frame.ChargeManagement {
		tip = localization.T("充电管理") + " · " + tip
	}
	return tray.BatteryPlan{
		WantItem:   true,
		BatteryKey: tray.BatteryKey{ToolTip: tip, Symbol: reading.Symbol, Appearance: appearance},
		RenderImage: func() []byte {
			return battery.Image(false, appearance)
		},
		SplitItems:    rest,
		FallbackItems: items,
	}
}

func projectMainTray(frame tray.Frame, items []string, hasAwake, awakeActive bool, awakeLabel string) tray.MainView {
	readings := prefs.MenuBarReadings(items, frame.Snapshot)
	selectedTitle := readings.Title()
	if awakeActive {
		selectedTitle = strings.TrimPrefix(selectedTitle+" · "+awakeLabel, " · ")
	}
	toolTip := "RockshinOps" + localization.T(" · 本机监控")
	if selectedTitle != "" {
		toolTip = "RockshinOps · " + selectedTitle
	}
	s := frame.Snapshot
	var capacityLabel string
	if s.Disk.CapacityError == "" {
		title := storage.FormatCapacity(s.Disk.Volume.Available)
		capacityLabel = localization.T("剩余 ") + title + localization.T(" / 共 ") + storage.FormatCapacity(s.Disk.Volume.Total)
	} else {
		capacityLabel = localization.T("容量读取失败")
	}
	var activityLabel string
	if s.CPU.Ready && s.Memory.Error == "" {
		activityLabel = fmt.Sprintf(localization.T("CPU %.0f%% · 内存 %s"), s.CPU.Usage, storage.FormatCapacity(s.Memory.Used))
	} else {
		activityLabel = localization.T("CPU / 内存采样中或不可用")
	}
	updatedLabel := localization.T("更新于 ") + s.UpdatedAt.Local().Format("15:04:05")
	return tray.MainView{
		Title:           selectedTitle,
		Image:           readings.Image(awakeActive, trayimage.Battery{}),
		ToolTip:         toolTip,
		CapacityLabel:   capacityLabel,
		ActivityLabel:   activityLabel,
		UpdatedLabel:    updatedLabel,
		ShowChargeItem:  frame.ChargeManagement,
		HasAwakeFeature: hasAwake,
	}
}
