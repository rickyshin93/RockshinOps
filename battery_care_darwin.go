package main

/*
#cgo LDFLAGS: -framework IOKit
#include <notify.h>
#include <stdlib.h>
uint32_t roc_watch_power_source(int *token);
char *roc_read_charge(int *limit, int *mode, int *levels);
char *roc_write_charge(int limit, int temporary);
int roc_custom_charge_supported(void);
int roc_limit_registered(const char *body, int limit, int *optimized);
int roc_smc_probe(int *limit, int *inhibited);
*/
import "C"
import (
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unsafe"

	"rockshinops/internal/localization"
	"rockshinops/internal/metrics"
)

// One pending signal is enough. The sampler reads the current source from IOKit.
var powerSourceChanges = make(chan struct{}, 1)

//export rockshin_power_source_changed
func rockshin_power_source_changed() {
	select {
	case powerSourceChanges <- struct{}{}:
	default:
	}
}

func watchPowerSource() (<-chan struct{}, func()) {
	var token C.int
	if status := C.roc_watch_power_source(&token); status != C.NOTIFY_STATUS_OK {
		log.Printf("watch power source failed (status %d), using periodic samples", status)
		return nil, func() {}
	}
	return powerSourceChanges, func() { C.notify_cancel(token) }
}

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
	if !st.supports(st.Limit) || !(mode == 0 && limit == 100 || mode == 1 && limit < 100 || mode == 3 && limit == 100) {
		return BatteryCare{}, errors.New(localization.T("无法确认当前充电策略，请检查电池设置。"))
	}
	st.Conflict = awakeAppRunning("com.apphousekitchen.aldente-pro")
	return st, nil
}

func chargeLimits(output string, limit int) (registered bool, optimized int) {
	body, ok := strings.CutPrefix(strings.TrimSpace(output), "Battery level limits:")
	if !ok {
		return false, 0
	}
	raw := C.CString(body)
	defer C.free(unsafe.Pointer(raw))
	var held C.int
	registered = C.roc_limit_registered(raw, C.int(limit), &held) != 0
	return registered, int(held)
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
		if st.Helper == "" {
			s.charge.mu.Lock()
			st.Helper = chargeHelperStatus(s.config.PowerAssertionIntervalSeconds)
			s.charge.mu.Unlock()
		}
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
	custom := st.custom(st.Limit)
	if err == nil && !st.isSMC() && !st.Temporary && b.ExternalPower &&
		(custom || (!b.Charging && b.Percent < float64(st.Limit))) {
		registered, optimized := s.charge.activeLimits(st.Limit, s.config)
		st.Pending = custom && !registered
		st.OptimizedLimit = optimized
	} else {
		st.Pending = err == nil && !st.isSMC() && custom
		s.charge.checkedLimit = 0
	}
	st.ManagementEnabled = true
	st.Energy = energy
	if err != nil {
		st.Error = err.Error()
	}
	return st
}

// A manual limit and a lower optimized charging limit can both be active.
func (c *chargeController) activeLimits(limit int, cfg Config) (bool, int) {
	interval := cfg.PowerAssertionIntervalSeconds
	if !c.registered && limit < 100 {
		interval = cfg.MetricsIntervalSeconds
	}
	if c.checkedLimit != limit || time.Since(c.checkedAt) >= time.Duration(interval)*time.Second {
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.MachineInfoTimeoutSeconds)*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "/usr/bin/pmset", "-g", "battlimit").Output()
		c.registered, c.optimizedLimit = false, 0
		if err == nil {
			c.registered, c.optimizedLimit = chargeLimits(string(out), limit)
		}
		c.checkedLimit, c.checkedAt = limit, time.Now()
	}
	return c.registered, c.optimizedLimit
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
