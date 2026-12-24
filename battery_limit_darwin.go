package main

/*
#cgo LDFLAGS: -framework ServiceManagement -framework Security
#include <stdlib.h>
#include <stdbool.h>
#include "native/charge-helper/Result.h"
const char *roc_charge_helper_status(int interval);
char *roc_configure_charge_helper(bool enable, bool repair);
int roc_probe_charge_helper(int timeout);
int roc_send_charge_limit(int target, int expected, int mode);
int roc_send_charge_operation(int op, int target, int expected);
*/
import "C"

import (
	_ "embed"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"rockshinops/internal/localization"
)

//go:embed battery_limit.jxa
var chargeScript string

func chargeAuthorization() string {
	return `on run argv
	set cmd to "/usr/bin/osascript -l JavaScript -e " & quoted form of ` + strconv.Quote(chargeScript) + `
	repeat with arg in argv
		set cmd to cmd & " " & quoted form of (arg as text)
	end repeat
	try
		return do shell script cmd with administrator privileges
	on error reason number code
		if code is -128 then return "cancel"
		error reason number code
	end try
end run`
}

// Serialized by chargeController.mu. A service can remain approved even when
// launchd can no longer resolve the registered bundle.
type chargeHelperLink struct {
	registration func(interval int) string
	probe        func(timeout int) bool
	configure    func(enable, repair bool) error
	service      string
	health       string
}

var macChargeHelper = chargeHelperLink{
	registration: func(interval int) string {
		return C.GoString(C.roc_charge_helper_status(C.int(interval)))
	},
	probe: func(timeout int) bool {
		return C.roc_probe_charge_helper(C.int(timeout)) == C.ROCReady
	},
	configure: func(enable, repair bool) error {
		return chargeError(C.roc_configure_charge_helper(C.bool(enable), C.bool(repair)))
	},
}

func (h *chargeHelperLink) status(interval, probeSeconds int) string {
	service := h.registration(interval)
	if h.service != service {
		h.service, h.health = service, ""
	}
	if service != "enabled" && service != "legacy" {
		return service
	}
	// Only the first interactive read starts the helper. Polling and native
	// samples must let the on-demand service exit after its idle interval.
	if h.health == "" && probeSeconds > 0 {
		if h.probe(probeSeconds) {
			h.health = "enabled"
		} else {
			h.offline()
		}
	}
	if h.health == "offline" {
		return "offline"
	}
	return "enabled"
}

func (h *chargeHelperLink) offline() {
	h.health = "offline"
}

func (h *chargeHelperLink) set(enable bool, timeout int) error {
	repair := enable && h.status(0, 0) == "offline"
	if repair {
		service := h.service
		if h.probe(timeout) {
			h.health = "enabled"
			return nil
		}
		if h.status(0, 0) != "offline" || h.service != service {
			return errors.New(localization.T("系统充电策略已变化，请核对后重试。"))
		}
	}
	if err := h.configure(enable, repair); err != nil {
		return err
	}
	h.health = ""
	if enable {
		switch h.status(0, timeout) {
		case "enabled", "approval":
		default:
			return errors.New(localization.T("限充助手无法连接，请修复助手后重试。"))
		}
	}
	return nil
}

func chargeHelperStatus(interval int) string {
	return macChargeHelper.status(interval, 0)
}

func (s *System) ConfigureChargeHelper(enable bool) error {
	if err := s.configureChargeHelper(enable); err != nil {
		return err
	}
	notifyChargePolicyChanged()
	return nil
}

func (s *System) configureChargeHelper(enable bool) error {
	s.charge.mu.Lock()
	defer s.charge.mu.Unlock()
	if enable && !s.charge.enabled {
		b := s.monitor.Current().Battery
		if !b.Present || b.ExternalPower || b.Error != "" {
			return errors.New(localization.T("充电管理已关闭。"))
		}
	}
	if s.charge.closed || chargeHelperStatus(s.config.PowerAssertionIntervalSeconds) == "manual" {
		return errors.New(localization.T("此版本未包含限充助手。"))
	}
	err := macChargeHelper.set(enable, s.config.MachineInfoTimeoutSeconds)
	if enable {
		return chargeHelperSetupError(err)
	}
	return err
}

func chargeHelperSetupError(err error) error {
	if err != nil && strings.Contains(err.Error(), "SMAppServiceErrorDomain Code=1") {
		return fmt.Errorf("%s (%w)", localization.T("系统拒绝启用限充助手。请检查登录项中的 RockshinOps 授权；旧版签名登记也可能导致冲突。"), err)
	}
	return err
}

func writeCustomCharge(st BatteryCare, limit int) error {
	mode := 1
	if st.Temporary {
		mode = 3
	} else if st.Limit == 100 {
		mode = 0
	}
	switch st.Helper {
	case "enabled":
		return helperWriteError(C.roc_send_charge_limit(C.int(limit), C.int(st.Limit), C.int(mode)))
	case "manual":
		// Development builds and explicit one-shot authorizations use the same script.
	default:
		return errors.New(localization.T("请先在充电管理中启用限充助手。"))
	}
	out, err := exec.Command("/usr/bin/osascript", "-e", chargeAuthorization(),
		strconv.Itoa(limit), strconv.Itoa(st.Limit), strconv.Itoa(mode)).Output()
	if err != nil {
		return fmt.Errorf("%s (%w)", localization.T("系统未确认充电上限，请检查电池设置。"), err)
	}
	switch strings.TrimSpace(string(out)) {
	case "ok":
		return nil
	case "cancel":
		return errors.New(localization.T("已取消授权，充电上限未更改。"))
	case "conflict":
		return errors.New(localization.T("请先退出 AlDente，避免同时控制充电。"))
	case "changed":
		return errors.New(localization.T("系统充电策略已变化，请核对后重试。"))
	case "unsupported":
		return errors.New(localization.T("系统不支持这个充电上限。"))
	default:
		return errors.New(localization.T("系统未确认充电上限，请检查电池设置。"))
	}
}

func writeSMCFirmwareCharge(st BatteryCare, limit int) error {
	switch st.Helper {
	case "enabled":
		return helperWriteError(C.roc_send_charge_operation(C.ROCOpSMCFirmware, C.int(limit), C.int(st.Limit)))
	case "manual":
		return errors.New(localization.T("此版本未包含已签名的限充助手，无法写入硬件充电上限。"))
	default:
		return errors.New(localization.T("请先在充电管理中启用限充助手。"))
	}
}

func writeSMCInhibitCharge(st BatteryCare, inhibit bool) error {
	var target, expected C.int
	if inhibit {
		target = 1
	}
	if st.inhibited {
		expected = 1
	}
	switch st.Helper {
	case "enabled":
		return helperWriteError(C.roc_send_charge_operation(C.ROCOpSMCInhibit, target, expected))
	case "manual":
		return errors.New(localization.T("此版本未包含已签名的限充助手，无法写入硬件充电上限。"))
	default:
		return errors.New(localization.T("请先在充电管理中启用限充助手。"))
	}
}

func helperWriteError(code C.int) error {
	switch code {
	case C.ROCSaved:
		return nil
	case C.ROCOffline:
		macChargeHelper.offline()
		return errors.New(localization.T("限充助手无法连接，请修复助手后重试。"))
	case C.ROCConflict:
		return errors.New(localization.T("请先退出 AlDente，避免同时控制充电。"))
	case C.ROCChanged:
		return errors.New(localization.T("系统充电策略已变化，请核对后重试。"))
	case C.ROCUnsupported:
		return errors.New(localization.T("系统不支持这个充电上限。"))
	default:
		return errors.New(localization.T("系统未确认充电上限，请检查电池设置。"))
	}
}
