package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"rockshinops/internal/localization"
	"rockshinops/internal/metrics"
	"rockshinops/internal/trayimage"
)

const (
	chargeBackendPowerUI     = "powerui"
	chargeBackendSMCFirmware = "smc-firmware"
	chargeBackendSMCInhibit  = "smc-inhibit"
	smcInhibitHysteresis     = 2
)

type BatteryCare struct {
	ManagementEnabled bool             `json:"managementEnabled"`
	Energy            *AppEnergyReport `json:"energy"`
	MaximumCapacity   int              `json:"maximumCapacity"`
	Backend           string           `json:"backend,omitempty"`
	Limit             int              `json:"limit"`
	Levels            []int            `json:"levels"`
	CustomMin         int              `json:"customMin"`
	Helper            string           `json:"helper"`
	Pending           bool             `json:"pending"`
	OptimizedLimit    int              `json:"optimizedLimit,omitempty"`
	Original          int              `json:"original"`
	TopUpFrom         int              `json:"topUpFrom"`
	Temporary         bool             `json:"temporary"`
	Conflict          bool             `json:"conflict"`
	Error             string           `json:"error"`
	inhibited         bool
}

func (st BatteryCare) custom(limit int) bool {
	return st.CustomMin > 0 && limit >= st.CustomMin && limit < 100 && !slices.Contains(st.Levels, limit)
}

func (st BatteryCare) supports(limit int) bool {
	return slices.Contains(st.Levels, limit) || st.custom(limit)
}

func (st BatteryCare) isSMC() bool {
	return st.Backend == chargeBackendSMCFirmware || st.Backend == chargeBackendSMCInhibit
}

func (st BatteryCare) needsHelper(limit int) bool {
	return st.isSMC() || st.custom(limit)
}

type nativeChargeDevice struct {
	min                int
	helperCheckSeconds int
}

type chargeDevice interface {
	read() (BatteryCare, error)
	write(before BatteryCare, limit int, temporary bool) error
	writeInhibit(before BatteryCare, inhibit bool) error
}

type chargeController struct {
	mu                           sync.Mutex
	device                       chargeDevice
	power                        batteryPower
	original, applied, topUpFrom int
	limitPath                    string
	savedLimit                   chargeLimit
	resumePending                bool
	enabled                      bool
	closed                       bool
	restoreError                 string
	checkedAt                    time.Time
	checkedLimit                 int
	registered                   bool
	optimizedLimit               int
}

// The user's target survives Quit. The live session still ends on Quit.
type chargeLimit struct {
	Backend  string `json:"backend"`
	Original int    `json:"original"`
	Limit    int    `json:"limit"`
}

func (c *chargeController) loadLimit(path string) {
	c.limitPath = path
	if !c.enabled {
		return
	}
	// An update may have handed off a live session before this file existed.
	c.resumePending = c.original != 0
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var saved chargeLimit
	if err == nil {
		err = json.Unmarshal(data, &saved)
	}
	if err != nil {
		log.Printf("load battery charge limit: %v", err)
		c.restoreError = localization.T("无法读取保存的充电上限，请重新设置。")
		return
	}
	c.savedLimit = saved
	c.resumePending = c.resumePending || saved != (chargeLimit{})
}

func (c *chargeController) saveLimit(saved chargeLimit) error {
	c.resumePending = false
	if c.limitPath == "" || saved == c.savedLimit {
		return nil
	}
	if err := writeLocalJSON(c.limitPath, saved); err != nil {
		log.Printf("save battery charge limit: %v", err)
		return fmt.Errorf("%s: %w", localization.T("未能保存充电上限"), err)
	}
	c.savedLimit = saved
	return nil
}

func (c *chargeController) rememberLimit(backend string) error {
	target := c.applied
	if c.topUpFrom != 0 {
		target = c.topUpFrom
	}
	if target == c.original {
		return c.saveLimit(chargeLimit{})
	}
	return c.saveLimit(chargeLimit{Backend: backend, Original: c.original, Limit: target})
}

func (c *chargeController) resumeLimit(st BatteryCare, percent float64) error {
	c.resumePending = false
	saved := c.savedLimit
	// Only reclaim an unchanged target or the baseline we restored on Quit.
	if st.Backend != saved.Backend || st.Temporary || st.Conflict ||
		!st.supports(saved.Original) || !st.supports(saved.Limit) || saved.Original == saved.Limit ||
		(st.Limit != saved.Original && st.Limit != saved.Limit) {
		return c.saveLimit(chargeLimit{})
	}
	if st.Limit == saved.Limit {
		c.original = saved.Original
		c.record(saved.Limit, 0)
		return nil
	}
	if st.needsHelper(saved.Limit) && st.Helper != "enabled" {
		return fmt.Errorf(localization.T("未能恢复 %d%% 的充电上限，请检查限充助手后重新设置。"), saved.Limit)
	}
	return c.apply(st, saved.Limit, 0, percent)
}

func (c *chargeController) read() (BatteryCare, error) {
	st, err := c.device.read()
	if err != nil {
		return st, err
	}
	if st.Backend == chargeBackendSMCInhibit {
		if c.applied != 0 {
			st.Limit = c.applied
			st.Temporary = c.topUpFrom != 0
		} else {
			st.Limit = 100
			st.Temporary = false
		}
	} else if st.Backend == chargeBackendSMCFirmware && c.topUpFrom != 0 && st.Limit == 100 {
		st.Temporary = true
	}
	// A change in System Settings transfers ownership back to the user.
	owned := c.applied != 0
	if owned && (st.Limit != c.applied || st.Temporary != (c.topUpFrom != 0)) {
		if c.topUpFrom != 0 && !st.Temporary && st.Limit == c.topUpFrom {
			c.record(st.Limit, 0)
		} else {
			c.record(0, 0)
		}
	}
	// A verified update handoff takes priority over the saved target.
	if owned && (c.resumePending || c.original == 0) {
		err = c.rememberLimit(st.Backend)
	}
	st.Original, st.TopUpFrom, st.Error = c.original, c.topUpFrom, c.restoreError
	return st, err
}

func (c *chargeController) record(limit, topUpFrom int) {
	c.checkedLimit = 0
	c.applied, c.topUpFrom, c.restoreError = limit, topUpFrom, ""
	if limit == 0 || (limit == c.original && topUpFrom == 0) {
		c.original, c.applied = 0, 0
	}
}

func (c *chargeController) apply(st BatteryCare, limit, topUpFrom int, percent float64) error {
	if st.Conflict {
		return errors.New(localization.T("请先退出 AlDente，避免同时控制充电。"))
	}
	if !st.supports(limit) {
		return errors.New(localization.T("系统不支持这个充电上限。"))
	}
	if st.Backend == chargeBackendSMCInhibit {
		wantInhibit := limit < 100 && topUpFrom == 0 && percent >= float64(limit)
		if err := c.device.writeInhibit(st, wantInhibit); err != nil {
			return err
		}
		got, err := c.device.read()
		if err == nil && got.inhibited != wantInhibit {
			return errors.New(localization.T("系统未确认充电上限，请检查电池设置。"))
		}
		if c.original == 0 {
			c.original = st.Limit
		}
		if err != nil {
			c.applied, c.topUpFrom = limit, topUpFrom
			return err
		}
		c.record(limit, topUpFrom)
		return nil
	}
	if err := c.device.write(st, limit, topUpFrom != 0); err != nil {
		return err
	}
	got, err := c.device.read()
	if err == nil && got.Backend == chargeBackendSMCFirmware && topUpFrom != 0 && got.Limit == 100 {
		got.Temporary = true
	}
	if err == nil && (got.Limit != limit || got.Temporary != (topUpFrom != 0)) {
		// If the system ignored a second request, we still own the first.
		if got.Limit != st.Limit || got.Temporary != st.Temporary {
			c.record(0, 0)
			if err := c.saveLimit(chargeLimit{}); err != nil {
				return err
			}
		}
		return errors.New(localization.T("系统未确认充电上限，请检查电池设置。"))
	}
	if c.original == 0 {
		c.original = st.Limit
	}
	if err != nil {
		// Keep a possible write for the next ownership check, without reporting success.
		c.applied, c.topUpFrom = limit, topUpFrom
		return err
	}
	c.record(limit, topUpFrom)
	return nil
}

func (c *chargeController) change(action string, limit, expected int, b metrics.Battery) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.enabled {
		return errors.New(localization.T("充电管理已关闭。"))
	}
	if c.closed || !b.Present || b.Error != "" {
		return errors.New(localization.T("电池暂不可用"))
	}
	st, err := c.read()
	if err != nil {
		return err
	}
	if st.Limit != expected || (st.Temporary && c.topUpFrom == 0) {
		return errors.New(localization.T("系统充电策略已变化，请核对后重试。"))
	}
	set := func(limit, topUpFrom int) error {
		if err := c.apply(st, limit, topUpFrom, b.Percent); err != nil {
			return err
		}
		return c.rememberLimit(st.Backend)
	}
	switch action {
	case "authorize":
		// A separate user action can reuse the one-shot PowerUI flow for
		// this target only. Neither the device nor background policy changes mode.
		if st.Backend != chargeBackendPowerUI || st.Helper != "offline" || !st.custom(limit) || limit == st.Limit {
			break
		}
		if st.Temporary && limit != c.topUpFrom && limit != c.original {
			break
		}
		st.Helper = "manual"
		return set(limit, 0)
	case "limit":
		if st.Temporary || (limit == st.Limit && !(st.Backend == chargeBackendSMCInhibit && st.inhibited && limit == 100)) {
			break
		}
		return set(limit, 0)
	case "topUp":
		if !st.Temporary && st.Limit < 100 && b.ExternalPower && b.Percent < 100 {
			return set(100, st.Limit)
		}
	case "cancel":
		if c.topUpFrom != 0 {
			return set(c.topUpFrom, 0)
		}
	case "restore":
		if c.original != 0 {
			return set(c.original, 0)
		}
	}
	return errors.New(localization.T("当前无法执行此充电操作。"))
}

func (c *chargeController) sample(b metrics.Battery, notify bool) int {
	// Do not stall monitoring and tray updates while the user is authorizing a change.
	if !c.mu.TryLock() {
		return 0
	}
	defer c.mu.Unlock()
	if c.power.restore == batteryModeHigh {
		c.power.observe(b, trayimage.LowPowerMode())
	}
	if !c.enabled || c.closed || b.Error != "" || !b.Present {
		return 0
	}
	endTopUp := c.topUpFrom != 0 && (!b.ExternalPower || b.Percent >= 100)
	if !c.resumePending && c.applied == 0 && !(notify && b.ExternalPower) {
		return 0
	}
	st, err := c.read()
	if err == nil && c.resumePending {
		if err := c.resumeLimit(st, b.Percent); err != nil {
			c.restoreError = err.Error()
			log.Printf("resume battery charge limit: %v", err)
			return 0
		}
		if c.applied != 0 {
			return c.applied
		}
		return st.Limit
	}
	if err == nil && endTopUp && c.topUpFrom != 0 && c.restoreError == "" {
		if st.needsHelper(c.topUpFrom) && st.Helper != "enabled" {
			// macOS owns the temporary override. Never request authorization from a timer.
			err = errors.New(localization.T("系统尚未恢复自定义上限，请点击「恢复限充」。"))
		} else {
			err = c.apply(st, c.topUpFrom, 0, b.Percent)
		}
	} else if err == nil && st.Backend == chargeBackendSMCInhibit && c.applied > 0 && c.applied < 100 && c.topUpFrom == 0 {
		resumeAt := max(1, c.applied-smcInhibitHysteresis)
		want := st.inhibited
		if b.Percent >= float64(c.applied) && !st.inhibited {
			want = true
		} else if b.Percent <= float64(resumeAt) && st.inhibited {
			want = false
		}
		if want != st.inhibited {
			if st.Helper != "enabled" {
				if c.restoreError == "" {
					c.restoreError = localization.T("限充助手未启用，无法维持充电上限。")
				}
			} else {
				writeErr := c.device.writeInhibit(st, want)
				if writeErr == nil {
					if got, readErr := c.device.read(); readErr != nil {
						writeErr = readErr
					} else if got.inhibited != want {
						writeErr = errors.New(localization.T("系统未确认充电上限，请检查电池设置。"))
					}
				}
				if writeErr != nil {
					if c.restoreError == "" {
						c.restoreError = writeErr.Error()
						log.Printf("maintain battery charge limit: %v", writeErr)
					}
				} else {
					c.restoreError = ""
				}
			}
		}
	}
	if err != nil {
		if endTopUp && c.restoreError == "" {
			c.restoreError = err.Error()
			log.Printf("restore battery charge limit: %v", err)
		}
		return 0
	}
	return st.Limit
}

func (c *chargeController) finish(updates *updateManager) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.endSession(updates, false); err != nil {
		return err
	}
	c.closed = true
	return nil
}

func (c *chargeController) disable() error {
	if err := c.endSession(nil, true); err != nil {
		return err
	}
	c.restoreError = ""
	return c.saveLimit(chargeLimit{})
}

func (c *chargeController) endSession(updates *updateManager, interactive bool) error {
	if c.original == 0 {
		return nil
	}
	st, err := c.read()
	if err != nil || c.original == 0 {
		return err
	}
	// Installation replaces the app even when relaunch is deferred. Leave
	// the policy untouched and pass restoration to the installed build.
	if up := updates.installedUpdate(); up != nil {
		return updates.updateState(func(state *updateState) {
			state.Charge = &chargeHandoff{
				Version: up.Version, Original: c.original, Applied: c.applied, TopUpFrom: c.topUpFrom,
			}
		})
	}
	if st.Backend == chargeBackendSMCInhibit && c.original == 100 && !st.inhibited {
		c.record(0, 0)
		return nil
	}
	if !interactive && st.needsHelper(c.original) && st.Helper != "enabled" {
		return errors.New(localization.T("恢复自定义上限需要授权，请在「能耗」的「电源管理」中点击「恢复原值」。"))
	}
	return c.apply(st, c.original, 0, 0)
}

func (s *System) ControlCharge(action string, limit, expected int) error {
	if err := s.charge.change(action, limit, expected, s.monitor.Current().Battery); err != nil {
		return err
	}
	notifyChargePolicyChanged()
	return nil
}

func (s *System) OpenBatterySettings() error {
	if runtime.GOOS != "darwin" {
		return errors.New(localization.T("电池暂不可用"))
	}
	return mygo.Shell.OpenExternal("x-apple.systempreferences:com.apple.Battery-Settings.extension")
}

func systemCapacity(data []byte) (int, error) {
	var report struct {
		Power []struct {
			Health struct {
				Maximum string `json:"sppower_battery_health_maximum_capacity"`
			} `json:"sppower_battery_health_info"`
		} `json:"SPPowerDataType"`
	}
	if err := json.Unmarshal(data, &report); err != nil {
		return 0, err
	}
	for _, p := range report.Power {
		if v, ok := strings.CutSuffix(strings.TrimSpace(p.Health.Maximum), "%"); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 && n <= 100 {
				return n, nil
			}
		}
	}
	return 0, errors.New("SPPowerDataType: missing or invalid maximum capacity")
}

func (s *System) confirmChargeQuit(reason error) bool {
	t := localization.T
	message := t("未能恢复原充电上限")
	if s.updates.installedUpdate() != nil {
		message = t("未能为新版本保留限充设置")
	}
	answer, err := mygo.Dialog.Message(mygo.MessageOptions{
		Type: mygo.MessageWarning, Message: message,
		Detail:  reason.Error() + "\n" + t("仍要退出，请稍后在系统电池设置中核对上限。"),
		Buttons: []string{t("仍然退出"), t("取消")}, DefaultButton: 1, CancelButton: 1,
	})
	return err == nil && answer.Button == 0
}
