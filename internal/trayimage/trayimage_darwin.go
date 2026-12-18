package trayimage

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework Cocoa
#include <stdlib.h>
#include <stdbool.h>
bool rockshinops_low_power(void);
void *rockshinops_tray_png(const char **symbols, const char **texts, int count, const char *style, bool hidePercent, bool plugged, bool lowPower, bool dark, size_t *length);
*/
import "C"

import (
	"errors"
	"unsafe"
)

func LowPowerMode() bool { return bool(C.rockshinops_low_power()) }

func renderNative(items []Item) ([]byte, error) {
	if len(items) == 0 {
		return nil, errors.New("no menu bar items")
	}
	symbols := make([]*C.char, len(items))
	texts := make([]*C.char, len(items))
	var battery Battery
	for i, item := range items {
		if item.Battery.Style != "" {
			battery = item.Battery
		}
		symbols[i] = C.CString(item.Symbol)
		texts[i] = C.CString(item.Text)
		defer C.free(unsafe.Pointer(symbols[i]))
		defer C.free(unsafe.Pointer(texts[i]))
	}
	style := C.CString(battery.Style)
	defer C.free(unsafe.Pointer(style))
	var length C.size_t
	data := C.rockshinops_tray_png(&symbols[0], &texts[0], C.int(len(items)), style,
		C.bool(battery.HidePercent), C.bool(battery.Plugged), C.bool(battery.LowPower), C.bool(battery.Dark), &length)
	if data == nil {
		return nil, errors.New("menu bar image unavailable")
	}
	defer C.free(data)
	return C.GoBytes(data, C.int(length)), nil
}
