//go:build darwin

package battery

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestChargeHelperRegistrationErrorKeepsCause(t *testing.T) {
	denied := errors.New("Error Domain=SMAppServiceErrorDomain Code=1 operation not permitted")
	got := formatHelperSetupError(denied)
	if got == denied || !errors.Is(got, denied) || !strings.Contains(got.Error(), "RockshinOps") {
		t.Fatalf("registration denial must explain the possible conflict and preserve its cause: %v", got)
	}
	other := errors.New("unrelated failure")
	if formatHelperSetupError(other) != other || formatHelperSetupError(nil) != nil {
		t.Fatal("other errors must be preserved")
	}
}

func TestChargeAuthorizationCompiles(t *testing.T) {
	if out, err := exec.Command("/usr/bin/osacompile", "-o", filepath.Join(t.TempDir(), "charge.scpt"), "-e", chargeAuthorization()).CombinedOutput(); err != nil {
		t.Fatalf("compile charge request: %v %s", err, out)
	}
}

func TestChargeRegistration(t *testing.T) {
	const prefix = "Battery level limits:\n"
	const manual = `{ Terminated = 0; chargeSocLimitReason = manualChargeLimit; chargeSocLimitSoc = 75; }`
	const other = `{ Terminated = 0; chargeSocLimitReason = optimizedBatteryCharging; chargeSocLimitSoc = 80; }`
	const ended = `{ Terminated = 1; chargeSocLimitReason = manualChargeLimit; chargeSocLimitSoc = 75; }`
	const stale = `{ Terminated = 0; chargeSocLimitReason = "manualChargeLimit"; chargeSocLimitSoc = 80; }`
	if ok, optimized := ParseChargeLimits(prefix+"("+other+", "+manual+")", 75); !ok || optimized != 80 {
		t.Fatal("missing active manual registration")
	}
	const custom = `{ Terminated = 0; chargeSocLimitReason = manualChargeLimit; chargeSocLimitSoc = 89; }`
	if ok, optimized := ParseChargeLimits(prefix+"("+other+", "+custom+", "+other+")", 89); !ok || optimized != 80 {
		t.Fatalf("manual 89 and optimized 80 should coexist: %v, %d", ok, optimized)
	}
	if ok, optimized := ParseChargeLimits(prefix+"("+custom+", "+strings.Replace(other, "Terminated = 0", "Terminated = 1", 1)+")", 89); !ok || optimized != 0 {
		t.Fatal("expired optimized limit still active")
	}
	for _, output := range []string{"", "No battery level limits set", prefix + "()", prefix + "(" + ended + ")", prefix + "(" + manual + "," + stale + ")", prefix + "(" + other + ")", prefix + "(invalid"} {
		if ok, _ := ParseChargeLimits(output, 75); ok {
			t.Fatalf("unexpected confirmation %s", output)
		}
	}
}

func TestChargeCustomAuthorizationScript(t *testing.T) {
	const fixture = `
function run() {
    let mode, limit, prefs, written, running, notifyOK, reload, external, enabling
    const identity = x => x
    const client = {
        isMCLSupported: true, getMCLLimitWithError: () => limit,
        isMCLCurrentlyEnabled: () => String(mode),
        enableMCL: () => { mode = 1; limit = 80; enabling = true; return true },
        disableMCL: () => { mode = 0; limit = 100; return true },
    }
    const bridge = Object.assign(x => x, {
        geteuid: () => 0,
        NSProcessInfo: {processInfo: {operatingSystemVersion: {majorVersion: "27"}}},
        NSRunningApplication: {runningApplicationsWithBundleIdentifier: () => ({count: String(running)})},
        NSBundle: {bundleWithPath: () => ({load: true})},
        NSClassFromString: () => ({alloc: {initWithClientName: () => client}}),
        NSNumber: {numberWithInt: identity}, NSThread: {sleepForTimeInterval: () => {
            if (enabling) { prefs.MCLFeatureState = 1; prefs.mclLimitValue = limit = 80; enabling = false }
            if (external) limit = prefs.mclLimitValue = external
        }},
        CFPreferencesCopyMultiple: () => ({...prefs}),
        CFPreferencesSynchronize: () => true,
        CFPreferencesSetMultiple: (values, remove) => {
            written++
            Object.assign(prefs, values)
            remove.forEach(key => delete prefs[key])
        },
        notify_post: () => {
            if (!notifyOK) { notifyOK = true; return 1 }
            if (reload && prefs.MCLFeatureState === 1) limit = prefs.mclLimitValue
            return 0
        }
    })
    const fake = {import: identity, bindFunction: identity, unwrap: identity, deepUnwrap: identity, castRefToObject: identity}
    const attempt = (function($, ObjC, Ref) {
        /*SCRIPT*/
        return run
    })(bridge, fake, () => [])
    function check(ok) { if (!ok) throw Error("unexpected result " + JSON.stringify({mode,limit,prefs,written})) }
    mode = 0; limit = 100; prefs = {}; written = 0; running = 1; notifyOK = true; reload = true
    check(attempt(["75","100","0"]) === "conflict" && !written)
    running = 0
    check(attempt(["75","95","1"]) === "changed" && !written)
    check(attempt(["-1","100","0"]) === "unsupported" && !written)
    notifyOK = false
    check(attempt(["75","100","0"]) === "failed" && mode === 0 && limit === 100 && !Object.keys(prefs).length)
    check(attempt(["75","100","0"]) === "ok" && mode === 1 && limit === 75)
    reload = false
    check(attempt(["71","75","1"]) === "failed" && prefs.mclLimitValue === 75)
    reload = true
    check(attempt(["73","75","1"]) === "ok" && prefs.mclLimitValue === 73 && limit === 73)
    mode = 3; limit = 100; prefs.MCLFeatureState = 2
    check(attempt(["73","100","3"]) === "ok" && mode === 1 && limit === 73)
    external = 85
    check(attempt(["71","73","1"]) === "changed" && limit === 85 && prefs.mclLimitValue === 85)
    // R8-P1-09: External tool changes prefs to 85% while enabling waits for initial 80% prefs -> MUST NOT overwrite 85%!
    external = 0; mode = 0; limit = 100; prefs = {MCLFeatureState: 0, mclLimitValue: 100}; written = 0; reload = true
    let sleptP109 = 0
    bridge.NSThread.sleepForTimeInterval = () => {
        if (++sleptP109 === 1) {
            // PowerUI active is 80, but external tool wrote prefs=85 before our apply()!
            prefs = {MCLFeatureState: 1, mclLimitValue: 85}
        }
    }
    check(attempt(["75","100","0"]) === "failed" && written === 0 && prefs.MCLFeatureState === 1 && prefs.mclLimitValue === 85)
    return "ok"
}`
	script := strings.Replace(fixture, "/*SCRIPT*/", chargeScript, 1)
	if out, err := exec.Command("/usr/bin/osascript", "-l", "JavaScript", "-e", script).CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("custom limit script: %v %s", err, out)
	}
}

func TestChargeHelperFailsClosed(t *testing.T) {
	adapter := &darwinAdapter{customMin: 20}
	for _, state := range []string{"off", "approval", "missing", "offline", ""} {
		if err := writeCustomCharge(Care{Limit: 80, Helper: state}, 75); err == nil {
			t.Fatalf("accepted %q without approval", state)
		}
		if err := writeSMCFirmwareCharge(Care{Backend: BackendSMCFirmware, Limit: 100, Helper: state}, 80); err == nil {
			t.Fatalf("accepted SMC firmware %q without approval", state)
		}
		if err := adapter.WriteInhibit(Care{Backend: BackendSMCInhibit, Helper: state}, true); err == nil {
			t.Fatalf("accepted SMC inhibit %q without approval", state)
		}
	}
	if err := writeSMCFirmwareCharge(Care{Backend: BackendSMCFirmware, Limit: 100, Helper: "manual"}, 80); err == nil {
		t.Fatal("accepted SMC firmware without signed helper")
	}
	if err := adapter.WriteInhibit(Care{Backend: BackendSMCInhibit, Helper: "manual"}, true); err == nil {
		t.Fatal("accepted SMC inhibit without signed helper")
	}
	if helperWriteError(0, 0) == nil || helperWriteError(-1, 0) == nil {
		t.Fatal("unrecognized helper response treated as success")
	}
	// R6-P1-03, R7-P1-03 & R8-P1-06/07: Definitive rejections MUST NOT wrap ErrWriteUncertain;
	// partial writes wrap ErrPartialWrite+ErrWriteUncertain; timeouts wrap ErrWriteInFlight+ErrWriteUncertain.
	for _, code := range []int{0 /* ROCInvalid */, 2 /* ROCChanged */, 3 /* ROCConflict */, 4 /* ROCUnsupported */, 8 /* ROCPreconditionFailed */} {
		err := helperWriteError(code, 0)
		if err == nil || errors.Is(err, ErrWriteUncertain) {
			t.Fatalf("definitive helper code %d must return non-uncertain error, got %v", code, err)
		}
	}
	if err := helperWriteError(2 /* ROCChanged */, 0); !errors.Is(err, ErrPolicyChanged) {
		t.Fatalf("ROCChanged must wrap ErrPolicyChanged, got %v", err)
	}
	preSendOffline := helperWriteError(6 /* ROCOffline */, 0)
	if !errors.Is(preSendOffline, ErrHelperOffline) || errors.Is(preSendOffline, ErrWriteUncertain) {
		t.Fatalf("pre-send offline must wrap ErrHelperOffline only, got %v", preSendOffline)
	}
	interruptedOffline := helperWriteError(6 /* ROCOffline */, 1)
	if !errors.Is(interruptedOffline, ErrHelperOffline) || !errors.Is(interruptedOffline, ErrWriteUncertain) || errors.Is(interruptedOffline, ErrWriteInFlight) {
		t.Fatalf("interrupted offline must wrap ErrHelperOffline+ErrWriteUncertain (not ErrWriteInFlight), got %v", interruptedOffline)
	}
	timedOutOffline := helperWriteError(6 /* ROCOffline */, 2)
	if !errors.Is(timedOutOffline, ErrHelperOffline) || !errors.Is(timedOutOffline, ErrWriteUncertain) || !errors.Is(timedOutOffline, ErrWriteInFlight) {
		t.Fatalf("timed-out offline must wrap ErrHelperOffline+ErrWriteInFlight+ErrWriteUncertain, got %v", timedOutOffline)
	}
	partial := helperWriteError(9 /* ROCPartialWrite */, 0)
	if !errors.Is(partial, ErrPartialWrite) || !errors.Is(partial, ErrWriteUncertain) {
		t.Fatalf("ROCPartialWrite must wrap ErrPartialWrite+ErrWriteUncertain, got %v", partial)
	}
	if err := helperWriteError(5 /* ROCFailed */, 0); !errors.Is(err, ErrWriteUncertain) {
		t.Fatalf("ROCFailed must wrap ErrWriteUncertain, got %v", err)
	}
}

func TestNativeChargeHelper(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "charge-helper-test")
	cmd := exec.Command("/usr/bin/xcrun", "clang", "-fobjc-arc", "-Wall", "-Wextra", "-Wno-unused-function", "-Werror", "-DROC_MIN_CHARGE=20",
		"-DROC_POWER_TIMEOUT=5", "../../native/charge-helper/tests.m", "-framework", "Foundation", "-framework", "IOKit", "-framework", "Security", "-framework", "ServiceManagement", "-o", bin)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build helper test: %v %s", err, out)
	}
	if out, err := exec.Command(bin).CombinedOutput(); err != nil {
		t.Fatalf("helper test: %v %s", err, out)
	}
}
