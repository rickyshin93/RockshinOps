package main

import (
	"bytes"
	"fmt"
	"log"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"rockshinops/internal/localization"
	"rockshinops/internal/storage"
	"rockshinops/internal/trayimage"
)

func (d *desktop) installTray(updateItem *mygo.MenuItem) {
	service := d.service
	capacityItem := &mygo.MenuItem{Label: "正在读取磁盘容量…", Disabled: true}
	updatedItem := &mygo.MenuItem{Label: "RockshinOps · 本机监控", Disabled: true}
	activityItem := &mygo.MenuItem{Label: "正在采样…", Disabled: true}
	trayItems := []*mygo.MenuItem{capacityItem, activityItem, updatedItem, mygo.Separator()}
	awake := service.awake
	batteryTray := chargeTray{service: service}
	chargeItem := &mygo.MenuItem{Label: "充电管理…", Hidden: !service.Preferences().ChargeManagement, Click: func(*mygo.MenuItem, *mygo.Window) { batteryTray.toggle() }}
	if awake != nil {
		trayItems = append(trayItems, chargeItem)
		trayItems = append(trayItems, awake.menu, awake.stopItem, &mygo.MenuItem{Label: "剪贴板历史", Click: func(*mygo.MenuItem, *mygo.Window) {
			service.launcher.show(true)
		}}, mygo.Separator())
	}
	trayItems = append(trayItems,
		&mygo.MenuItem{Label: "打开 RockshinOps", Click: func(*mygo.MenuItem, *mygo.Window) { d.open() }},
		&mygo.MenuItem{Label: "设置…", Click: d.openSettings},
		updateItem,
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
	lastTitle := "—"
	var lastImage []byte
	var lastCapacityLabel, lastActivityLabel, lastUpdatedLabel, lastToolTip string
	language := service.Preferences().Language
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
		if d.quitting || latest.sequence == 0 || menuTracking() {
			return
		}
		if awake != nil && chargeItem.IsVisible() != latest.preferences.ChargeManagement {
			chargeItem.SetVisible(latest.preferences.ChargeManagement)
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
	var newestSequence uint64
	var lastDispatchedTitle, lastDispatchedLang, lastDispatchedCapErr, lastDispatchedBatErr string
	var lastDispatchedMenuBar []string
	var lastDispatchedExternal, lastDispatchedPresent, lastDispatchedCharging bool
	var lastDispatchedIcon BatteryIconPreferences
	var lastChargeManagement bool
	var lastDispatchedAt time.Time
	var pendingFrame trayFrame
	var hasPendingFrame bool
	applyFrame := func(frame trayFrame) {
		if d.quitting || frame.sequence <= latest.sequence {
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
		if d.quitting {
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
		// A delayed producer must not replace a newer pending frame or its skip criteria.
		if frame.sequence <= newestSequence {
			dispatchMu.Unlock()
			return
		}
		newestSequence = frame.sequence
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
			frame.preferences.ChargeManagement == lastChargeManagement &&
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
			lastChargeManagement = frame.preferences.ChargeManagement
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
}
