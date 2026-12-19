package main

/*
#cgo LDFLAGS: -framework AppKit
#include <stdlib.h>
char *roc_app_energy(int seconds, int groups, double minimum);
*/
import "C"

import (
	"encoding/json"
	"errors"
	"unsafe"
)

func readAppEnergy(cfg appEnergyConfig) ([]EnergyApp, error) {
	raw := C.roc_app_energy(C.int(cfg.WindowSeconds), C.int(cfg.MaxGroups), C.double(cfg.Thresholds[0]))
	if raw == nil {
		return nil, errors.New("systemstats_get_top_coalitions unavailable or invalid report")
	}
	defer C.free(unsafe.Pointer(raw))
	var apps []EnergyApp
	err := json.Unmarshal([]byte(C.GoString(raw)), &apps)
	return apps, err
}
