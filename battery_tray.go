package main

import (
	"log"

	"github.com/egoist/mygo"
	"rockshinops/internal/battery"
	"rockshinops/internal/localization"
)

func (s *System) confirmChargeQuit(reason error) bool {
	t := localization.T
	message := t("未能恢复原充电上限")
	if s.updates.isRelaunching() {
		message = t("未能为新版本保留限充设置")
	}
	answer, err := mygo.Dialog.Message(mygo.MessageOptions{
		Type: mygo.MessageWarning, Message: message,
		Detail:  reason.Error() + "\n" + t("仍要退出，请稍后在系统电池设置中核对上限。"),
		Buttons: []string{t("仍然退出"), t("取消")}, DefaultButton: 1, CancelButton: 1,
	})
	return err == nil && answer.Button == 0
}

// All tray and panel operations run on the MyGo main thread.
type chargeTray struct {
	service        *System
	item, fallback *mygo.Tray
	panel          *mygo.Window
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
	t.panel = mygo.NewFlyout(mygo.FlyoutOptions{
		Tray: anchor, Placement: mygo.PlacementBottom, Gap: 6, Focusable: true, Hidden: true,
		Vibrancy: mygo.VibrancyPopover, Shadow: true, CornerRadius: 20,
		URL: "/battery.html", Width: battery.PanelWidth, FitContent: true,
		MinWidth: battery.PanelWidth, MaxWidth: battery.PanelWidth, MaxHeight: battery.PanelMaxHeight,
	})
	panel := t.panel
	panel.Page().OnDidFailLoad(func(err *mygo.LoadError) {
		log.Printf("load battery panel: %v", err)
		panel.Close()
	})
	t.panel.OnClosed(func() {
		t.panel = nil
		t.service.chargeVisible.Store(false)
	})
	go t.service.refresh(false)
}

func (t *chargeTray) Ensure(png []byte, template bool, tooltip string) error {
	item, err := mygo.NewTray(mygo.TrayOptions{ID: "rockshinops.charge", Icon: png, IconIsTemplate: template, ToolTip: tooltip})
	if err != nil {
		return err
	}
	t.item = item
	item.OnClick(t.toggle)
	if t.service.menuBar != nil {
		t.service.menuBar.RefreshOwnItems()
	}
	return nil
}

func (t *chargeTray) Update(png []byte, template bool, tooltip string) error {
	if t.item == nil {
		return nil
	}
	t.item.SetToolTip(tooltip)
	if len(png) == 0 {
		return nil
	}
	return t.item.SetIcon(png, template)
}

func (t *chargeTray) Destroy() {
	if t.panel != nil {
		t.panel.Close()
	}
	if t.item != nil {
		t.item.Destroy()
		t.item = nil
	}
}
