package main

import (
	"log"
	"time"

	"github.com/egoist/mygo"
	"rockshinops/internal/windowchrome"
)

// The main thread owns window creation, hiding, idle reclamation and quit.
type desktop struct {
	service      *System
	mainWin      *mygo.Window
	quitting     bool
	reclaimTimer *time.Timer
	dock         func(bool)
	present      func(*mygo.Window, bool)
}

func presentWindow(win *mygo.Window, focus bool) {
	win.Show()
	if focus {
		win.Focus()
	}
}

func (d *desktop) setCalculatorFocus(focused bool) {
	d.service.calculatorInput.focused = focused
	if err := d.service.calculatorInput.sync(); err != nil {
		log.Printf("calculator input source: %v", err)
	}
}

func (d *desktop) cancelReclaim() {
	if d.reclaimTimer != nil {
		d.reclaimTimer.Stop()
		d.reclaimTimer = nil
	}
}

func (d *desktop) scheduleReclaim() {
	d.cancelReclaim()
	if d.quitting {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(5*time.Minute, func() {
		mygo.RunOnMain(func() { d.reclaim(timer) })
	})
	d.reclaimTimer = timer
}

func (d *desktop) reclaim(timer *time.Timer) {
	if d.reclaimTimer != timer {
		return
	}
	d.reclaimTimer = nil
	if d.quitting || d.mainWin == nil || d.mainWin.IsVisible() {
		return
	}
	w := d.mainWin
	d.mainWin = nil
	d.service.mainInitialized = false
	d.service.setMainVisible(false)
	w.Destroy()
}

func (d *desktop) newMainWindow() *mygo.Window {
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
		d.cancelReclaim()
		d.service.setMainVisible(true)
		d.dock(true)
	})
	win.OnFocus(func() {
		d.setCalculatorFocus(true)
		d.cancelReclaim()
		d.service.setMainVisible(true)
	})
	win.OnBlur(func() { d.setCalculatorFocus(false) })
	win.OnHide(func() {
		d.setCalculatorFocus(false)
		d.service.setMainVisible(false)
		if !d.quitting {
			d.dock(false)
		}
		d.scheduleReclaim()
	})
	win.OnClose(func(e *mygo.CloseEvent) {
		if !d.quitting {
			e.PreventDefault()
			win.Hide()
		}
	})
	return win
}

func (d *desktop) show(focus bool) {
	d.cancelReclaim()
	if d.mainWin == nil {
		d.mainWin = d.newMainWindow()
	}
	d.service.setMainVisible(true)
	d.dock(true)
	d.present(d.mainWin, focus)
}

func (d *desktop) open() {
	d.show(true)
	go d.service.refresh(true)
}

func (d *desktop) openSettings(*mygo.MenuItem, *mygo.Window) {
	d.open()
	d.service.queueOrBroadcastPage("settings")
}

func (d *desktop) activate(_ bool) {
	if d.service.chargeVisible.Load() {
		return
	}
	if d.mainWin == nil || !d.mainWin.IsVisible() {
		d.open()
	} else {
		// The nonactivating Launcher can own the keyboard even while the
		// main window is visible. Reopening must make the main window key.
		d.show(true)
	}
}

func (d *desktop) beginQuit() {
	d.quitting = true
	d.cancelReclaim()
	d.service.calculatorInput.page = false
	d.setCalculatorFocus(false)
}
