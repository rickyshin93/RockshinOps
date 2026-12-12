package main

/*
#cgo LDFLAGS: -framework CoreFoundation -framework IOKit
#include <stdlib.h>
#include <stdbool.h>
#include <time.h>
#include <CoreFoundation/CFNumber.h>
#include <IOKit/IOKitLib.h>
#include <IOKit/pwr_mgt/IOPM.h>
#include <IOKit/pwr_mgt/IOPMLib.h>

static bool mac_has_lid(void) {
	io_service_t root = IOServiceGetMatchingService(kIOMainPortDefault, IOServiceMatching("IOPMrootDomain"));
	if (!root) return false;
	CFTypeRef state = IORegistryEntryCreateCFProperty(root, CFSTR(kAppleClamshellStateKey), NULL, 0);
	IOObjectRelease(root);
	if (!state) return false;
	CFRelease(state);
	return true;
}

static IOReturn take_idle_sleep_assertion(double seconds, bool display, IOPMAssertionID *id) {
	CFStringRef type = display ? kIOPMAssertPreventUserIdleDisplaySleep : kIOPMAssertPreventUserIdleSystemSleep;
	return IOPMAssertionCreateWithDescription(type,
		CFSTR("RockshinOps: Keep Awake"), NULL, NULL, NULL, seconds,
		kIOPMAssertionTimeoutActionTurnOff, id);
}

static bool awake_assertion_active(IOPMAssertionID id) {
	CFDictionaryRef properties = IOPMAssertionCopyProperties(id);
	if (!properties) return false;
	CFNumberRef level = CFDictionaryGetValue(properties, kIOPMAssertionLevelKey);
	int value = 0;
	if (level) CFNumberGetValue(level, kCFNumberIntType, &value);
	CFRelease(properties);
	return value == kIOPMAssertionLevelOn;
}

bool rockshin_awake_app_running(const char *bundle);
char *rockshin_awake_dialog(const char *input);
*/
import "C"

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"unsafe"

	"rockshinops/internal/localization"
)

func macHasLid() bool { return bool(C.mac_has_lid()) }

// Use a clock that counts sleep and is independent of civil-time adjustments.
func awakeClock() time.Duration {
	return time.Duration(C.clock_gettime_nsec_np(C.CLOCK_MONOTONIC_RAW))
}

func takeIdleSleepAssertion(duration time.Duration, display bool) (uint32, error) {
	var id C.IOPMAssertionID
	status := C.take_idle_sleep_assertion(C.double(duration.Seconds()), C.bool(display), &id)
	if status != C.kIOReturnSuccess {
		return 0, fmt.Errorf("IOPMAssertionCreateWithDescription: 0x%08x", uint32(status))
	}
	return uint32(id), nil
}

func releaseIdleSleepAssertion(id uint32) error {
	if status := C.IOPMAssertionRelease(C.IOPMAssertionID(id)); status != C.kIOReturnSuccess {
		// macOS returns BadArgument for a lost ID. Confirm it is gone before
		// treating release as complete, including when repairing after wake.
		if (status == C.kIOReturnBadArgument || status == C.kIOReturnNotFound) && !awakeAssertionActive(id) {
			return nil
		}
		return fmt.Errorf("IOPMAssertionRelease: 0x%08x", uint32(status))
	}
	return nil
}

func awakeAssertionActive(id uint32) bool {
	return bool(C.awake_assertion_active(C.IOPMAssertionID(id)))
}

func awakeAppRunning(bundleID string) bool {
	id := C.CString(bundleID)
	defer C.free(unsafe.Pointer(id))
	return bool(C.rockshin_awake_app_running(id))
}

func awakeDialog(input map[string]any, output any) (bool, error) {
	data, err := json.Marshal(input)
	if err != nil {
		return false, err
	}
	request := C.CString(string(data))
	defer C.free(unsafe.Pointer(request))
	reply := C.rockshin_awake_dialog(request)
	if reply == nil {
		return false, nil
	}
	defer C.free(unsafe.Pointer(reply))
	return true, json.Unmarshal([]byte(C.GoString(reply)), output)
}

func editAwakeRules(r awakeRules, hasBattery bool) (awakeRules, bool, error) {
	t := localization.T
	var result awakeRules
	ok, err := awakeDialog(map[string]any{
		"rules": r, "title": t("自动唤醒"), "accept": t("保存"), "cancel": t("取消"),
		"help":  t("满足条件时保持 Mac 唤醒，条件不再满足时自动结束。取消所有触发条件即可关闭。"),
		"all":   t("要求同时满足所有勾选条件"),
		"daily": t("每天"), "from": t("开始时间"), "to": t("结束时间"),
		"power": t("接通电源时"), "hasBattery": hasBattery, "noBattery": t("接通电源时（电池信息不可用）"),
		"app": t("应用运行时"), "choose": t("选择运行中的应用"),
		"display": t("自动唤醒时保持屏幕亮起"),
		"note":    t("仍可锁屏，合盖可能使 Mac 休眠。自动规则不会唤醒已睡眠的 Mac。"),
	}, &result)
	return result, ok, err
}

func pickAwakeDuration(minutes int) (time.Duration, error) {
	t := localization.T
	var result struct {
		Minutes int   `json:"minutes"`
		Until   int64 `json:"until"`
	}
	ok, err := awakeDialog(map[string]any{
		"minutes": minutes, "title": t("保持唤醒"), "accept": t("开始"), "cancel": t("取消"),
		"duration": t("持续时间"), "unit": t("分钟"), "until": t("结束时间"),
		"help": t("输入 1 到 1440 分钟，或选择结束日期和时间。"),
	}, &result)
	if err != nil || !ok {
		return 0, err
	}
	if result.Until != 0 {
		d := time.Until(time.Unix(result.Until, 0))
		if d <= 0 {
			return 0, errors.New(t("请选择未来的结束时间"))
		}
		return d, nil
	}
	if result.Minutes < 1 || result.Minutes > 1440 {
		return 0, errors.New(t("请输入 1 到 1440 之间的整数"))
	}
	return time.Duration(result.Minutes) * time.Minute, nil
}
