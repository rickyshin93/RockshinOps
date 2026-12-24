package main

/*
#include "native/charge-helper/Result.h"
int roc_read_battery_mode(int timeout);
int roc_send_charge_operation(int op, int target, int expected);
*/
import "C"

import (
	"errors"

	"rockshinops/internal/localization"
)

// Return the required helper action separately so the panel can ask for
// approval without registering a service or changing the charge limit.
func (s *System) SetBatteryLowPower(enable bool) (string, error) {
	s.charge.mu.Lock()
	defer s.charge.mu.Unlock()
	b := s.monitor.Current().Battery
	if s.charge.closed || !b.Present || b.ExternalPower || b.Error != "" {
		return "", errors.New(localization.T("请在使用电池供电时切换低电量模式。"))
	}
	switch status := chargeHelperStatus(0); status {
	case "off", "approval", "offline":
		return status, nil
	case "enabled":
	default:
		return "", errors.New(localization.T("此版本未包含限充助手。"))
	}
	current := int(C.roc_read_battery_mode(C.int(s.config.MachineInfoTimeoutSeconds)))
	if current == C.ROCModeUnsupported {
		return "", errors.New(localization.T("此设备不支持低电量模式。"))
	}
	return "", s.charge.power.change(enable, current, func(target, expected int) error {
		switch C.roc_send_charge_operation(C.ROCOpBatteryMode, C.int(target), C.int(expected)) {
		case C.ROCSaved:
			return nil
		case C.ROCOffline:
			return helperWriteError(C.ROCOffline)
		case C.ROCChanged:
			return errors.New(localization.T("供电方式或能耗模式已变化，请核对后重试。"))
		case C.ROCUnsupported:
			return errors.New(localization.T("此设备不支持低电量模式。"))
		default:
			return errors.New(localization.T("未能确认低电量模式，请检查电池设置。"))
		}
	})
}
