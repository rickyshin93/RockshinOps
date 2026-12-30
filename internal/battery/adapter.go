package battery

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
)

const (
	BackendPowerUI     = "powerui"
	BackendSMCFirmware = "smc-firmware"
	BackendSMCInhibit  = "smc-inhibit"

	ModeUnsupported = -1
	ModeAutomatic   = 0
	ModeLow         = 1
	ModeHigh        = 2

	smcInhibitHysteresis = 2
)

// ErrHelperOffline reports that an XPC write could not reach the registered charge helper.
var ErrHelperOffline = errors.New("charge helper offline")

// ErrWriteUncertain marks a write failure whose hardware effect could not be confirmed
// (e.g. transport interruption/timeout after dispatch or unknown post-write failure), so
// Controller must reconcile actual hardware on the next read. Errors that do NOT wrap
// ErrWriteUncertain are definitive rejections that never touched hardware.
var ErrWriteUncertain = errors.New("charge write outcome uncertain")

// ErrPolicyChanged reports that the underlying system charge policy or SMC state no longer
// matched the expected baseline when a write was attempted, indicating an external controller
// or user changed hardware first.
var ErrPolicyChanged = errors.New("system charge policy changed")

// ErrPartialWrite marks a multi-stage hardware write whose rollback also failed, leaving
// hardware in an intermediate state where Controller must retain original restore responsibility
// instead of wiping the session.
var ErrPartialWrite = errors.New("charge write left hardware in partial state")

// ErrWriteInFlight marks an XPC write that timed out on the client while the helper daemon's
// serial queue may still be executing the request; Controller must not clear pending reconciliation
// on a pre-write reading until a helper serial barrier (ProbeHelper) confirms completion.
var ErrWriteInFlight = errors.New("charge write timed out while still in flight")

// WriteResult classifies low-level helper responses for battery power mode changes.
type WriteResult int

const (
	WriteFailed WriteResult = iota
	WriteSaved
	WriteOffline
	WriteConflict
	WriteChanged
	WriteUnsupported
)

// Config holds timing and threshold configuration for the battery controller.
type Config struct {
	CustomMin                 int
	ConfirmationSeconds       int
	HelperCheckSeconds        int
	MetricsIntervalSeconds    int
	MachineInfoTimeoutSeconds int
	HealthIntervalSeconds     int
	AppEnergy                 AppEnergyConfig
}

// Handoff preserves an active charge session across an in-place application update.
type Handoff struct {
	Version       string `json:"version"`
	Token         string `json:"token,omitempty"`
	Backend       string `json:"backend,omitempty"`
	Original      int    `json:"original"`
	Applied       int    `json:"applied"`
	TopUpFrom     int    `json:"topUpFrom,omitempty"`
	Partial       bool   `json:"partial,omitempty"`
	InhibitKnown  bool   `json:"inhibitKnown,omitempty"`
	LastInhibited bool   `json:"lastInhibited,omitempty"`
}

// Care is the user-facing battery care and charging policy snapshot.
type Care struct {
	ManagementEnabled bool             `json:"managementEnabled"`
	Energy            *AppEnergyReport `json:"energy"`
	MaximumCapacity   int              `json:"maximumCapacity"`
	Backend           string           `json:"backend,omitempty"`
	Limit             int              `json:"limit"`
	Levels            []int            `json:"levels"`
	CustomMin         int              `json:"customMin"`
	Helper            string           `json:"helper"`
	HelperRecovery    bool             `json:"helperRecovery,omitempty"`
	Pending           bool             `json:"pending"`
	LimitRegistered   bool             `json:"limitRegistered,omitempty"`
	OptimizedLimit    int              `json:"optimizedLimit,omitempty"`
	Original          int              `json:"original"`
	TopUpFrom         int              `json:"topUpFrom"`
	Temporary         bool             `json:"temporary"`
	Conflict          bool             `json:"conflict"`
	Error             string           `json:"error"`
	Inhibited         bool             `json:"-"`
	ExternalInhibit   bool             `json:"-"`
}

// Custom reports whether limit is a supported non-preset custom limit.
func (st Care) Custom(limit int) bool {
	return st.CustomMin > 0 && limit >= st.CustomMin && limit < 100 && !slices.Contains(st.Levels, limit)
}

// Supports reports whether limit can be written on this hardware/backend.
func (st Care) Supports(limit int) bool {
	return slices.Contains(st.Levels, limit) || st.Custom(limit)
}

// IsSMC reports whether the active backend talks to AppleSMC directly.
func (st Care) IsSMC() bool {
	return st.Backend == BackendSMCFirmware || st.Backend == BackendSMCInhibit
}

// NeedsHelper reports whether applying limit requires the privileged charge helper.
func (st Care) NeedsHelper(limit int) bool {
	return st.IsSMC() || st.Custom(limit)
}

// Adapter is the single OS power/charging seam behind Controller.
type Adapter interface {
	Supported() bool
	ReadCharge() (Care, error)
	WriteCharge(before Care, limit int, temporary bool) error
	WriteInhibit(before Care, inhibit bool) error
	HelperRegistration(intervalSeconds int) string
	ProbeHelper(timeoutSeconds int) bool
	ConfigureHelper(enable, repair bool) error
	ReadBatteryMode(timeoutSeconds int) int
	WriteBatteryMode(target, expected int) WriteResult
	ReadActiveLimits(limit, timeoutSeconds int) (registered bool, optimized int)
	ReloadChargePolicy() error
	ReadMaximumCapacity(timeoutSeconds int) (int, error)
	ReadAppEnergy(cfg AppEnergyConfig) ([]EnergyApp, error)
	LowPowerActive() bool
}

// ParseSystemCapacity extracts macOS maximum capacity percentage from system_profiler JSON.
func ParseSystemCapacity(data []byte) (int, error) {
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
