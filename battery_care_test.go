package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"rockshinops/internal/metrics"
)

type fakeCharger struct {
	state        BatteryCare
	writeHelper  string
	writes       []int
	inhibits     []bool
	deny, ignore bool
	readErr      error
}

func (d *fakeCharger) read() (BatteryCare, error) { return d.state, d.readErr }
func (d *fakeCharger) write(before BatteryCare, n int, temporary bool) error {
	d.writeHelper = before.Helper
	d.writes = append(d.writes, n)
	if d.deny {
		return errors.New("denied")
	}
	if !d.ignore {
		d.state.Limit = n
		if d.state.Backend != chargeBackendSMCFirmware {
			d.state.Temporary = temporary
		} else {
			d.state.Temporary = false
		}
	}
	return nil
}
func (d *fakeCharger) writeInhibit(_ BatteryCare, inhibit bool) error {
	d.inhibits = append(d.inhibits, inhibit)
	if d.deny {
		return errors.New("denied")
	}
	if !d.ignore {
		d.state.inhibited = inhibit
	}
	return nil
}
func chargerFixture(n int) (*chargeController, *fakeCharger) {
	d := &fakeCharger{state: BatteryCare{Limit: n, Levels: []int{80, 85, 90, 95, 100}}}
	return &chargeController{device: d, enabled: true}, d
}

func TestChargeLimitAcrossOrdinaryRestarts(t *testing.T) {
	dir := t.TempDir()
	_, d := chargerFixture(100)
	d.state.Backend, d.state.CustomMin, d.state.Helper = chargeBackendPowerUI, 20, "enabled"
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 75}
	start := func() *chargeController {
		c := &chargeController{device: d, enabled: true}
		u := &updateManager{file: filepath.Join(dir, "updater.json")}
		u.resumeCharge(c, nil)
		c.loadLimit(filepath.Join(dir, "charge-limit.json"))
		c.sample(b, false)
		return c
	}
	c := start()
	if err := c.change("limit", 75, 100, b); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		if i == 2 {
			if err := c.change("topUp", 0, 75, b); err != nil {
				t.Fatal(err)
			}
		}
		if err := c.finish(nil); err != nil || d.state.Limit != 100 {
			t.Fatalf("ordinary quit: %v, writes %v", err, d.writes)
		}
		before := len(d.writes)
		c = start()
		st, err := c.read()
		if err != nil || st.Limit != 75 || st.Original != 100 || st.Temporary {
			t.Fatalf("restart %d: expected 75%% with original 100%%, got %d%% with original %d%%, writes %v, error %v", i, st.Limit, st.Original, d.writes, err)
		}
		c.sample(b, false)
		if len(d.writes) != before+1 {
			t.Fatalf("repeated startup write: %v", d.writes)
		}
	}
	if err := c.change("restore", 0, 75, b); err != nil {
		t.Fatal(err)
	}
	if c = start(); d.state.Limit != 100 || c.original != 0 {
		t.Fatalf("explicit restore resurrected the old target: %v", d.writes)
	}
}

func TestChargeLimitSaveFailurePreservesLiveOwnership(t *testing.T) {
	c, d := chargerFixture(100)
	c.loadLimit(filepath.Join(t.TempDir(), "charge-limit.json"))
	if err := os.Mkdir(c.limitPath, 0700); err != nil {
		t.Fatal(err)
	}
	if err := c.change("limit", 80, 100, metrics.Battery{Present: true}); err == nil || d.state.Limit != 80 || c.savedLimit.Limit != 0 {
		t.Fatalf("failed save: err=%v, live=%d, saved=%+v", err, d.state.Limit, c.savedLimit)
	}
	if err := c.finish(nil); err != nil || d.state.Limit != 100 {
		t.Fatalf("quit after failed save: %v, writes %v", err, d.writes)
	}
}

func TestChargeRestartChecksLivePolicy(t *testing.T) {
	b := metrics.Battery{Present: true, Percent: 75}
	for _, tc := range []struct {
		name                      string
		limit                     int
		helper                    string
		temporary, conflict, keep bool
	}{
		{"already applied", 75, "enabled", false, false, true},
		{"external preset", 90, "enabled", false, false, false},
		{"external temporary charge", 100, "enabled", true, false, false},
		{"other controller", 100, "enabled", false, true, false},
		{"no automatic authorization", 100, "manual", false, false, true},
		{"helper offline", 100, "offline", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "charge-limit.json")
			saved := chargeLimit{Backend: chargeBackendPowerUI, Original: 100, Limit: 75}
			if err := writeLocalJSON(path, saved); err != nil {
				t.Fatal(err)
			}
			c, d := chargerFixture(tc.limit)
			d.state.Backend, d.state.CustomMin, d.state.Helper = saved.Backend, 20, tc.helper
			d.state.Temporary, d.state.Conflict = tc.temporary, tc.conflict
			c.loadLimit(path)
			c.sample(b, false)
			c.sample(b, false)
			st, err := c.read()
			if err != nil || len(d.writes) != 0 || (st.Original == 100) != (tc.limit == 75) || (st.Error != "") != (tc.helper != "enabled") {
				t.Fatalf("unexpected recovery: %+v, %v, writes %v", st, err, d.writes)
			}
			next, _ := chargerFixture(100)
			next.loadLimit(path)
			if (next.savedLimit == saved) != tc.keep {
				t.Fatalf("saved target after restart: %+v", next.savedLimit)
			}
		})
	}
}

func TestChargeRestartWaitsForBatteryAndConfirmsWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "charge-limit.json")
	c, d := chargerFixture(100)
	d.state.Backend = chargeBackendPowerUI
	c.loadLimit(path)
	b := metrics.Battery{Present: true, Percent: 65}
	if err := c.change("limit", 85, 100, b); err != nil {
		t.Fatal(err)
	}
	d.ignore = true
	if c.change("limit", 90, 85, b) == nil {
		t.Fatal("unconfirmed limit accepted")
	}
	// Simulate a reboot without a quit callback. The device has reset its limit.
	d.state.Limit, d.writes = 100, nil
	next := &chargeController{enabled: true, device: d}
	next.loadLimit(path)
	next.sample(metrics.Battery{}, false)
	d.readErr = errors.New("PowerUI not ready")
	next.sample(b, false)
	if len(d.writes) != 0 {
		t.Fatal("wrote before the first usable reading")
	}
	d.readErr = nil
	next.sample(b, false)
	next.sample(b, false)
	st, err := next.read()
	if err != nil || !slices.Equal(d.writes, []int{85}) || st.Limit != 100 || st.Original != 0 || st.Error == "" {
		t.Fatalf("unconfirmed startup write: %+v, %v, writes %v", st, err, d.writes)
	}
}

func TestSMCChargeRestartUsesFreshPercent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "charge-limit.json")
	c, d := chargerFixture(100)
	d.state.Backend, d.state.Helper = chargeBackendSMCInhibit, "enabled"
	c.loadLimit(path)
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 65}
	if err := c.change("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	if err := c.finish(nil); err != nil {
		t.Fatal(err)
	}
	next := &chargeController{enabled: true, device: d}
	next.loadLimit(path)
	b.Percent = 82
	if next.sample(b, false) != 80 || !d.state.inhibited {
		t.Fatalf("missing SMC limit after restart: %v", d.inhibits)
	}
	if err := next.finish(nil); err != nil || d.state.inhibited {
		t.Fatalf("quit left the charging switch off: %v, %v", err, d.inhibits)
	}
}

func TestChargeManagementPreferences(t *testing.T) {
	cfg, err := parseConfig(configJSON)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "preferences.json")
	if err := os.WriteFile(path, []byte(`{"menuBarItems":["battery"],"alerts":{"charged":true}}`), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := readPreferences(path, cfg.defaultPreferences())
	if err != nil || p.ChargeManagement || cfg.defaultPreferences().ChargeManagement {
		t.Fatalf("new and existing preferences must default to off: %+v %v", p, err)
	}
	s := &System{preferences: p, preferencesPath: path, monitor: metrics.NewMonitor(metrics.Options{})}
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 70}
	c := &s.charge
	limitPath := filepath.Join(filepath.Dir(path), "charge-limit.json")
	c.loadLimit(limitPath)
	// No device is attached until opt-in. Even a full-charge alert must not probe it.
	if c.change("limit", 80, 95, b) == nil || c.sample(b, true) != 0 {
		t.Fatal("disabled controller accepted an action")
	}
	_, d := chargerFixture(95)
	c.device = d
	save := func(enabled bool) error {
		p.ChargeManagement = enabled
		_, err := s.SavePreferences(p)
		return err
	}
	check := func(enabled bool) {
		t.Helper()
		saved, err := readPreferences(path, cfg.defaultPreferences())
		if err != nil || saved.ChargeManagement != enabled || c.enabled != enabled || s.Preferences().ChargeManagement != enabled ||
			!saved.Alerts.Charged || !slices.Equal(saved.MenuBarItems, []string{"battery"}) {
			t.Fatalf("expected enabled=%v, persisted=%+v, controller=%v, err=%v", enabled, saved, c.enabled, err)
		}
	}
	if err := save(true); err != nil || len(d.writes) != 0 {
		t.Fatalf("enable must not change the system limit: %v %v", err, d.writes)
	}
	check(true)
	if err := c.change("limit", 80, 95, b); err != nil {
		t.Fatal(err)
	}
	if err := c.change("topUp", 0, 80, b); err != nil {
		t.Fatal(err)
	}
	d.deny = true
	if err := save(false); err == nil || c.original != 95 || c.topUpFrom != 80 {
		t.Fatalf("failed restore lost policy: %v, original=%d, temporary=%d", err, c.original, c.topUpFrom)
	}
	check(true)
	d.deny = false
	if err := save(false); err != nil || d.state.Limit != 95 || d.state.Temporary || c.original != 0 || c.applied != 0 || c.topUpFrom != 0 {
		t.Fatalf("disable did not restore the pre-session limit: %+v %v", d, err)
	}
	check(false)
	if c.sample(b, true) != 0 || c.change("limit", 80, 95, b) == nil || d.state.Limit != 95 {
		t.Fatal("charging continued after disable")
	}
	if err := save(true); err != nil {
		t.Fatal(err)
	}
	restarted := &chargeController{device: d, enabled: true}
	restarted.loadLimit(limitPath)
	restarted.sample(b, false)
	if d.state.Limit != 95 || restarted.original != 0 {
		t.Fatalf("disabled target returned after re-enabling: %v", d.writes)
	}
	if err := c.change("limit", 80, 95, b); err != nil {
		t.Fatal(err)
	}
	d.state.Limit = 90
	if err := save(false); err != nil || d.state.Limit != 90 || c.original != 0 {
		t.Fatalf("disable overwrote an external change: %v %v", d.writes, err)
	}
	check(false)
}

func TestChargeManagementReleasesSMC(t *testing.T) {
	_, d := chargerFixture(100)
	d.state.Backend, d.state.Helper = chargeBackendSMCInhibit, "enabled"
	s := &System{
		preferences:     Preferences{ChargeManagement: true, BatteryIcon: testBatteryIcon, Language: "system", MenuBarItems: []string{"disk"}},
		preferencesPath: filepath.Join(t.TempDir(), "prefs.json"), monitor: metrics.NewMonitor(metrics.Options{}),
		charge: chargeController{device: d, enabled: true},
	}
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 85}
	if err := s.charge.change("limit", 80, 100, b); err != nil || !d.state.inhibited {
		t.Fatalf("initial inhibit: %v", err)
	}
	p := s.Preferences()
	p.ChargeManagement = false
	if _, err := s.SavePreferences(p); err != nil {
		t.Fatal(err)
	}
	s.charge.sample(b, true)
	if d.state.inhibited || !slices.Equal(d.inhibits, []bool{true, false}) {
		t.Fatalf("unexpected hardware switch writes %v", d.inhibits)
	}
}

func TestChargeOwnsOnlyConfirmedChanges(t *testing.T) {
	b := metrics.Battery{Present: true, Percent: 76}
	c, d := chargerFixture(95)
	for _, limit := range []int{80, 90} {
		if err := c.change("limit", limit, d.state.Limit, b); err != nil {
			t.Fatal(err)
		}
	}
	if c.original != 95 {
		t.Fatal(c.original)
	}
	if err := c.finish(nil); err != nil || !slices.Equal(d.writes, []int{80, 90, 95}) {
		t.Fatalf("%v %v", d.writes, err)
	}
	if c.change("limit", 80, 95, b) == nil {
		t.Fatal("allowed write during shutdown")
	}

	c, d = chargerFixture(100)
	if err := c.change("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	d.state.Limit = 85
	if c.change("limit", 95, 80, b) == nil {
		t.Fatal("accepted stale limit")
	}
	if err := c.finish(nil); err != nil || len(d.writes) != 1 {
		t.Fatalf("overwrote external limit %v %v", d.writes, err)
	}
}

func TestChargeRefusesUnknownOrConflictingPolicy(t *testing.T) {
	b := metrics.Battery{Present: true, Percent: 75}
	c, d := chargerFixture(90)
	for _, v := range []int{-1, 0, 75, 81, 101} {
		if c.change("limit", v, 90, b) == nil {
			t.Fatal(v)
		}
	}
	if c.change("topUp", 0, 90, b) == nil {
		t.Fatal("unplugged")
	}
	d.state.Conflict = true
	if c.change("limit", 80, 90, b) == nil {
		t.Fatal("conflict")
	}
	d.state.Conflict = false
	d.state.Temporary = true
	if c.change("limit", 80, 90, b) == nil {
		t.Fatal("external override")
	}
	d.state.Temporary = false
	d.readErr = errors.New("PowerUI")
	if c.change("limit", 80, 90, b) == nil || len(d.writes) != 0 {
		t.Fatal("wrote without a confirmed baseline")
	}
	d.readErr = nil
	d.deny = true
	if c.change("limit", 80, 90, b) == nil || c.original != 0 {
		t.Fatal("recorded denied write")
	}
	d.deny, d.ignore = false, true
	if c.change("limit", 80, 90, b) == nil {
		t.Fatal("accepted unconfirmed write")
	}
	if err := c.finish(nil); err != nil || len(d.writes) != 2 {
		t.Fatalf("spurious restore %v %v", d.writes, err)
	}
}

func TestChargeTopUpRestoresSessionLimit(t *testing.T) {
	for _, reason := range []string{"full", "unplug", "cancel", "external", "quit", "native"} {
		t.Run(reason, func(t *testing.T) {
			c, d := chargerFixture(100)
			b := metrics.Battery{Present: true, ExternalPower: true, Percent: 76}
			if err := c.change("limit", 80, 100, b); err != nil {
				t.Fatal(err)
			}
			if err := c.change("topUp", 0, 80, b); err != nil {
				t.Fatal(err)
			}
			if c.sample(b, true) != 100 || !d.state.Temporary {
				t.Fatal("expected temporary full")
			}
			switch reason {
			case "full":
				b.Percent = 100
			case "unplug":
				b.ExternalPower = false
			case "cancel":
				if err := c.change("cancel", 0, 100, b); err != nil {
					t.Fatal(err)
				}
			case "external":
				d.state.Limit, d.state.Temporary = 85, false
				b.ExternalPower = false
			case "native":
				d.state.Limit, d.state.Temporary = 80, false
			case "quit":
				if err := c.finish(nil); err != nil || d.state.Temporary || d.state.Limit != 100 {
					t.Fatalf("quit: %v %+v", err, d.state)
				}
				return
			}
			c.sample(b, true)
			if reason == "external" {
				if err := c.finish(nil); err != nil || len(d.writes) != 2 {
					t.Fatal("overrode external change")
				}
				return
			}
			if d.state.Limit != 80 || d.state.Temporary || c.original != 100 {
				t.Fatalf("restore: %+v", d)
			}
			if err := c.change("restore", 0, 80, b); err != nil || d.state.Limit != 100 || c.original != 0 {
				t.Fatalf("reset: %v %+v", err, d)
			}
		})
	}
}

func TestChargeRestoreFailureVisibleAndRecoverable(t *testing.T) {
	c, d := chargerFixture(85)
	b := metrics.Battery{Present: true, ExternalPower: true}
	if err := c.change("topUp", 0, 85, b); err != nil {
		t.Fatal(err)
	}
	d.deny = true
	b.ExternalPower = false
	c.sample(b, false)
	c.sample(b, false)
	if st, err := c.read(); err != nil || st.Error == "" || len(d.writes) != 2 {
		t.Fatalf("%v %+v", err, st)
	}
	d.deny = false
	if err := c.change("cancel", 0, 100, b); err != nil || d.state.Limit != 85 || c.restoreError != "" {
		t.Fatal("manual restore failed")
	}
}

func TestBatterySystemCapacity(t *testing.T) {
	for text, want := range map[string]int{"94%": 94, "100 %": 100, "101%": 0, "0%": 0, "bad": 0} {
		v, err := systemCapacity([]byte(`{"SPPowerDataType":[{},{"sppower_battery_health_info":{"sppower_battery_health_maximum_capacity":"` + text + `"}}]}`))
		if v != want || (err != nil) != (want == 0) {
			t.Errorf("%s: %d %v", text, v, err)
		}
	}
}

func TestBatteryCareAlerts(t *testing.T) {
	c := alertConfig(t)
	p := AlertPreferences{BatteryHeat: true, Charged: true}
	a := alertMonitor{goal: 80}
	temp := float64(c.AlertRules.BatteryCelsius)
	s := metrics.Snapshot{Battery: metrics.Battery{ExternalPower: true, Present: true, Percent: 80, Charging: true}}
	s.Sensors.TemperatureSummary.Battery = &temp
	check := func(sec int, want string) {
		t.Helper()
		s.UpdatedAt = time.Unix(int64(sec), 0)
		n := a.check(p, &c, s, metrics.ProcessList{})
		if want == "" && len(n) == 0 {
			return
		}
		if len(n) != 1 || n[0].ID != want || !n[0].Silent {
			t.Fatalf("at %d expected %q, got %+v", sec, want, n)
		}
	}
	check(0, "")
	s.Battery.Charging = false
	check(2, chargedAlert)
	for sec := 4; sec < c.AlertRules.BatterySeconds; sec += 2 {
		check(sec, "")
	}
	check(c.AlertRules.BatterySeconds, heatAlert)
	check(32, "")
	s.Battery.ExternalPower = false
	check(34, "")
	s.Battery.ExternalPower = true
	check(36, chargedAlert)
	s.Battery.Percent = 100
	check(38, chargedAlert)
	check(40, "")
	a.resetDisabled(AlertPreferences{})
	if a.notifiedGoal != 0 || a.heat.active {
		t.Fatal("disabled state retained")
	}
}

func TestChargeIgnoredSecondWriteKeepsOriginalLimit(t *testing.T) {
	c, d := chargerFixture(95)
	b := metrics.Battery{Present: true}
	if err := c.change("limit", 80, 95, b); err != nil {
		t.Fatal(err)
	}
	d.ignore = true
	if err := c.change("limit", 90, 80, b); err == nil {
		t.Fatal("unconfirmed change succeeded")
	}
	d.ignore = false
	if err := c.finish(nil); err != nil || d.state.Limit != 95 {
		t.Fatalf("lost original setting: %v %+v", err, d)
	}
}

func TestChargeReleasesControlOnExternalChangeEvenWhenHidden(t *testing.T) {
	c, d := chargerFixture(95)
	b := metrics.Battery{Present: true}
	if err := c.change("limit", 80, 95, b); err != nil {
		t.Fatal(err)
	}
	d.state.Limit = 90
	c.sample(b, false)
	d.state.Limit = 80
	if err := c.finish(nil); err != nil || len(d.writes) != 1 {
		t.Fatal("overwrote user changes")
	}
}

func TestChargeCustomLimitAndRestore(t *testing.T) {
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 76}
	c, d := chargerFixture(100)
	d.state.CustomMin = 20
	for _, n := range []int{-1, 0, 19, 101} {
		if c.change("limit", n, 100, b) == nil || len(d.writes) != 0 {
			t.Fatal("wrote invalid limit", n)
		}
	}
	d.deny = true
	if c.change("limit", 75, 100, b) == nil || c.original != 0 || d.state.Limit != 100 {
		t.Fatal("denied authorization changed ownership")
	}
	d.deny = false
	for _, n := range []int{20, 81, 99, 75} {
		if err := c.change("limit", n, d.state.Limit, b); err != nil || d.state.Limit != n {
			t.Fatalf("set %d: %v", n, err)
		}
	}
	if c.sample(b, true) != 75 || c.original != 100 {
		t.Fatal("custom target lost")
	}
	if err := c.change("topUp", 0, 75, b); err != nil {
		t.Fatal(err)
	}
	writes := len(d.writes)
	b.ExternalPower = false
	c.sample(b, false)
	if len(d.writes) != writes || c.restoreError == "" {
		t.Fatal("background restoration requested authorization or hid failure")
	}
	if err := c.change("cancel", 0, 100, b); err != nil || d.state.Limit != 75 || c.restoreError != "" {
		t.Fatal("manual resume failed", err)
	}
	if err := c.finish(nil); err != nil || d.state.Limit != 100 {
		t.Fatal("quit did not restore the native baseline", err)
	}
}

func TestChargeCustomBaselineRequiresManualRestore(t *testing.T) {
	b := metrics.Battery{Present: true}
	c, d := chargerFixture(71)
	d.state.CustomMin = 20
	if err := c.change("limit", 75, 71, b); err != nil {
		t.Fatal(err)
	}
	if c.finish(nil) == nil || len(d.writes) != 1 {
		t.Fatal("unexpected authorization on quit")
	}
	if err := c.change("restore", 0, 75, b); err != nil || d.state.Limit != 71 || c.original != 0 {
		t.Fatal("failed to manually restore custom baseline", err)
	}
}

func TestApprovedChargeHelperRestoresCustomLimits(t *testing.T) {
	for _, helper := range []string{"enabled", "off", "approval", "missing", "manual", "offline"} {
		t.Run(helper, func(t *testing.T) {
			c, d := chargerFixture(73)
			d.state.Helper, d.state.CustomMin = helper, 20
			b := metrics.Battery{Present: true, ExternalPower: true, Percent: 74}
			if err := c.change("limit", 75, 73, b); err != nil {
				t.Fatal(err)
			}
			if err := c.change("topUp", 0, 75, b); err != nil {
				t.Fatal(err)
			}
			b.ExternalPower = false
			c.sample(b, false)
			c.sample(b, false)
			err := c.finish(nil)
			if helper == "enabled" {
				if err != nil || !slices.Equal(d.writes, []int{75, 100, 75, 73}) {
					t.Fatalf("authorized restoration: writes %v, exit %v", d.writes, err)
				}
			} else if err == nil || !slices.Equal(d.writes, []int{75, 100}) {
				t.Fatalf("unexpected unattended write: %v, exit %v", d.writes, err)
			}
		})
	}
}

func TestChargeOfflineOneShotRequiresExplicitCustomTarget(t *testing.T) {
	c, d := chargerFixture(73)
	d.state.Backend, d.state.CustomMin = chargeBackendPowerUI, 20
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 65}
	for _, helper := range []string{"off", "approval", "missing", "enabled"} {
		d.state.Helper = helper
		if c.change("authorize", 75, 73, b) == nil {
			t.Fatalf("unexpected manual action with helper %s", helper)
		}
	}
	d.state.Helper = "offline"
	for _, limit := range []int{19, 73, 80, 100} {
		if c.change("authorize", limit, 73, b) == nil {
			t.Fatalf("unexpected manual action at %d", limit)
		}
	}
	d.state.Backend = chargeBackendSMCFirmware
	if c.change("authorize", 75, 73, b) == nil {
		t.Fatal("one-shot script cannot write SMC limits")
	}
	d.state.Backend, d.state.Conflict = chargeBackendPowerUI, true
	if c.change("authorize", 75, 73, b) == nil || len(d.writes) != 0 {
		t.Fatal("unsafe authorization")
	}
	d.state.Conflict = false
	if err := c.change("authorize", 75, 73, b); err != nil || d.writeHelper != "manual" || d.state.Helper != "offline" {
		t.Fatalf("one-time authorization: %v, helper=%s", err, d.writeHelper)
	}
	if err := c.change("topUp", 0, 75, b); err != nil || d.writeHelper != "offline" {
		t.Fatalf("manual authorization carried over: %v", err)
	}
	b.ExternalPower = false
	c.sample(b, false)
	if len(d.writes) != 2 || c.finish(nil) == nil || c.change("authorize", 71, 100, b) == nil {
		t.Fatal("unexpected background or unrelated top-up write")
	}
	if err := c.change("authorize", 75, 100, b); err != nil || c.applied != 75 || c.topUpFrom != 0 {
		t.Fatalf("one-shot resume: %v", err)
	}
	if err := c.change("authorize", 73, 75, b); err != nil || c.original != 0 || d.state.Limit != 73 {
		t.Fatalf("one-shot restore: %v", err)
	}
}

func TestSMCFirmwareTopUpAndExternalChange(t *testing.T) {
	d := &fakeCharger{state: BatteryCare{
		Backend: chargeBackendSMCFirmware, Limit: 100,
		Levels: []int{80, 85, 90, 95, 100}, CustomMin: 20, Helper: "enabled",
	}}
	c := &chargeController{device: d, enabled: true}
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 72}
	if err := c.change("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	if err := c.change("topUp", 0, 80, b); err != nil {
		t.Fatal(err)
	}
	st, err := c.read()
	if err != nil || st.Limit != 100 || !st.Temporary || st.TopUpFrom != 80 {
		t.Fatalf("firmware top-up state: %+v %v", st, err)
	}
	b.Percent = 100
	if got := c.sample(b, true); got != 100 || d.state.Limit != 80 {
		t.Fatalf("top-up did not restore firmware limit: got=%d state=%+v", got, d.state)
	}
	if st, err := c.read(); err != nil || st.Limit != 80 || st.Temporary || st.TopUpFrom != 0 {
		t.Fatalf("post-restore state: %+v %v", st, err)
	}
	// Removing helper blocks unattended quit restoration on SMC firmware.
	d.state.Helper = "off"
	if c.finish(nil) == nil {
		t.Fatal("quit restored SMC firmware without helper")
	}
	d.state.Helper = "enabled"
	if err := c.finish(nil); err != nil || d.state.Limit != 100 {
		t.Fatalf("quit restore failed: %v %+v", err, d.state)
	}
	// External firmware change relinquishes ownership.
	c2 := &chargeController{device: d, enabled: true}
	if err := c2.change("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	d.state.Limit = 85
	if st, err := c2.read(); err != nil || st.Limit != 85 || st.Original != 0 {
		t.Fatalf("external change not relinquished: %+v %v", st, err)
	}
	writes := len(d.writes)
	if err := c2.finish(nil); err != nil || len(d.writes) != writes {
		t.Fatalf("overwrote external firmware change: %v", d.writes)
	}
}

func TestSMCInhibitMaintainsHysteresisTopUpAndQuit(t *testing.T) {
	d := &fakeCharger{state: BatteryCare{
		Backend: chargeBackendSMCInhibit, Limit: 100,
		Levels: []int{80, 85, 90, 95, 100}, CustomMin: 20, Helper: "enabled",
	}}
	c := &chargeController{device: d, enabled: true}
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 75}
	// Setting 80% while at 75% keeps charging allowed and verifies SMC write access.
	if err := c.change("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(d.inhibits, []bool{false}) || d.state.inhibited {
		t.Fatalf("unexpected initial inhibit: %v", d.inhibits)
	}
	// Reaching 80% pauses charging.
	b.Percent = 80
	if got := c.sample(b, false); got != 80 || !d.state.inhibited {
		t.Fatalf("did not inhibit at upper bound: got=%d inhibited=%v", got, d.state.inhibited)
	}
	// 79% stays inside the hysteresis band without rewriting SMC.
	b.Percent = 79
	writes := len(d.inhibits)
	c.sample(b, false)
	if len(d.inhibits) != writes || !d.state.inhibited {
		t.Fatalf("chattered inside hysteresis band: %v", d.inhibits)
	}
	// Dropping to 78% resumes charging.
	b.Percent = 78
	c.sample(b, false)
	if d.state.inhibited {
		t.Fatal("did not resume charging at lower hysteresis bound")
	}
	// Reach 80% again, then top up to 100% and verify unplug restores 80% + inhibit.
	b.Percent = 82
	c.sample(b, false)
	if !d.state.inhibited {
		t.Fatal("expected inhibit above limit")
	}
	if err := c.change("topUp", 0, 80, b); err != nil {
		t.Fatal(err)
	}
	if d.state.inhibited {
		t.Fatal("top-up did not release inhibit")
	}
	b.ExternalPower = false
	c.sample(b, false)
	if !d.state.inhibited || c.topUpFrom != 0 || c.applied != 80 {
		t.Fatalf("unplug did not restore limit+inhibit: inhibited=%v topUp=%d applied=%d", d.state.inhibited, c.topUpFrom, c.applied)
	}
	// Removing helper while inhibited blocks quit so charging is not left stuck off.
	d.state.Helper = "off"
	if c.finish(nil) == nil {
		t.Fatal("quit left SMC inhibited without helper")
	}
	d.state.Helper = "enabled"
	if err := c.finish(nil); err != nil || d.state.inhibited {
		t.Fatalf("quit did not release inhibit: %v inhibited=%v", err, d.state.inhibited)
	}
}

func TestSMCInhibitQuitSkipsHelperWhenAlreadyAllowed(t *testing.T) {
	d := &fakeCharger{state: BatteryCare{
		Backend: chargeBackendSMCInhibit, Limit: 100,
		Levels: []int{80, 85, 90, 95, 100}, CustomMin: 20, Helper: "enabled",
	}}
	c := &chargeController{device: d, enabled: true}
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 60}
	if err := c.change("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	d.state.Helper = "off"
	if err := c.finish(nil); err != nil {
		t.Fatalf("quit should succeed without helper when charging is not inhibited: %v", err)
	}
}
