package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"rockshinops/internal/battery"
	"rockshinops/internal/metrics"
	"rockshinops/internal/prefs"
)

type fakeBatteryAdapter struct {
	state    battery.Care
	writes   []int
	inhibits []bool
	deny     bool
}

func (d *fakeBatteryAdapter) Supported() bool                  { return true }
func (d *fakeBatteryAdapter) ReadCharge() (battery.Care, error) { return d.state, nil }
func (d *fakeBatteryAdapter) WriteCharge(_ battery.Care, n int, temporary bool) error {
	d.writes = append(d.writes, n)
	if d.deny {
		return errors.New("denied")
	}
	d.state.Limit = n
	if d.state.Backend != battery.BackendSMCFirmware {
		d.state.Temporary = temporary
	} else {
		d.state.Temporary = false
	}
	return nil
}
func (d *fakeBatteryAdapter) WriteInhibit(_ battery.Care, inhibit bool) error {
	d.inhibits = append(d.inhibits, inhibit)
	if d.deny {
		return errors.New("denied")
	}
	d.state.Inhibited = inhibit
	return nil
}
func (d *fakeBatteryAdapter) HelperRegistration(int) string                  { return "enabled" }
func (d *fakeBatteryAdapter) ProbeHelper(int) bool                           { return true }
func (d *fakeBatteryAdapter) ConfigureHelper(bool, bool) error               { return nil }
func (d *fakeBatteryAdapter) ReadBatteryMode(int) int                        { return battery.ModeAutomatic }
func (d *fakeBatteryAdapter) WriteBatteryMode(int, int) battery.WriteResult  { return battery.WriteSaved }
func (d *fakeBatteryAdapter) ReadActiveLimits(int, int) (bool, int)          { return false, 0 }
func (d *fakeBatteryAdapter) ReloadChargePolicy() error                      { return nil }
func (d *fakeBatteryAdapter) ReadMaximumCapacity(int) (int, error)           { return 100, nil }
func (d *fakeBatteryAdapter) ReadAppEnergy(battery.AppEnergyConfig) ([]battery.EnergyApp, error) {
	return nil, errors.New("unavailable")
}
func (d *fakeBatteryAdapter) LowPowerActive() bool { return false }

func batteryTestFixture(limit int) (*battery.Controller, *fakeBatteryAdapter) {
	d := &fakeBatteryAdapter{state: battery.Care{Limit: limit, Levels: []int{80, 85, 90, 95, 100}}}
	return battery.NewController(d, battery.Config{CustomMin: 20}, true), d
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
	p, err := prefs.Read(path, cfg.defaultPreferences())
	if err != nil || p.ChargeManagement || cfg.defaultPreferences().ChargeManagement {
		t.Fatalf("new and existing preferences must default to off: %+v %v", p, err)
	}
	d := &fakeBatteryAdapter{state: battery.Care{Limit: 95, Levels: []int{80, 85, 90, 95, 100}}}
	c := battery.NewController(d, cfg.batteryConfig(), false)
	s := &System{monitor: metrics.NewMonitor(metrics.Options{}), charge: c}
	s.initPrefsStore(path, p, nil)
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 70}
	limitPath := filepath.Join(filepath.Dir(path), "charge-limit.json")
	c.LoadLimit(limitPath)
	if c.ControlCharge("limit", 80, 95, b) == nil || c.Sample(b, true) != 0 {
		t.Fatal("disabled controller accepted an action")
	}
	save := func(enabled bool) error {
		p.ChargeManagement = enabled
		_, err := s.prefs.Save(p)
		return err
	}
	check := func(enabled bool) {
		t.Helper()
		saved, err := prefs.Read(path, cfg.defaultPreferences())
		if err != nil || saved.ChargeManagement != enabled || c.Enabled() != enabled || s.prefs.Current().ChargeManagement != enabled ||
			!saved.Alerts.Charged || !slices.Equal(saved.MenuBarItems, []string{"battery"}) {
			t.Fatalf("expected enabled=%v, persisted=%+v, controller=%v, err=%v", enabled, saved, c.Enabled(), err)
		}
	}
	if err := save(true); err != nil || len(d.writes) != 0 {
		t.Fatalf("enable must not change the system limit: %v %v", err, d.writes)
	}
	check(true)
	if err := c.ControlCharge("limit", 80, 95, b); err != nil {
		t.Fatal(err)
	}
	if err := c.ControlCharge("topUp", 0, 80, b); err != nil {
		t.Fatal(err)
	}
	d.deny = true
	if err := save(false); err == nil {
		t.Fatal("expected restore failure to abort preference write")
	}
	if st := c.Policy(b, 1, nil); st.Original != 95 || st.TopUpFrom != 80 {
		t.Fatalf("failed restore lost policy: %+v", st)
	}
	check(true)
	d.deny = false
	if err := save(false); err != nil || d.state.Limit != 95 || d.state.Temporary {
		t.Fatalf("disable did not restore the pre-session limit: %+v %v", d, err)
	}
	check(false)
	if c.Sample(b, true) != 0 || c.ControlCharge("limit", 80, 95, b) == nil || d.state.Limit != 95 {
		t.Fatal("charging continued after disable")
	}
	if err := save(true); err != nil {
		t.Fatal(err)
	}
	restarted := battery.NewController(d, cfg.batteryConfig(), true)
	restarted.LoadLimit(limitPath)
	restarted.Sample(b, false)
	if d.state.Limit != 95 || restarted.Policy(b, 1, nil).Original != 0 {
		t.Fatalf("disabled target returned after re-enabling: %v", d.writes)
	}
	if err := c.ControlCharge("limit", 80, 95, b); err != nil {
		t.Fatal(err)
	}
	d.state.Limit = 90
	if err := save(false); err != nil || d.state.Limit != 90 {
		t.Fatalf("disable overwrote an external change: %v %v", d.writes, err)
	}
	check(false)
}

func TestChargeManagementReleasesSMC(t *testing.T) {
	c, d := batteryTestFixture(100)
	d.state.Backend, d.state.Helper = battery.BackendSMCInhibit, "enabled"
	s := &System{
		monitor: metrics.NewMonitor(metrics.Options{}),
		charge:  c,
	}
	s.initPrefsStore(filepath.Join(t.TempDir(), "prefs.json"), prefs.Preferences{ChargeManagement: true, BatteryIcon: testBatteryIcon, Language: "system", MenuBarItems: []string{"disk"}}, nil)
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 85}
	if err := s.charge.ControlCharge("limit", 80, 100, b); err != nil || !d.state.Inhibited {
		t.Fatalf("initial inhibit: %v", err)
	}
	p := s.prefs.Current()
	p.ChargeManagement = false
	if _, err := s.prefs.Save(p); err != nil {
		t.Fatal(err)
	}
	s.charge.Sample(b, true)
	if d.state.Inhibited || !slices.Equal(d.inhibits, []bool{true, false}) {
		t.Fatalf("unexpected hardware switch writes %v", d.inhibits)
	}
}

func TestBatteryCareAlerts(t *testing.T) {
	c := alertConfig(t)
	p := prefs.AlertPreferences{BatteryHeat: true, Charged: true}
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
	a.resetDisabled(prefs.AlertPreferences{})
	if a.notifiedGoal != 0 || a.heat.active {
		t.Fatal("disabled state retained")
	}
}

func TestAppEnergyConfigAndPreferences(t *testing.T) {
	c, err := parseConfig(configJSON)
	if err != nil {
		t.Fatal(err)
	}
	cfg := c.AppEnergy
	if cfg.WindowSeconds != 30 || cfg.MaxGroups != 1000 || !slices.Equal(cfg.Thresholds, []float64{10000, 20000, 35000}) {
		t.Fatalf("unexpected energy query: %+v", cfg)
	}
	path := filepath.Join(t.TempDir(), "prefs.json")
	if err := os.WriteFile(path, []byte(`{"menuBarItems":["battery"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := prefs.Read(path, c.defaultPreferences())
	if err != nil || p.EnergyThreshold != 1 {
		t.Fatalf("upgrading preferences should select medium: %+v, %v", p, err)
	}
	p.EnergyThreshold = 2
	store := prefs.NewStore(path, p, nil, nil, prefs.Hooks{})
	if _, err := store.Save(p); err != nil {
		t.Fatal(err)
	}
	p, err = prefs.Read(path, c.defaultPreferences())
	if err != nil || p.EnergyThreshold != 2 {
		t.Fatalf("threshold did not persist: %+v, %v", p, err)
	}
	p.EnergyThreshold = 3
	if prefs.Validate(p) == nil {
		t.Fatal("accepted invalid threshold")
	}
	for _, thresholds := range [][]float64{nil, {10000, 20000}, {0, 20000, 35000}, {20000, 20000, 35000}} {
		cfg.Thresholds = thresholds
		if cfg.Valid() {
			t.Fatalf("accepted invalid thresholds %v", thresholds)
		}
	}
}
