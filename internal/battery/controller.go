package battery

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"rockshinops/internal/localization"
	"rockshinops/internal/localjson"
	"rockshinops/internal/metrics"
)

const savedLimitSchemaV2 = 2

type savedLimit struct {
	// Version distinguishes schema v2 records (which explicitly track Restored and SMC inhibit baseline)
	// from legacy v0 records (which only saved Backend/Original/Limit and cannot prove an active crash session).
	Version  int    `json:"version,omitempty"`
	Backend  string `json:"backend"`
	Original int    `json:"original"`
	Limit    int    `json:"limit"`
	// Restoring is written in phase 1 of two-phase write-ahead restore BEFORE mutating hardware:
	// it proves disk writability while keeping Restored=false so a crash before the hardware write
	// still preserves restore ownership of Original.
	Restoring bool `json:"restoring,omitempty"`
	// Restored marks a saved user target whose hardware baseline was cleanly restored on quit,
	// distinguishing it from an active session interrupted by a crash/kill. When Restored is true,
	// finding hardware already at Limit on next launch indicates an external tool set it and MUST NOT
	// be claimed as our own session.
	Restored bool `json:"restored,omitempty"`
	// Partial marks an unrequested intermediate hardware state left by a failed multi-stage write/rollback
	// (or an unresolved in-flight write on forced session exit). It preserves original restore responsibility
	// across crashes but MUST NEVER be replayed as a user-selected target on restart.
	Partial bool `json:"partial,omitempty"`
	// InFlight marks a record persisted during forced exit while an XPC helper write may still be
	// queued in the helper daemon's serial queue. On restart, Controller MUST wait for ProbeHelper to drain
	// the helper queue before inspecting hardware or clearing restore ownership.
	InFlight bool `json:"inFlight,omitempty"`
	// TopUpFrom records the active Top Up return target on an InFlight record so if an in-flight
	// restore or automatic Top Up end times out and leaves hardware at temporary 100%, the next
	// process reclaims Top Up and Original restore ownership instead of clearing charge-limit.json.
	TopUpFrom int `json:"topUpFrom,omitempty"`
	// InhibitKnown & LastInhibited capture the verified SMC inhibit hardware baseline across
	// restart and crash recovery so external SMC inhibit changes are never overwritten.
	InhibitKnown  bool `json:"inhibitKnown,omitempty"`
	LastInhibited bool `json:"lastInhibited,omitempty"`
	// InhibitPending is written ahead of an automatic hysteresis write, so a crash before the new
	// baseline is persisted still recognizes the opposite inhibit state as this app's own write.
	InhibitPending bool `json:"inhibitPending,omitempty"`
}

type uncertainWrite struct {
	backend        string
	prevOriginal   int
	prevApplied    int
	prevTopUpFrom  int
	prevInhibited  bool
	nextApplied    int
	nextTopUpFrom  int
	nextInhibited  bool
	writeSucceeded bool
	// inFlight marks an XPC client timeout where the helper's serial main queue may still be executing
	// the write; prevMatch MUST NOT clear reconciliation until ProbeHelper drains the serial queue.
	inFlight bool
	// partialWrite marks a multi-stage write whose rollback also failed, leaving dirty intermediate hardware
	// where Controller must retain original restore responsibility instead of wiping ownership.
	partialWrite bool
	// preserveSaved is true for normal app-quit restores (Finish), which restore hardware
	// without clearing charge-limit.json so the next launch can resume the user's target.
	preserveSaved bool
}

// Controller is the deep battery-care, helper, and battery power-mode state machine.
// Every OS interaction goes through the single injected Adapter seam.
type Controller struct {
	mu                sync.Mutex
	adapter           Adapter
	cfg               Config
	helper            helperLink
	power             powerMode
	original          int
	applied           int
	topUpFrom         int
	partialWrite      bool
	inhibitKnown      bool
	lastInhibited     bool
	handoffBackend    string
	pendingClearSaved bool
	pendingSaveLimit  bool
	uncertain         *uncertainWrite
	stateGen          uint64
	limitPath         string
	savedLimit        savedLimit
	resumePending     bool
	enabled           bool
	closed            bool
	restoreError      string
	// A full/unplugged sample can arrive while an interactive operation holds mu.
	topUpEnded       atomic.Bool
	topUpAutoBlocked bool
	onBattery        atomic.Bool
	checkedAt        time.Time
	checkedLimit     int
	registered       bool
	optimizedLimit   int
	confirmation     limitConfirmation

	capacityMu    sync.Mutex
	capacityAt    time.Time
	capacityValue int

	energy AppEnergyCache
}

// NewController constructs a Controller backed by adapter.
func NewController(adapter Adapter, cfg Config, enabled bool) *Controller {
	return &Controller{
		adapter: adapter,
		cfg:     cfg,
		helper:  helperLink{adapter: adapter},
		enabled: enabled,
	}
}

// SeedAppEnergy injects a cached app energy report (for deterministic testing).
func (c *Controller) SeedAppEnergy(report AppEnergyReport) {
	c.energy.Seed(report)
}

// Enabled reports whether battery charge management is currently active.
func (c *Controller) Enabled() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.enabled
}

// LoadPowerMode loads the persisted battery power restore target.
func (c *Controller) LoadPowerMode(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.power.load(path)
}

// LoadLimit loads the persisted charge limit target for restart resumption.
func (c *Controller) LoadLimit(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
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
	var saved savedLimit
	if err == nil {
		err = json.Unmarshal(data, &saved)
	}
	if err != nil {
		log.Printf("load battery charge limit: %v", err)
		c.restoreError = localization.T("无法读取保存的充电上限，请重新设置。")
		return
	}
	c.savedLimit = saved
	c.resumePending = c.resumePending || saved != (savedLimit{})
}

// ResumeHandoff restores live session ownership passed from a previous version across an update.
func (c *Controller) ResumeHandoff(h Handoff, activate func() error) bool {
	if h.Original < 1 || h.Original > 100 || h.Applied < 1 || h.Applied > 100 ||
		h.TopUpFrom < 0 || h.TopUpFrom >= 100 || (h.TopUpFrom != 0 && h.Applied != 100) {
		return false
	}
	c.mu.Lock()
	enabled := c.enabled
	c.mu.Unlock()
	if !enabled {
		if activate == nil {
			return false
		}
		if err := activate(); err != nil {
			log.Printf("Preserve charge session after update: %v", err)
			return false
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stateGen++
	c.enabled = true
	c.uncertain = nil
	c.original = h.Original
	c.recordLocked(h.Applied, h.TopUpFrom)
	c.partialWrite = h.Partial
	c.handoffBackend = h.Backend
	c.inhibitKnown = h.InhibitKnown
	c.lastInhibited = h.LastInhibited
	return true
}

// DisableAndRestore turns charge management off, restores any app-owned hardware limit,
// and clears the saved restart target. Never called while another package holds a mutex.
func (c *Controller) DisableAndRestore() (changed bool, err error) {
	changed, _, err = c.BeginDisableAndRestore()
	return changed, err
}

// BeginDisableAndRestore disables charge management and returns a compensating rollback
// closure that restores the enabled flag, persisted restart target, and active hardware
// session if the caller's outer persistence commit fails.
func (c *Controller) BeginDisableAndRestore() (changed bool, rollback func() error, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.enabled {
		return false, nil, nil
	}
	if c.recoveringHelperWriteLocked() {
		return false, nil, errors.New(localization.T("限充助手仍在处理上一次请求，请稍后再关闭充电管理。"))
	}
	var beforeSt Care
	var hasSession bool
	if c.original != 0 || c.applied != 0 || c.uncertain != nil || c.pendingSessionLocked() {
		// Verify current live hardware ownership (reconciling any prior uncertain write) BEFORE
		// capturing any rollback snapshot. If reading fails, abort immediately rather than
		// proceeding with unverified state; if the user already reclaimed ownership externally,
		// readLocked clears c.original/c.applied.
		st, readErr := c.readForChangeLocked(c.cfg.MachineInfoTimeoutSeconds)
		if readErr != nil {
			return false, nil, readErr
		}
		beforeSt = st
		hasSession = c.original != 0 && c.applied != 0 && (c.applied != c.original || c.topUpFrom != 0)
	}
	prevOriginal := c.original
	prevApplied := c.applied
	prevTopUpFrom := c.topUpFrom
	prevSaved := c.savedLimit
	prevResume := c.resumePending
	prevBackend := beforeSt.Backend
	prevInhibited := beforeSt.Inhibited
	expectedRestoredInhibited := prevInhibited
	if prevBackend == BackendSMCInhibit && prevOriginal == 100 {
		expectedRestoredInhibited = false
	}

	var disableGen uint64
	restoreLocked := func(checkGen bool) error {
		if c.closed {
			return nil
		}
		if checkGen && c.stateGen != disableGen {
			return nil
		}
		c.stateGen++
		c.enabled = true
		var errs []error
		restoreSaved := !hasSession
		if hasSession {
			st, readErr := c.readLocked(c.cfg.MachineInfoTimeoutSeconds)
			if readErr != nil {
				errs = append(errs, readErr)
			} else {
				// P2-13: Verify hardware is STILL at the post-disable restored baseline before
				// reapplying our previous session. Any external change (including re-enabling
				// SMC inhibit, changing PowerUI/SMCFirmware away from prevOriginal, or starting
				// a temporary top-up) means the user reclaimed ownership and rollback must abort
				// without rewriting charge-limit.json.
				externallyModified := st.Conflict || (prevBackend != "" && st.Backend != prevBackend)
				if !externallyModified {
					if st.Backend == BackendSMCInhibit {
						externallyModified = st.Inhibited != expectedRestoredInhibited
					} else if prevOriginal != 0 {
						externallyModified = st.Limit != prevOriginal || st.Temporary
					}
				}
				if externallyModified {
					errs = append(errs, errors.New(localization.T("电池充电上限已被外部修改，未能自动恢复原会话。")))
				} else {
					c.original = prevOriginal
					var applyErr error
					if st.Backend == BackendSMCInhibit {
						applyErr = c.applySMCInhibitLocked(st, prevApplied, prevTopUpFrom, prevInhibited)
					} else {
						applyErr = c.applyLocked(st, prevApplied, prevTopUpFrom, 0)
					}
					if applyErr != nil {
						if c.applied == 0 && c.uncertain == nil {
							c.original = 0
						}
						errs = append(errs, applyErr)
					} else {
						restoreSaved = true
					}
				}
			}
		}
		if restoreSaved && prevSaved != (savedLimit{}) {
			if err := c.saveLimitLocked(prevSaved); err != nil {
				errs = append(errs, err)
			} else {
				c.resumePending = prevResume
			}
		}
		return errors.Join(errs...)
	}

	if hasSession {
		if err := c.restoreSessionLocked(beforeSt, nil, true); err != nil {
			return false, nil, err
		}
	}
	c.restoreError = ""
	if err := c.saveLimitLocked(savedLimit{}); err != nil {
		if rbErr := restoreLocked(false); rbErr != nil {
			err = errors.Join(err, rbErr)
		}
		return false, nil, err
	}
	c.stateGen++
	disableGen = c.stateGen
	c.enabled = false
	rollback = func() error {
		c.mu.Lock()
		defer c.mu.Unlock()
		return restoreLocked(true)
	}
	return true, rollback, nil
}

// SetEnabled enables charge management without acquiring external locks.
func (c *Controller) SetEnabled(enabled bool) (changed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	changed = c.enabled != enabled
	if changed {
		c.stateGen++
	}
	c.enabled = enabled
	return changed
}

// Care returns the full BatteryCare snapshot including cached maximum capacity and helper status.
func (c *Controller) Care(b metrics.Battery, energyLevel int, onEnergyReady func()) Care {
	if !c.adapter.Supported() {
		return Care{}
	}
	st := c.Policy(b, energyLevel, onEnergyReady)
	if b.Present {
		st.MaximumCapacity = c.maximumCapacity()
		if st.Helper == "" {
			c.mu.Lock()
			st.Helper = c.helper.status(c.cfg.HelperCheckSeconds, 0)
			c.mu.Unlock()
		}
	}
	return st
}

// Policy computes the live charging policy and app energy report for b.
func (c *Controller) Policy(b metrics.Battery, energyLevel int, onEnergyReady func()) Care {
	if !c.adapter.Supported() || !b.Present {
		return Care{}
	}
	energy := c.energy.Current(c.cfg.AppEnergy, energyLevel, c.adapter.ReadAppEnergy, onEnergyReady)
	c.mu.Lock()
	defer c.mu.Unlock()
	var st Care
	if c.enabled {
		st = c.chargePolicyLocked(b)
	}
	// Keep the panel's repair action available if reading the policy failed.
	// Low Power Mode also follows approval when charging controls are off.
	if (st.HelperRecovery || !b.ExternalPower) && st.Helper == "" && c.helper.service != "" {
		st.Helper = c.helper.status(c.cfg.HelperCheckSeconds, 0)
	}
	st.Energy = energy
	return st
}

func (c *Controller) chargePolicyLocked(b metrics.Battery) Care {
	st, err := c.readLocked(c.cfg.MachineInfoTimeoutSeconds)
	// The UI refresh after repair can precede the next hardware sample. Reconcile
	// the drained request here without reapplying any startup target.
	if err == nil && c.recoveringHelperWriteLocked() {
		err = c.reclaimSessionLocked(&st)
	}
	checkLimit := st.Backend == BackendPowerUI && st.Limit < 100 && (st.Custom(st.Limit) || st.Limit == c.applied)
	if err == nil && !st.IsSMC() && !st.Temporary && b.ExternalPower &&
		(checkLimit || (!b.Charging && b.Percent < float64(st.Limit))) {
		registered, optimized := c.activeLimitsLocked(st.Limit)
		st.LimitRegistered = checkLimit && registered
		st.Pending = checkLimit && (!registered || chargingAtLimit(st.Limit, b))
		if st.Pending && st.Error == "" && !st.Conflict && st.Limit == c.applied {
			st.Error = c.confirmation.message(c.cfg.ConfirmationSeconds)
		}
		st.OptimizedLimit = optimized
	} else {
		st.Pending = err == nil && !st.Temporary && checkLimit
		c.checkedLimit = 0
	}
	st.ManagementEnabled = true
	st.HelperRecovery = c.helperWritePendingLocked()
	if st.ExternalInhibit {
		st.Conflict = true
		st.Error = externalInhibitMessage()
	}
	if err != nil {
		st.Error = err.Error()
	}
	return st
}

func externalInhibitMessage() string {
	return localization.T("检测到其他工具暂停了充电。如使用 AlDente，请关闭「应用程序关闭时停止充电」后退出。")
}

// ObserveLowPower reads live Low Power Mode from the adapter and updates restore ownership.
func (c *Controller) ObserveLowPower(b metrics.Battery) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	active := c.adapter.LowPowerActive()
	c.power.observe(b, active)
	return active
}

// ControlCharge applies a user charging action ("limit", "topUp", "cancel", "restore", "authorize").
func (c *Controller) ControlCharge(action string, limit, expected int, b metrics.Battery) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.enabled {
		return errors.New(localization.T("充电管理已关闭。"))
	}
	if c.closed || !b.Present || b.Error != "" {
		return errors.New(localization.T("电池暂不可用"))
	}
	if c.recoveringHelperWriteLocked() {
		return errors.New(localization.T("限充助手仍在处理上一次请求，请稍后再试。"))
	}
	returnTarget := c.topUpFrom
	st, err := c.readForChangeLocked(0)
	if err != nil {
		return err
	}
	if st.ExternalInhibit {
		return errors.New(externalInhibitMessage())
	}
	if action == "cancel" && expected == 100 && returnTarget != 0 && !st.Temporary && st.Limit == returnTarget {
		return nil // macOS already resumed while the panel was open.
	}
	if st.Limit != expected || (st.Temporary && c.topUpFrom == 0) {
		return errors.New(localization.T("系统充电策略已变化，请核对后重试。"))
	}
	switch action {
	case "authorize":
		// A separate user action can reuse the one-shot PowerUI flow for
		// this target only. Neither the device nor background policy changes mode.
		if st.Backend != BackendPowerUI || st.Helper != "offline" || !st.Custom(limit) || limit == st.Limit {
			break
		}
		if st.Temporary && limit != c.topUpFrom && limit != c.original {
			break
		}
		st.Helper = "manual"
		return c.setLimitLocked(st, limit, 0, b.Percent)
	case "limit":
		if st.Temporary || (limit == st.Limit && !(st.Backend == BackendSMCInhibit && st.Inhibited && limit == 100)) {
			break
		}
		return c.setLimitLocked(st, limit, 0, b.Percent)
	case "topUp":
		if !st.Temporary && st.Limit < 100 && b.ExternalPower && b.Percent < 100 {
			c.topUpEnded.Store(false)
			return c.setLimitLocked(st, 100, st.Limit, b.Percent)
		}
	case "cancel":
		if c.topUpFrom != 0 {
			return c.setLimitLocked(st, c.topUpFrom, 0, b.Percent)
		}
	case "restore":
		if c.original != 0 {
			return c.setLimitLocked(st, c.original, 0, b.Percent)
		}
	}
	return errors.New(localization.T("当前无法执行此充电操作。"))
}

func (c *Controller) setLimitLocked(st Care, limit, topUpFrom int, percent float64) error {
	if err := c.applyLocked(st, limit, topUpFrom, percent); err != nil {
		if c.topUpFrom != 0 && errors.Is(err, ErrWriteUncertain) {
			c.topUpAutoBlocked = true
		}
		return err
	}
	err := c.rememberLimitLocked(st.Backend)
	if err != nil && c.original == 0 && c.applied == 0 {
		c.pendingClearSaved = true
	}
	return err
}

// ConfigureHelper enables, repairs, or disables the privileged charge helper daemon.
func (c *Controller) ConfigureHelper(enable bool, b metrics.Battery) error {
	if !c.adapter.Supported() {
		return errors.New(localization.T("当前系统不支持充电控制。"))
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if enable && !c.enabled {
		if !b.Present || b.ExternalPower || b.Error != "" {
			return errors.New(localization.T("充电管理已关闭。"))
		}
	}
	if c.closed || c.helper.status(c.cfg.HelperCheckSeconds, 0) == "manual" {
		return errors.New(localization.T("此版本未包含限充助手。"))
	}
	if !enable && c.helperWritePendingLocked() {
		return errors.New(localization.T("上次限充操作尚未确认，请先恢复助手连接。"))
	}
	if !enable && (c.original != 0 || c.applied != 0 || c.pendingSessionLocked()) {
		// Removing the helper mid-session would strand hardware it alone can restore; reading first
		// reclaims a crash-interrupted session that has not been resumed yet.
		st, err := c.readForChangeLocked(c.cfg.MachineInfoTimeoutSeconds)
		if err != nil {
			return err
		}
		active := c.original != 0 && c.applied != 0 && (c.applied != c.original || c.topUpFrom != 0)
		if active && (st.NeedsHelper(c.applied) || st.NeedsHelper(c.original) || st.NeedsHelper(c.topUpFrom)) {
			return errors.New(localization.T("移除限充助手前，请先点击「恢复原值」。"))
		}
	}
	if err := c.helper.set(enable, c.cfg.MachineInfoTimeoutSeconds); err != nil {
		return formatHelperSetupError(err)
	}
	return nil
}

// SetLowPower switches battery Low Power Mode via the helper, returning helper approval state
// when the user must enable or repair the helper first.
func (c *Controller) SetLowPower(enable bool, b metrics.Battery) (string, error) {
	if !c.adapter.Supported() {
		return "", errors.New(localization.T("此设备不支持低电量模式。"))
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || !b.Present || b.ExternalPower || b.Error != "" {
		return "", errors.New(localization.T("请在使用电池供电时切换低电量模式。"))
	}
	switch status := c.helper.status(0, 0); status {
	case "off", "approval", "offline":
		// Let the panel ask for approval without registering a service or changing the charge limit.
		return status, nil
	case "enabled":
	default:
		return "", errors.New(localization.T("此版本未包含限充助手。"))
	}
	current := c.adapter.ReadBatteryMode(c.cfg.MachineInfoTimeoutSeconds)
	if current == ModeUnsupported {
		return "", errors.New(localization.T("此设备不支持低电量模式。"))
	}
	return "", c.power.change(enable, current, func(target, expected int) error {
		switch c.adapter.WriteBatteryMode(target, expected) {
		case WriteSaved:
			return nil
		case WriteOffline:
			c.helper.markOffline()
			return errors.New(localization.T("限充助手无法连接，请修复助手后重试。"))
		case WriteChanged:
			return errors.New(localization.T("供电方式或能耗模式已变化，请核对后重试。"))
		case WriteUnsupported:
			return errors.New(localization.T("此设备不支持低电量模式。"))
		default:
			return errors.New(localization.T("未能确认低电量模式，请检查电池设置。"))
		}
	})
}

// Sample runs periodic battery policy maintenance without blocking monitoring if a user
// authorization dialog holds the controller lock.
func (c *Controller) Sample(b metrics.Battery, notify bool) int {
	if b.Present && b.Error == "" {
		if !b.ExternalPower {
			c.onBattery.Store(true)
		}
		if !b.ExternalPower || b.Percent >= 100 {
			c.topUpEnded.Store(true)
		}
	}
	if !c.mu.TryLock() {
		return 0
	}
	defer c.mu.Unlock()
	if c.power.restore == ModeHigh {
		c.power.observe(b, c.adapter.LowPowerActive())
	}
	if !c.enabled || c.closed || b.Error != "" || !b.Present {
		return 0
	}
	reconnected := b.ExternalPower && c.onBattery.Swap(false)
	if !b.ExternalPower || reconnected {
		c.resetConfirmationLocked()
	}
	// pendingClearSaved keeps sampling so readLocked retries clearing a released session record.
	if !c.resumePending && !c.pendingSaveLimit && !c.pendingClearSaved && c.applied == 0 && c.uncertain == nil && !(notify && b.ExternalPower) {
		return 0
	}
	// An offline result is cached across ordinary samples. On reconnect, give
	// a registered helper one fresh probe before reading the policy for resume.
	if reconnected && (c.topUpFrom != 0 || c.resumePending) && !c.helperWritePendingLocked() &&
		c.helper.health == "offline" && c.helper.status(0, 0) == "offline" {
		c.helper.probe(max(1, c.cfg.MachineInfoTimeoutSeconds))
	}
	probeSeconds := 0
	if c.handoffBackend != "" || c.helper.recheckDue(c.cfg.HelperCheckSeconds) {
		probeSeconds = max(1, c.cfg.MachineInfoTimeoutSeconds)
	}
	st, err := c.readLocked(probeSeconds)
	if err == nil && c.resumePending {
		// Defer startup replay during an external hold, but still reconcile interrupted writes.
		if st.ExternalInhibit && !c.recoveringHelperWriteLocked() {
			return 0
		}
		if err := c.resumeLimitLocked(st, &b); err != nil {
			if c.restoreError != err.Error() {
				c.restoreError = err.Error()
				log.Printf("resume battery charge limit: %v", err)
			}
			return 0
		}
		if c.topUpFrom == 0 || !c.topUpEnded.Load() {
			if c.applied != 0 {
				return c.confirmLimitLocked(st, b, c.applied)
			}
			return st.Limit
		}
		// R12-P1-A: Reclaimed an active Top Up while already unplugged or at 100%; end it immediately.
		st, err = c.readLocked(0)
	}
	if err == nil && c.pendingSaveLimit && c.applied != 0 {
		// N-P1-06: Retry persisting updated inhibit/session baseline after a transient disk write failure.
		if saveErr := c.rememberLimitLocked(st.Backend); saveErr != nil {
			if c.restoreError == "" {
				c.restoreError = saveErr.Error()
			}
		} else {
			c.restoreError = ""
		}
	}
	if err == nil && st.ExternalInhibit {
		return 0
	}
	endTopUp := c.topUpFrom != 0 && c.topUpEnded.Load() && !c.topUpAutoBlocked && !c.partialWrite
	if err == nil && endTopUp {
		if st.Conflict {
			return 0
		}
		target := c.topUpFrom
		if st.NeedsHelper(target) && st.Helper != "enabled" {
			// macOS owns the temporary override. Never request authorization from a timer.
			switch st.Helper {
			case "manual":
				err = errors.New(localization.T("系统尚未恢复自定义上限，请点击「恢复限充」。"))
			case "offline":
				err = errors.New(localization.T("限充助手无法连接"))
			default:
				err = errors.New(localization.T("限充助手未启用，无法维持充电上限。"))
			}
		} else {
			err = c.setLimitLocked(st, target, 0, b.Percent)
			if err != nil && c.topUpFrom != 0 && !errors.Is(err, ErrHelperOffline) {
				// A rejected write requires an explicit retry.
				c.topUpAutoBlocked = true
			}
			if err == nil && b.Percent < 100 {
				// Preserve the full-charge alert on the sample that reached 100%.
				st.Limit = target
			}
		}
	} else if err == nil && st.Backend == BackendSMCInhibit && c.applied > 0 && c.applied < 100 && c.topUpFrom == 0 {
		resumeAt := max(1, c.applied-smcInhibitHysteresis)
		want := st.Inhibited
		if b.Percent >= float64(c.applied) && !st.Inhibited {
			want = true
		} else if b.Percent <= float64(resumeAt) && st.Inhibited {
			want = false
		}
		if want != st.Inhibited {
			if st.Helper != "enabled" {
				if c.restoreError == "" {
					c.restoreError = localization.T("限充助手未启用，无法维持充电上限。")
				}
			} else {
				uw := uncertainWrite{
					backend:       st.Backend,
					prevOriginal:  c.original,
					prevApplied:   c.applied,
					prevTopUpFrom: c.topUpFrom,
					prevInhibited: st.Inhibited,
					nextApplied:   c.applied,
					nextTopUpFrom: c.topUpFrom,
					nextInhibited: want,
				}
				// Best-effort write-ahead: a save failure is retried and reported by rememberLimitLocked below.
				_ = c.rememberInhibitIntentLocked(st.Backend)
				writeErr := c.writeInhibitLocked(st, want)
				if writeErr != nil {
					if errors.Is(writeErr, ErrPolicyChanged) {
						// R7-P1-04 / R8-P1-11: External tool changed SMC inhibit before our write; relinquish ownership
						// immediately and surface/retry any persistence failure instead of ignoring it.
						c.recordLocked(0, 0)
						if saveErr := c.saveLimitLocked(savedLimit{}); saveErr != nil {
							c.pendingClearSaved = true
							writeErr = saveErr
						}
					} else if errors.Is(writeErr, ErrWriteUncertain) {
						uw.inFlight = errors.Is(writeErr, ErrWriteInFlight)
						uw.partialWrite = errors.Is(writeErr, ErrPartialWrite)
						c.uncertain = &uw
					} else {
						// Rejected write left hardware unchanged: drop the pending flip (save failures retry via pendingSaveLimit).
						_ = c.rememberLimitLocked(st.Backend)
					}
				} else {
					if got, readErr := c.readRawLocked(0); readErr != nil {
						uw.writeSucceeded = true
						c.uncertain = &uw
						writeErr = readErr
					} else if got.Inhibited != want {
						writeErr = errors.New(localization.T("系统未确认充电上限，请检查电池设置。"))
						_ = c.rememberLimitLocked(st.Backend)
					} else {
						c.inhibitKnown = true
						c.lastInhibited = want
						writeErr = c.rememberLimitLocked(st.Backend)
					}
				}
				if writeErr != nil {
					if c.restoreError == "" && !errors.Is(writeErr, ErrPolicyChanged) {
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
		if endTopUp && c.restoreError != err.Error() {
			log.Printf("restore battery charge limit: %v", err)
			c.restoreError = err.Error()
		}
		return 0
	}
	return c.confirmLimitLocked(st, b, st.Limit)
}

// Finish ends the live session on quit, either handing it off to an installed update
// via handoff (when non-nil) or restoring the original hardware limit.
func (c *Controller) Finish(handoff func(Handoff) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	if c.recoveringHelperWriteLocked() {
		return errors.New(localization.T("限充助手仍在处理上一次请求，请稍后再退出。"))
	}
	if err := c.endSessionLocked(handoff, false); err != nil {
		return err
	}
	if c.pendingClearSaved {
		if err := c.saveLimitLocked(savedLimit{}); err != nil {
			return err
		}
		c.pendingClearSaved = false
	}
	c.stateGen++
	c.closed = true
	return nil
}

// Reopen clears the closed flag when a previously started Quit/Relaunch transaction is canceled
// by another window or OnWillQuit listener so monitoring and subsequent Quit restoration remain active.
func (c *Controller) Reopen() {
	c.mu.Lock()
	// Ordinary Quit may already have restored the baseline. Recheck it on the next
	// sample before resuming the user's target. Relaunch handoffs still own a live session.
	if c.closed && c.original == 0 && c.savedLimit.Restored {
		c.resumePending = true
	}
	c.closed = false
	c.mu.Unlock()
}

// PersistPendingOnForcedExit persists any unresolved in-flight helper write as an InFlight record
// when the OS forces session termination (or the user forces quit anyway) before the helper serial
// queue drains — covering BOTH new-target writes (Partial+InFlight) and restore-to-original writes
// (Restoring+InFlight), including active Top Up sessions (TopUpFrom).
func (c *Controller) PersistPendingOnForcedExit() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	u := c.uncertain
	if u == nil || !u.inFlight || u.prevOriginal == 0 {
		return nil
	}
	if u.nextApplied == 0 || (u.nextApplied == u.prevOriginal && u.nextTopUpFrom == 0) {
		// R11-P1-2, R12-P1-A & R13-P1-2: Restore-to-original XPC write timed out in-flight! Persist
		// InFlight=true + Restoring=true (+ TopUpFrom if restoring from Top Up). Always record the
		// user's real target limit (u.prevTopUpFrom when restoring from Top Up, NEVER temporary 100%)
		// so if the in-flight restore succeeds to Original, the next launch reapplies the true target.
		limit := u.prevTopUpFrom
		if limit == 0 {
			limit = u.prevApplied
			if limit == 0 || limit == u.prevOriginal {
				limit = c.savedLimit.Limit
			}
		}
		if limit == 0 || (limit == u.prevOriginal && u.prevTopUpFrom == 0) {
			return nil
		}
		rec := savedLimit{
			Version:   savedLimitSchemaV2,
			Backend:   u.backend,
			Original:  u.prevOriginal,
			Limit:     limit,
			Restoring: true,
			Partial:   c.partialWrite || c.savedLimit.Partial,
			InFlight:  true,
			TopUpFrom: u.prevTopUpFrom,
		}
		if u.backend == BackendSMCInhibit {
			rec.InhibitKnown = true
			if u.prevApplied != 0 {
				rec.LastInhibited = u.prevInhibited
			} else if c.savedLimit.InhibitKnown {
				rec.LastInhibited = c.savedLimit.LastInhibited
			}
		}
		return c.saveLimitLocked(rec)
	}
	topUpFrom := u.prevTopUpFrom
	if u.nextTopUpFrom != 0 {
		topUpFrom = u.nextTopUpFrom
	}
	rec := savedLimit{
		Version:   savedLimitSchemaV2,
		Backend:   u.backend,
		Original:  u.prevOriginal,
		Limit:     u.nextApplied,
		Partial:   true,
		InFlight:  true,
		TopUpFrom: topUpFrom,
	}
	if u.backend == BackendSMCInhibit {
		rec.InhibitKnown = true
		rec.LastInhibited = u.nextInhibited
	}
	return c.saveLimitLocked(rec)
}

func (c *Controller) endSessionLocked(handoff func(Handoff) error, interactive bool) error {
	if c.original == 0 && c.uncertain == nil && !c.pendingSessionLocked() {
		return nil
	}
	st, err := c.readForChangeLocked(0)
	if err != nil {
		return err
	}
	if c.original == 0 {
		return nil
	}
	return c.restoreSessionLocked(st, handoff, interactive)
}

func (c *Controller) restoreSessionLocked(st Care, handoff func(Handoff) error, interactive bool) error {
	if c.original == 0 {
		return nil
	}
	if handoff != nil {
		return handoff(Handoff{
			Backend:       st.Backend,
			Original:      c.original,
			Applied:       c.applied,
			TopUpFrom:     c.topUpFrom,
			Partial:       c.partialWrite,
			InhibitKnown:  c.inhibitKnown,
			LastInhibited: c.lastInhibited,
		})
	}
	if (st.Backend == BackendSMCInhibit && c.original == 100 && !st.Inhibited) ||
		(st.Backend == BackendSMCFirmware && c.original == 100 && st.Limit == 100) {
		if !interactive {
			if c.savedLimit.Partial {
				if err := c.saveLimitLocked(savedLimit{}); err != nil {
					c.pendingClearSaved = true
					return err
				}
			} else if err := c.markSavedRestoredLocked(); err != nil {
				return err
			}
		}
		c.recordLocked(0, 0)
		return nil
	}
	if !interactive && st.NeedsHelper(c.original) && st.Helper != "enabled" {
		return errors.New(localization.T("恢复自定义上限需要授权，请在「能耗」的「电源管理」中点击「恢复原值」。"))
	}
	prevSaved := c.savedLimit
	if !interactive {
		// R8-P1-11 & N-P1-04 (two-phase write-ahead): Phase 1 writes Restoring=true BEFORE mutating
		// hardware so disk writability is proven up front while keeping Restored=false — if the
		// process crashes before the hardware restore lands, restart still retains restore ownership!
		if err := c.markSavedRestoringLocked(); err != nil {
			return err
		}
	}
	if err := c.applyLockedWithIntent(st, c.original, 0, 0, !interactive); err != nil {
		// R8-P1-11: Only restore prevSaved when hardware definitely was NOT written AND ownership
		// is still intact. Never resurrect an active record after ErrPolicyChanged released ownership!
		if !interactive && c.uncertain == nil && c.original != 0 && !errors.Is(err, ErrPolicyChanged) &&
			prevSaved != (savedLimit{}) && !prevSaved.Restored {
			if rbErr := c.saveLimitLocked(prevSaved); rbErr != nil {
				return errors.Join(err, rbErr)
			}
		}
		return err
	}
	if !interactive {
		// Phase 3 (AFTER hardware restore succeeded): clear Partial records completely so unrequested
		// intermediate values are never replayed, and mark normal saved targets Restored=true.
		if prevSaved.Partial {
			if err := c.saveLimitLocked(savedLimit{}); err != nil {
				c.pendingClearSaved = true
				return err
			}
		} else if err := c.markSavedRestoredLocked(); err != nil {
			return err
		}
	}
	return nil
}

func (c *Controller) readRawLocked(probeSeconds int) (Care, error) {
	st, err := c.adapter.ReadCharge()
	if err != nil {
		return st, err
	}
	if st.Helper == "" && (st.CustomMin > 0 || st.IsSMC()) {
		st.Helper = c.helper.status(c.cfg.HelperCheckSeconds, probeSeconds)
	}
	return st, nil
}

func (c *Controller) reconcileUncertainLocked(st Care) (Care, error) {
	u := c.uncertain
	if u == nil {
		return st, nil
	}
	if st.Backend != u.backend {
		c.uncertain = nil
		c.recordLocked(0, 0)
		if err := c.saveLimitLocked(savedLimit{}); err != nil {
			c.pendingClearSaved = true
			return st, err
		}
		return st, nil
	}
	actual := st
	nextMatch, prevMatch := st.Inhibited == u.nextInhibited, st.Inhibited == u.prevInhibited
	if st.Backend != BackendSMCInhibit {
		if st.Backend == BackendSMCFirmware && st.Limit == 100 {
			if u.nextTopUpFrom != 0 && u.nextApplied == 100 && (u.prevApplied != 100 || u.writeSucceeded) {
				actual.Temporary = true
			} else if u.prevTopUpFrom != 0 && u.prevApplied == 100 {
				actual.Temporary = true
			}
		}
		nextMatch = actual.Limit == u.nextApplied && actual.Temporary == (u.nextTopUpFrom != 0)
		prevLimit := u.prevApplied
		if prevLimit == 0 {
			prevLimit = u.prevOriginal
		}
		prevMatch = actual.Limit == prevLimit && actual.Temporary == (u.prevTopUpFrom != 0)
	}
	c.uncertain = nil
	if st.Backend == BackendSMCInhibit {
		if nextMatch && (!prevMatch || u.writeSucceeded) {
			c.original = u.prevOriginal
			c.recordLocked(u.nextApplied, u.nextTopUpFrom)
			if c.applied != 0 {
				c.inhibitKnown = true
				c.lastInhibited = st.Inhibited
			}
			if u.preserveSaved {
				if c.savedLimit.Partial {
					return st, c.saveLimitLocked(savedLimit{})
				}
				return st, c.markSavedRestoredLocked()
			}
			return st, c.rememberLimitLocked(st.Backend)
		}
		if prevMatch {
			// Hardware stayed at its pre-write state: preserve any restoreError recorded by the caller.
			if u.prevApplied == 0 {
				c.original, c.applied, c.topUpFrom = 0, 0, 0
				c.partialWrite = false
				c.inhibitKnown, c.lastInhibited = false, false
				return st, nil
			}
			c.original, c.applied, c.topUpFrom = u.prevOriginal, u.prevApplied, u.prevTopUpFrom
			c.inhibitKnown = true
			c.lastInhibited = st.Inhibited
			if u.preserveSaved && c.savedLimit.Limit != 0 && c.savedLimit.Restored {
				active := c.savedLimit
				active.Restored = false
				active.InhibitKnown = true
				active.LastInhibited = st.Inhibited
				return st, c.saveLimitLocked(active)
			}
			if c.savedLimit.InhibitPending {
				// The automatic flip never landed: drop the write-ahead so a later crash cannot claim an external change.
				return st, c.rememberLimitLocked(st.Backend)
			}
			return st, nil
		}
		if u.partialWrite && u.prevOriginal != 0 {
			// R8-P1-06 & N-P1-04: Partial write whose rollback failed left dirty hardware; retain original restore
			// responsibility while marking Partial=true so the dirty state is NEVER replayed as a user target!
			c.original = u.prevOriginal
			c.applied = u.prevApplied
			if c.applied == 0 {
				c.applied = u.nextApplied
			}
			c.topUpFrom = u.prevTopUpFrom
			c.partialWrite = true
			c.inhibitKnown = true
			c.lastInhibited = st.Inhibited
			c.restoreError = localization.T("充电上限写入中途失败，请点击「恢复原值」或重新设置。")
			return st, c.rememberLimitLocked(st.Backend)
		}
		c.recordLocked(0, 0)
		if err := c.saveLimitLocked(savedLimit{}); err != nil {
			c.pendingClearSaved = true
			return st, err
		}
		return st, nil
	}
	if nextMatch && (!prevMatch || u.writeSucceeded) {
		c.original = u.prevOriginal
		c.recordLocked(u.nextApplied, u.nextTopUpFrom)
		if u.preserveSaved {
			if c.savedLimit.Partial {
				return st, c.saveLimitLocked(savedLimit{})
			}
			return st, c.markSavedRestoredLocked()
		}
		return st, c.rememberLimitLocked(st.Backend)
	}
	if prevMatch {
		// Hardware stayed at its pre-write state: preserve any restoreError recorded by the caller.
		if u.prevApplied == 0 {
			c.original, c.applied, c.topUpFrom = 0, 0, 0
			c.partialWrite = false
			return st, nil
		}
		c.original, c.applied, c.topUpFrom = u.prevOriginal, u.prevApplied, u.prevTopUpFrom
		if u.preserveSaved && c.savedLimit.Limit != 0 && c.savedLimit.Restored {
			active := c.savedLimit
			active.Restored = false
			return st, c.saveLimitLocked(active)
		}
		return st, nil
	}
	if u.prevTopUpFrom != 0 && !actual.Temporary && actual.Limit == u.prevTopUpFrom {
		c.original = u.prevOriginal
		c.recordLocked(actual.Limit, 0)
		return st, c.rememberLimitLocked(st.Backend)
	}
	if u.partialWrite && u.prevOriginal != 0 && actual.Limit != u.prevOriginal {
		// R8-P1-06 & N-P1-04: Multi-stage firmware write & rollback left intermediate state (e.g. bfF0=0 -> 100% while
		// original was 80%). Retain original for Restore/Finish, and mark Partial=true so 100% is NEVER replayed!
		c.original = u.prevOriginal
		c.applied = actual.Limit
		c.topUpFrom = 0
		c.partialWrite = true
		c.restoreError = localization.T("充电上限写入中途失败，请点击「恢复原值」或重新设置。")
		return st, c.rememberLimitLocked(st.Backend)
	}
	c.recordLocked(0, 0)
	if err := c.saveLimitLocked(savedLimit{}); err != nil {
		c.pendingClearSaved = true
		return st, err
	}
	return st, nil
}

// Only Sample can reconcile a persisted, pending write against a fresh battery reading.
func (c *Controller) recoveringHelperWriteLocked() bool {
	return c.resumePending && c.savedLimit.InFlight
}

func (c *Controller) helperWritePendingLocked() bool {
	return c.recoveringHelperWriteLocked() || (c.uncertain != nil && c.uncertain.inFlight)
}

func (c *Controller) pendingSessionLocked() bool {
	return c.resumePending && c.original == 0 && c.savedLimit.Version >= savedLimitSchemaV2 &&
		!c.savedLimit.Restored && !c.savedLimit.InFlight
}

// Quit, disable and manual changes can arrive before the first usable sample.
// Reclaim only a verified, still-active session without applying a startup target.
func (c *Controller) readForChangeLocked(probeSeconds int) (Care, error) {
	st, err := c.readLocked(probeSeconds)
	if err != nil || !c.pendingSessionLocked() {
		return st, err
	}
	err = c.reclaimSessionLocked(&st)
	return st, err
}

func (c *Controller) reclaimSessionLocked(st *Care) error {
	if err := c.resumeLimitLocked(*st, nil); err != nil {
		return err
	}
	if c.applied != 0 {
		st.Limit, st.Temporary = c.applied, c.topUpFrom != 0
	}
	st.Original, st.TopUpFrom = c.original, c.topUpFrom
	return nil
}

func (c *Controller) readLocked(probeSeconds int) (Care, error) {
	// An XPC timeout can leave a write or rollback queued. Neither a matching
	// target nor a changed backend proves the helper finished. Drain its queue
	// before using hardware state for ownership checks, new writes or cleanup.
	if c.helperWritePendingLocked() && !c.helper.drain(c.cfg.HelperCheckSeconds, c.cfg.MachineInfoTimeoutSeconds) {
		// Keep the helper setup and repair controls available while writes are blocked.
		st, err := c.readRawLocked(0)
		return st, errors.Join(errors.New(localization.T("上次限充操作尚未确认，请先恢复助手连接。")), err)
	}
	st, err := c.readRawLocked(probeSeconds)
	if err != nil {
		return st, err
	}
	if c.uncertain != nil {
		c.uncertain.inFlight = false
	}
	var persistErr error
	if c.pendingClearSaved {
		if err := c.saveLimitLocked(savedLimit{}); err != nil {
			persistErr = errors.Join(persistErr, err)
		} else {
			c.pendingClearSaved = false
		}
	}
	if c.uncertain != nil {
		var recErr error
		st, recErr = c.reconcileUncertainLocked(st)
		if recErr != nil {
			persistErr = errors.Join(persistErr, recErr)
		}
	}
	if c.applied != 0 && c.handoffBackend != "" {
		if st.Backend != c.handoffBackend {
			c.recordLocked(0, 0)
		}
		c.handoffBackend = ""
	}
	if st.Backend == BackendSMCInhibit {
		if c.applied != 0 {
			if !c.inhibitKnown || st.Inhibited != c.lastInhibited {
				// R7-P1-04 / R8-P1-10: External tool changed hardware SMC inhibit state (or handoff lacked
				// a verified inhibit baseline): release ownership instead of overwriting external state.
				c.recordLocked(0, 0)
				if err := c.saveLimitLocked(savedLimit{}); err != nil {
					c.pendingClearSaved = true
					persistErr = errors.Join(persistErr, err)
				}
				st.Limit = 100
				st.Temporary = false
			} else {
				st.Limit = c.applied
				st.Temporary = c.topUpFrom != 0
			}
		} else {
			st.Limit = 100
			st.Temporary = false
		}
	} else if st.Backend == BackendSMCFirmware && c.topUpFrom != 0 && st.Limit == 100 {
		st.Temporary = true
	}
	// A change in System Settings transfers ownership back to the user.
	owned := c.applied != 0
	if owned && (st.Limit != c.applied || st.Temporary != (c.topUpFrom != 0)) {
		if c.topUpFrom != 0 && !st.Temporary && st.Limit == c.topUpFrom {
			c.recordLocked(st.Limit, 0)
		} else {
			c.recordLocked(0, 0)
		}
	}
	// A verified update handoff takes priority over the saved target.
	if owned && (c.resumePending || c.original == 0 || c.savedLimit.TopUpFrom != c.topUpFrom) {
		if remErr := c.rememberLimitLocked(st.Backend); remErr != nil {
			if c.original == 0 && c.applied == 0 {
				c.pendingClearSaved = true
			}
			persistErr = errors.Join(persistErr, remErr)
		}
	}
	st.Original, st.TopUpFrom, st.Error = c.original, c.topUpFrom, c.restoreError
	return st, persistErr
}

func (c *Controller) recordLocked(limit, topUpFrom int) {
	c.resetConfirmationLocked()
	c.topUpAutoBlocked = false
	c.applied, c.topUpFrom, c.restoreError = limit, topUpFrom, ""
	c.partialWrite = false
	if limit == 0 || (limit == c.original && topUpFrom == 0) {
		c.original, c.applied = 0, 0
		c.inhibitKnown, c.lastInhibited = false, false
		c.handoffBackend = ""
	}
}

func (c *Controller) markSavedRestoringLocked() error {
	if c.savedLimit.Limit == 0 || (c.savedLimit.Restored && c.savedLimit.Version >= savedLimitSchemaV2) {
		return nil
	}
	next := c.savedLimit
	next.Version = savedLimitSchemaV2
	next.Restoring = true
	next.Restored = false
	return c.saveLimitLocked(next)
}

func (c *Controller) markSavedRestoredLocked() error {
	if c.savedLimit.Limit == 0 || (c.savedLimit.Restored && !c.savedLimit.Restoring && c.savedLimit.TopUpFrom == 0 && c.savedLimit.Version >= savedLimitSchemaV2) {
		return nil
	}
	if c.savedLimit.Original == c.savedLimit.Limit {
		return c.saveLimitLocked(savedLimit{})
	}
	next := c.savedLimit
	next.Version = savedLimitSchemaV2
	next.Restoring = false
	next.Restored = true
	next.TopUpFrom = 0
	next.InhibitPending = false
	if next.Backend == BackendSMCInhibit {
		next.InhibitKnown = true
		next.LastInhibited = false
	}
	return c.saveLimitLocked(next)
}

func (c *Controller) saveLimitLocked(saved savedLimit) error {
	c.resumePending = false
	if c.limitPath == "" || saved == c.savedLimit {
		c.pendingSaveLimit = false
		return nil
	}
	if err := localjson.Write(c.limitPath, saved); err != nil {
		log.Printf("save battery charge limit: %v", err)
		return fmt.Errorf("%s: %w", localization.T("未能保存充电上限"), err)
	}
	c.savedLimit = saved
	c.pendingSaveLimit = false
	return nil
}

func (c *Controller) rememberLimitLocked(backend string) error {
	target := c.applied
	if c.topUpFrom != 0 {
		target = c.topUpFrom
	}
	if target == c.original && c.topUpFrom == 0 {
		return c.saveLimitLocked(savedLimit{})
	}
	err := c.saveLimitLocked(savedLimit{
		Version:       savedLimitSchemaV2,
		Backend:       backend,
		Original:      c.original,
		Limit:         target,
		TopUpFrom:     c.topUpFrom,
		Partial:       c.partialWrite,
		InhibitKnown:  c.inhibitKnown,
		LastInhibited: c.lastInhibited,
	})
	c.pendingSaveLimit = err != nil
	return err
}

// rememberInhibitIntentLocked persists the current session marked with a pending inhibit flip.
func (c *Controller) rememberInhibitIntentLocked(backend string) error {
	return c.saveLimitLocked(savedLimit{
		Version:        savedLimitSchemaV2,
		Backend:        backend,
		Original:       c.original,
		Limit:          c.applied,
		InhibitKnown:   c.inhibitKnown,
		Partial:        c.partialWrite,
		LastInhibited:  c.lastInhibited,
		InhibitPending: true,
	})
}

func (c *Controller) resumeLimitLocked(st Care, sample *metrics.Battery) error {
	c.resumePending = false
	saved := c.savedLimit
	// R12-P1-A, R13-P1-1, R14-P1-1 & R15-P1-3: If an active v2 Top Up session (saved.TopUpFrom != 0 && !saved.Restored)
	// was interrupted by an in-flight timeout or crash (including repeated crashes after takeover)
	// and fresh hardware still matches an active Top Up for this backend (PowerUI native Temporary=true
	// 100%, SMCFirmware Limit=100 when not restoring to Original=100, or SMCInhibit un-inhibited when
	// not restoring to Original=100), reclaim Top Up + Original restore ownership and retain TopUpFrom
	// on disk instead of clearing charge-limit.json.
	// Note: The PowerUI methods used here expose only {Limit, mode} (no creator/session token), and SMC
	// firmware exposes only BCLM=100 (no temporary bit), so an external change to that identical state
	// while an active Top Up record remains on disk is not distinguishable at the hardware API boundary.
	topUpMatch := false
	if saved.Version >= savedLimitSchemaV2 && !saved.Restored && saved.TopUpFrom != 0 &&
		st.Backend == saved.Backend && !st.Conflict &&
		st.Supports(saved.Original) && st.Supports(saved.TopUpFrom) {
		switch st.Backend {
		case BackendPowerUI:
			topUpMatch = st.Temporary && st.Limit == 100
		case BackendSMCFirmware:
			topUpMatch = !st.Temporary && st.Limit == 100 && !(saved.Restoring && saved.Original == 100)
		case BackendSMCInhibit:
			topUpMatch = !st.Temporary && !st.Inhibited && !(saved.Restoring && saved.Original == 100) &&
				(saved.InFlight || (saved.InhibitKnown && !saved.LastInhibited))
		}
	}
	if topUpMatch {
		c.original = saved.Original
		c.recordLocked(100, saved.TopUpFrom)
		c.partialWrite = false
		if st.Backend == BackendSMCInhibit {
			c.inhibitKnown = true
			c.lastInhibited = false
		}
		if saved.InFlight || saved.Restoring || saved.Partial || saved.Limit != saved.TopUpFrom {
			return c.rememberLimitLocked(st.Backend)
		}
		return nil
	}
	// N-P1-04 & R11-P1-2: A Partial record represents a failed intermediate hardware state (or a
	// forced-exit InFlight helper write), NEVER a user target.
	if saved.Partial {
		if saved.Restored || st.Backend != saved.Backend || st.Temporary || st.Conflict ||
			!st.Supports(saved.Original) || saved.Original == saved.Limit {
			if err := c.saveLimitLocked(savedLimit{}); err != nil {
				c.pendingClearSaved = true
				return err
			}
			return nil
		}
		if st.Backend == BackendSMCInhibit {
			if st.Inhibited && (saved.InFlight || (saved.InhibitKnown && saved.LastInhibited)) {
				c.original = saved.Original
				c.recordLocked(saved.Limit, 0)
				c.partialWrite = true
				c.inhibitKnown = true
				c.lastInhibited = true
				if saved.InFlight || saved.Restoring {
					return c.rememberLimitLocked(st.Backend)
				}
				return nil
			}
			if err := c.saveLimitLocked(savedLimit{}); err != nil {
				c.pendingClearSaved = true
				return err
			}
			return nil
		}
		if st.Limit != saved.Original && (st.Limit == saved.Limit || (saved.InFlight && st.Limit > 0)) {
			// R11-P1-2: After draining an InFlight helper write, ANY non-original limit (either
			// saved.Limit OR a 3rd dirty intermediate value left by a failed multi-stage SMC write/rollback)
			// retains Original restore responsibility without auto-replaying it as a user target!
			c.original = saved.Original
			c.recordLocked(st.Limit, 0)
			c.partialWrite = true
			if saved.InFlight || saved.Restoring || st.Limit != saved.Limit {
				return c.rememberLimitLocked(st.Backend)
			}
			return nil
		}
		if err := c.saveLimitLocked(savedLimit{}); err != nil {
			c.pendingClearSaved = true
			return err
		}
		return nil
	}
	// R11-P1-2: If a normal session's restore-to-original XPC write timed out in-flight and left
	// hardware at a 3rd intermediate value (neither Original nor Limit) after the helper drained,
	// retain restore ownership of Original as Partial rather than clearing the record!
	if saved.InFlight && st.Backend != BackendSMCInhibit && st.Backend == saved.Backend &&
		!st.Temporary && !st.Conflict && st.Supports(saved.Original) &&
		st.Limit > 0 && st.Limit != saved.Original && st.Limit != saved.Limit {
		c.original = saved.Original
		c.recordLocked(st.Limit, 0)
		c.partialWrite = true
		return c.rememberLimitLocked(st.Backend)
	}
	// Only reclaim an unchanged v2 active session (Restored==false) or reapply onto the verified baseline we restored on Quit.
	if st.Backend != saved.Backend || st.Temporary || st.Conflict ||
		!st.Supports(saved.Original) || !st.Supports(saved.Limit) || saved.Original == saved.Limit ||
		(st.Limit != saved.Original && st.Limit != saved.Limit) {
		c.restoreError = ""
		if err := c.saveLimitLocked(savedLimit{}); err != nil {
			c.pendingClearSaved = true
			return err
		}
		return nil
	}
	if st.Backend == BackendSMCInhibit {
		// R8-P1-10: Check actual SMC inhibit hardware baseline before resuming or claiming ownership.
		if saved.Restored {
			// Clean quit restored inhibit=false. Seeing Inhibited=true now means an external tool took over!
			if st.Inhibited {
				if err := c.saveLimitLocked(savedLimit{}); err != nil {
					c.pendingClearSaved = true
					return err
				}
				return nil
			}
		} else if saved.Version >= savedLimitSchemaV2 && saved.InhibitKnown {
			if st.Inhibited == saved.LastInhibited || saved.InhibitPending {
				// Verified interrupted active session at the last known inhibit state, or at the state
				// our pending automatic write targeted before the crash: reclaim cleanly.
				c.original = saved.Original
				c.recordLocked(saved.Limit, 0)
				c.inhibitKnown = true
				c.lastInhibited = st.Inhibited
				if saved.InFlight || saved.Restoring || saved.TopUpFrom != 0 || saved.InhibitPending {
					return c.rememberLimitLocked(st.Backend)
				}
				return nil
			}
			// Two-phase write-ahead: if we crashed AFTER restoring inhibit=false and BEFORE phase-3 mark,
			// saved.Restoring is true and st.Inhibited is false -> safely reapply user target below.
			if !(saved.Restoring && !st.Inhibited) {
				// External tool changed SMC inhibit while we were crashed/closed: never overwrite it,
				// but tell the user the saved limit is no longer maintained.
				if err := c.saveLimitLocked(savedLimit{}); err != nil {
					c.pendingClearSaved = true
					return err
				}
				c.restoreError = localization.T("电池充电上限已被外部修改，未能自动恢复原会话。")
				return nil
			}
		} else if st.Inhibited {
			// Legacy v0 record without inhibit ownership proof: never turn off an active external inhibit!
			if err := c.saveLimitLocked(savedLimit{}); err != nil {
				c.pendingClearSaved = true
				return err
			}
			return nil
		}
	} else if st.Limit == saved.Limit {
		// R7-P1-05 / R8-P1-11: Only reclaim hardware already at Limit if a v2 active session proves
		// we crashed while owning it. Clean-quit records (Restored==true) and legacy v0 records
		// lacking Restored metadata MUST NOT hijack an external limit!
		if saved.Restored || saved.Version < savedLimitSchemaV2 {
			c.restoreError = ""
			if err := c.saveLimitLocked(savedLimit{}); err != nil {
				c.pendingClearSaved = true
				return err
			}
			return nil
		}
		c.original = saved.Original
		c.recordLocked(saved.Limit, 0)
		if saved.InFlight || saved.Restoring || saved.TopUpFrom != 0 {
			return c.rememberLimitLocked(st.Backend)
		}
		return nil
	}
	if sample == nil {
		c.resumePending = true
		return nil
	}
	if st.NeedsHelper(saved.Limit) {
		// Registration can outlive the installed daemon across an app upgrade.
		// A failed read-only probe must not become a timed-out hardware write.
		if st.Helper != "enabled" || c.helper.status(0, max(1, c.cfg.MachineInfoTimeoutSeconds)) != "enabled" {
			// Nothing was submitted. Revalidate the baseline on subsequent
			// samples so later approval can resume without restarting the app.
			c.resumePending = !saved.InFlight
			return fmt.Errorf(localization.T("未能恢复 %d%% 的充电上限，请检查限充助手。"), saved.Limit)
		}
	}
	if err := c.applyLocked(st, saved.Limit, 0, sample.Percent); err != nil {
		// R7-P1-05 / R8-P1-11: An expected-value mismatch (ROCChanged) means another controller mutated hardware
		// concurrently; invalidate the saved target and surface any persistence failure explicitly.
		if errors.Is(err, ErrPolicyChanged) {
			if saveErr := c.saveLimitLocked(savedLimit{}); saveErr != nil {
				c.pendingClearSaved = true
				return errors.Join(err, saveErr)
			}
		}
		return err
	}
	return c.rememberLimitLocked(st.Backend)
}

func (c *Controller) writeChargeLocked(before Care, limit int, temporary bool) error {
	err := c.adapter.WriteCharge(before, limit, temporary)
	if errors.Is(err, ErrHelperOffline) {
		c.helper.markOffline()
	}
	return err
}

func (c *Controller) writeInhibitLocked(before Care, inhibit bool) error {
	err := c.adapter.WriteInhibit(before, inhibit)
	if errors.Is(err, ErrHelperOffline) {
		c.helper.markOffline()
	}
	return err
}

func (c *Controller) applySMCInhibitLocked(st Care, limit, topUpFrom int, wantInhibit bool) error {
	return c.applySMCInhibitLockedWithIntent(st, limit, topUpFrom, wantInhibit, false)
}

func (c *Controller) applySMCInhibitLockedWithIntent(st Care, limit, topUpFrom int, wantInhibit bool, preserveSaved bool) error {
	if st.Conflict {
		return errors.New(localization.T("请先退出 AlDente，避免同时控制充电。"))
	}
	if !st.Supports(limit) {
		return errors.New(localization.T("系统不支持这个充电上限。"))
	}
	orig := c.original
	if orig == 0 {
		orig = st.Limit
	}
	uw := uncertainWrite{
		backend:       st.Backend,
		prevOriginal:  orig,
		prevApplied:   c.applied,
		prevTopUpFrom: c.topUpFrom,
		prevInhibited: st.Inhibited,
		nextApplied:   limit,
		nextTopUpFrom: topUpFrom,
		nextInhibited: wantInhibit,
		preserveSaved: preserveSaved,
	}
	// R14-P1-2, R15-P1-1 & R16-P1-1: Write-ahead Top Up ownership BEFORE mutating hardware when
	// hardware inhibit state will actually change (st.Inhibited != wantInhibit), so a crash between
	// hardware write and rememberLimitLocked still preserves Original + TopUpFrom recovery while a
	// crash before hardware write stays distinguishable (Inhibited still true -> restores pre-TopUp
	// limit). When st.Inhibited == wantInhibit (already un-inhibited below limit), hardware does not
	// change, so skipping WAL keeps crash-before-commit cleanly atomic at prevSaved. Refuse to mutate
	// hardware if WAL persistence fails.
	prevSaved := c.savedLimit
	preSaved := false
	if topUpFrom != 0 && !preserveSaved && c.limitPath != "" && st.Inhibited != wantInhibit {
		wal := savedLimit{
			Version:       savedLimitSchemaV2,
			Backend:       st.Backend,
			Original:      orig,
			Limit:         topUpFrom,
			TopUpFrom:     topUpFrom,
			Partial:       c.partialWrite,
			InFlight:      true,
			InhibitKnown:  true,
			LastInhibited: st.Inhibited,
		}
		if err := c.saveLimitLocked(wal); err != nil {
			return err
		}
		preSaved = true
	}
	if err := c.writeInhibitLocked(st, wantInhibit); err != nil {
		// R6-P1-03 / R8-P1-06 / R8-P1-07 / R8-P1-11: Distinguish definitive rejections, policy-changed
		// ownership release, partial dirty writes, and timed-out in-flight helper calls.
		if errors.Is(err, ErrPolicyChanged) && c.applied != 0 {
			c.recordLocked(0, 0)
			if saveErr := c.saveLimitLocked(savedLimit{}); saveErr != nil {
				c.pendingClearSaved = true
				return errors.Join(err, saveErr)
			}
		} else if errors.Is(err, ErrWriteUncertain) {
			uw.inFlight = errors.Is(err, ErrWriteInFlight)
			uw.partialWrite = errors.Is(err, ErrPartialWrite)
			if uw.partialWrite && c.original == 0 {
				c.original = orig
			}
			c.uncertain = &uw
		} else if preSaved {
			if rbErr := c.saveLimitLocked(prevSaved); rbErr != nil {
				return errors.Join(err, rbErr)
			}
		}
		return err
	}
	got, err := c.readRawLocked(0)
	if err == nil && got.Inhibited != wantInhibit {
		c.uncertain = nil
		if preSaved {
			if rbErr := c.saveLimitLocked(prevSaved); rbErr != nil {
				return errors.Join(errors.New(localization.T("系统未确认充电上限，请检查电池设置。")), rbErr)
			}
		}
		return errors.New(localization.T("系统未确认充电上限，请检查电池设置。"))
	}
	if c.original == 0 {
		c.original = orig
	}
	if err != nil {
		uw.writeSucceeded = true
		c.uncertain = &uw
		if limit != c.original || topUpFrom != 0 {
			c.applied, c.topUpFrom = limit, topUpFrom
		}
		return err
	}
	c.uncertain = nil
	c.recordLocked(limit, topUpFrom)
	if c.applied != 0 {
		c.inhibitKnown = true
		c.lastInhibited = wantInhibit
	}
	return nil
}

func (c *Controller) applyLocked(st Care, limit, topUpFrom int, percent float64) error {
	return c.applyLockedWithIntent(st, limit, topUpFrom, percent, false)
}

func (c *Controller) applyLockedWithIntent(st Care, limit, topUpFrom int, percent float64, preserveSaved bool) error {
	if st.Conflict {
		return errors.New(localization.T("请先退出 AlDente，避免同时控制充电。"))
	}
	if !st.Supports(limit) {
		return errors.New(localization.T("系统不支持这个充电上限。"))
	}
	if st.Backend == BackendSMCInhibit {
		wantInhibit := limit < 100 && topUpFrom == 0 && percent >= float64(limit)
		return c.applySMCInhibitLockedWithIntent(st, limit, topUpFrom, wantInhibit, preserveSaved)
	}
	orig := c.original
	if orig == 0 {
		orig = st.Limit
	}
	uw := uncertainWrite{
		backend:       st.Backend,
		prevOriginal:  orig,
		prevApplied:   c.applied,
		prevTopUpFrom: c.topUpFrom,
		nextApplied:   limit,
		nextTopUpFrom: topUpFrom,
		preserveSaved: preserveSaved,
	}
	// R14-P1-2, R15-P1-1 & R15-P1-2: Write-ahead Top Up ownership BEFORE mutating hardware so a crash
	// between hardware write and rememberLimitLocked still preserves Original + TopUpFrom recovery.
	// Refuse to mutate hardware if WAL persistence fails. Only mark InFlight when the backend routes
	// Top Up through the privileged helper queue (SMC); native PowerUI temporary 100% never uses the
	// helper and must recover even when no helper is installed.
	prevSaved := c.savedLimit
	preSaved := false
	if topUpFrom != 0 && !preserveSaved && c.limitPath != "" {
		wal := savedLimit{
			Version:   savedLimitSchemaV2,
			Backend:   st.Backend,
			Original:  orig,
			Limit:     topUpFrom,
			TopUpFrom: topUpFrom,
			Partial:   c.partialWrite,
			InFlight:  st.Backend != BackendPowerUI,
		}
		if err := c.saveLimitLocked(wal); err != nil {
			return err
		}
		preSaved = true
	}
	if err := c.writeChargeLocked(st, limit, topUpFrom != 0); err != nil {
		if errors.Is(err, ErrPolicyChanged) && st.Backend == BackendPowerUI && st.Temporary && c.topUpFrom == limit {
			// PowerUI may restore the limit between our read and the helper's
			// expected-mode check. Reconcile before releasing the return target.
			actual, readErr := c.readLocked(0)
			if readErr != nil {
				return errors.Join(err, readErr)
			}
			if !actual.Temporary && actual.Limit == limit && actual.Backend == st.Backend {
				return nil
			}
			return err
		}
		// R6-P1-03 / R8-P1-06 / R8-P1-07 / R8-P1-11: Distinguish definitive rejections, policy-changed
		// ownership release, partial dirty writes, and timed-out in-flight helper calls.
		if errors.Is(err, ErrPolicyChanged) && c.applied != 0 {
			c.recordLocked(0, 0)
			if saveErr := c.saveLimitLocked(savedLimit{}); saveErr != nil {
				c.pendingClearSaved = true
				return errors.Join(err, saveErr)
			}
		} else if errors.Is(err, ErrWriteUncertain) {
			uw.inFlight = errors.Is(err, ErrWriteInFlight)
			uw.partialWrite = errors.Is(err, ErrPartialWrite)
			if uw.partialWrite && c.original == 0 {
				c.original = orig
			}
			c.uncertain = &uw
		} else if preSaved {
			if rbErr := c.saveLimitLocked(prevSaved); rbErr != nil {
				return errors.Join(err, rbErr)
			}
		}
		return err
	}
	got, err := c.readRawLocked(0)
	if err == nil && got.Backend == BackendSMCFirmware && topUpFrom != 0 && got.Limit == 100 {
		got.Temporary = true
	}
	if err == nil && (got.Limit != limit || got.Temporary != (topUpFrom != 0)) {
		c.uncertain = nil
		// If the system ignored a second request, we still own the first.
		if got.Limit != st.Limit || got.Temporary != st.Temporary {
			c.recordLocked(0, 0)
			if err := c.saveLimitLocked(savedLimit{}); err != nil {
				c.pendingClearSaved = true
				return err
			}
		} else if preSaved {
			if rbErr := c.saveLimitLocked(prevSaved); rbErr != nil {
				return errors.Join(errors.New(localization.T("系统未确认充电上限，请检查电池设置。")), rbErr)
			}
		}
		return errors.New(localization.T("系统未确认充电上限，请检查电池设置。"))
	}
	if c.original == 0 {
		c.original = orig
	}
	if err != nil {
		// P2-14: Keep both previous and candidate target via c.uncertain. When restoring to
		// c.original, preserve previous c.applied so BeginDisableAndRestore retries safely
		// instead of falsely thinking the session is already restored.
		uw.writeSucceeded = true
		c.uncertain = &uw
		if limit != c.original || topUpFrom != 0 {
			c.applied, c.topUpFrom = limit, topUpFrom
		}
		return err
	}
	c.uncertain = nil
	c.recordLocked(limit, topUpFrom)
	return nil
}

func (c *Controller) activeLimitsLocked(limit int) (bool, int) {
	interval := c.cfg.HelperCheckSeconds
	if !c.registered && limit < 100 {
		interval = c.cfg.MetricsIntervalSeconds
	}
	if c.checkedLimit != limit || time.Since(c.checkedAt) >= time.Duration(interval)*time.Second {
		c.registered, c.optimizedLimit = c.adapter.ReadActiveLimits(limit, c.cfg.MachineInfoTimeoutSeconds)
		c.checkedLimit, c.checkedAt = limit, time.Now()
	}
	return c.registered, c.optimizedLimit
}

func (c *Controller) maximumCapacity() int {
	c.capacityMu.Lock()
	defer c.capacityMu.Unlock()
	if time.Since(c.capacityAt) < time.Duration(c.cfg.HealthIntervalSeconds)*time.Second {
		return c.capacityValue
	}
	val, err := c.adapter.ReadMaximumCapacity(c.cfg.MachineInfoTimeoutSeconds)
	if err != nil {
		c.capacityValue = 0
		log.Printf("battery maximum capacity: %v", err)
	} else {
		c.capacityValue = val
	}
	c.capacityAt = time.Now()
	return c.capacityValue
}
