//go:build !darwin

package battery

import (
	"errors"

	"rockshinops/internal/localization"
)

type unsupportedAdapter struct{}

// NewNativeAdapter returns the platform OS power adapter.
func NewNativeAdapter(_ Config, _ func(string) bool) Adapter {
	return unsupportedAdapter{}
}

// WatchPowerSource returns nil on platforms without IOKit power-source notifications.
func WatchPowerSource() (<-chan struct{}, func()) { return nil, func() {} }

func (unsupportedAdapter) Supported() bool { return false }
func (unsupportedAdapter) ReadCharge() (Care, error) {
	return Care{}, errors.New(localization.T("当前系统不支持充电控制。"))
}
func (unsupportedAdapter) WriteCharge(Care, int, bool) error {
	return errors.New(localization.T("当前系统不支持充电控制。"))
}
func (unsupportedAdapter) WriteInhibit(Care, bool) error {
	return errors.New(localization.T("当前系统不支持充电控制。"))
}
func (unsupportedAdapter) HelperRegistration(int) string        { return "" }
func (unsupportedAdapter) ProbeHelper(int) bool                 { return false }
func (unsupportedAdapter) ConfigureHelper(bool, bool) error     { return errors.New(localization.T("当前系统不支持充电控制。")) }
func (unsupportedAdapter) ReadBatteryMode(int) int              { return ModeUnsupported }
func (unsupportedAdapter) WriteBatteryMode(int, int) WriteResult { return WriteUnsupported }
func (unsupportedAdapter) ReadActiveLimits(int, int) (bool, int) { return false, 0 }
func (unsupportedAdapter) ReloadChargePolicy() error              { return errors.New("unsupported") }
func (unsupportedAdapter) ReadMaximumCapacity(int) (int, error)  { return 0, errors.New("unsupported") }
func (unsupportedAdapter) ReadAppEnergy(AppEnergyConfig) ([]EnergyApp, error) {
	return nil, errors.New("unsupported")
}
func (unsupportedAdapter) LowPowerActive() bool { return false }
