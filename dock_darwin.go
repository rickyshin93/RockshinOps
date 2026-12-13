package main

/*
#cgo LDFLAGS: -framework AppKit
void rockshin_observe_app_hide(void);
int rockshin_is_dock_hidden(void);
void rockshin_unhide_without_activation(void);
void rockshin_cancel_dock_confirm(void);
void rockshin_confirm_dock_visible(int wasAccessory);
*/
import "C"

import "github.com/egoist/mygo"

var appHideHandler func()

//export rockshin_app_did_hide
func rockshin_app_did_hide() {
	if appHideHandler != nil {
		appHideHandler()
	}
}

func observeAppHide(onHide func()) {
	appHideHandler = onHide
	C.rockshin_observe_app_hide()
}

func unhideAppWithoutActivation() {
	C.rockshin_unhide_without_activation()
}

func setDockVisible(visible bool) {
	if visible {
		wasAccessory := C.rockshin_is_dock_hidden()
		C.rockshin_unhide_without_activation()
		mygo.App.Dock.Show()
		C.rockshin_confirm_dock_visible(wasAccessory)
		return
	}
	C.rockshin_cancel_dock_confirm()
	mygo.App.Dock.Hide()
}
