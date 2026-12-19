package main

import (
	"errors"
	"slices"
	"testing"
	"time"

	"rockshinops/internal/metrics"
)

type fakeCharger struct {
	state        BatteryCare
	writes       []int
	deny, ignore bool
	readErr      error
}

func (d *fakeCharger) read() (BatteryCare, error) { return d.state, d.readErr }
func (d *fakeCharger) write(_ BatteryCare, n int, temporary bool) error {
	d.writes = append(d.writes, n)
	if d.deny {
		return errors.New("denied")
	}
	if !d.ignore {
		d.state.Limit, d.state.Temporary = n, temporary
	}
	return nil
}
func chargerFixture(n int) (*chargeController, *fakeCharger) {
	d := &fakeCharger{state: BatteryCare{Limit: n, Levels: []int{80, 85, 90, 95, 100}}}
	return &chargeController{device: d}, d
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
	for _, helper := range []string{"enabled", "off", "approval", "missing", "manual"} {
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
