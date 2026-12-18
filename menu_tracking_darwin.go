package main

/*
#cgo LDFLAGS: -framework AppKit -framework QuartzCore
void rockshin_observe_menu_tracking(void);
int rockshin_is_menu_tracking(void);
int rockshin_is_menu_tracking_atomic(void);
*/
import "C"

var menuTrackingEndHandler func()

//export rockshin_menu_did_end_tracking
func rockshin_menu_did_end_tracking() {
	if menuTrackingEndHandler != nil {
		menuTrackingEndHandler()
	}
}

func observeMenuTracking(onEnd func()) {
	menuTrackingEndHandler = onEnd
	C.rockshin_observe_menu_tracking()
}

func menuTracking() bool {
	return C.rockshin_is_menu_tracking() != 0
}

func menuTrackingActive() bool {
	return C.rockshin_is_menu_tracking_atomic() != 0
}
