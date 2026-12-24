package main

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rockshinops/internal/metrics"
)

func TestPowerSourceChangeRefreshesTrayBeforeNextTick(t *testing.T) {
	const interval = 2 * time.Second
	s := &System{monitor: metrics.NewMonitor(metrics.Options{Interval: interval, DiskInterval: time.Minute, HistorySeconds: 60})}
	s.monitor.SetActive(false)
	ctx, cancel := context.WithTimeout(t.Context(), 2*interval)
	defer cancel()
	var start time.Time
	s.publishTray = func(frame trayFrame) {
		if start.IsZero() {
			start = time.Now()
			rockshin_power_source_changed()
			return
		}
		cancel()
		elapsed := time.Since(start)
		t.Logf("power change callback to tray frame: %v", elapsed)
		if elapsed >= interval/2 || frame.snapshot.UpdatedAt.Before(start) {
			t.Error("power source change did not trigger a fresh sample before the periodic tick")
		}
	}
	s.sampleUntil(ctx, interval, false)
	if ctx.Err() == context.DeadlineExceeded {
		t.Fatal("no tray update after power source change")
	}
}

func TestChargeManagementOffKeepsEnergyReadOnly(t *testing.T) {
	cfg, err := parseConfig(configJSON)
	if err != nil {
		t.Fatal(err)
	}
	s := &System{config: cfg, preferences: cfg.defaultPreferences()}
	s.appEnergy.at = time.Now()
	s.appEnergy.report.Source = "fixture"
	// A device read would panic. The disabled view only needs the energy cache.
	st := s.chargePolicy(metrics.Battery{Present: true, ExternalPower: true})
	if st.ManagementEnabled || st.Energy == nil || st.Energy.Source != "fixture" || len(st.Levels) != 0 || st.Error != "" {
		t.Fatalf("disabled panel %+v", st)
	}
}

func TestChargeHelperRegistrationErrorKeepsCause(t *testing.T) {
	denied := errors.New("Error Domain=SMAppServiceErrorDomain Code=1 operation not permitted")
	got := chargeHelperSetupError(denied)
	if got == denied || !errors.Is(got, denied) || !strings.Contains(got.Error(), "RockshinOps") {
		t.Fatalf("registration denial must explain the possible conflict and preserve its cause: %v", got)
	}
	other := errors.New("unrelated failure")
	if chargeHelperSetupError(other) != other || chargeHelperSetupError(nil) != nil {
		t.Fatal("other errors must be preserved")
	}
}

func TestChargeAuthorizationCompiles(t *testing.T) {
	// Compile the AppleScript without ever executing the authorization command.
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
	if ok, optimized := chargeLimits(prefix+"("+other+", "+manual+")", 75); !ok || optimized != 80 {
		t.Fatal("missing active manual registration")
	}
	const custom = `{ Terminated = 0; chargeSocLimitReason = manualChargeLimit; chargeSocLimitSoc = 89; }`
	if ok, optimized := chargeLimits(prefix+"("+other+", "+custom+", "+other+")", 89); !ok || optimized != 80 {
		t.Fatalf("manual 89 and optimized 80 should coexist: %v, %d", ok, optimized)
	}
	if ok, optimized := chargeLimits(prefix+"("+custom+", "+strings.Replace(other, "Terminated = 0", "Terminated = 1", 1)+")", 89); !ok || optimized != 0 {
		t.Fatal("expired optimized limit still active")
	}
	for _, output := range []string{"", "No battery level limits set", prefix + "()", prefix + "(" + ended + ")", prefix + "(" + manual + "," + stale + ")", prefix + "(" + other + ")", prefix + "(invalid"} {
		if ok, _ := chargeLimits(output, 75); ok {
			t.Fatalf("unexpected confirmation %s", output)
		}
	}
}

// Execute the embedded JXA in an isolated scope. All Objective-C calls, including
// preference writes, are in-memory fakes. No administrator privileges are used.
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
    return "ok"
}`
	script := strings.Replace(fixture, "/*SCRIPT*/", chargeScript, 1)
	if out, err := exec.Command("/usr/bin/osascript", "-l", "JavaScript", "-e", script).CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("custom limit script: %v %s", err, out)
	}
}

func TestChargeHelperFailsClosed(t *testing.T) {
	for _, state := range []string{"off", "approval", "missing", "offline", ""} {
		if err := writeCustomCharge(BatteryCare{Limit: 80, Helper: state}, 75); err == nil {
			t.Fatalf("accepted %q without approval", state)
		}
		if err := writeSMCFirmwareCharge(BatteryCare{Backend: chargeBackendSMCFirmware, Limit: 100, Helper: state}, 80); err == nil {
			t.Fatalf("accepted SMC firmware %q without approval", state)
		}
		if err := writeSMCInhibitCharge(BatteryCare{Backend: chargeBackendSMCInhibit, Helper: state}, true); err == nil {
			t.Fatalf("accepted SMC inhibit %q without approval", state)
		}
	}
	if err := writeSMCFirmwareCharge(BatteryCare{Backend: chargeBackendSMCFirmware, Limit: 100, Helper: "manual"}, 80); err == nil {
		t.Fatal("accepted SMC firmware without signed helper")
	}
	if err := writeSMCInhibitCharge(BatteryCare{Backend: chargeBackendSMCInhibit, Helper: "manual"}, true); err == nil {
		t.Fatal("accepted SMC inhibit without signed helper")
	}
	if helperWriteError(0) == nil || helperWriteError(-1) == nil {
		t.Fatal("unrecognized helper response treated as success")
	}
}

func TestNativeChargeHelper(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "charge-helper-test")
	cmd := exec.Command("/usr/bin/xcrun", "clang", "-fobjc-arc", "-Wall", "-Wextra", "-Wno-unused-function", "-Werror", "-DROC_MIN_CHARGE=20",
		"native/charge-helper/tests.m", "-framework", "Foundation", "-framework", "IOKit", "-framework", "Security", "-o", bin)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build helper test: %v %s", err, out)
	}
	if out, err := exec.Command(bin).CombinedOutput(); err != nil {
		t.Fatalf("helper test: %v %s", err, out)
	}
}

func TestChargeHelperUnreachableRegistration(t *testing.T) {
	for _, service := range []string{"enabled", "legacy"} {
		t.Run(service, func(t *testing.T) {
			registered, reachable := service, false
			probes, repairs := 0, 0
			link := chargeHelperLink{
				registration: func(int) string { return registered },
				probe:        func(int) bool { probes++; return reachable },
				configure: func(enable, repair bool) error {
					if !enable || !repair {
						t.Fatal("expected an explicit repair")
					}
					repairs++
					return nil
				},
			}
			// A registration that launchd cannot start must not appear healthy.
			if got := link.status(10, 1); got != "offline" {
				t.Fatalf("unreachable helper reported %q", got)
			}
			for range 5 {
				if link.status(10, 1) != "offline" || link.status(10, 0) != "offline" {
					t.Fatal("lost failure on refresh")
				}
			}
			if probes != 1 || repairs != 0 {
				t.Fatalf("polling woke the helper: %d probes, %d repairs", probes, repairs)
			}
			if link.set(true, 1) == nil || repairs != 1 || link.status(10, 1) != "offline" {
				t.Fatal("registration without a working connection was accepted")
			}
			reachable = true
			if err := link.set(true, 1); err != nil || repairs != 1 || link.status(10, 1) != "enabled" {
				t.Fatalf("recovered service should not be unregistered: %v", err)
			}
			link.offline()
			if link.status(10, 1) != "offline" {
				t.Fatal("write failure did not invalidate health")
			}
			registered = "approval"
			if link.status(10, 1) != "approval" {
				t.Fatal("revoked approval hidden by stale failure")
			}
		})
	}
}

func TestChargeHelperRepairReadback(t *testing.T) {
	for _, after := range []string{"enabled", "approval", "off"} {
		t.Run(after, func(t *testing.T) {
			registered := "enabled"
			probes, repairs := 0, 0
			link := chargeHelperLink{
				registration: func(int) string { return registered },
				probe:        func(int) bool { probes++; return repairs == 1 },
				configure: func(enable, repair bool) error {
					if !enable || !repair {
						t.Fatal("wrong repair request")
					}
					registered = after
					repairs++
					return nil
				},
			}
			link.status(10, 0)
			if probes != 0 {
				t.Fatal("background sample started the helper")
			}
			if link.status(10, 1) != "offline" {
				t.Fatal("expected failed first contact")
			}
			err := link.set(true, 1)
			if (err != nil) != (after == "off") || repairs != 1 || link.status(10, 1) != after {
				t.Fatalf("repair: status=%s repairs=%d err=%v", after, repairs, err)
			}
			want := 2 // initial check and explicit recheck before replacing the registration
			if after == "enabled" {
				want++
			}
			if probes != want {
				t.Fatalf("expected %d probes, got %d", want, probes)
			}
		})
	}
}

func TestChargeHelperRepairStopsWhenRegistrationChangesDuringProbe(t *testing.T) {
	for _, next := range []string{"off", "approval", "legacy"} {
		t.Run(next, func(t *testing.T) {
			registered := "enabled"
			link := chargeHelperLink{
				registration: func(int) string { return registered },
				probe:        func(int) bool { registered = next; return false },
				configure: func(bool, bool) error {
					t.Fatal("replaced a different or revoked registration")
					return nil
				},
			}
			link.status(10, 0)
			link.offline()
			if err := link.set(true, 1); err == nil {
				t.Fatal("accepted a changed registration")
			}
		})
	}
}

func TestChargeHelperRemovalWithoutChargeManagement(t *testing.T) {
	old := macChargeHelper
	defer func() { macChargeHelper = old }()
	removed := false
	macChargeHelper = chargeHelperLink{
		registration: func(int) string { return "enabled" },
		configure: func(enable, repair bool) error {
			removed = !enable && !repair
			return nil
		},
	}
	s := &System{monitor: metrics.NewMonitor(metrics.Options{Interval: time.Second, DiskInterval: time.Minute, HistorySeconds: 60})}
	if err := s.configureChargeHelper(false); err != nil || !removed || s.charge.enabled {
		t.Fatalf("remove helper: removed=%t enabled=%t err=%v", removed, s.charge.enabled, err)
	}
}
