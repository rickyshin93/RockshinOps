//go:build !darwin

package main

import (
	"errors"

	"rockshinops/internal/localization"
	"rockshinops/internal/metrics"
)

func watchPowerSource() (<-chan struct{}, func()) { return nil, func() {} }

func (nativeChargeDevice) read() (BatteryCare, error) {
	return BatteryCare{}, errors.New(localization.T("当前系统不支持充电控制。"))
}
func (nativeChargeDevice) write(BatteryCare, int, bool) error {
	return errors.New(localization.T("当前系统不支持充电控制。"))
}
func (nativeChargeDevice) writeInhibit(BatteryCare, bool) error {
	return errors.New(localization.T("当前系统不支持充电控制。"))
}

func (s *System) ConfigureChargeHelper(enable bool) error {
	return errors.New(localization.T("当前系统不支持充电控制。"))
}

func (s *System) SetBatteryLowPower(enable bool) (string, error) {
	return "", errors.New(localization.T("此设备不支持低电量模式。"))
}

type capacityCache struct{}

func (s *System) BatteryCare() BatteryCare                 { return BatteryCare{} }
func (s *System) chargePolicy(metrics.Battery) BatteryCare { return BatteryCare{} }
