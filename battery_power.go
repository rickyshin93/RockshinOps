package main

import (
	"errors"
	"log"
	"os"
	"strconv"
	"strings"

	"rockshinops/internal/localization"
	"rockshinops/internal/metrics"
)

const (
	batteryModeAutomatic = 0
	batteryModeLow       = 1
	batteryModeHigh      = 2
)

// Serialized by chargeController.mu. We only own a restore target while
// macOS stays in the low power session that we started.
type batteryPower struct {
	path        string
	restore     int
	err         error
	awaitingLow bool
}

func (p *batteryPower) load(path string) {
	p.path = path
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		p.err = err
		return
	}
	mode, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || (mode != batteryModeAutomatic && mode != batteryModeHigh) {
		p.err = errors.New(localization.T("保存的电池模式无效，请在系统设置中调整。"))
		return
	}
	p.restore = mode
}

func (p *batteryPower) remember(mode int) error {
	if p.restore != mode {
		p.restore = mode
		p.err = writeLocalJSON(p.path, mode)
	}
	return p.err
}

func (p *batteryPower) observe(b metrics.Battery, low bool) {
	if p.restore != batteryModeHigh || !b.Present || b.Error != "" || b.ExternalPower {
		return
	}
	if low {
		p.awaitingLow = false
	} else if !p.awaitingLow {
		if err := p.remember(batteryModeAutomatic); err != nil {
			log.Printf("clear previous battery mode: %v", err)
		}
	}
}

func (p *batteryPower) change(enable bool, current int, write func(target, expected int) error) error {
	if current < batteryModeAutomatic || current > batteryModeHigh {
		return errors.New(localization.T("无法读取电池能耗模式，请检查电池设置。"))
	}
	if p.err != nil {
		return p.err
	}
	if enable == (current == batteryModeLow) {
		if !enable {
			return p.remember(batteryModeAutomatic)
		}
		return nil
	}
	target, nextRestore := p.restore, batteryModeAutomatic
	if enable {
		target, nextRestore = batteryModeLow, current
	}
	if err := write(target, current); err != nil {
		return err
	}
	// The first live reading can predate the confirmed pmset change.
	p.awaitingLow = nextRestore == batteryModeHigh
	return p.remember(nextRestore)
}
