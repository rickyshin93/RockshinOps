package main

/*
#cgo LDFLAGS: -framework IOKit
#include <stdlib.h>
char *roc_read_charge(int *limit, int *mode, int *levels);
char *roc_write_charge(int limit, int temporary);
int roc_custom_charge_supported(void);
int roc_limit_registered(const char *body, int limit);
int roc_smc_probe(int *limit, int *inhibited);
*/
import "C"
import (
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
	"unsafe"

	"rockshinops/internal/localization"
	"rockshinops/internal/metrics"
)

func chargeError(raw *C.char) error {
	if raw == nil {
		return nil
	}
	defer C.free(unsafe.Pointer(raw))
	return fmt.Errorf(localization.T("系统充电服务返回错误（%s）"), C.GoString(raw))
}

func (d nativeChargeDevice) read() (BatteryCare, error) {
	var limit, mode C.int
	var levels [21]C.int
	if err := chargeError(C.roc_read_charge(&limit, &mode, &levels[0])); err != nil {
		return BatteryCare{}, err
	}
	st := BatteryCare{Limit: int(limit), Temporary: mode == 3}
	for i, allowed := range levels {
		if allowed != 0 {
			st.Levels = append(st.Levels, i+80)
		}
	}
	if len(st.Levels) == 0 {
		var smcLimit, smcInhibited C.int
		switch C.roc_smc_probe(&smcLimit, &smcInhibited) {
		case 1:
			return BatteryCare{
				Backend:   chargeBackendSMCFirmware,
				Limit:     int(smcLimit),
				Levels:    []int{80, 85, 90, 95, 100},
				CustomMin: d.min,
				Helper:    chargeHelperStatus(d.helperCheckSeconds),
				Conflict:  awakeAppRunning("com.apphousekitchen.aldente-pro"),
			}, nil
		case 2, 3:
			return BatteryCare{
				Backend:   chargeBackendSMCInhibit,
				Limit:     100,
				Levels:    []int{80, 85, 90, 95, 100},
				CustomMin: d.min,
				Helper:    chargeHelperStatus(d.helperCheckSeconds),
				Conflict:  awakeAppRunning("com.apphousekitchen.aldente-pro"),
				inhibited: smcInhibited != 0,
			}, nil
		default:
			return BatteryCare{}, errors.New(localization.T("此 Mac 的系统充电上限不可用。"))
		}
	}
	st.Backend = chargeBackendPowerUI
	if C.roc_custom_charge_supported() != 0 {
		st.CustomMin = d.min
		st.Helper = chargeHelperStatus(d.helperCheckSeconds)
	}
	if !(slices.Contains(st.Levels, st.Limit) || st.custom(st.Limit)) || !(mode == 0 && limit == 100 || mode == 1 && limit < 100 || mode == 3 && limit == 100) {
		return BatteryCare{}, errors.New(localization.T("无法确认当前充电策略，请检查电池设置。"))
	}
	st.Conflict = awakeAppRunning("com.apphousekitchen.aldente-pro")
	return st, nil
}

func limitRegistered(output string, limit int) bool {
	body, ok := strings.CutPrefix(strings.TrimSpace(output), "Battery level limits:")
	if !ok {
		return false
	}
	raw := C.CString(body)
	defer C.free(unsafe.Pointer(raw))
	return C.roc_limit_registered(raw, C.int(limit)) != 0
}

func (nativeChargeDevice) write(before BatteryCare, limit int, temporary bool) error {
	if before.Backend == chargeBackendSMCFirmware {
		return writeSMCFirmwareCharge(before, limit)
	}
	if before.custom(limit) {
		return writeCustomCharge(before, limit)
	}
	var topUp C.int
	if temporary {
		topUp = 1
	}
	return chargeError(C.roc_write_charge(C.int(limit), topUp))
}

func (nativeChargeDevice) writeInhibit(before BatteryCare, inhibit bool) error {
	return writeSMCInhibitCharge(before, inhibit)
}

func (s *System) BatteryCare() BatteryCare {
	b := s.monitor.Current().Battery
	st := s.chargePolicy(b)
	if b.Present {
		st.MaximumCapacity = s.capacity.read(s.config)
	}
	return st
}

func (s *System) chargePolicy(b metrics.Battery) BatteryCare {
	if !b.Present {
		return BatteryCare{}
	}
	energy := s.appEnergy.current(s.config.AppEnergy, s.Preferences().EnergyThreshold, readAppEnergy, notifyChargePolicyChanged)
	s.charge.mu.Lock()
	defer s.charge.mu.Unlock()
	if !s.charge.enabled {
		return BatteryCare{Energy: energy}
	}
	st, err := s.charge.read()
	if err == nil && st.Helper == "enabled" {
		st.Helper = macChargeHelper.status(s.config.PowerAssertionIntervalSeconds, s.config.MachineInfoTimeoutSeconds)
	}
	if err == nil && !st.isSMC() && st.custom(st.Limit) && b.ExternalPower {
		st.Pending = !s.charge.confirmed(st.Limit, s.config)
	} else {
		st.Pending = err == nil && !st.isSMC() && st.custom(st.Limit)
		s.charge.checkedLimit = 0
	}
	st.ManagementEnabled = true
	st.Energy = energy
	if err != nil {
		st.Error = err.Error()
	}
	return st
}

// Query powerd on demand for a custom limit on external power.
func (c *chargeController) confirmed(limit int, cfg Config) bool {
	if c.checkedLimit != limit || time.Since(c.checkedAt) >= time.Duration(cfg.PowerAssertionIntervalSeconds)*time.Second {
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.MachineInfoTimeoutSeconds)*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "/usr/bin/pmset", "-g", "battlimit").Output()
		c.registered = err == nil && limitRegistered(string(out), limit)
		c.checkedLimit, c.checkedAt = limit, time.Now()
	}
	return c.registered
}

// macOS can omit raw capacities from AppleSmartBattery. The system estimate
// is a separate metric, queried only on the Energy page, outside sampling.
type capacityCache struct {
	mu    sync.Mutex
	at    time.Time
	value int
}

func (c *capacityCache) read(cfg Config) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.at) < time.Duration(cfg.BatteryHealthIntervalSeconds)*time.Second {
		return c.value
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.MachineInfoTimeoutSeconds)*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/system_profiler", "-json", "SPPowerDataType").Output()
	if err == nil {
		c.value, err = systemCapacity(out)
	}
	if err != nil {
		c.value = 0
		log.Printf("battery maximum capacity: %v", err)
	}
	c.at = time.Now()
	return c.value
}
