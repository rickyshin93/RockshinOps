package battery

import (
	"errors"
	"log"
	"os"
	"strconv"
	"strings"

	"rockshinops/internal/localjson"
	"rockshinops/internal/localization"
	"rockshinops/internal/metrics"
)

// powerMode tracks app-owned battery Low Power Mode sessions so disabling Low Power Mode
// restores High Power only while macOS stayed in the session RockshinOps started.
type powerMode struct {
	path        string
	restore     int
	err         error
	awaitingLow bool
}

func (p *powerMode) load(path string) {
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
	if err != nil || (mode != ModeAutomatic && mode != ModeHigh) {
		p.err = errors.New(localization.T("保存的电池模式无效，请在系统设置中调整。"))
		return
	}
	p.restore = mode
}

// remember persists the restore target, retrying after an earlier load or write failure.
func (p *powerMode) remember(mode int) error {
	if p.restore == mode && p.err == nil {
		return nil
	}
	p.restore = mode
	p.err = nil
	if p.path != "" {
		p.err = localjson.Write(p.path, mode)
	}
	return p.err
}

func (p *powerMode) observe(b metrics.Battery, low bool) {
	if p.restore != ModeHigh || !b.Present || b.Error != "" || b.ExternalPower {
		return
	}
	if low {
		p.awaitingLow = false
	} else if !p.awaitingLow {
		if err := p.remember(ModeAutomatic); err != nil {
			log.Printf("clear previous battery mode: %v", err)
		}
	}
}

func (p *powerMode) change(enable bool, current int, write func(target, expected int) error) error {
	if current < ModeAutomatic || current > ModeHigh {
		return errors.New(localization.T("无法读取电池能耗模式，请检查电池设置。"))
	}
	// An unreadable or unsaved restore target falls back to Automatic once it can be saved again.
	if p.err != nil {
		log.Printf("battery power mode: replacing unusable restore target after: %v", p.err)
		if err := p.remember(p.restore); err != nil {
			return err
		}
	}
	if enable == (current == ModeLow) {
		if !enable {
			return p.remember(ModeAutomatic)
		}
		return nil
	}
	target, nextRestore := p.restore, ModeAutomatic
	if enable {
		target, nextRestore = ModeLow, current
	}
	if err := write(target, current); err != nil {
		return err
	}
	// The first live reading can predate the confirmed pmset change.
	p.awaitingLow = nextRestore == ModeHigh
	return p.remember(nextRestore)
}
