package main

import (
	"context"
	"log"
	"runtime"
	"slices"

	"github.com/egoist/mygo"
	"rockshinops/internal/localization"
	"rockshinops/internal/metrics"
	"rockshinops/internal/trayimage"
)

// The panel owns no sampler. A hidden main window can be reclaimed while
// this small page subscribes to updates from the existing monitor.
var ChargePanelChanged = mygo.NewEvent[bool]("chargePanelChanged")
var ChargePolicyChanged = mygo.NewEvent[bool]("chargePolicyChanged")

func notifyChargePolicyChanged() {
	if err := ChargePolicyChanged.Broadcast(true); err != nil {
		log.Printf("refresh charge policy: %v", err)
	}
}

type ChargePanelSnapshot struct {
	Battery  metrics.Battery `json:"battery"`
	Care     BatteryCare     `json:"care"`
	LowPower *bool           `json:"lowPower"`
}

func (s *System) ChargePanel() ChargePanelSnapshot {
	sample := s.monitor.Current()
	panel := ChargePanelSnapshot{Battery: sample.Battery, Care: s.chargePolicy(sample.Battery)}
	if runtime.GOOS == "darwin" && panel.Battery.Present && !panel.Battery.ExternalPower && panel.Battery.Error == "" {
		s.charge.mu.Lock()
		active := trayimage.LowPowerMode()
		s.charge.power.observe(panel.Battery, active)
		s.charge.mu.Unlock()
		panel.LowPower = &active
	}
	return panel
}

const (
	chargePanelWidth     = 404
	chargePanelMaxHeight = 490
)

// DOM ready precedes the first battery reading. Size the calling flyout to
// its first populated layout before showing it. FitContent follows edits.
func (s *System) PresentChargePanel(ctx context.Context, height int) {
	panel := mygo.CallerWindow(ctx)
	if panel == nil || !panel.IsFlyout() {
		return
	}
	mygo.RunOnMain(func() {
		if ctx.Err() != nil || panel.IsDestroyed() || panel.IsVisible() {
			return
		}
		panel.SetSize(chargePanelWidth, min(max(height, 1), chargePanelMaxHeight))
		panel.Show()
	})
}

func (s *System) OpenChargeSettings(ctx context.Context) {
	panel := mygo.CallerWindow(ctx)
	mygo.RunOnMain(func() {
		if panel != nil && panel.IsFlyout() && !panel.IsDestroyed() {
			panel.Close()
		}
		s.openMainWindow()
		s.queueOrBroadcastPage("energy")
	})
}

// All tray and panel operations run on the MyGo main thread.
type chargeTray struct {
	service        *System
	item, fallback *mygo.Tray
	panel          *mygo.Window
	reading        menuBarReading
	appearance     trayimage.Battery
	management     bool
}

func (t *chargeTray) toggle() {
	if t.panel != nil {
		t.panel.Close()
		return
	}
	anchor := t.item
	if anchor == nil {
		anchor = t.fallback
	}
	t.service.chargeVisible.Store(true)
	t.service.monitor.SetActive(true)
	t.panel = mygo.NewFlyout(mygo.FlyoutOptions{
		Tray: anchor, Placement: mygo.PlacementBottom, Gap: 6, Focusable: true, Hidden: true,
		Vibrancy: mygo.VibrancyPopover, Shadow: true, CornerRadius: 20,
		URL: "/battery.html", Width: chargePanelWidth, FitContent: true,
		MinWidth: chargePanelWidth, MaxWidth: chargePanelWidth, MaxHeight: chargePanelMaxHeight,
	})
	panel := t.panel
	panel.Page().OnDidFailLoad(func(err *mygo.LoadError) {
		log.Printf("load battery panel: %v", err)
		panel.Close()
	})
	t.panel.OnClosed(func() {
		t.panel = nil
		t.service.chargeVisible.Store(false)
		t.service.monitor.SetActive(t.service.mainVisible.Load())
	})
	go t.service.refresh(true)
}

func (t *chargeTray) paint(frame trayFrame) []string {
	items := frame.preferences.MenuBarItems
	index := slices.Index(items, "battery")
	if index >= 0 && frame.preferences.BatteryIcon.hidden() {
		items = slices.Delete(slices.Clone(items), index, index+1)
		index = -1
	}
	if index < 0 || !frame.snapshot.Battery.Present {
		if t.item != nil {
			if t.panel != nil {
				t.panel.Close()
			}
			t.item.Destroy()
			t.item = nil
		}
		return items
	}

	battery := []string{"battery"}
	reading := menuBarReadings(battery, frame.snapshot)[0]
	rest := slices.Delete(slices.Clone(items), index, index+1)
	appearance := batteryAppearance(frame.preferences.BatteryIcon, frame.snapshot.Battery)
	if !appearance.Template() {
		appearance.Dark = t.fallback.Dark()
	}
	if t.item != nil && reading == t.reading && appearance == t.appearance && t.management == frame.preferences.ChargeManagement {
		return rest
	}
	image := menuBarImage(battery, frame.snapshot, false, appearance)
	if image == nil && t.item == nil {
		return items
	}
	tip := reading.label + reading.value
	if frame.preferences.ChargeManagement {
		tip = localization.T("充电管理") + " · " + tip
	}
	if t.item == nil {
		item, err := mygo.NewTray(mygo.TrayOptions{ID: "rockshinops.charge", Icon: image, IconIsTemplate: appearance.Template(), ToolTip: tip})
		if err != nil {
			log.Printf("create battery item: %v", err)
			return items
		}
		t.item = item
		item.OnClick(t.toggle)
		refreshOwnMenuBarItems()
	} else {
		t.item.SetToolTip(tip)
		if image == nil {
			return rest
		}
		if err := t.item.SetIcon(image, appearance.Template()); err != nil {
			log.Printf("set battery icon: %v", err)
			return rest
		}
	}
	t.reading, t.appearance = reading, appearance
	t.management = frame.preferences.ChargeManagement
	return rest
}
