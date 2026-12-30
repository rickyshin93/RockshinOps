//go:build darwin

package battery

/*
#cgo LDFLAGS: -framework IOKit -framework ServiceManagement -framework Security -framework AppKit
#include <notify.h>
#include <stdlib.h>
#include <stdbool.h>
#include "../../native/charge-helper/Result.h"
uint32_t roc_watch_power_source(int *token);
uint32_t roc_reload_charge_policy(void);
char *roc_read_charge(int *limit, int *mode, int *levels);
char *roc_write_charge(int limit, int temporary, int expectedLimit, int expectedMode, bool *changed, bool *uncertain);
int roc_custom_charge_supported(void);
int roc_limit_registered(const char *body, int limit, int *optimized);
int roc_smc_probe(int *limit, int *inhibited, int *external);
const char *roc_charge_helper_status(int interval);
char *roc_configure_charge_helper(bool enable, bool repair);
int roc_probe_charge_helper(int timeout);
int roc_send_charge_limit(int target, int expected, int mode, int *uncertainKind);
int roc_send_charge_operation(int op, int target, int expected, int *uncertainKind);
int roc_read_battery_mode(int timeout);
char *roc_app_energy(int seconds, int groups, double minimum);
*/
import "C"

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"rockshinops/internal/localization"
	"rockshinops/internal/trayimage"
)

//go:embed limit.jxa
var chargeScript string

// One pending signal is enough. The sampler reads the current source from IOKit.
var powerSourceChanges = make(chan struct{}, 1)

//export rockshin_power_source_changed
func rockshin_power_source_changed() {
	NotifyPowerSourceChanged()
}

// NotifyPowerSourceChanged triggers an immediate power-source refresh signal.
func NotifyPowerSourceChanged() {
	select {
	case powerSourceChanges <- struct{}{}:
	default:
	}
}

// WatchPowerSource subscribes to macOS IOKit power-source change notifications.
func WatchPowerSource() (<-chan struct{}, func()) {
	var token C.int
	if status := C.roc_watch_power_source(&token); status != C.NOTIFY_STATUS_OK {
		log.Printf("watch power source failed (status %d), using periodic samples", status)
		return nil, func() {}
	}
	return powerSourceChanges, func() { C.notify_cancel(token) }
}

type darwinAdapter struct {
	customMin       int
	conflictRunning func(string) bool
}

// NewNativeAdapter constructs the macOS OS Power adapter behind the battery.Adapter seam.
func NewNativeAdapter(cfg Config, conflictRunning func(string) bool) Adapter {
	if conflictRunning == nil {
		conflictRunning = func(string) bool { return false }
	}
	return &darwinAdapter{customMin: cfg.CustomMin, conflictRunning: conflictRunning}
}

func (a *darwinAdapter) Supported() bool { return true }

func chargeError(raw *C.char) error {
	if raw == nil {
		return nil
	}
	defer C.free(unsafe.Pointer(raw))
	return fmt.Errorf(localization.T("系统充电服务返回错误（%s）"), C.GoString(raw))
}

func (a *darwinAdapter) ReadCharge() (Care, error) {
	var limit, mode C.int
	var levels [21]C.int
	if err := chargeError(C.roc_read_charge(&limit, &mode, &levels[0])); err != nil {
		return Care{}, err
	}
	st := Care{Limit: int(limit), Temporary: mode == 3}
	for i, allowed := range levels {
		if allowed != 0 {
			st.Levels = append(st.Levels, i+80)
		}
	}
	if len(st.Levels) == 0 {
		var smcLimit, smcInhibited, external C.int
		switch C.roc_smc_probe(&smcLimit, &smcInhibited, &external) {
		case 1:
			return Care{
				Backend:   BackendSMCFirmware,
				Limit:     int(smcLimit),
				Levels:    []int{80, 85, 90, 95, 100},
				CustomMin: a.customMin,
				Conflict:  a.conflictRunning("com.apphousekitchen.aldente-pro"),
			}, nil
		case 2, 3:
			return Care{
				Backend:         BackendSMCInhibit,
				Limit:           100,
				Levels:          []int{80, 85, 90, 95, 100},
				CustomMin:       a.customMin,
				Conflict:        a.conflictRunning("com.apphousekitchen.aldente-pro"),
				Inhibited:       smcInhibited != 0,
				ExternalInhibit: external != 0,
			}, nil
		default:
			return Care{}, errors.New(localization.T("此 Mac 的系统充电上限不可用。"))
		}
	}
	st.Backend = BackendPowerUI
	if C.roc_custom_charge_supported() != 0 {
		st.CustomMin = a.customMin
	}
	if !st.Supports(st.Limit) || !(mode == 0 && limit == 100 || mode == 1 && limit < 100 || mode == 3 && limit == 100) {
		return Care{}, errors.New(localization.T("无法确认当前充电策略，请检查电池设置。"))
	}
	st.Conflict = a.conflictRunning("com.apphousekitchen.aldente-pro")
	return st, nil
}

func (a *darwinAdapter) WriteCharge(before Care, limit int, temporary bool) error {
	if before.Backend == BackendSMCFirmware {
		return writeSMCFirmwareCharge(before, limit)
	}
	if before.Custom(limit) {
		return writeCustomCharge(before, limit)
	}
	var topUp C.int
	if temporary {
		topUp = 1
	}
	expectedMode := C.int(-1)
	if before.Limit > 0 {
		if before.Temporary {
			expectedMode = 3
		} else if before.Limit == 100 {
			expectedMode = 0
		} else {
			expectedMode = 1
		}
	}
	var changed, uncertain C.bool
	err := chargeError(C.roc_write_charge(C.int(limit), topUp, C.int(before.Limit), expectedMode, &changed, &uncertain))
	if err != nil {
		if bool(changed) {
			return fmt.Errorf("%s: %w", localization.T("系统充电策略已变化，请核对后重试。"), ErrPolicyChanged)
		}
		if bool(uncertain) {
			return fmt.Errorf("%w: %w", err, ErrWriteUncertain)
		}
	}
	return err
}

func (a *darwinAdapter) WriteInhibit(before Care, inhibit bool) error {
	var target, expected C.int
	if inhibit {
		target = 1
	}
	if before.Inhibited {
		expected = 1
	}
	switch before.Helper {
	case "enabled":
		var uncertainKind C.int
		code := C.roc_send_charge_operation(C.ROCOpSMCInhibit, target, expected, &uncertainKind)
		return helperWriteError(int(code), int(uncertainKind))
	case "manual":
		return errors.New(localization.T("此版本未包含已签名的限充助手，无法写入硬件充电上限。"))
	default:
		return errors.New(localization.T("请先在充电管理中启用限充助手。"))
	}
}

func (a *darwinAdapter) HelperRegistration(intervalSeconds int) string {
	return C.GoString(C.roc_charge_helper_status(C.int(intervalSeconds)))
}

func (a *darwinAdapter) ProbeHelper(timeoutSeconds int) bool {
	return C.roc_probe_charge_helper(C.int(timeoutSeconds)) == C.ROCReady
}

func (a *darwinAdapter) ConfigureHelper(enable, repair bool) error {
	return chargeError(C.roc_configure_charge_helper(C.bool(enable), C.bool(repair)))
}

func (a *darwinAdapter) ReadBatteryMode(timeoutSeconds int) int {
	return int(C.roc_read_battery_mode(C.int(timeoutSeconds)))
}

func (a *darwinAdapter) WriteBatteryMode(target, expected int) WriteResult {
	switch C.roc_send_charge_operation(C.ROCOpBatteryMode, C.int(target), C.int(expected), nil) {
	case C.ROCSaved:
		return WriteSaved
	case C.ROCOffline:
		return WriteOffline
	case C.ROCConflict:
		return WriteConflict
	case C.ROCChanged:
		return WriteChanged
	case C.ROCUnsupported:
		return WriteUnsupported
	default:
		return WriteFailed
	}
}

func (a *darwinAdapter) ReloadChargePolicy() error {
	if status := C.roc_reload_charge_policy(); status != C.NOTIFY_STATUS_OK {
		return fmt.Errorf("notify_post: %d", status)
	}
	return nil
}

func (a *darwinAdapter) ReadActiveLimits(limit, timeoutSeconds int) (bool, int) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutSeconds)*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/pmset", "-g", "battlimit").Output()
	if err != nil {
		return false, 0
	}
	return ParseChargeLimits(string(out), limit)
}

// ParseChargeLimits parses `pmset -g battlimit` OpenStep plist output.
func ParseChargeLimits(output string, limit int) (registered bool, optimized int) {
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

func (a *darwinAdapter) ReadMaximumCapacity(timeoutSeconds int) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutSeconds)*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/system_profiler", "-json", "SPPowerDataType").Output()
	if err != nil {
		return 0, err
	}
	return ParseSystemCapacity(out)
}

func (a *darwinAdapter) ReadAppEnergy(cfg AppEnergyConfig) ([]EnergyApp, error) {
	raw := C.roc_app_energy(C.int(cfg.WindowSeconds), C.int(cfg.MaxGroups), C.double(cfg.Thresholds[0]))
	if raw == nil {
		return nil, errors.New("systemstats_get_top_coalitions unavailable or invalid report")
	}
	defer C.free(unsafe.Pointer(raw))
	var apps []EnergyApp
	err := json.Unmarshal([]byte(C.GoString(raw)), &apps)
	return apps, err
}

func (a *darwinAdapter) LowPowerActive() bool {
	return trayimage.LowPowerMode()
}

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

func writeCustomCharge(st Care, limit int) error {
	mode := 1
	if st.Temporary {
		mode = 3
	} else if st.Limit == 100 {
		mode = 0
	}
	switch st.Helper {
	case "enabled":
		var uncertainKind C.int
		code := C.roc_send_charge_limit(C.int(limit), C.int(st.Limit), C.int(mode), &uncertainKind)
		return helperWriteError(int(code), int(uncertainKind))
	case "manual":
		// Development builds and explicit one-shot authorizations use the same script.
	default:
		return errors.New(localization.T("请先在充电管理中启用限充助手。"))
	}
	cmd := exec.Command("/usr/bin/osascript", "-e", chargeAuthorization(),
		strconv.Itoa(limit), strconv.Itoa(st.Limit), strconv.Itoa(mode))
	var out bytes.Buffer
	cmd.Stdout = &out
	// R8-P1-04: Separate Start() vs Wait() so ANY fork/exec launch failure (*exec.Error, *os.PathError,
	// EACCES, EAGAIN, etc.) is guaranteed zero-write and never wrapped as ErrWriteUncertain.
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%s (%w)", localization.T("系统未确认充电上限，请检查电池设置。"), err)
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("%s (%w): %w", localization.T("系统未确认充电上限，请检查电池设置。"), err, ErrWriteUncertain)
	}
	switch strings.TrimSpace(out.String()) {
	case "ok":
		return nil
	case "cancel":
		return errors.New(localization.T("已取消授权，充电上限未更改。"))
	case "conflict":
		return errors.New(localization.T("请先退出 AlDente，避免同时控制充电。"))
	case "changed":
		return fmt.Errorf("%s: %w", localization.T("系统充电策略已变化，请核对后重试。"), ErrPolicyChanged)
	case "unsupported":
		return errors.New(localization.T("系统不支持这个充电上限。"))
	default:
		return fmt.Errorf("%s: %w", localization.T("系统未确认充电上限，请检查电池设置。"), ErrWriteUncertain)
	}
}

func writeSMCFirmwareCharge(st Care, limit int) error {
	switch st.Helper {
	case "enabled":
		var uncertainKind C.int
		code := C.roc_send_charge_operation(C.ROCOpSMCFirmware, C.int(limit), C.int(st.Limit), &uncertainKind)
		return helperWriteError(int(code), int(uncertainKind))
	case "manual":
		return errors.New(localization.T("此版本未包含已签名的限充助手，无法写入硬件充电上限。"))
	default:
		return errors.New(localization.T("请先在充电管理中启用限充助手。"))
	}
}

func helperWriteError(code int, uncertainKind int) error {
	switch C.int(code) {
	case C.ROCSaved:
		return nil
	case C.ROCOffline:
		if uncertainKind == 2 {
			return fmt.Errorf("%s: %w: %w: %w", localization.T("限充助手无法连接，请修复助手后重试。"), ErrHelperOffline, ErrWriteInFlight, ErrWriteUncertain)
		}
		if uncertainKind == 1 {
			return fmt.Errorf("%s: %w: %w", localization.T("限充助手无法连接，请修复助手后重试。"), ErrHelperOffline, ErrWriteUncertain)
		}
		return fmt.Errorf("%s: %w", localization.T("限充助手无法连接，请修复助手后重试。"), ErrHelperOffline)
	case C.ROCInvalid, C.ROCPreconditionFailed:
		return errors.New(localization.T("系统未确认充电上限，请检查电池设置。"))
	case C.ROCConflict:
		return errors.New(localization.T("请先退出 AlDente，避免同时控制充电。"))
	case C.ROCChanged:
		return fmt.Errorf("%s: %w", localization.T("系统充电策略已变化，请核对后重试。"), ErrPolicyChanged)
	case C.ROCUnsupported:
		return errors.New(localization.T("系统不支持这个充电上限。"))
	case C.ROCPartialWrite:
		return fmt.Errorf("%s: %w: %w", localization.T("充电上限写入中途失败，请点击「恢复原值」或重新设置。"), ErrPartialWrite, ErrWriteUncertain)
	default:
		return fmt.Errorf("%s: %w", localization.T("系统未确认充电上限，请检查电池设置。"), ErrWriteUncertain)
	}
}
