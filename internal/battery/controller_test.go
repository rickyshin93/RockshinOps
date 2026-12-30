package battery_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"rockshinops/internal/battery"
	"rockshinops/internal/localjson"
	"rockshinops/internal/metrics"
)

type fakePowerAdapter struct {
	supported    bool
	state        battery.Care
	readErr      error
	readErrAfter int
	readCount    int

	writeHelper  string
	writes       []int
	inhibits     []bool
	deny         bool
	writeErr     error
	writeFn      func(before battery.Care, n int, temporary bool) error
	inhibitFn    func(inhibit bool) error
	uncertainErr bool
	ignore       bool
	offlineOn    bool

	helperReg       string
	helperReachable bool
	probes          int
	repairs         int
	configureFn     func(enable, repair bool) error
	probeFn         func(timeout int) bool

	batteryMode    int
	modeWrites     int
	modeWriteErr   battery.WriteResult
	lowPowerActive bool

	capacity    int
	capacityErr error

	appEnergyFn func(battery.AppEnergyConfig) ([]battery.EnergyApp, error)
}

func newFakeAdapter(limit int) *fakePowerAdapter {
	return &fakePowerAdapter{
		supported: true,
		state: battery.Care{
			Limit:  limit,
			Levels: []int{80, 85, 90, 95, 100},
		},
		helperReg:       "enabled",
		helperReachable: true,
		batteryMode:     battery.ModeAutomatic,
		modeWriteErr:    battery.WriteSaved,
	}
}

func (f *fakePowerAdapter) Supported() bool { return f.supported }

func (f *fakePowerAdapter) ReadCharge() (battery.Care, error) {
	f.readCount++
	if f.readErrAfter > 0 && f.readCount > f.readErrAfter {
		return f.state, errors.New("injected readback failure")
	}
	return f.state, f.readErr
}

func (f *fakePowerAdapter) WriteCharge(before battery.Care, n int, temporary bool) error {
	f.writeHelper = before.Helper
	f.writes = append(f.writes, n)
	if f.writeFn != nil {
		return f.writeFn(before, n, temporary)
	}
	if f.offlineOn {
		return battery.ErrHelperOffline
	}
	if f.deny {
		return errors.New("denied")
	}
	if f.writeErr != nil {
		return f.writeErr
	}
	if !f.ignore {
		f.state.Limit = n
		if f.state.Backend != battery.BackendSMCFirmware {
			f.state.Temporary = temporary
		} else {
			f.state.Temporary = false
		}
	}
	if f.uncertainErr {
		return battery.ErrWriteUncertain
	}
	return nil
}

func (f *fakePowerAdapter) WriteInhibit(_ battery.Care, inhibit bool) error {
	f.inhibits = append(f.inhibits, inhibit)
	if f.inhibitFn != nil {
		return f.inhibitFn(inhibit)
	}
	if f.offlineOn {
		return battery.ErrHelperOffline
	}
	if f.deny {
		return errors.New("denied")
	}
	if f.writeErr != nil {
		return f.writeErr
	}
	if !f.ignore {
		f.state.Inhibited = inhibit
	}
	if f.uncertainErr {
		return battery.ErrWriteUncertain
	}
	return nil
}

func (f *fakePowerAdapter) HelperRegistration(int) string { return f.helperReg }

func (f *fakePowerAdapter) ProbeHelper(timeout int) bool {
	f.probes++
	if f.probeFn != nil {
		return f.probeFn(timeout)
	}
	return f.helperReachable
}

func (f *fakePowerAdapter) ConfigureHelper(enable, repair bool) error {
	if repair {
		f.repairs++
	}
	if f.configureFn != nil {
		return f.configureFn(enable, repair)
	}
	return nil
}

func (f *fakePowerAdapter) ReadBatteryMode(int) int { return f.batteryMode }

func (f *fakePowerAdapter) WriteBatteryMode(target, expected int) battery.WriteResult {
	if f.modeWriteErr != battery.WriteSaved {
		return f.modeWriteErr
	}
	if expected != f.batteryMode {
		return battery.WriteChanged
	}
	f.batteryMode = target
	f.modeWrites++
	return battery.WriteSaved
}

func (f *fakePowerAdapter) ReadActiveLimits(limit, _ int) (bool, int) {
	return f.state.Limit == limit, 0
}
func (f *fakePowerAdapter) ReloadChargePolicy() error { return nil }

func (f *fakePowerAdapter) ReadMaximumCapacity(int) (int, error) {
	return f.capacity, f.capacityErr
}

func (f *fakePowerAdapter) ReadAppEnergy(cfg battery.AppEnergyConfig) ([]battery.EnergyApp, error) {
	if f.appEnergyFn != nil {
		return f.appEnergyFn(cfg)
	}
	return nil, errors.New("unavailable")
}

func (f *fakePowerAdapter) LowPowerActive() bool { return f.lowPowerActive }

func newFixture(limit int) (*battery.Controller, *fakePowerAdapter) {
	d := newFakeAdapter(limit)
	cfg := battery.Config{
		CustomMin:                 20,
		HelperCheckSeconds:        10,
		MetricsIntervalSeconds:    2,
		MachineInfoTimeoutSeconds: 1,
		HealthIntervalSeconds:     60,
	}
	return battery.NewController(d, cfg, true), d
}

func TestChargeLimitAcrossOrdinaryRestarts(t *testing.T) {
	dir := t.TempDir()
	_, d := newFixture(100)
	d.state.Backend, d.state.CustomMin, d.state.Helper = battery.BackendPowerUI, 20, "enabled"
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 75}
	cfg := battery.Config{CustomMin: 20, HelperCheckSeconds: 10, MachineInfoTimeoutSeconds: 1}
	start := func() *battery.Controller {
		c := battery.NewController(d, cfg, true)
		c.LoadLimit(filepath.Join(dir, "charge-limit.json"))
		c.Sample(b, false)
		return c
	}
	c := start()
	if err := c.ControlCharge("limit", 75, 100, b); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		if i == 2 {
			if err := c.ControlCharge("topUp", 0, 75, b); err != nil {
				t.Fatal(err)
			}
		}
		if err := c.Finish(nil); err != nil || d.state.Limit != 100 {
			t.Fatalf("ordinary quit: %v, writes %v", err, d.writes)
		}
		before := len(d.writes)
		c = start()
		st := c.Policy(b, 1, nil)
		if st.Error != "" || st.Limit != 75 || st.Original != 100 || st.Temporary {
			t.Fatalf("restart %d: expected 75%% with original 100%%, got %d%% with original %d%%, writes %v, error %q", i, st.Limit, st.Original, d.writes, st.Error)
		}
		c.Sample(b, false)
		if len(d.writes) != before+1 {
			t.Fatalf("repeated startup write: %v", d.writes)
		}
	}
	if err := c.ControlCharge("restore", 0, 75, b); err != nil {
		t.Fatal(err)
	}
	c = start()
	if st := c.Policy(b, 1, nil); d.state.Limit != 100 || st.Original != 0 {
		t.Fatalf("explicit restore resurrected the old target: %v", d.writes)
	}
}

func TestCanceledQuitRechecksRestoredChargeTarget(t *testing.T) {
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 70}
	for _, tc := range []struct {
		name                 string
		live, want, original int
	}{
		{"unchanged baseline", 100, 75, 100},
		{"external preset", 90, 90, 0},
		{"external matching target", 75, 75, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, d := newFixture(100)
			d.state.Backend, d.state.CustomMin, d.state.Helper = battery.BackendPowerUI, 20, "enabled"
			c.LoadLimit(filepath.Join(t.TempDir(), "charge-limit.json"))
			if err := c.ControlCharge("limit", 75, 100, b); err != nil {
				t.Fatal(err)
			}
			if err := c.Finish(nil); err != nil || d.state.Limit != 100 {
				t.Fatalf("prepare quit: err=%v writes=%v", err, d.writes)
			}
			d.state.Limit = tc.live
			c.Reopen()
			c.Sample(b, false)
			c.Sample(b, false)
			st := c.Policy(b, 1, nil)
			if st.Error != "" || st.Limit != tc.want || st.Original != tc.original {
				t.Fatalf("canceled quit: policy=%+v writes=%v", st, d.writes)
			}
			if tc.original == 0 && len(d.writes) != 2 {
				t.Fatalf("overwrote external limit: %v", d.writes)
			}
		})
	}
}

func TestChargeStartupChecksRegisteredHelperBeforeReapplyingCustomLimit(t *testing.T) {
	c, d := newFixture(100)
	d.state.Backend, d.state.CustomMin = battery.BackendPowerUI, 20
	d.helperReachable = false
	d.writeErr = errors.Join(battery.ErrHelperOffline, battery.ErrWriteInFlight, battery.ErrWriteUncertain)
	path := filepath.Join(t.TempDir(), "charge-limit.json")
	saved := `{"version":2,"backend":"powerui","original":100,"limit":75,"restored":true}`
	if err := os.WriteFile(path, []byte(saved), 0600); err != nil {
		t.Fatal(err)
	}
	c.LoadLimit(path)
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 99}
	c.Sample(b, false)
	st := c.Policy(b, 1, nil)
	if len(d.writes) != 0 || d.probes != 1 || st.Helper != "offline" || st.Limit != 100 || st.Error == "" {
		t.Fatalf("unreachable helper got writes=%v probes=%d policy=%+v", d.writes, d.probes, st)
	}
	if err := c.Finish(nil); err != nil {
		t.Fatalf("unsubmitted request blocked quit: %v", err)
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != saved {
		t.Fatalf("lost confirmed startup target: %s %v", raw, err)
	}
}

func TestChargeRepairAfterUpgrade(t *testing.T) {
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 99}
	for _, landed := range []bool{false, true} {
		t.Run(fmt.Sprintf("lateWrite=%t", landed), func(t *testing.T) {
			c, d := newFixture(100)
			d.state.Backend, d.state.CustomMin = battery.BackendPowerUI, 20
			d.helperReachable = false
			path := filepath.Join(t.TempDir(), "charge-limit.json")
			saved := `{"version":2,"backend":"powerui","original":100,"limit":75,"partial":true,"inFlight":true}`
			if err := os.WriteFile(path, []byte(saved), 0600); err != nil {
				t.Fatal(err)
			}
			c.LoadLimit(path)
			for range 4 {
				c.Sample(b, false)
				st := c.Policy(b, 1, nil)
				if st.Helper != "offline" || !st.HelperRecovery || st.Error == "" || st.Limit != 100 {
					t.Fatalf("missing helper recovery state: %+v", st)
				}
			}
			d.readErr = errors.New("PowerUI not ready")
			if st := c.Policy(b, 1, nil); !st.HelperRecovery || st.Helper != "offline" || !strings.Contains(st.Error, d.readErr.Error()) {
				t.Fatalf("panel lost helper repair during hardware read failure: %+v", st)
			}
			d.readErr = nil
			if d.probes != 1 {
				t.Errorf("repeated long probes during polling: %d", d.probes)
			}
			if err := c.ControlCharge("authorize", 76, 100, b); err == nil || len(d.writes) > 0 {
				t.Fatal("one-shot authorization raced an unresolved write")
			}
			if err := c.ConfigureHelper(false, b); err == nil {
				t.Error("removed the only way to verify a pending write")
			}
			if raw, err := os.ReadFile(path); err != nil || string(raw) != saved {
				t.Fatalf("forgot pending request: %s %v", raw, err)
			}
			d.configureFn = func(enable, repair bool) error {
				d.helperReachable = enable && repair
				if landed {
					d.state.Limit = 75
				}
				return nil
			}
			if err := c.ConfigureHelper(true, b); err != nil || d.repairs != 1 {
				t.Fatalf("repair: %v repairs=%d", err, d.repairs)
			}
			// An immediate UI read and edit must work before the next monitor tick.
			st := c.Policy(b, 1, nil)
			if st.Error != "" || st.HelperRecovery || st.Helper != "enabled" || (st.Original == 100) != landed || len(d.writes) > 0 {
				t.Fatalf("wrong policy after repair: %+v writes=%v", st, d.writes)
			}
			if err := c.ControlCharge("limit", 76, st.Limit, b); err != nil || !slices.Equal(d.writes, []int{76}) {
				t.Fatalf("edit after repair: %v writes=%v", err, d.writes)
			}
		})
	}
}

func TestChargeChangesWaitForPendingHelperRecovery(t *testing.T) {
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 70}
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprintf("restart=%t", restart), func(t *testing.T) {
			c, d := newFixture(100)
			d.state.Backend, d.state.CustomMin = battery.BackendPowerUI, 20
			path := filepath.Join(t.TempDir(), "charge-limit.json")
			c.LoadLimit(path)
			d.helperReachable = false
			d.writeErr = errors.Join(battery.ErrHelperOffline, battery.ErrWriteInFlight, battery.ErrWriteUncertain)
			if err := c.ControlCharge("limit", 75, 100, b); !errors.Is(err, battery.ErrWriteInFlight) {
				t.Fatalf("initial write: %v", err)
			}
			d.writeErr = nil
			if restart {
				if err := c.PersistPendingOnForcedExit(); err != nil {
					t.Fatal(err)
				}
				c = battery.NewController(d, battery.Config{CustomMin: 20}, true)
				c.LoadLimit(path)
				c.Sample(b, false)
			}
			if err := c.ControlCharge("limit", 80, 100, b); err == nil || len(d.writes) != 1 {
				t.Fatalf("preset raced a pending custom limit: err=%v writes=%v", err, d.writes)
			}
			if changed, _, err := c.BeginDisableAndRestore(); err == nil || changed || !c.Enabled() {
				t.Fatalf("disabled during recovery: changed=%v err=%v", changed, err)
			}
			if err := c.Finish(nil); err == nil {
				t.Fatal("quit while the helper was still busy")
			}
			if restart {
				if data, err := os.ReadFile(path); err != nil || !strings.Contains(string(data), `"inFlight":true`) {
					t.Fatalf("lost pending restore: %q err=%v", data, err)
				}
			}
			if st := c.Policy(b, 1, nil); st.Error == "" || st.Helper != "offline" || st.CustomMin != 20 {
				t.Fatalf("helper repair unavailable during recovery: %+v", st)
			}
			d.configureFn = func(enable, repair bool) error {
				d.helperReachable = enable && repair
				return nil
			}
			if err := c.ConfigureHelper(true, b); err != nil || d.repairs != 1 {
				t.Fatalf("repair during recovery: repairs=%d err=%v", d.repairs, err)
			}
			d.state.Limit = 75
			c.Sample(b, false)
			if err := c.Finish(nil); err != nil || d.state.Limit != 100 {
				t.Fatalf("did not restore after helper drained: err=%v writes=%v", err, d.writes)
			}
		})
	}
}

func TestChargeLimitSaveFailurePreservesLiveOwnership(t *testing.T) {
	c, d := newFixture(100)
	path := filepath.Join(t.TempDir(), "charge-limit.json")
	c.LoadLimit(path)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := c.ControlCharge("limit", 80, 100, metrics.Battery{Present: true}); err == nil || d.state.Limit != 80 {
		t.Fatalf("failed save: err=%v, live=%d", err, d.state.Limit)
	}
	if err := c.Finish(nil); err != nil || d.state.Limit != 100 {
		t.Fatalf("quit after failed save: %v, writes %v", err, d.writes)
	}
}

func TestChargeLimitRetriesSavingConfirmedWrite(t *testing.T) {
	c, d := newFixture(100)
	d.state.Backend = battery.BackendPowerUI
	b := metrics.Battery{Present: true, Percent: 65}
	path := filepath.Join(t.TempDir(), "charge-limit.json")
	c.LoadLimit(path)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := c.ControlCharge("limit", 80, 100, b); err == nil || d.state.Limit != 80 {
		t.Fatalf("expected confirmed hardware change and persistence error: %v, writes %v", err, d.writes)
	}
	if err := os.Rename(path, path+".unblocked"); err != nil {
		t.Fatal(err)
	}
	c.Sample(b, false)
	next := battery.NewController(d, battery.Config{}, true)
	next.LoadLimit(path)
	next.Sample(b, false)
	if err := next.Finish(nil); err != nil || !slices.Equal(d.writes, []int{80, 100}) {
		t.Fatalf("lost restore responsibility after persistence recovered: %v, writes %v", err, d.writes)
	}
}

func TestInterruptedChargeSessionBeforeFirstSample(t *testing.T) {
	b := metrics.Battery{Present: true, Percent: 65}
	for _, action := range []string{"disable", "quit", "limit"} {
		t.Run(action, func(t *testing.T) {
			c, d := newFixture(100)
			d.state.Backend = battery.BackendPowerUI
			path := filepath.Join(t.TempDir(), "charge-limit.json")
			c.LoadLimit(path)
			if err := c.ControlCharge("limit", 80, 100, b); err != nil {
				t.Fatal(err)
			}
			next := battery.NewController(d, battery.Config{}, true)
			next.LoadLimit(path)
			next.Sample(metrics.Battery{}, false)
			if action == "disable" {
				if _, err := next.DisableAndRestore(); err != nil {
					t.Fatal(err)
				}
			} else {
				if action == "limit" {
					if err := next.ControlCharge("limit", 85, 80, b); err != nil {
						t.Fatal(err)
					}
				}
				if err := next.Finish(nil); err != nil {
					t.Fatal(err)
				}
			}
			if d.state.Limit != 100 {
				t.Fatalf("lost original charge limit, writes %v", d.writes)
			}
		})
	}
}

func TestEarlyDisableRequiresVerifiedSessionAndNeverReplaysTarget(t *testing.T) {
	for _, live := range []int{90, 100} {
		c, d := newFixture(live)
		d.state.Backend = battery.BackendPowerUI
		path := filepath.Join(t.TempDir(), "charge-limit.json")
		if err := os.WriteFile(path, []byte(`{"version":2,"backend":"powerui","original":100,"limit":80}`), 0600); err != nil {
			t.Fatal(err)
		}
		c.LoadLimit(path)
		d.readErr = errors.New("hardware not ready")
		if _, err := c.DisableAndRestore(); !errors.Is(err, d.readErr) || !c.Enabled() {
			t.Fatalf("disabled without verifying active session: %v", err)
		}
		d.readErr = nil
		if _, err := c.DisableAndRestore(); err != nil || len(d.writes) != 0 || c.Enabled() {
			t.Fatalf("disable at %d%%: %v, writes %v", live, err, d.writes)
		}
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
			saved := struct {
				Version  int    `json:"version"`
				Backend  string `json:"backend"`
				Original int    `json:"original"`
				Limit    int    `json:"limit"`
			}{Version: 2, Backend: battery.BackendPowerUI, Original: 100, Limit: 75}
			if err := localjson.Write(path, saved); err != nil {
				t.Fatal(err)
			}
			c, d := newFixture(tc.limit)
			d.state.Backend, d.state.CustomMin, d.state.Helper = saved.Backend, 20, tc.helper
			d.state.Temporary, d.state.Conflict = tc.temporary, tc.conflict
			c.LoadLimit(path)
			c.Sample(b, false)
			c.Sample(b, false)
			st := c.Policy(b, 1, nil)
			if len(d.writes) != 0 || (st.Original == 100) != (tc.limit == 75) || (st.Error != "") != (tc.helper != "enabled") {
				t.Fatalf("unexpected recovery: %+v, writes %v", st, d.writes)
			}
			next, d2 := newFixture(100)
			d2.state.Backend, d2.state.CustomMin, d2.state.Helper = battery.BackendPowerUI, 20, "enabled"
			next.LoadLimit(path)
			next.Sample(b, false)
			if (d2.state.Limit == 75) != tc.keep {
				t.Fatalf("saved target kept=%v, got live limit %d", tc.keep, d2.state.Limit)
			}
		})
	}
}

func TestChargeRestartWaitsForBatteryAndConfirmsWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "charge-limit.json")
	c, d := newFixture(100)
	d.state.Backend = battery.BackendPowerUI
	c.LoadLimit(path)
	b := metrics.Battery{Present: true, Percent: 65}
	if err := c.ControlCharge("limit", 85, 100, b); err != nil {
		t.Fatal(err)
	}
	d.ignore = true
	if c.ControlCharge("limit", 90, 85, b) == nil {
		t.Fatal("unconfirmed limit accepted")
	}
	d.state.Limit, d.writes = 100, nil
	next := battery.NewController(d, battery.Config{CustomMin: 20}, true)
	next.LoadLimit(path)
	next.Sample(metrics.Battery{}, false)
	d.readErr = errors.New("PowerUI not ready")
	next.Sample(b, false)
	if len(d.writes) != 0 {
		t.Fatal("wrote before the first usable reading")
	}
	d.readErr = nil
	next.Sample(b, false)
	next.Sample(b, false)
	st := next.Policy(b, 1, nil)
	if !slices.Equal(d.writes, []int{85}) || st.Limit != 100 || st.Original != 0 || st.Error == "" {
		t.Fatalf("unconfirmed startup write: %+v, writes %v", st, d.writes)
	}
}

func TestSMCChargeRestartUsesFreshPercent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "charge-limit.json")
	c, d := newFixture(100)
	d.state.Backend, d.state.Helper = battery.BackendSMCInhibit, "enabled"
	c.LoadLimit(path)
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 65}
	if err := c.ControlCharge("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	if err := c.Finish(nil); err != nil {
		t.Fatal(err)
	}
	next := battery.NewController(d, battery.Config{CustomMin: 20}, true)
	next.LoadLimit(path)
	b.Percent = 82
	d.state.ExternalInhibit = true
	writes := len(d.inhibits)
	if next.Sample(b, false) != 0 || len(d.inhibits) != writes || !next.Policy(b, 1, nil).Conflict {
		t.Fatal("replayed saved limit before the external hold ended")
	}
	d.state.ExternalInhibit = false
	if next.Sample(b, false) != 80 || !d.state.Inhibited {
		t.Fatalf("missing SMC limit after restart: %v", d.inhibits)
	}
	if err := next.Finish(nil); err != nil || d.state.Inhibited {
		t.Fatalf("quit left the charging switch off: %v, %v", err, d.inhibits)
	}
}

func TestChargeDisableAndRestoreSemantics(t *testing.T) {
	c, d := newFixture(95)
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 70}
	limitPath := filepath.Join(t.TempDir(), "charge-limit.json")
	c.LoadLimit(limitPath)
	if err := c.ControlCharge("limit", 80, 95, b); err != nil {
		t.Fatal(err)
	}
	if err := c.ControlCharge("topUp", 0, 80, b); err != nil {
		t.Fatal(err)
	}
	d.deny = true
	if _, err := c.DisableAndRestore(); err == nil || !c.Enabled() {
		t.Fatalf("failed restore disabled controller: err=%v enabled=%v", err, c.Enabled())
	}
	if st := c.Policy(b, 1, nil); st.Original != 95 || st.TopUpFrom != 80 {
		t.Fatalf("failed restore lost policy: %+v", st)
	}
	d.deny = false
	if changed, err := c.DisableAndRestore(); err != nil || !changed || c.Enabled() || d.state.Limit != 95 || d.state.Temporary {
		t.Fatalf("disable did not restore pre-session limit: changed=%v err=%v state=%+v", changed, err, d.state)
	}
	if c.Sample(b, true) != 0 || c.ControlCharge("limit", 80, 95, b) == nil || d.state.Limit != 95 {
		t.Fatal("charging continued after disable")
	}
}

func TestChargeOwnsOnlyConfirmedChanges(t *testing.T) {
	b := metrics.Battery{Present: true, Percent: 76}
	c, d := newFixture(95)
	for _, limit := range []int{80, 90} {
		if err := c.ControlCharge("limit", limit, d.state.Limit, b); err != nil {
			t.Fatal(err)
		}
	}
	if st := c.Policy(b, 1, nil); st.Original != 95 {
		t.Fatal(st.Original)
	}
	if err := c.Finish(nil); err != nil || !slices.Equal(d.writes, []int{80, 90, 95}) {
		t.Fatalf("%v %v", d.writes, err)
	}
	if c.ControlCharge("limit", 80, 95, b) == nil {
		t.Fatal("allowed write during shutdown")
	}

	c, d = newFixture(100)
	if err := c.ControlCharge("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	d.state.Limit = 85
	if c.ControlCharge("limit", 95, 80, b) == nil {
		t.Fatal("accepted stale limit")
	}
	if err := c.Finish(nil); err != nil || len(d.writes) != 1 {
		t.Fatalf("overwrote external limit %v %v", d.writes, err)
	}
}

func TestChargeRefusesUnknownOrConflictingPolicy(t *testing.T) {
	b := metrics.Battery{Present: true, Percent: 75}
	c, d := newFixture(90)
	for _, v := range []int{-1, 0, 75, 81, 101} {
		if c.ControlCharge("limit", v, 90, b) == nil {
			t.Fatal(v)
		}
	}
	if c.ControlCharge("topUp", 0, 90, b) == nil {
		t.Fatal("unplugged")
	}
	d.state.Conflict = true
	if c.ControlCharge("limit", 80, 90, b) == nil {
		t.Fatal("conflict")
	}
	d.state.Conflict = false
	d.state.Temporary = true
	if c.ControlCharge("limit", 80, 90, b) == nil {
		t.Fatal("external override")
	}
	d.state.Temporary = false
	d.readErr = errors.New("PowerUI")
	if c.ControlCharge("limit", 80, 90, b) == nil || len(d.writes) != 0 {
		t.Fatal("wrote without a confirmed baseline")
	}
	d.readErr = nil
	d.deny = true
	if c.ControlCharge("limit", 80, 90, b) == nil || c.Policy(b, 1, nil).Original != 0 {
		t.Fatal("recorded denied write")
	}
	d.deny, d.ignore = false, true
	if c.ControlCharge("limit", 80, 90, b) == nil {
		t.Fatal("accepted unconfirmed write")
	}
	if err := c.Finish(nil); err != nil || len(d.writes) != 2 {
		t.Fatalf("spurious restore %v %v", d.writes, err)
	}
}

func TestChargeTopUpRestoresSessionLimit(t *testing.T) {
	for _, reason := range []string{"full", "unplug", "cancel", "external", "quit", "native"} {
		t.Run(reason, func(t *testing.T) {
			c, d := newFixture(100)
			b := metrics.Battery{Present: true, ExternalPower: true, Percent: 76}
			if err := c.ControlCharge("limit", 80, 100, b); err != nil {
				t.Fatal(err)
			}
			if err := c.ControlCharge("topUp", 0, 80, b); err != nil {
				t.Fatal(err)
			}
			if c.Sample(b, true) != 100 || !d.state.Temporary {
				t.Fatal("expected temporary full")
			}
			switch reason {
			case "full":
				b.Percent = 100
			case "unplug":
				b.ExternalPower = false
			case "cancel":
				if err := c.ControlCharge("cancel", 0, 100, b); err != nil {
					t.Fatal(err)
				}
			case "external":
				d.state.Limit, d.state.Temporary = 85, false
				b.ExternalPower = false
			case "native":
				d.state.Limit, d.state.Temporary = 80, false
			case "quit":
				if err := c.Finish(nil); err != nil || d.state.Temporary || d.state.Limit != 100 {
					t.Fatalf("quit: %v %+v", err, d.state)
				}
				return
			}
			c.Sample(b, true)
			if reason == "external" {
				if err := c.Finish(nil); err != nil || len(d.writes) != 2 {
					t.Fatal("overrode external change")
				}
				return
			}
			if st := c.Policy(b, 1, nil); d.state.Limit != 80 || d.state.Temporary || st.Original != 100 {
				t.Fatalf("restore: %+v %+v", d, st)
			}
			if err := c.ControlCharge("restore", 0, 80, b); err != nil || d.state.Limit != 100 || c.Policy(b, 1, nil).Original != 0 {
				t.Fatalf("reset: %v %+v", err, d)
			}
		})
	}
}

func TestChargeRestoreFailureVisibleAndRecoverable(t *testing.T) {
	c, d := newFixture(85)
	b := metrics.Battery{Present: true, ExternalPower: true}
	if err := c.ControlCharge("topUp", 0, 85, b); err != nil {
		t.Fatal(err)
	}
	d.deny = true
	b.ExternalPower = false
	c.Sample(b, false)
	c.Sample(b, false)
	if st := c.Policy(b, 1, nil); st.Error == "" || len(d.writes) != 2 {
		t.Fatalf("%+v", st)
	}
	d.deny = false
	if err := c.ControlCharge("cancel", 0, 100, b); err != nil || d.state.Limit != 85 || c.Policy(b, 1, nil).Error != "" {
		t.Fatal("manual restore failed")
	}
}

func TestChargeIgnoredSecondWriteKeepsOriginalLimit(t *testing.T) {
	c, d := newFixture(95)
	b := metrics.Battery{Present: true}
	if err := c.ControlCharge("limit", 80, 95, b); err != nil {
		t.Fatal(err)
	}
	d.ignore = true
	if err := c.ControlCharge("limit", 90, 80, b); err == nil {
		t.Fatal("unconfirmed change succeeded")
	}
	d.ignore = false
	if err := c.Finish(nil); err != nil || d.state.Limit != 95 {
		t.Fatalf("lost original setting: %v %+v", err, d)
	}
}

func TestChargeReleasesControlOnExternalChangeEvenWhenHidden(t *testing.T) {
	c, d := newFixture(95)
	b := metrics.Battery{Present: true}
	if err := c.ControlCharge("limit", 80, 95, b); err != nil {
		t.Fatal(err)
	}
	d.state.Limit = 90
	c.Sample(b, false)
	d.state.Limit = 80
	if err := c.Finish(nil); err != nil || len(d.writes) != 1 {
		t.Fatal("overwrote user changes")
	}
}

func TestChargeCustomLimitAndRestore(t *testing.T) {
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 76}
	c, d := newFixture(100)
	d.state.CustomMin = 20
	d.state.Helper = "manual"
	for _, n := range []int{-1, 0, 19, 101} {
		if c.ControlCharge("limit", n, 100, b) == nil || len(d.writes) != 0 {
			t.Fatal("wrote invalid limit", n)
		}
	}
	d.deny = true
	if c.ControlCharge("limit", 75, 100, b) == nil || c.Policy(b, 1, nil).Original != 0 || d.state.Limit != 100 {
		t.Fatal("denied authorization changed ownership")
	}
	d.deny = false
	for _, n := range []int{20, 81, 99, 75} {
		if err := c.ControlCharge("limit", n, d.state.Limit, b); err != nil || d.state.Limit != n {
			t.Fatalf("set %d: %v", n, err)
		}
	}
	if c.Sample(b, true) != 75 || c.Policy(b, 1, nil).Original != 100 {
		t.Fatal("custom target lost")
	}
	if err := c.ControlCharge("topUp", 0, 75, b); err != nil {
		t.Fatal(err)
	}
	writes := len(d.writes)
	b.ExternalPower = false
	c.Sample(b, false)
	if len(d.writes) != writes || c.Policy(b, 1, nil).Error == "" {
		t.Fatal("background restoration requested authorization or hid failure")
	}
	if err := c.ControlCharge("cancel", 0, 100, b); err != nil || d.state.Limit != 75 || c.Policy(b, 1, nil).Error != "" {
		t.Fatal("manual resume failed", err)
	}
	if err := c.Finish(nil); err != nil || d.state.Limit != 100 {
		t.Fatal("quit did not restore the native baseline", err)
	}
}

func TestChargeCustomBaselineRequiresManualRestore(t *testing.T) {
	b := metrics.Battery{Present: true}
	c, d := newFixture(71)
	d.state.CustomMin = 20
	d.state.Helper = "manual"
	if err := c.ControlCharge("limit", 75, 71, b); err != nil {
		t.Fatal(err)
	}
	if c.Finish(nil) == nil || len(d.writes) != 1 {
		t.Fatal("unexpected authorization on quit")
	}
	if err := c.ControlCharge("restore", 0, 75, b); err != nil || d.state.Limit != 71 || c.Policy(b, 1, nil).Original != 0 {
		t.Fatal("failed to manually restore custom baseline", err)
	}
}

func TestApprovedChargeHelperRestoresCustomLimits(t *testing.T) {
	for _, helper := range []string{"enabled", "off", "approval", "missing", "manual", "offline"} {
		t.Run(helper, func(t *testing.T) {
			c, d := newFixture(73)
			d.state.Helper, d.state.CustomMin = helper, 20
			b := metrics.Battery{Present: true, ExternalPower: true, Percent: 74}
			if err := c.ControlCharge("limit", 75, 73, b); err != nil {
				t.Fatal(err)
			}
			if err := c.ControlCharge("topUp", 0, 75, b); err != nil {
				t.Fatal(err)
			}
			b.ExternalPower = false
			c.Sample(b, false)
			c.Sample(b, false)
			err := c.Finish(nil)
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
	c, d := newFixture(73)
	d.state.Backend, d.state.CustomMin = battery.BackendPowerUI, 20
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 65}
	for _, helper := range []string{"off", "approval", "missing", "enabled"} {
		d.state.Helper = helper
		if c.ControlCharge("authorize", 75, 73, b) == nil {
			t.Fatalf("unexpected manual action with helper %s", helper)
		}
	}
	d.state.Helper = "offline"
	for _, limit := range []int{19, 73, 80, 100} {
		if c.ControlCharge("authorize", limit, 73, b) == nil {
			t.Fatalf("unexpected manual action at %d", limit)
		}
	}
	d.state.Backend = battery.BackendSMCFirmware
	if c.ControlCharge("authorize", 75, 73, b) == nil {
		t.Fatal("one-shot script cannot write SMC limits")
	}
	d.state.Backend, d.state.Conflict = battery.BackendPowerUI, true
	if c.ControlCharge("authorize", 75, 73, b) == nil || len(d.writes) != 0 {
		t.Fatal("unsafe authorization")
	}
	d.state.Conflict = false
	if err := c.ControlCharge("authorize", 75, 73, b); err != nil || d.writeHelper != "manual" || d.state.Helper != "offline" {
		t.Fatalf("one-time authorization: %v, helper=%s", err, d.writeHelper)
	}
	if err := c.ControlCharge("topUp", 0, 75, b); err != nil || d.writeHelper != "offline" {
		t.Fatalf("manual authorization carried over: %v", err)
	}
	b.ExternalPower = false
	c.Sample(b, false)
	if len(d.writes) != 2 || c.Finish(nil) == nil || c.ControlCharge("authorize", 71, 100, b) == nil {
		t.Fatal("unexpected background or unrelated top-up write")
	}
	if err := c.ControlCharge("authorize", 75, 100, b); err != nil {
		t.Fatalf("one-shot resume: %v", err)
	}
	if st := c.Policy(b, 1, nil); st.Limit != 75 || st.TopUpFrom != 0 {
		t.Fatalf("post-resume state: %+v", st)
	}
	if err := c.ControlCharge("authorize", 73, 75, b); err != nil || c.Policy(b, 1, nil).Original != 0 || d.state.Limit != 73 {
		t.Fatalf("one-shot restore: %v", err)
	}
}

func TestSMCFirmwareTopUpAndExternalChange(t *testing.T) {
	c, d := newFixture(100)
	d.state.Backend = battery.BackendSMCFirmware
	d.state.CustomMin = 20
	d.state.Helper = "enabled"
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 72}
	if err := c.ControlCharge("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	if err := c.ControlCharge("topUp", 0, 80, b); err != nil {
		t.Fatal(err)
	}
	if st := c.Policy(b, 1, nil); st.Limit != 100 || !st.Temporary || st.TopUpFrom != 80 {
		t.Fatalf("firmware top-up state: %+v", st)
	}
	b.Percent = 100
	if got := c.Sample(b, true); got != 100 || d.state.Limit != 80 {
		t.Fatalf("top-up did not restore firmware limit: got=%d state=%+v", got, d.state)
	}
	if st := c.Policy(b, 1, nil); st.Limit != 80 || st.Temporary || st.TopUpFrom != 0 {
		t.Fatalf("post-restore state: %+v", st)
	}
	d.state.Helper = "off"
	if c.Finish(nil) == nil {
		t.Fatal("quit restored SMC firmware without helper")
	}
	d.state.Helper = "enabled"
	if err := c.Finish(nil); err != nil || d.state.Limit != 100 {
		t.Fatalf("quit restore failed: %v %+v", err, d.state)
	}
	c2 := battery.NewController(d, battery.Config{CustomMin: 20}, true)
	if err := c2.ControlCharge("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	d.state.Limit = 85
	if st := c2.Policy(b, 1, nil); st.Limit != 85 || st.Original != 0 {
		t.Fatalf("external change not relinquished: %+v", st)
	}
	writes := len(d.writes)
	if err := c2.Finish(nil); err != nil || len(d.writes) != writes {
		t.Fatalf("overwrote external firmware change: %v", d.writes)
	}
}

func TestSMCExternalHoldPreservesTargetUntilReleased(t *testing.T) {
	c, d := newFixture(100)
	d.state.Backend, d.state.Helper = battery.BackendSMCInhibit, "enabled"
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 70}
	if err := c.ControlCharge("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	d.state.ExternalInhibit = true
	if st := c.Policy(b, 1, nil); !st.Conflict || !strings.Contains(st.Error, "AlDente") || st.Limit != 80 {
		t.Fatalf("missing external hold or lost target: %+v", st)
	}
	if err := c.ControlCharge("topUp", 0, 80, b); err == nil {
		t.Fatal("accepted Top Up despite an independent hardware hold")
	}
	if err := c.ControlCharge("limit", 85, 80, b); err == nil {
		t.Fatal("accepted a new target despite an independent hardware hold")
	}
	if goal := c.Sample(b, true); goal != 0 || !slices.Equal(d.inhibits, []bool{false}) {
		t.Fatalf("maintained a target during external hold: goal=%d writes=%v", goal, d.inhibits)
	}
	d.state.ExternalInhibit = false
	if st := c.Policy(b, 1, nil); st.Conflict || st.Error != "" || st.Limit != 80 {
		t.Fatalf("did not recover automatically: %+v", st)
	}
	b.Percent = 80
	if c.Sample(b, false) != 80 || !d.state.Inhibited {
		t.Fatal("did not maintain saved target after external release")
	}
	d.state.ExternalInhibit = true
	if err := c.Finish(nil); err != nil || d.state.Inhibited || !d.state.ExternalInhibit {
		t.Fatalf("quit must release only our switch: %+v, %v", d.state, err)
	}
}

func TestSMCInhibitMaintainsHysteresisTopUpAndQuit(t *testing.T) {
	c, d := newFixture(100)
	d.state.Backend = battery.BackendSMCInhibit
	d.state.CustomMin = 20
	d.state.Helper = "enabled"
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 75}
	if err := c.ControlCharge("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(d.inhibits, []bool{false}) || d.state.Inhibited {
		t.Fatalf("unexpected initial inhibit: %v", d.inhibits)
	}
	b.Percent = 80
	if got := c.Sample(b, false); got != 80 || !d.state.Inhibited {
		t.Fatalf("did not inhibit at upper bound: got=%d inhibited=%v", got, d.state.Inhibited)
	}
	b.Percent = 79
	writes := len(d.inhibits)
	c.Sample(b, false)
	if len(d.inhibits) != writes || !d.state.Inhibited {
		t.Fatalf("chattered inside hysteresis band: %v", d.inhibits)
	}
	b.Percent = 78
	c.Sample(b, false)
	if d.state.Inhibited {
		t.Fatal("did not resume charging at lower hysteresis bound")
	}
	b.Percent = 82
	c.Sample(b, false)
	if !d.state.Inhibited {
		t.Fatal("expected inhibit above limit")
	}
	if err := c.ControlCharge("topUp", 0, 80, b); err != nil {
		t.Fatal(err)
	}
	if d.state.Inhibited {
		t.Fatal("top-up did not release inhibit")
	}
	b.ExternalPower = false
	c.Sample(b, false)
	if st := c.Policy(b, 1, nil); !d.state.Inhibited || st.TopUpFrom != 0 || st.Limit != 80 {
		t.Fatalf("unplug did not restore limit+inhibit: inhibited=%v state=%+v", d.state.Inhibited, st)
	}
	d.state.Helper = "off"
	if c.Finish(nil) == nil {
		t.Fatal("quit left SMC inhibited without helper")
	}
	d.state.Helper = "enabled"
	if err := c.Finish(nil); err != nil || d.state.Inhibited {
		t.Fatalf("quit did not release inhibit: %v inhibited=%v", err, d.state.Inhibited)
	}
}

func TestSMCInhibitQuitSkipsHelperWhenAlreadyAllowed(t *testing.T) {
	c, d := newFixture(100)
	d.state.Backend = battery.BackendSMCInhibit
	d.state.CustomMin = 20
	d.state.Helper = "enabled"
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 60}
	if err := c.ControlCharge("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	d.state.Helper = "off"
	if err := c.Finish(nil); err != nil {
		t.Fatalf("quit should succeed without helper when charging is not inhibited: %v", err)
	}
}

func TestHelperLivenessRepairAndOfflineThroughController(t *testing.T) {
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 60}
	for _, service := range []string{"enabled", "legacy"} {
		t.Run(service, func(t *testing.T) {
			c, d := newFixture(100)
			d.state.Backend = battery.BackendPowerUI
			d.state.CustomMin = 20
			d.state.Helper = "" // force Controller to resolve via Adapter.HelperRegistration + ProbeHelper
			d.helperReg = service
			d.helperReachable = false

			// Background sample must not wake the helper.
			c.Sample(b, false)
			if d.probes != 0 {
				t.Fatalf("background sample woke helper: %d probes", d.probes)
			}
			// First interactive Policy read probes once and caches offline.
			if got := c.Policy(b, 1, nil).Helper; got != "offline" {
				t.Fatalf("unreachable helper reported %q", got)
			}
			for range 5 {
				if c.Policy(b, 1, nil).Helper != "offline" {
					t.Fatal("lost offline state on refresh")
				}
			}
			if d.probes != 1 || d.repairs != 0 {
				t.Fatalf("polling woke helper: %d probes, %d repairs", d.probes, d.repairs)
			}
			// Repair while still unreachable fails cleanly.
			if err := c.ConfigureHelper(true, b); err == nil || d.repairs != 1 || c.Policy(b, 1, nil).Helper != "offline" {
				t.Fatalf("unreachable repair accepted: err=%v repairs=%d", err, d.repairs)
			}
			// Helper recovers before repair re-registers -> probe succeeds without re-running repair!
			d.helperReachable = true
			if err := c.ConfigureHelper(true, b); err != nil || d.repairs != 1 || c.Policy(b, 1, nil).Helper != "enabled" {
				t.Fatalf("recovered helper should not re-register: err=%v repairs=%d", err, d.repairs)
			}
			// XPC write returning ErrHelperOffline invalidates health immediately.
			d.offlineOn = true
			if err := c.ControlCharge("limit", 75, 100, b); err == nil {
				t.Fatal("expected offline write error")
			}
			d.offlineOn = false
			if got := c.Policy(b, 1, nil).Helper; got != "offline" {
				t.Fatalf("write offline did not invalidate helper: %q", got)
			}
			// Registration revoked to approval overrides stale offline state.
			d.helperReg = "approval"
			if got := c.Policy(b, 1, nil).Helper; got != "approval" {
				t.Fatalf("revoked approval hidden: %q", got)
			}
		})
	}
}

func TestHelperRepairStopsWhenRegistrationChangesDuringProbe(t *testing.T) {
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 60}
	for _, next := range []string{"off", "approval", "legacy"} {
		t.Run(next, func(t *testing.T) {
			c, d := newFixture(100)
			d.state.CustomMin = 20
			d.helperReg = "enabled"
			d.helperReachable = false
			if got := c.Policy(b, 1, nil).Helper; got != "offline" {
				t.Fatalf("expected offline, got %q", got)
			}
			d.probeFn = func(int) bool {
				d.helperReg = next
				return false
			}
			d.configureFn = func(bool, bool) error {
				t.Fatal("replaced a changed or revoked registration")
				return nil
			}
			if err := c.ConfigureHelper(true, b); err == nil {
				t.Fatal("accepted changed registration")
			}
		})
	}
}

func TestHelperRemovalAllowedWithoutChargeManagement(t *testing.T) {
	d := newFakeAdapter(100)
	removed := false
	d.configureFn = func(enable, repair bool) error {
		removed = !enable && !repair
		return nil
	}
	c := battery.NewController(d, battery.Config{HelperCheckSeconds: 10, MachineInfoTimeoutSeconds: 1}, false)
	if err := c.ConfigureHelper(false, metrics.Battery{}); err != nil || !removed || c.Enabled() {
		t.Fatalf("remove helper: removed=%t enabled=%t err=%v", removed, c.Enabled(), err)
	}
}

func TestHelperRemovalBlockedWhileHelperOwnsChargeSession(t *testing.T) {
	d := newFakeAdapter(100)
	d.state.Backend = battery.BackendSMCInhibit
	d.state.CustomMin = 50
	d.state.Helper = "enabled"
	removed := false
	d.configureFn = func(enable, repair bool) error {
		removed = !enable && !repair
		return nil
	}
	c := battery.NewController(d, battery.Config{CustomMin: 50, HelperCheckSeconds: 10, MachineInfoTimeoutSeconds: 1}, true)
	c.LoadLimit(filepath.Join(t.TempDir(), "charge-limit.json"))
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 85}
	if err := c.ControlCharge("limit", 80, 100, b); err != nil || !d.state.Inhibited {
		t.Fatalf("set 80%%: inhibited=%v err=%v", d.state.Inhibited, err)
	}
	if err := c.ConfigureHelper(false, b); err == nil || removed {
		t.Fatalf("helper removed while it alone can release the inhibit: removed=%v err=%v", removed, err)
	}
}

func TestPanelTracksLowPowerApprovalWithoutChangingChargePolicy(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("only macOS exposes the low-power switch")
	}
	for _, enabled := range []bool{false, true} {
		d := newFakeAdapter(100)
		d.helperReg = "approval"
		c := battery.NewController(d, battery.Config{HelperCheckSeconds: 10}, enabled)
		s := battery.NewService(c, battery.ServiceDeps{
			CurrentBattery: func() metrics.Battery { return metrics.Battery{Present: true} },
		})
		if status, err := s.SetBatteryLowPower(true); err != nil || status != "approval" {
			t.Fatalf("first request: %q, %v", status, err)
		}
		d.helperReg = "enabled"
		panel := s.ChargePanel()
		if panel.LowPower == nil {
			t.Fatal("missing low-power switch")
		}
		if panel.Care.Helper != "enabled" || *panel.LowPower || panel.Care.ManagementEnabled != enabled {
			t.Errorf("management=%t, helper=%q, low power=%t", enabled, panel.Care.Helper, *panel.LowPower)
		}
		if d.probes != 0 || d.modeWrites != 0 || len(d.writes) != 0 || (!enabled && d.readCount != 0) {
			t.Error("reading approval must not wake the helper, change settings or read disabled charging policy")
		}
	}
}

func TestLowPowerModeThroughControllerInterface(t *testing.T) {
	path := filepath.Join(t.TempDir(), "battery-power-mode.json")
	b := metrics.Battery{Present: true, ExternalPower: false, Percent: 60}
	d := newFakeAdapter(100)
	d.batteryMode = battery.ModeHigh
	cfg := battery.Config{MachineInfoTimeoutSeconds: 1, HelperCheckSeconds: 10}
	c := battery.NewController(d, cfg, false)
	c.LoadPowerMode(path)

	// Enable Low Power Mode -> saves High Power restore target.
	if status, err := c.SetLowPower(true, b); err != nil || status != "" || d.batteryMode != battery.ModeLow {
		t.Fatalf("enable low power: status=%q mode=%d err=%v", status, d.batteryMode, err)
	}
	// Delayed activation: first live reading still reports false; must not lose restore target.
	d.lowPowerActive = false
	c.ObserveLowPower(b)
	d.lowPowerActive = true
	c.ObserveLowPower(b)

	// Restart controller from disk -> idempotent enable, no duplicate write.
	c2 := battery.NewController(d, cfg, false)
	c2.LoadPowerMode(path)
	if status, err := c2.SetLowPower(true, b); err != nil || status != "" || d.modeWrites != 1 {
		t.Fatalf("duplicate write on restart: status=%q writes=%d err=%v", status, d.modeWrites, err)
	}
	// Adapter write failure preserves restore target.
	d.modeWriteErr = battery.WriteFailed
	if _, err := c2.SetLowPower(false, b); err == nil {
		t.Fatal("lost write failure")
	}
	// Helper offline marks helper offline so next call asks for repair!
	d.modeWriteErr = battery.WriteOffline
	if _, err := c2.SetLowPower(false, b); err == nil {
		t.Fatal("expected offline error")
	}
	d.modeWriteErr = battery.WriteSaved
	if status, err := c2.SetLowPower(false, b); err != nil || status != "offline" {
		t.Fatalf("expected offline prompt after write offline: status=%q err=%v", status, err)
	}
	// Recover helper and disable Low Power -> restores High Power.
	d.helperReachable = true
	if err := c2.ConfigureHelper(true, b); err != nil {
		t.Fatal(err)
	}
	if status, err := c2.SetLowPower(false, b); err != nil || status != "" || d.batteryMode != battery.ModeHigh {
		t.Fatalf("restore high power: status=%q mode=%d err=%v", status, d.batteryMode, err)
	}
	// External override while on battery clears High Power restore target.
	if _, err := c2.SetLowPower(true, b); err != nil {
		t.Fatal(err)
	}
	d.lowPowerActive = true
	c2.ObserveLowPower(b)
	// Plugged-in observation must not clear restore target.
	d.lowPowerActive = false
	c2.ObserveLowPower(metrics.Battery{Present: true, ExternalPower: true})
	// Unplugged false observation indicates Control Center turned off Low Power.
	c2.ObserveLowPower(b)
	d.batteryMode = battery.ModeLow
	c3 := battery.NewController(d, cfg, false)
	c3.LoadPowerMode(path)
	if _, err := c3.SetLowPower(false, b); err != nil || d.batteryMode != battery.ModeAutomatic {
		t.Fatalf("restored stale mode %d after external override: %v", d.batteryMode, err)
	}
	// Plugged-in request is rejected.
	if _, err := c3.SetLowPower(true, metrics.Battery{Present: true, ExternalPower: true}); err == nil {
		t.Fatal("accepted low power toggle on AC power")
	}
}

func TestLowPowerModeRecoversCorruptSavedRestoreTarget(t *testing.T) {
	path := filepath.Join(t.TempDir(), "battery-power-mode.json")
	if err := os.WriteFile(path, []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := metrics.Battery{Present: true, ExternalPower: false, Percent: 60}
	d := newFakeAdapter(100)
	d.batteryMode = battery.ModeAutomatic
	c := battery.NewController(d, battery.Config{MachineInfoTimeoutSeconds: 1, HelperCheckSeconds: 10}, false)
	c.LoadPowerMode(path)
	if status, err := c.SetLowPower(true, b); err != nil || status != "" || d.batteryMode != battery.ModeLow {
		t.Fatalf("corrupt saved mode blocked Low Power Mode: status=%q mode=%d err=%v", status, d.batteryMode, err)
	}
	if raw, err := os.ReadFile(path); err != nil || strings.TrimSpace(string(raw)) != "0" {
		t.Fatalf("restore target not repaired: %q err=%v", raw, err)
	}
}

func TestTopUpEndRetriesAfterHelperOutage(t *testing.T) {
	d := newFakeAdapter(100)
	d.state.Backend = battery.BackendSMCInhibit
	d.state.CustomMin = 50
	d.state.Helper = "enabled"
	c := battery.NewController(d, battery.Config{CustomMin: 50, HelperCheckSeconds: 10, MachineInfoTimeoutSeconds: 1}, true)
	c.LoadLimit(filepath.Join(t.TempDir(), "charge-limit.json"))
	plugged := metrics.Battery{Present: true, ExternalPower: true, Percent: 85}
	unplugged := metrics.Battery{Present: true, ExternalPower: false, Percent: 85}
	if err := c.ControlCharge("limit", 80, 100, plugged); err != nil {
		t.Fatal(err)
	}
	if err := c.ControlCharge("topUp", 0, 80, plugged); err != nil || d.state.Inhibited {
		t.Fatalf("start Top Up: inhibited=%v err=%v", d.state.Inhibited, err)
	}
	d.offlineOn = true
	c.Sample(unplugged, false)
	if d.state.Inhibited {
		t.Fatal("Top Up ended while the helper was offline")
	}
	// A transient read failure must not cancel the pending retry.
	d.readErr = errors.New("transient read failure")
	c.Sample(unplugged, false)
	d.readErr = nil
	d.offlineOn = false
	d.helperReachable = true
	if err := c.ConfigureHelper(true, unplugged); err != nil {
		t.Fatal(err)
	}
	c.Sample(unplugged, false)
	if st := c.Policy(unplugged, 1, nil); !d.state.Inhibited || st.TopUpFrom != 0 || st.Error != "" {
		t.Fatalf("Top Up did not end after the helper returned: inhibited=%v st=%+v", d.state.Inhibited, st)
	}
}

func TestBackgroundSampleRetriesClearingReleasedSession(t *testing.T) {
	limitPath := filepath.Join(t.TempDir(), "charge-limit.json")
	d := newFakeAdapter(100)
	d.state.Backend = battery.BackendSMCInhibit
	d.state.CustomMin = 50
	d.state.Helper = "enabled"
	c := battery.NewController(d, battery.Config{CustomMin: 50}, true)
	c.LoadLimit(limitPath)
	below := metrics.Battery{Present: true, ExternalPower: true, Percent: 75}
	if err := c.ControlCharge("limit", 80, 100, below); err != nil {
		t.Fatal(err)
	}
	unblock := blockSavedLimit(t, limitPath)
	d.state.Inhibited = true // an external tool takes over while the disk rejects writes
	c.Sample(below, false)
	unblock()
	c.Sample(below, false)
	if raw, err := os.ReadFile(limitPath); err == nil && strings.Contains(string(raw), `"limit":80`) {
		t.Fatalf("released session stayed on disk after the disk recovered: %s", raw)
	}
}

func TestParseSystemCapacity(t *testing.T) {
	for text, want := range map[string]int{"94%": 94, "100 %": 100, "101%": 0, "0%": 0, "bad": 0} {
		v, err := battery.ParseSystemCapacity([]byte(`{"SPPowerDataType":[{},{"sppower_battery_health_info":{"sppower_battery_health_maximum_capacity":"` + text + `"}}]}`))
		if v != want || (err != nil) != (want == 0) {
			t.Errorf("%s: %d %v", text, v, err)
		}
	}
}

func TestAppEnergySharedReadAndCutoffs(t *testing.T) {
	cfg := battery.AppEnergyConfig{
		WindowSeconds:  30,
		RefreshSeconds: 10,
		MaxGroups:      1000,
		Thresholds:     []float64{10000, 20000, 35000},
		DefaultLevel:   1,
	}
	var cache battery.AppEnergyCache
	release := make(chan struct{})
	done := make(chan struct{})
	read := func(battery.AppEnergyConfig) ([]battery.EnergyApp, error) {
		<-release
		return []battery.EnergyApp{
			{Name: "A", Path: "/A.app", Impact: 20000},
			{Name: "B", Path: "/B.app", Impact: 20001},
			{Name: "C", Path: "/C.app", Impact: 10000},
			{Name: "D", Path: "/D.app", Impact: 35000},
			{Name: "B", Path: "/B.app", Impact: 35000.1},
		}, nil
	}
	get := func(level int) *battery.AppEnergyReport {
		return cache.Current(cfg, level, read, func() { close(done) })
	}
	if get(1) != nil || get(1) != nil {
		t.Fatal("pending reads must not return an empty report")
	}
	close(release)
	<-done
	for level, want := range []string{"BDA", "BD", "B"} {
		got := get(level)
		var names string
		for _, app := range got.Apps {
			names += app.Name
		}
		if names != want || got.Source != "macOS SystemStats" || got.Error != "" {
			t.Fatalf("level %d: %+v, want %q", level, got, want)
		}
	}
}

func TestChargeManagementOffKeepsEnergyReadOnly(t *testing.T) {
	d := newFakeAdapter(100)
	d.readErr = errors.New("must not be called")
	cfg := battery.Config{
		AppEnergy: battery.AppEnergyConfig{
			WindowSeconds:  30,
			RefreshSeconds: 10,
			MaxGroups:      1000,
			Thresholds:     []float64{10000, 20000, 35000},
			DefaultLevel:   1,
		},
	}
	c := battery.NewController(d, cfg, false)
	c.SeedAppEnergy(battery.AppEnergyReport{Source: "fixture", Apps: []battery.EnergyApp{}})
	st := c.Policy(metrics.Battery{Present: true, ExternalPower: true}, 1, nil)
	if st.ManagementEnabled || st.Energy == nil || st.Energy.Source != "fixture" || len(st.Levels) != 0 || st.Error != "" {
		t.Fatalf("disabled panel %+v", st)
	}
}

func TestBeginDisableAndRestoreCompensatesHardwareAndSavedTarget(t *testing.T) {
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 50}
	d := newFakeAdapter(100)
	limitPath := filepath.Join(t.TempDir(), "charge-limit.json")
	c := battery.NewController(d, battery.Config{}, true)
	c.LoadLimit(limitPath)

	if err := c.ControlCharge("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	if d.state.Limit != 80 {
		t.Fatalf("expected hardware limit 80, got %d", d.state.Limit)
	}

	changed, rollback, err := c.BeginDisableAndRestore()
	if err != nil || !changed || rollback == nil {
		t.Fatalf("BeginDisableAndRestore: changed=%v err=%v", changed, err)
	}
	if c.Enabled() || d.state.Limit != 100 {
		t.Fatalf("expected disabled & hardware restored to 100, enabled=%v limit=%d", c.Enabled(), d.state.Limit)
	}

	// Simulate preference rename failure -> rollback must restore enabled, hardware 80%, session original=100, and saved target!
	if err := rollback(); err != nil {
		t.Fatalf("rollback failed: %v", err)
	}
	if !c.Enabled() || d.state.Limit != 80 {
		t.Fatalf("expected enabled & hardware re-applied to 80, enabled=%v limit=%d", c.Enabled(), d.state.Limit)
	}
	st := c.Policy(b, 1, nil)
	if st.Original != 100 || st.Limit != 80 {
		t.Fatalf("expected session restored (original=100 limit=80), got %+v", st)
	}
	if raw, err := os.ReadFile(limitPath); err != nil || !strings.Contains(string(raw), `"limit":80`) {
		t.Fatalf("expected saved restart target restored on disk, raw=%q err=%v", string(raw), err)
	}

	// If hardware was modified externally before rollback, rollback must refuse to overwrite it and report error!
	_, rollback2, err := c.BeginDisableAndRestore()
	if err != nil {
		t.Fatal(err)
	}
	d.state.Limit = 90
	if err := rollback2(); err == nil {
		t.Fatal("expected rollback to fail when hardware limit was modified externally")
	}
	if d.state.Limit != 90 {
		t.Fatalf("rollback overwrote external hardware limit: %d", d.state.Limit)
	}
}

func TestBeginDisableAndRestoreCompensatesSMCInhibitHysteresisReadbackAndClose(t *testing.T) {
	d := newFakeAdapter(100)
	d.state.Backend = battery.BackendSMCInhibit
	d.state.CustomMin = 50
	d.state.Helper = "enabled"
	limitPath := filepath.Join(t.TempDir(), "charge-limit.json")
	c := battery.NewController(d, battery.Config{CustomMin: 50}, true)
	c.LoadLimit(limitPath)

	// Set 80% limit at 80% -> charging is inhibited. Then battery drops to 79% (still inside hysteresis band, inhibited remains true).
	if err := c.ControlCharge("limit", 80, 100, metrics.Battery{Present: true, ExternalPower: true, Percent: 80}); err != nil {
		t.Fatal(err)
	}
	if !d.state.Inhibited {
		t.Fatal("expected SMC charging inhibited at 80%")
	}
	c.Sample(metrics.Battery{Present: true, ExternalPower: true, Percent: 79}, false)
	if !d.state.Inhibited {
		t.Fatal("expected SMC charging to stay inhibited inside hysteresis band at 79%")
	}

	// Disable clears inhibit; rollback must restore inhibited=true (NOT false from percent=0!).
	changed, rollback, err := c.BeginDisableAndRestore()
	if err != nil || !changed || rollback == nil {
		t.Fatalf("BeginDisableAndRestore: changed=%v err=%v", changed, err)
	}
	if d.state.Inhibited {
		t.Fatal("expected inhibit cleared on disable")
	}
	if err := rollback(); err != nil {
		t.Fatalf("SMC inhibit rollback failed: %v", err)
	}
	if !d.state.Inhibited {
		t.Fatal("rollback lost SMC inhibit hysteresis state")
	}

	// If write succeeds during rollback but confirmation readback fails, ownership must remain recorded!
	_, rollbackReadback, err := c.BeginDisableAndRestore()
	if err != nil {
		t.Fatal(err)
	}
	// Inject readback failure after WriteInhibit succeeds by failing the 2nd ReadCharge inside rollback.
	d.readErrAfter = 1
	d.readCount = 0
	if err := rollbackReadback(); err == nil {
		t.Fatal("expected rollback readback error")
	}
	d.readErrAfter = 0
	st := c.Policy(metrics.Battery{Present: true, ExternalPower: true, Percent: 79}, 1, nil)
	if st.Limit != 80 || st.Original != 100 {
		t.Fatalf("rollback readback failure wiped ownership: got %+v", st)
	}

	// If controller is finished/closed before rollback runs, rollback must be a no-op and not touch hardware.
	_, rollbackClosed, err := c.BeginDisableAndRestore()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Finish(nil); err != nil {
		t.Fatal(err)
	}
	d.state.Inhibited = false
	if err := rollbackClosed(); err != nil {
		t.Fatalf("rollback after Finish returned error: %v", err)
	}
	if d.state.Inhibited || c.Enabled() {
		t.Fatalf("rollback after Finish resurrected controller: inhibited=%v enabled=%v", d.state.Inhibited, c.Enabled())
	}
}

func TestBeginDisableAndRestoreAbortsOnInitialReadFailureAndRespectsExternalOwnershipRelease(t *testing.T) {
	// Part A (R3-P2-01): If initial hardware read fails inside BeginDisableAndRestore,
	// it must abort immediately and NEVER proceed with an unverified snapshot.
	d1 := newFakeAdapter(100)
	d1.state.Backend = battery.BackendSMCInhibit
	d1.state.CustomMin = 50
	d1.state.Helper = "enabled"
	c1 := battery.NewController(d1, battery.Config{CustomMin: 50}, true)
	if err := c1.ControlCharge("limit", 80, 100, metrics.Battery{Present: true, ExternalPower: true, Percent: 80}); err != nil {
		t.Fatal(err)
	}
	if !d1.state.Inhibited {
		t.Fatal("expected inhibited=true at 80%")
	}
	d1.readErr = errors.New("transient smc read error")
	changed, rb, err := c1.BeginDisableAndRestore()
	if err == nil || changed || rb != nil {
		t.Fatalf("R3-P2-01: expected BeginDisableAndRestore to abort on initial read error, got changed=%v rb=%v err=%v", changed, rb != nil, err)
	}
	if !c1.Enabled() || !d1.state.Inhibited {
		t.Fatalf("R3-P2-01: failed initial read must preserve enabled and inhibited state, enabled=%v inhibited=%v", c1.Enabled(), d1.state.Inhibited)
	}

	// Part B (R4-P2-02): If user externally restored limit from 80% back to 100% before BeginDisableAndRestore
	// ran (before next poll), BeginDisableAndRestore must detect external ownership release BEFORE taking
	// any rollback snapshot so rollback NEVER overwrites the user's 100% back to 80%.
	d2 := newFakeAdapter(100)
	d2.state.CustomMin = 50
	d2.state.Helper = "enabled"
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 60}
	limitPath := filepath.Join(t.TempDir(), "charge-limit.json")
	c2 := battery.NewController(d2, battery.Config{CustomMin: 50}, true)
	c2.LoadLimit(limitPath)
	if err := c2.ControlCharge("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	if d2.state.Limit != 80 {
		t.Fatalf("expected hardware limit 80, got %d", d2.state.Limit)
	}
	writesBeforeExternal := len(d2.writes)
	// User externally resets charge limit back to 100% in System Settings without RockshinOps polling yet.
	d2.state.Limit = 100
	changed, rb, err = c2.BeginDisableAndRestore()
	if err != nil || !changed || rb == nil {
		t.Fatalf("BeginDisableAndRestore after external reset: changed=%v rb=%v err=%v", changed, rb != nil, err)
	}
	if len(d2.writes) != writesBeforeExternal {
		t.Fatalf("R4-P2-02: BeginDisableAndRestore must not write hardware after user already reclaimed ownership, writes=%v", d2.writes)
	}
	// Caller's preference rename fails and invokes rollback -> must restore enabled=true WITHOUT writing 80% back!
	if err := rb(); err != nil {
		t.Fatalf("rollback after external ownership release failed: %v", err)
	}
	if !c2.Enabled() {
		t.Fatal("expected controller re-enabled by rollback")
	}
	if d2.state.Limit != 100 || len(d2.writes) != writesBeforeExternal {
		t.Fatalf("R4-P2-02: rollback reclaimed externally released ownership! limit=%d writes=%v", d2.state.Limit, d2.writes)
	}
}

func TestBeginDisableRollbackRejectsExternalPostDisableChangesAndStaleGen(t *testing.T) {
	// Part A (R5 P2-13 · PowerUI): After BeginDisableAndRestore restores 80%->100%, if the user
	// externally sets 80% (matching prevApplied!) or starts a temporary top-up, rollback MUST fail,
	// MUST NOT touch hardware, and MUST NOT rewrite charge-limit.json.
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 60}
	d := newFakeAdapter(100)
	d.state.CustomMin = 50
	d.state.Helper = "enabled"
	limitPath := filepath.Join(t.TempDir(), "charge-limit.json")
	c := battery.NewController(d, battery.Config{CustomMin: 50}, true)
	c.LoadLimit(limitPath)
	if err := c.ControlCharge("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	changed, rb, err := c.BeginDisableAndRestore()
	if err != nil || !changed || rb == nil {
		t.Fatalf("BeginDisableAndRestore: changed=%v err=%v", changed, err)
	}
	// User externally sets 80% (same number as prevApplied!) in System Settings.
	d.state.Limit = 80
	writesBefore := len(d.writes)
	if err := rb(); err == nil {
		t.Fatal("R5-P2-13: rollback must reject external change even when external limit equals prevApplied")
	}
	if len(d.writes) != writesBefore {
		t.Fatalf("R5-P2-13: rollback wrote hardware despite external change: %v", d.writes)
	}
	// charge-limit.json must remain cleared (not rewritten with stale prevSaved!).
	raw, err := os.ReadFile(limitPath)
	if err == nil && strings.Contains(string(raw), `"limit":80`) {
		t.Fatalf("R5-P2-13: rollback rewrote stale charge-limit.json after external modification: %s", string(raw))
	}

	// Part B (R5 P2-13 · BackendSMCInhibit): After disable clears Inhibited=false, an external tool
	// turning Inhibited=true MUST cause rollback to reject instead of reclaiming ownership.
	dSMC := newFakeAdapter(100)
	dSMC.state.Backend = battery.BackendSMCInhibit
	dSMC.state.CustomMin = 50
	dSMC.state.Helper = "enabled"
	cSMC := battery.NewController(dSMC, battery.Config{CustomMin: 50}, true)
	if err := cSMC.ControlCharge("limit", 80, 100, metrics.Battery{Present: true, ExternalPower: true, Percent: 85}); err != nil {
		t.Fatal(err)
	}
	changed, rbSMC, err := cSMC.BeginDisableAndRestore()
	if err != nil || !changed || rbSMC == nil || dSMC.state.Inhibited {
		t.Fatalf("SMC BeginDisableAndRestore: changed=%v inhibited=%v err=%v", changed, dSMC.state.Inhibited, err)
	}
	dSMC.state.Inhibited = true
	inhibitsBefore := len(dSMC.inhibits)
	if err := rbSMC(); err == nil {
		t.Fatal("R5-P2-13: SMC inhibit rollback must detect external Inhibited=true change")
	}
	if len(dSMC.inhibits) != inhibitsBefore {
		t.Fatalf("R5-P2-13: SMC rollback wrote inhibit despite external change: %v", dSMC.inhibits)
	}

	// Part C (R5 P2-13 · stale generation): If SetEnabled(true) runs after BeginDisableAndRestore,
	// a stale rollback closure MUST be a no-op and not touch hardware.
	dGen := newFakeAdapter(100)
	dGen.state.CustomMin = 50
	dGen.state.Helper = "enabled"
	cGen := battery.NewController(dGen, battery.Config{CustomMin: 50}, true)
	if err := cGen.ControlCharge("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	_, rbStale, err := cGen.BeginDisableAndRestore()
	if err != nil || rbStale == nil {
		t.Fatal(err)
	}
	cGen.SetEnabled(true)
	writesBeforeStale := len(dGen.writes)
	if err := rbStale(); err != nil {
		t.Fatalf("stale rollback returned error: %v", err)
	}
	if len(dGen.writes) != writesBeforeStale {
		t.Fatalf("R5-P2-13: stale rollback wrote hardware after SetEnabled(true): %v", dGen.writes)
	}
}

func TestUncertainWriteReconciliationRecoversBothOutcomes(t *testing.T) {
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 60}

	// Case A (R5 P2-14): Restore write succeeds, readback fails, hardware actually STAYED at 80%.
	// Next BeginDisableAndRestore retry MUST still recognize active session and restore 80%->100%!
	dA := newFakeAdapter(100)
	dA.state.CustomMin = 50
	dA.state.Helper = "enabled"
	cA := battery.NewController(dA, battery.Config{CustomMin: 50}, true)
	if err := cA.ControlCharge("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	dA.ignore = true // simulate hardware staying at 80% even though WriteCharge returns nil
	dA.readErrAfter = 1
	dA.readCount = 0
	if _, _, err := cA.BeginDisableAndRestore(); err == nil {
		t.Fatal("expected readback error on first BeginDisableAndRestore")
	}
	// Recover readback and allow write to land: retry MUST restore hardware to 100%!
	dA.ignore = false
	dA.readErrAfter = 0
	changed, _, err := cA.BeginDisableAndRestore()
	if err != nil || !changed {
		t.Fatalf("R5-P2-14 Case A: retry BeginDisableAndRestore failed: changed=%v err=%v", changed, err)
	}
	if dA.state.Limit != 100 {
		t.Fatalf("R5-P2-14 Case A: retry skipped hardware restore after uncertain restore readback (limit=%d)", dA.state.Limit)
	}

	// Case B (R5 P2-14): Restore write succeeds, readback fails, hardware ACTUALLY changed to 100%.
	// Next Policy() reconciles uncertain write and cleanly releases ownership.
	dB := newFakeAdapter(100)
	dB.state.CustomMin = 50
	dB.state.Helper = "enabled"
	cB := battery.NewController(dB, battery.Config{CustomMin: 50}, true)
	if err := cB.ControlCharge("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	dB.readErrAfter = 1
	dB.readCount = 0
	if _, _, err := cB.BeginDisableAndRestore(); err == nil {
		t.Fatal("expected readback error on BeginDisableAndRestore")
	}
	dB.readErrAfter = 0
	stB := cB.Policy(b, 1, nil)
	if stB.Limit != 100 || stB.Original != 0 {
		t.Fatalf("R5-P2-14 Case B: expected reconciled ownership release at 100%%, got %+v", stB)
	}

	// Case C1 (R6 P1-03): DEFINITIVE write rejection (e.g. ROCChanged / user cancel / conflict) MUST NOT
	// enter uncertainWrite reconciliation or hijack a subsequent external tool's matching hardware change!
	dC1 := newFakeAdapter(100)
	dC1.state.CustomMin = 50
	dC1.state.Helper = "enabled"
	limitPathC1 := filepath.Join(t.TempDir(), "definitive-reject.json")
	cC1 := battery.NewController(dC1, battery.Config{CustomMin: 50}, true)
	cC1.LoadLimit(limitPathC1)
	dC1.deny = true
	if err := cC1.ControlCharge("limit", 80, 100, b); err == nil {
		t.Fatal("expected definitive rejection error")
	}
	// An external tool (e.g., System Settings / AlDente) sets hardware to 80%.
	dC1.state.Limit = 80
	dC1.deny = false
	stC1 := cC1.Policy(b, 1, nil)
	if stC1.Original != 0 || stC1.Limit != 80 {
		t.Fatalf("R6-P1-03 Case C1 (PowerUI): definitive rejection hijacked external 80%% limit: %+v", stC1)
	}
	writesBeforeQuitC1 := len(dC1.writes)
	if err := cC1.Finish(nil); err != nil {
		t.Fatalf("Finish after definitive rejection failed: %v", err)
	}
	if dC1.state.Limit != 80 || len(dC1.writes) != writesBeforeQuitC1 {
		t.Fatalf("R6-P1-03 Case C1 (PowerUI): Finish overwrote external 80%% limit after definitive rejection (limit=%d writes=%v)", dC1.state.Limit, dC1.writes)
	}
	if _, err := os.Stat(limitPathC1); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("R6-P1-03 Case C1: definitive rejection must not persist charge-limit.json (stat err=%v)", err)
	}

	// Same definitive-rejection guarantee for BackendSMCInhibit!
	dC1SMC := newFakeAdapter(100)
	dC1SMC.state.Backend = battery.BackendSMCInhibit
	dC1SMC.state.CustomMin = 50
	dC1SMC.state.Helper = "enabled"
	cC1SMC := battery.NewController(dC1SMC, battery.Config{CustomMin: 50}, true)
	dC1SMC.deny = true
	if err := cC1SMC.ControlCharge("limit", 80, 100, metrics.Battery{Present: true, ExternalPower: true, Percent: 85}); err == nil {
		t.Fatal("expected SMC definitive rejection error")
	}
	// External tool sets SMC inhibit=true.
	dC1SMC.state.Inhibited = true
	dC1SMC.deny = false
	stC1SMC := cC1SMC.Policy(metrics.Battery{Present: true, ExternalPower: true, Percent: 85}, 1, nil)
	if stC1SMC.Original != 0 {
		t.Fatalf("R6-P1-03 Case C1 (SMCInhibit): definitive rejection hijacked external inhibit: %+v", stC1SMC)
	}
	inhibitsBeforeC1 := len(dC1SMC.inhibits)
	if err := cC1SMC.Finish(nil); err != nil {
		t.Fatalf("SMC Finish after definitive rejection failed: %v", err)
	}
	if !dC1SMC.state.Inhibited || len(dC1SMC.inhibits) != inhibitsBeforeC1 {
		t.Fatalf("R6-P1-03 Case C1 (SMCInhibit): Finish overwrote external inhibit after definitive rejection")
	}

	// Case C2 (R6 P1-03 / R5 P2-14): Write SUCCEEDS on hardware then returns ErrWriteUncertain
	// (e.g. XPC timeout/interrupted reply). Next Policy()/Finish() MUST adopt ownership and restore 80%->100%!
	dC2 := newFakeAdapter(100)
	dC2.state.CustomMin = 50
	dC2.state.Helper = "enabled"
	cC2 := battery.NewController(dC2, battery.Config{CustomMin: 50}, true)
	dC2.uncertainErr = true
	if err := cC2.ControlCharge("limit", 80, 100, b); err == nil {
		t.Fatal("expected uncertain write error")
	}
	dC2.uncertainErr = false
	stC2 := cC2.Policy(b, 1, nil)
	if stC2.Limit != 80 || stC2.Original != 100 {
		t.Fatalf("R6-P1-03 Case C2: expected controller to adopt ownership after uncertain write landed, got %+v", stC2)
	}
	if err := cC2.Finish(nil); err != nil {
		t.Fatalf("Finish after adopted uncertain write failed: %v", err)
	}
	if dC2.state.Limit != 100 {
		t.Fatalf("R6-P1-03 Case C2: Finish did not restore adopted 80%% limit back to 100%% (got %d)", dC2.state.Limit)
	}

	// Case D (R5 P2-14): Changing 80%->70% has readback failure while hardware stayed at 80%.
	// Next Policy() MUST keep ownership at 80% (original=100) instead of dropping ownership!
	dD := newFakeAdapter(100)
	dD.state.CustomMin = 50
	dD.state.Helper = "enabled"
	cD := battery.NewController(dD, battery.Config{CustomMin: 50}, true)
	if err := cD.ControlCharge("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	dD.ignore = true
	dD.readErrAfter = 1
	dD.readCount = 0
	if err := cD.ControlCharge("limit", 70, 80, b); err == nil {
		t.Fatal("expected readback failure on 80->70")
	}
	dD.ignore = false
	dD.readErrAfter = 0
	stD := cD.Policy(b, 1, nil)
	if stD.Limit != 80 || stD.Original != 100 {
		t.Fatalf("R5-P2-14 Case D: lost ownership of 80%% session after uncertain 80->70 readback failure: %+v", stD)
	}

	// Case E (R6 P2-10): Normal Quit (Finish(nil)) writes 100% successfully but readback fails.
	// Reconciling via Policy()/Finish() MUST preserve charge-limit.json so next launch resumes 80%,
	// while explicit ControlCharge("restore") or BeginDisableAndRestore clears charge-limit.json!
	limitPathE := filepath.Join(t.TempDir(), "quit-preserve.json")
	dE := newFakeAdapter(100)
	dE.state.CustomMin = 50
	dE.state.Helper = "enabled"
	cE := battery.NewController(dE, battery.Config{CustomMin: 50}, true)
	cE.LoadLimit(limitPathE)
	if err := cE.ControlCharge("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	// Normal quit write lands at 100%, confirmation readback fails!
	dE.readErrAfter = 1
	dE.readCount = 0
	if err := cE.Finish(nil); err == nil {
		t.Fatal("expected Finish readback failure")
	}
	dE.readErrAfter = 0
	// Reconcile via Policy() then complete Finish(nil): ownership clears, hardware is 100%, saved limit STAYS 80%!
	stE := cE.Policy(b, 1, nil)
	if stE.Limit != 100 || stE.Original != 0 {
		t.Fatalf("R6-P2-10 Case E: expected reconciled 100%% release, got %+v", stE)
	}
	if err := cE.Finish(nil); err != nil {
		t.Fatalf("second Finish failed: %v", err)
	}
	rawE, err := os.ReadFile(limitPathE)
	if err != nil || !strings.Contains(string(rawE), `"limit":80`) {
		t.Fatalf("R6-P2-10 Case E: normal quit readback reconciliation cleared restart target! raw=%q err=%v", string(rawE), err)
	}
	// Next app launch resumes 80% automatically from charge-limit.json!
	cERestart := battery.NewController(dE, battery.Config{CustomMin: 50}, true)
	cERestart.LoadLimit(limitPathE)
	if got := cERestart.Sample(b, false); got != 80 || dE.state.Limit != 80 {
		t.Fatalf("R6-P2-10 Case E: restart failed to resume 80%% target: got=%d limit=%d", got, dE.state.Limit)
	}
	// Explicit user ControlCharge("restore") with readback failure + reconcile MUST clear charge-limit.json!
	dE.readErrAfter = 1
	dE.readCount = 0
	if err := cERestart.ControlCharge("restore", 0, 80, b); err == nil {
		t.Fatal("expected explicit restore readback failure")
	}
	dE.readErrAfter = 0
	_ = cERestart.Policy(b, 1, nil)
	rawCleared, err := os.ReadFile(limitPathE)
	if err == nil && strings.Contains(string(rawCleared), `"limit":80`) {
		t.Fatalf("R6-P2-10 Case E: explicit restore reconciliation failed to clear charge-limit.json: %s", string(rawCleared))
	}

	// SMC Inhibit normal quit readback failure ALSO preserves charge-limit.json!
	limitPathESMC := filepath.Join(t.TempDir(), "quit-preserve-smc.json")
	dESMC := newFakeAdapter(100)
	dESMC.state.Backend = battery.BackendSMCInhibit
	dESMC.state.CustomMin = 50
	dESMC.state.Helper = "enabled"
	cESMC := battery.NewController(dESMC, battery.Config{CustomMin: 50}, true)
	cESMC.LoadLimit(limitPathESMC)
	if err := cESMC.ControlCharge("limit", 80, 100, metrics.Battery{Present: true, ExternalPower: true, Percent: 85}); err != nil {
		t.Fatal(err)
	}
	dESMC.readErrAfter = 1
	dESMC.readCount = 0
	if err := cESMC.Finish(nil); err == nil {
		t.Fatal("expected SMC Finish readback failure")
	}
	dESMC.readErrAfter = 0
	if err := cESMC.Finish(nil); err != nil {
		t.Fatalf("SMC second Finish failed: %v", err)
	}
	rawESMC, err := os.ReadFile(limitPathESMC)
	if err != nil || !strings.Contains(string(rawESMC), `"limit":80`) {
		t.Fatalf("R6-P2-10 Case E (SMCInhibit): normal quit readback reconciliation cleared restart target! raw=%q err=%v", string(rawESMC), err)
	}
}

func TestSMCInhibitMidSessionExternalChangeReleasesOwnership(t *testing.T) {
	t.Run("write returns ErrPolicyChanged on maintenance toggle", func(t *testing.T) {
		limitPath := filepath.Join(t.TempDir(), "smc-inhibit-changed.json")
		d := newFakeAdapter(100)
		d.state.Backend = battery.BackendSMCInhibit
		d.state.CustomMin = 50
		d.state.Helper = "enabled"
		c := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c.LoadLimit(limitPath)

		// Start at 60% (< 80%), so inhibit is initially false.
		if err := c.ControlCharge("limit", 80, 100, metrics.Battery{Present: true, ExternalPower: true, Percent: 60}); err != nil {
			t.Fatal(err)
		}
		if d.state.Inhibited {
			t.Fatal("expected inhibited=false below 80%")
		}

		// Battery reaches 82%: maintenance write sees external tool mutated inhibit first -> ErrPolicyChanged!
		// R8-P2-11: Keep d.state.Inhibited=false before checking saved file and Policy() so Policy()'s
		// read-flip path CANNOT mask a missing immediate release inside Sample()!
		d.writeErr = battery.ErrPolicyChanged
		c.Sample(metrics.Battery{Present: true, ExternalPower: true, Percent: 82}, false)
		d.writeErr = nil

		// Assert persisted target was ALREADY cleared immediately by Sample() BEFORE Policy() is ever called!
		rawAfterSample, err := os.ReadFile(limitPath)
		if err != nil || strings.Contains(string(rawAfterSample), `"limit":80`) {
			t.Fatalf("R8-P2-11: Sample() did not immediately clear saved limit on ErrPolicyChanged: raw=%q err=%v", string(rawAfterSample), err)
		}
		// Even WITHOUT flipping d.state.Inhibited, Policy() must report Original==0 (immediate release, not read-flip!).
		st := c.Policy(metrics.Battery{Present: true, ExternalPower: true, Percent: 82}, 1, nil)
		if st.Original != 0 {
			t.Fatalf("R7-P1-04 / R8-P2-11: expected immediate ownership release inside Sample(), got %+v", st)
		}
		d.state.Inhibited = true
		inhibitsBeforeFinish := len(d.inhibits)
		if err := c.Finish(nil); err != nil {
			t.Fatalf("Finish failed: %v", err)
		}
		if len(d.inhibits) != inhibitsBeforeFinish || !d.state.Inhibited {
			t.Fatalf("R7-P1-04: Finish overwrote external SMC inhibit! inhibits=%d->%d inhibited=%v", inhibitsBeforeFinish, len(d.inhibits), d.state.Inhibited)
		}
	})

	t.Run("external inhibit flip observed on read releases ownership", func(t *testing.T) {
		limitPath := filepath.Join(t.TempDir(), "smc-inhibit-readflip.json")
		d := newFakeAdapter(100)
		d.state.Backend = battery.BackendSMCInhibit
		d.state.CustomMin = 50
		d.state.Helper = "enabled"
		c := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c.LoadLimit(limitPath)

		if err := c.ControlCharge("limit", 80, 100, metrics.Battery{Present: true, ExternalPower: true, Percent: 85}); err != nil {
			t.Fatal(err)
		}
		if !d.state.Inhibited {
			t.Fatal("expected inhibited=true at 85%")
		}

		// External tool clears inhibit behind our back.
		d.state.Inhibited = false
		st := c.Policy(metrics.Battery{Present: true, ExternalPower: true, Percent: 85}, 1, nil)
		if st.Original != 0 || st.Limit != 100 {
			t.Fatalf("R7-P1-04: expected ownership released after external inhibit flip, got %+v", st)
		}
		writesBeforeFinish := len(d.writes)
		if err := c.Finish(nil); err != nil {
			t.Fatalf("Finish failed: %v", err)
		}
		if len(d.writes) != writesBeforeFinish {
			t.Fatalf("R7-P1-04: Finish wrote hardware after releasing ownership: %v", d.writes)
		}
	})
}

func TestRestartNeverHijacksExternalLimitAfterCleanQuitOrPolicyChanged(t *testing.T) {
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 60}

	t.Run("clean quit then external tool sets same limit while app closed", func(t *testing.T) {
		limitPath := filepath.Join(t.TempDir(), "clean-quit-external.json")
		d := newFakeAdapter(100)
		d.state.CustomMin = 50
		d.state.Helper = "enabled"
		c1 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c1.LoadLimit(limitPath)
		if err := c1.ControlCharge("limit", 80, 100, b); err != nil {
			t.Fatal(err)
		}
		if err := c1.Finish(nil); err != nil {
			t.Fatal(err)
		}
		if d.state.Limit != 100 {
			t.Fatalf("expected hardware restored to 100 on clean quit, got %d", d.state.Limit)
		}

		// While app is closed, external tool independently sets hardware to 80%.
		d.state.Limit = 80
		c2 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c2.LoadLimit(limitPath)
		c2.Sample(b, false)
		st := c2.Policy(b, 1, nil)
		if st.Original != 0 || st.Limit != 80 {
			t.Fatalf("R7-P1-05: hijacked external 80%% limit after clean quit! got %+v", st)
		}
		writesBefore := len(d.writes)
		if err := c2.Finish(nil); err != nil {
			t.Fatal(err)
		}
		if len(d.writes) != writesBefore || d.state.Limit != 80 {
			t.Fatalf("R7-P1-05: Finish overwrote external 80%% limit! limit=%d writes=%v", d.state.Limit, d.writes)
		}
	})

	t.Run("resume write hits ErrPolicyChanged then Launch 3 must not hijack external limit (both Restored=false and Restored=true)", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			cleanEnd bool
		}{
			{name: "active-session-crash-Restored=false", cleanEnd: false},
			{name: "clean-quit-Restored=true", cleanEnd: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				limitPath := filepath.Join(t.TempDir(), "resume-policy-changed.json")
				d := newFakeAdapter(100)
				d.state.Backend = battery.BackendPowerUI
				d.state.CustomMin = 50
				d.state.Helper = "enabled"
				c1 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
				c1.LoadLimit(limitPath)
				if err := c1.ControlCharge("limit", 80, 100, b); err != nil {
					t.Fatal(err)
				}
				if tc.cleanEnd {
					if err := c1.Finish(nil); err != nil {
						t.Fatal(err)
					}
				} else {
					// Simulate crash/kill (no Finish -> saved file has Restored=false) while hardware reset to 100% before Launch 2!
					d.state.Limit = 100
				}

				// Launch 2: hardware starts at 100%, resume tries to write 80%, concurrently external tool sets 80% -> ErrPolicyChanged.
				d.writeErr = battery.ErrPolicyChanged
				c2 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
				c2.LoadLimit(limitPath)
				c2.Sample(b, false)
				d.writeErr = nil

				// R8-P2-11: Directly inspect saved file on disk IMMEDIATELY after Launch 2 Sample()!
				rawAfterL2, err := os.ReadFile(limitPath)
				if err != nil || strings.Contains(string(rawAfterL2), `"limit":80`) {
					t.Fatalf("R8-P2-11 (%s): Launch 2 failed to clear saved file on ErrPolicyChanged: raw=%q err=%v", tc.name, string(rawAfterL2), err)
				}

				d.state.Limit = 80 // external tool's limit
				// Launch 3: saved target MUST have been cleared so Launch 3 does NOT hijack external 80%!
				c3 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
				c3.LoadLimit(limitPath)
				c3.Sample(b, false)
				st := c3.Policy(b, 1, nil)
				if st.Original != 0 || st.Limit != 80 {
					t.Fatalf("R7-P1-05 (%s): Launch 3 hijacked external 80%% after Launch 2 ErrPolicyChanged! got %+v", tc.name, st)
				}
				writesBefore := len(d.writes)
				if err := c3.Finish(nil); err != nil {
					t.Fatal(err)
				}
				if len(d.writes) != writesBefore || d.state.Limit != 80 {
					t.Fatalf("R7-P1-05 (%s): Launch 3 Finish overwrote external 80%%! limit=%d", tc.name, d.state.Limit)
				}
			})
		}
	})
}

// A directory in place of the saved limit forces the final rename to fail on all platforms.
func blockSavedLimit(t *testing.T, path string) func() {
	t.Helper()
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".saved", path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBatteryR8HardeningPartialWriteInFlightTimeoutSMCBaselineAndPersistence(t *testing.T) {
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 75}

	t.Run("R8-P1-06 & N-P1-04 firmware partial write retains original 80% without ever replaying dirty 100% on restart", func(t *testing.T) {
		limitPath := filepath.Join(t.TempDir(), "partial-fw.json")
		d := newFakeAdapter(80)
		d.state.Backend = battery.BackendSMCFirmware
		d.state.CustomMin = 50
		d.state.Helper = "enabled"
		c := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c.LoadLimit(limitPath)

		// User changes 80% -> 65%: helper disables bfF0 (hardware now reads 100%), bfE0 fails, rollback fails -> ErrPartialWrite!
		d.writeFn = func(before battery.Care, n int, temporary bool) error {
			d.state.Limit = 100 // dirty intermediate state (bfF0=0 written before failure)
			return errors.Join(battery.ErrPartialWrite, battery.ErrWriteUncertain)
		}
		if err := c.ControlCharge("limit", 65, 80, b); !errors.Is(err, battery.ErrPartialWrite) {
			t.Fatalf("expected ErrPartialWrite, got %v", err)
		}
		d.writeFn = nil

		// Next read reconciles the dirty intermediate 100%: MUST retain Original=80 and surface error!
		st := c.Policy(b, 1, nil)
		if st.Original != 80 || st.Limit != 100 || st.Error == "" {
			t.Fatalf("R8-P1-06: expected Original=80 retained after partial write, got %+v", st)
		}
		// Quit Finish(nil) MUST automatically restore original 80%!
		if err := c.Finish(nil); err != nil {
			t.Fatalf("Finish restore after partial write failed: %v", err)
		}
		if d.state.Limit != 80 {
			t.Fatalf("R8-P1-06: Finish failed to restore original 80%% after partial write! got %d", d.state.Limit)
		}

		// N-P1-04: Next launch MUST NOT replay dirty intermediate 100% as a user target!
		writesBeforeL2 := len(d.writes)
		c2 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c2.LoadLimit(limitPath)
		c2.Sample(b, false)
		st2 := c2.Policy(b, 1, nil)
		if len(d.writes) != writesBeforeL2 || d.state.Limit != 80 || st2.Original != 0 || st2.Limit != 80 {
			t.Fatalf("N-P1-04: Launch 2 replayed failed partial-write 100%%! writes=%d->%d limit=%d st=%+v", writesBeforeL2, len(d.writes), d.state.Limit, st2)
		}

		// N-P1-04 crash variant: if process crashed while dirty 100% was still on hardware, Launch 2 reclaims restore
		// responsibility (Original=80) without auto-writing anything, and Finish restores 80%.
		crashPath := filepath.Join(t.TempDir(), "partial-fw-crash.json")
		dCrash := newFakeAdapter(80)
		dCrash.state.Backend = battery.BackendSMCFirmware
		dCrash.state.CustomMin = 50
		dCrash.state.Helper = "enabled"
		cCrash1 := battery.NewController(dCrash, battery.Config{CustomMin: 50}, true)
		cCrash1.LoadLimit(crashPath)
		dCrash.writeFn = func(before battery.Care, n int, temporary bool) error {
			dCrash.state.Limit = 100
			return errors.Join(battery.ErrPartialWrite, battery.ErrWriteUncertain)
		}
		_ = cCrash1.ControlCharge("limit", 65, 80, b)
		dCrash.writeFn = nil
		_ = cCrash1.Policy(b, 1, nil) // persists Partial=true record

		writesBeforeCrashL2 := len(dCrash.writes)
		cCrash2 := battery.NewController(dCrash, battery.Config{CustomMin: 50}, true)
		cCrash2.LoadLimit(crashPath)
		cCrash2.Sample(b, false)
		stCrash2 := cCrash2.Policy(b, 1, nil)
		if len(dCrash.writes) != writesBeforeCrashL2 || stCrash2.Original != 80 || stCrash2.Limit != 100 {
			t.Fatalf("N-P1-04 crash: expected reclaimed restore responsibility (Original=80, Limit=100, 0 writes), got writes=%d->%d st=%+v", writesBeforeCrashL2, len(dCrash.writes), stCrash2)
		}
		if err := cCrash2.Finish(nil); err != nil || dCrash.state.Limit != 80 {
			t.Fatalf("N-P1-04 crash: Finish did not restore original 80%%! err=%v limit=%d", err, dCrash.state.Limit)
		}
	})

	t.Run("R8-P1-07 & N-P2-02 XPC timeout blocks Finish/Disable while in-flight, recovers helperLink health on probe, and catches late write", func(t *testing.T) {
		limitPath := filepath.Join(t.TempDir(), "inflight-timeout.json")
		// Leave d.state.Helper empty so real helperLink health caching is exercised (N-P2-02)!
		d := newFakeAdapter(100)
		d.state.Backend = battery.BackendSMCFirmware
		d.state.CustomMin = 50
		d.state.Helper = ""
		d.helperReg = "enabled"
		helperBusy := true
		d.probeFn = func(int) bool {
			if helperBusy {
				return false
			}
			// Late write completed just as the serial queue drained!
			d.state.Limit = 75
			return true
		}
		c := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c.LoadLimit(limitPath)

		d.writeErr = errors.Join(battery.ErrHelperOffline, battery.ErrWriteInFlight, battery.ErrWriteUncertain)
		if err := c.ControlCharge("limit", 75, 100, b); !errors.Is(err, battery.ErrWriteInFlight) {
			t.Fatalf("expected ErrWriteInFlight, got %v", err)
		}
		d.writeErr = nil

		// While helper serial queue is still busy (ProbeHelper returns false, c.original == 0):
		// BOTH Finish(nil) AND BeginDisableAndRestore() MUST fail (refusing to close/disable)!
		if err := c.Finish(nil); err == nil {
			t.Fatal("R8-P1-07: Finish() succeeded while XPC write was still in-flight!")
		}
		if changed, _, err := c.BeginDisableAndRestore(); err == nil || changed {
			t.Fatalf("R8-P1-07: BeginDisableAndRestore() succeeded while XPC write was still in-flight! changed=%v err=%v", changed, err)
		}
		if !c.Enabled() {
			t.Fatal("R8-P1-07: Controller became disabled after blocked BeginDisableAndRestore")
		}

		// Forced OS session exit persists non-replayable Partial+InFlight record for next launch recovery.
		if err := c.PersistPendingOnForcedExit(); err != nil {
			t.Fatalf("PersistPendingOnForcedExit failed unexpectedly: %v", err)
		}

		// Now helper finishes late write (75%) and serial queue drains (ProbeHelper returns true).
		// N-P2-02: helperLink health MUST recover from "offline" back to "enabled" so SMC restore succeeds!
		helperBusy = false
		st2 := c.Policy(b, 1, nil)
		if st2.Original != 100 || st2.Limit != 75 || st2.Helper != "enabled" {
			t.Fatalf("R8-P1-07 & N-P2-02: late write lost ownership or helper stayed offline! got %+v", st2)
		}
		// Finish MUST succeed (not blocked by stale offline health!) and restore 100%!
		if err := c.Finish(nil); err != nil || d.state.Limit != 100 {
			t.Fatalf("R8-P1-07 & N-P2-02: Finish did not restore late write! err=%v limit=%d", err, d.state.Limit)
		}
	})

	t.Run("R10-P1-1 forced-exit PersistPendingOnForcedExit survives restart before late helper write lands and propagates disk error", func(t *testing.T) {
		limitPath := filepath.Join(t.TempDir(), "forced-exit-inflight.json")
		d := newFakeAdapter(100)
		d.state.Backend = battery.BackendSMCFirmware
		d.state.CustomMin = 50
		d.state.Helper = ""
		d.helperReg = "enabled"
		helperBusy := true
		d.probeFn = func(int) bool {
			if helperBusy {
				return false
			}
			// Old helper finishes its queued 75% write right as the serial queue drains!
			d.state.Limit = 75
			return true
		}

		// Controller 1: request 75% -> XPC timeout leaves write in-flight in helper serial queue.
		c1 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c1.LoadLimit(limitPath)
		d.writeErr = errors.Join(battery.ErrHelperOffline, battery.ErrWriteInFlight, battery.ErrWriteUncertain)
		if err := c1.ControlCharge("limit", 75, 100, b); !errors.Is(err, battery.ErrWriteInFlight) {
			t.Fatalf("expected ErrWriteInFlight, got %v", err)
		}
		d.writeErr = nil

		// First prove PersistPendingOnForcedExit propagates disk write failures rather than ignoring them.
		if err := os.Mkdir(limitPath, 0700); err != nil {
			t.Fatal(err)
		}
		if err := c1.PersistPendingOnForcedExit(); err == nil {
			t.Fatal("R10-P1-1: PersistPendingOnForcedExit swallowed disk write error")
		}
		if err := os.Remove(limitPath); err != nil {
			t.Fatal(err)
		}
		// Now persist cleanly on forced exit / user-confirmed quit anyway.
		if err := c1.PersistPendingOnForcedExit(); err != nil {
			t.Fatalf("PersistPendingOnForcedExit failed: %v", err)
		}

		// Controller 2 restarts BEFORE the old helper finishes! Hardware still reads 100%, ProbeHelper=false.
		// Controller 2 MUST NOT clear charge-limit.json while helper queue is undrained!
		c2 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c2.LoadLimit(limitPath)
		c2.Sample(b, false)
		rawBeforeDrain, err := os.ReadFile(limitPath)
		if err != nil || !strings.Contains(string(rawBeforeDrain), `"inFlight":true`) {
			t.Fatalf("R10-P1-1: restart cleared InFlight Partial record before helper queue drained! raw=%q err=%v", string(rawBeforeDrain), err)
		}

		// Release the old helper -> late write lands at 75% and ProbeHelper succeeds.
		// Controller 2 MUST now reclaim restore ownership (Original=100, Limit=75) and restore 100% on Finish!
		helperBusy = false
		c2.Sample(b, false)
		st2 := c2.Policy(b, 1, nil)
		if st2.Original != 100 || st2.Limit != 75 {
			t.Fatalf("R10-P1-1: restarted controller lost restore responsibility for late helper write! st=%+v", st2)
		}
		if err := c2.Finish(nil); err != nil || d.state.Limit != 100 {
			t.Fatalf("R10-P1-1: Finish did not restore original 100%% after late helper write! err=%v limit=%d", err, d.state.Limit)
		}
	})

	t.Run("R10-P1-2 in-flight XPC write blocks Finish and Disable even when aggregate read already matches target", func(t *testing.T) {
		limitPath := filepath.Join(t.TempDir(), "inflight-target-match.json")
		d := newFakeAdapter(100)
		d.state.Backend = battery.BackendSMCInhibit
		d.state.CustomMin = 50
		d.state.Helper = ""
		d.helperReg = "enabled"
		helperBusy := true
		d.probeFn = func(int) bool { return !helperBusy }

		// Simulate CH0B already written (aggregate Inhibited=true matches target) while CH0C/rollback is still blocked in helper!
		d.inhibitFn = func(inhibit bool) error {
			d.state.Inhibited = inhibit
			return errors.Join(battery.ErrHelperOffline, battery.ErrWriteInFlight, battery.ErrWriteUncertain)
		}
		c := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c.LoadLimit(limitPath)
		b85 := metrics.Battery{Present: true, ExternalPower: true, Percent: 85}
		if err := c.ControlCharge("limit", 80, 100, b85); !errors.Is(err, battery.ErrWriteInFlight) {
			t.Fatalf("expected ErrWriteInFlight, got %v", err)
		}
		d.inhibitFn = nil

		// Hardware aggregate read ALREADY reports Inhibited=true (matches target!), yet helper queue is still busy!
		if !d.state.Inhibited {
			t.Fatal("test setup expected aggregate Inhibited=true")
		}
		if err := c.Finish(nil); err == nil {
			t.Fatal("R10-P1-2: Finish() bypassed ProbeHelper and succeeded while CH0B/CH0C write was still in-flight!")
		}
		if changed, _, err := c.BeginDisableAndRestore(); err == nil || changed {
			t.Fatalf("R10-P1-2: BeginDisableAndRestore() bypassed ProbeHelper while write was still in-flight! changed=%v err=%v", changed, err)
		}

		// Once helper serial queue drains (ProbeHelper returns true), Finish MUST restore Inhibited=false cleanly.
		helperBusy = false
		if err := c.Finish(nil); err != nil || d.state.Inhibited {
			t.Fatalf("R10-P1-2: Finish failed after helper drained! err=%v inhibited=%v", err, d.state.Inhibited)
		}
	})

	t.Run("R10-P1-5 two-phase write-ahead crash before hardware restore preserves Partial restore ownership", func(t *testing.T) {
		limitPath := filepath.Join(t.TempDir(), "partial-two-phase-crash.json")
		d := newFakeAdapter(80)
		d.state.Backend = battery.BackendSMCFirmware
		d.state.CustomMin = 50
		d.state.Helper = "enabled"
		c1 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c1.LoadLimit(limitPath)

		// Produce Partial=true record (Original=80, dirty intermediate Limit=100).
		d.writeFn = func(before battery.Care, n int, temporary bool) error {
			d.state.Limit = 100
			return errors.Join(battery.ErrPartialWrite, battery.ErrWriteUncertain)
		}
		_ = c1.ControlCharge("limit", 65, 80, b)
		d.writeFn = nil
		_ = c1.Policy(b, 1, nil)

		// During Finish(), capture the exact on-disk file right BEFORE hardware restore mutates d.state.Limit
		// to simulate a hard SIGKILL / power loss between phase-1 disk write and phase-2 hardware write!
		var preHardwareFile []byte
		d.writeFn = func(before battery.Care, n int, temporary bool) error {
			var rerr error
			preHardwareFile, rerr = os.ReadFile(limitPath)
			if rerr != nil {
				return rerr
			}
			// Simulate process killed before hardware write lands (do not mutate d.state.Limit).
			return errors.New("simulated crash before hardware write")
		}
		_ = c1.Finish(nil)
		d.writeFn = nil
		if len(preHardwareFile) == 0 {
			t.Fatal("test setup did not capture pre-hardware charge-limit.json")
		}
		if !strings.Contains(string(preHardwareFile), `"restoring":true`) || strings.Contains(string(preHardwareFile), `"restored":true`) {
			t.Fatalf("R10-P1-5: phase-1 write-ahead must mark restoring=true and NOT restored=true before hardware restore! got %s", string(preHardwareFile))
		}

		// Launch 2 boots with that exact pre-hardware file and hardware still stuck at dirty 100%!
		crashFile := filepath.Join(t.TempDir(), "crashed-partial.json")
		if err := os.WriteFile(crashFile, preHardwareFile, 0o600); err != nil {
			t.Fatal(err)
		}
		c2 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c2.LoadLimit(crashFile)
		c2.Sample(b, false)
		st2 := c2.Policy(b, 1, nil)
		if st2.Original != 80 || st2.Limit != 100 {
			t.Fatalf("R10-P1-5: crash after phase-1 write-ahead lost Partial restore responsibility! got %+v", st2)
		}
		if err := c2.Finish(nil); err != nil || d.state.Limit != 80 {
			t.Fatalf("R10-P1-5: Finish on Launch 2 did not restore original 80%%! err=%v limit=%d", err, d.state.Limit)
		}
	})

	t.Run("R8-P1-10 SMC clean quit then external inhibit on while closed must not be cleared on restart", func(t *testing.T) {
		limitPath := filepath.Join(t.TempDir(), "smc-quit-ext-inhibit.json")
		d := newFakeAdapter(100)
		d.state.Backend = battery.BackendSMCInhibit
		d.state.CustomMin = 50
		d.state.Helper = "enabled"
		c1 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c1.LoadLimit(limitPath)
		if err := c1.ControlCharge("limit", 80, 100, metrics.Battery{Present: true, ExternalPower: true, Percent: 85}); err != nil {
			t.Fatal(err)
		}
		if err := c1.Finish(nil); err != nil || d.state.Inhibited {
			t.Fatalf("clean quit failed: err=%v inhibited=%v", err, d.state.Inhibited)
		}

		// While RockshinOps is closed, an external tool enables SMC inhibit.
		d.state.Inhibited = true
		inhibitsBefore := len(d.inhibits)
		c2 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c2.LoadLimit(limitPath)
		// Relaunch at 75% (< 80%): MUST NOT disable external tool's inhibit!
		c2.Sample(b, false)
		if len(d.inhibits) != inhibitsBefore || !d.state.Inhibited {
			t.Fatalf("R8-P1-10 Path A: restart turned off external SMC inhibit! inhibits=%d->%d inhibited=%v", inhibitsBefore, len(d.inhibits), d.state.Inhibited)
		}
	})

	t.Run("R8-P1-10 SMC update handoff preserves inhibit baseline and detects external change", func(t *testing.T) {
		d := newFakeAdapter(100)
		d.state.Backend = battery.BackendSMCInhibit
		d.state.CustomMin = 50
		d.state.Helper = "enabled"
		c1 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		if err := c1.ControlCharge("limit", 80, 100, metrics.Battery{Present: true, ExternalPower: true, Percent: 85}); err != nil {
			t.Fatal(err)
		}
		var handed battery.Handoff
		if err := c1.Finish(func(h battery.Handoff) error {
			handed = h
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if handed.Backend != battery.BackendSMCInhibit || !handed.InhibitKnown || !handed.LastInhibited {
			t.Fatalf("R8-P1-10 Path B: handoff missing SMC inhibit baseline: %+v", handed)
		}

		// External tool flips inhibit to false while update restarts.
		d.state.Inhibited = false
		c2 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		if !c2.ResumeHandoff(handed, nil) {
			t.Fatal("ResumeHandoff returned false")
		}
		st := c2.Policy(metrics.Battery{Present: true, ExternalPower: true, Percent: 85}, 1, nil)
		if st.Original != 0 || st.Limit != 100 {
			t.Fatalf("R8-P1-10 Path B: new process failed to relinquish ownership after external SMC inhibit change during update: %+v", st)
		}
	})

	t.Run("R8-P1-11 & N-P2-03 Finish persistence write-ahead (Windows-safe), ownership-loss guard, manual restore pending clear, and legacy v0 isolation", func(t *testing.T) {
		dir := t.TempDir()
		limitPath := filepath.Join(dir, "charge-limit.json")
		d := newFakeAdapter(100)
		d.state.Backend = battery.BackendPowerUI
		d.state.CustomMin = 50
		d.state.Helper = "enabled"
		c1 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c1.LoadLimit(limitPath)
		if err := c1.ControlCharge("limit", 80, 100, b); err != nil {
			t.Fatal(err)
		}
		unblock := blockSavedLimit(t, limitPath)
		writesBefore := len(d.writes)
		if err := c1.Finish(nil); err == nil {
			t.Fatal("R8-P1-11 Path A: Finish silently succeeded despite persistence failure!")
		}
		if len(d.writes) != writesBefore || d.state.Limit != 80 {
			t.Fatalf("N-P2-03: hardware was mutated despite write-ahead persistence failure! writes=%d->%d limit=%d", writesBefore, len(d.writes), d.state.Limit)
		}
		// Remove blocker and verify clean Finish now succeeds and writes Restored:true.
		unblock()
		if err := c1.Finish(nil); err != nil {
			t.Fatalf("Finish after removing persistence blocker failed: %v", err)
		}

		// R8-P1-11 ownership loss during Finish: when hardware write hits ErrPolicyChanged, outer restoreSessionLocked
		// MUST NOT write prevSaved back onto disk!
		lostPath := filepath.Join(t.TempDir(), "lost-ownership.json")
		dLost := newFakeAdapter(100)
		dLost.state.Backend = battery.BackendSMCInhibit
		dLost.state.CustomMin = 50
		dLost.state.Helper = "enabled"
		cLost := battery.NewController(dLost, battery.Config{CustomMin: 50}, true)
		cLost.LoadLimit(lostPath)
		if err := cLost.ControlCharge("limit", 80, 100, metrics.Battery{Present: true, ExternalPower: true, Percent: 85}); err != nil {
			t.Fatal(err)
		}
		dLost.writeErr = battery.ErrPolicyChanged
		if err := cLost.Finish(nil); !errors.Is(err, battery.ErrPolicyChanged) {
			t.Fatalf("expected ErrPolicyChanged on Finish, got %v", err)
		}
		rawLost, err := os.ReadFile(lostPath)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(rawLost), `"limit":80`) {
			t.Fatalf("R8-P1-11: outer Finish resurrected active saved limit after ErrPolicyChanged! raw=%q", string(rawLost))
		}

		// R8-P1-11 manual restore persistence failure sets pendingClearSaved so subsequent Finish refuses until cleared!
		manDir := t.TempDir()
		manPath := filepath.Join(manDir, "manual-restore.json")
		dMan := newFakeAdapter(100)
		dMan.state.Backend = battery.BackendPowerUI
		dMan.state.CustomMin = 50
		dMan.state.Helper = "enabled"
		cMan := battery.NewController(dMan, battery.Config{CustomMin: 50}, true)
		cMan.LoadLimit(manPath)
		if err := cMan.ControlCharge("limit", 80, 100, b); err != nil {
			t.Fatal(err)
		}
		unblockManual := blockSavedLimit(t, manPath)
		if err := cMan.ControlCharge("restore", 0, 80, b); err == nil {
			t.Fatal("expected manual restore to report persistence failure")
		}
		if err := cMan.Finish(nil); err == nil {
			t.Fatal("R8-P1-11: Finish succeeded even though manual restore failed to clear charge-limit.json!")
		}
		unblockManual()
		if err := cMan.Finish(nil); err != nil {
			t.Fatalf("Finish after clearing blocker failed: %v", err)
		}
		rawMan, err := os.ReadFile(manPath)
		if err != nil || strings.Contains(string(rawMan), `"limit":80`) {
			t.Fatalf("expected cleared saved file after retry Finish, raw=%q err=%v", string(rawMan), err)
		}

		// Path B: Legacy v0 record (no version, no restored) when hardware is already at 80% (external tool).
		legacyPath := filepath.Join(t.TempDir(), "legacy-limit.json")
		if err := os.WriteFile(legacyPath, []byte(`{"backend":"powerui","original":100,"limit":80}`), 0o600); err != nil {
			t.Fatal(err)
		}
		dLegacy := newFakeAdapter(80)
		dLegacy.state.Backend = battery.BackendPowerUI
		dLegacy.state.CustomMin = 50
		dLegacy.state.Helper = "enabled"
		cLegacy := battery.NewController(dLegacy, battery.Config{CustomMin: 50}, true)
		cLegacy.LoadLimit(legacyPath)
		cLegacy.Sample(b, false)
		st := cLegacy.Policy(b, 1, nil)
		if st.Original != 0 || st.Limit != 80 {
			t.Fatalf("R8-P1-11 Path B: legacy v0 record hijacked external 80%% limit! got %+v", st)
		}
		writesBeforeLegacy := len(dLegacy.writes)
		if err := cLegacy.Finish(nil); err != nil || len(dLegacy.writes) != writesBeforeLegacy || dLegacy.state.Limit != 80 {
			t.Fatalf("R8-P1-11 Path B: Finish overwrote external 80%% after legacy record! err=%v writes=%d->%d limit=%d", err, writesBeforeLegacy, len(dLegacy.writes), dLegacy.state.Limit)
		}
	})

	t.Run("N-P1-06 auto-ending Top Up updates persisted SMC inhibit baseline so crash recovery keeps ownership", func(t *testing.T) {
		limitPath := filepath.Join(t.TempDir(), "topup-end-smc.json")
		d := newFakeAdapter(100)
		d.state.Backend = battery.BackendSMCInhibit
		d.state.CustomMin = 50
		d.state.Helper = "enabled"
		c1 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c1.LoadLimit(limitPath)

		// Set 80% at 85% battery -> Inhibited=true.
		if err := c1.ControlCharge("limit", 80, 100, metrics.Battery{Present: true, ExternalPower: true, Percent: 85}); err != nil {
			t.Fatal(err)
		}
		if !d.state.Inhibited {
			t.Fatal("expected Inhibited=true at 85% with 80% limit")
		}
		// Start Top Up -> Inhibited=false, persists LastInhibited=false.
		if err := c1.ControlCharge("topUp", 0, 80, metrics.Battery{Present: true, ExternalPower: true, Percent: 85}); err != nil {
			t.Fatal(err)
		}
		if d.state.Inhibited {
			t.Fatal("expected Inhibited=false during Top Up")
		}
		// Unplug at 85% -> Sample() auto-ends Top Up, writes Inhibited=true, MUST persist LastInhibited=true!
		c1.Sample(metrics.Battery{Present: true, ExternalPower: false, Percent: 85}, false)
		if !d.state.Inhibited {
			t.Fatal("expected Inhibited=true after auto-end Top Up")
		}

		// Simulate crash and relaunch: Launch 2 MUST recognize persisted LastInhibited=true and keep ownership!
		c2 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c2.LoadLimit(limitPath)
		c2.Sample(metrics.Battery{Present: true, ExternalPower: false, Percent: 85}, false)
		st2 := c2.Policy(metrics.Battery{Present: true, ExternalPower: false, Percent: 85}, 1, nil)
		if st2.Original != 100 || st2.Limit != 80 {
			t.Fatalf("N-P1-06: crash recovery dropped SMC ownership because auto-end Top Up forgot to persist LastInhibited=true! got %+v", st2)
		}
	})

	t.Run("R10-P1-6 auto-end Top Up disk save failure retries on subsequent Sample and preserves SMC crash ownership", func(t *testing.T) {
		limitPath := filepath.Join(t.TempDir(), "topup-end-retry.json")
		d := newFakeAdapter(100)
		d.state.Backend = battery.BackendSMCInhibit
		d.state.CustomMin = 50
		d.state.Helper = "enabled"
		c1 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c1.LoadLimit(limitPath)

		if err := c1.ControlCharge("limit", 80, 100, metrics.Battery{Present: true, ExternalPower: true, Percent: 85}); err != nil {
			t.Fatal(err)
		}
		if err := c1.ControlCharge("topUp", 0, 80, metrics.Battery{Present: true, ExternalPower: true, Percent: 85}); err != nil {
			t.Fatal(err)
		}

		// Inject deterministic disk write failure while Sample() auto-ends Top Up!
		unblock := blockSavedLimit(t, limitPath)
		c1.Sample(metrics.Battery{Present: true, ExternalPower: false, Percent: 85}, false)
		if !d.state.Inhibited {
			t.Fatal("expected hardware Inhibited=true after auto-end Top Up")
		}
		// Restore the original file. Its stale baseline should be retried by the next sample.
		unblock()
		rawStale, err := os.ReadFile(limitPath)
		if err != nil || strings.Contains(string(rawStale), `"lastInhibited":true`) {
			t.Fatalf("expected stale disk baseline during write failure, got %q err=%v", string(rawStale), err)
		}

		c1.Sample(metrics.Battery{Present: true, ExternalPower: false, Percent: 85}, false)
		rawRetried, err := os.ReadFile(limitPath)
		if err != nil || !strings.Contains(string(rawRetried), `"lastInhibited":true`) {
			t.Fatalf("R10-P1-6: subsequent Sample() did not retry persisting LastInhibited=true! got %q err=%v", string(rawRetried), err)
		}

		// Simulate crash and restart -> Launch 2 MUST retain SMC ownership (Original=100, Limit=80)!
		c2 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c2.LoadLimit(limitPath)
		c2.Sample(metrics.Battery{Present: true, ExternalPower: false, Percent: 85}, false)
		st2 := c2.Policy(metrics.Battery{Present: true, ExternalPower: false, Percent: 85}, 1, nil)
		if st2.Original != 100 || st2.Limit != 80 {
			t.Fatalf("R10-P1-6: crash recovery lost ownership after retried Top Up save! got %+v", st2)
		}
	})

	t.Run("R11-P1-2 restore-to-original XPC timeout persists Restoring+InFlight and drains ProbeHelper across restart (lands, rolls back, or 3rd value)", func(t *testing.T) {
		for _, tc := range []struct {
			name            string
			original        int
			target          int
			finalHardware   int // value hardware holds once old helper finishes draining
			wantLimitAfter  int // expected hardware limit after Controller 2 drains & samples
			wantOrigAfter   int // expected Original after Controller 2 drains & samples
			wantFinishLimit int // expected hardware limit after Controller 2 Finish(nil)
		}{
			{"late restore lands at original 100%", 100, 80, 100, 80, 100, 100},
			{"late restore rolls back and stays at 80%", 100, 80, 80, 80, 100, 100},
			{"late restore leaves 3rd intermediate value 100% (original 80%, active 65%)", 80, 65, 100, 100, 80, 80},
		} {
			t.Run(tc.name, func(t *testing.T) {
				limitPath := filepath.Join(t.TempDir(), "restore-inflight.json")
				d := newFakeAdapter(tc.original)
				d.state.Backend = battery.BackendSMCFirmware
				d.state.CustomMin = 50
				d.state.Helper = ""
				d.helperReg = "enabled"
				helperBusy := false
				d.probeFn = func(int) bool {
					if helperBusy {
						return false
					}
					d.state.Limit = tc.finalHardware
					return true
				}

				c1 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
				c1.LoadLimit(limitPath)
				if err := c1.ControlCharge("limit", tc.target, tc.original, b); err != nil {
					t.Fatalf("initial ControlCharge(%d): %v", tc.target, err)
				}
				// Quit attempts to restore tc.original -> XPC times out in-flight!
				helperBusy = true
				d.writeErr = errors.Join(battery.ErrHelperOffline, battery.ErrWriteInFlight, battery.ErrWriteUncertain)
				if err := c1.Finish(nil); !errors.Is(err, battery.ErrWriteInFlight) {
					t.Fatalf("expected ErrWriteInFlight on Finish restore, got %v", err)
				}
				d.writeErr = nil

				// Forced exit / Quit Anyway MUST persist Restoring=true + InFlight=true!
				if err := c1.PersistPendingOnForcedExit(); err != nil {
					t.Fatalf("PersistPendingOnForcedExit failed: %v", err)
				}
				raw, err := os.ReadFile(limitPath)
				if err != nil || !strings.Contains(string(raw), `"inFlight":true`) || !strings.Contains(string(raw), `"restoring":true`) {
					t.Fatalf("R11-P1-2: expected Restoring+InFlight record, got %q err=%v", string(raw), err)
				}

				// Controller 2 starts BEFORE old helper finishes (hardware still reads tc.target, ProbeHelper=false).
				// Controller 2 MUST wait for ProbeHelper — MUST NOT claim or clear while helper is busy!
				c2 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
				c2.LoadLimit(limitPath)
				c2.Sample(b, false)
				rawBusy, err := os.ReadFile(limitPath)
				if err != nil || !strings.Contains(string(rawBusy), `"inFlight":true`) {
					t.Fatalf("R11-P1-2: Controller 2 modified/cleared InFlight record while helper was busy! raw=%q err=%v", string(rawBusy), err)
				}
				if stBusy := c2.Policy(b, 1, nil); stBusy.Original != 0 {
					t.Fatalf("R11-P1-2: Controller 2 claimed session before helper drained! st=%+v", stBusy)
				}

				// Release helper -> hardware reaches tc.finalHardware and ProbeHelper returns true!
				helperBusy = false
				c2.Sample(b, false)
				st2 := c2.Policy(b, 1, nil)
				if st2.Original != tc.wantOrigAfter || st2.Limit != tc.wantLimitAfter || d.state.Limit != tc.wantLimitAfter {
					t.Fatalf("R11-P1-2: post-drain state mismatch! got st=%+v hw=%d want orig=%d limit=%d",
						st2, d.state.Limit, tc.wantOrigAfter, tc.wantLimitAfter)
				}
				rawClean, err := os.ReadFile(limitPath)
				if err != nil || strings.Contains(string(rawClean), `"inFlight":true`) {
					t.Fatalf("R11-P1-2: expected InFlight cleared after drain, got %q err=%v", string(rawClean), err)
				}
				// Ordinary Quit on Controller 2 MUST cleanly restore Original!
				d.probeFn = func(int) bool { return true }
				if err := c2.Finish(nil); err != nil || d.state.Limit != tc.wantFinishLimit {
					t.Fatalf("R11-P1-2: Finish did not restore original %d%%! err=%v hw=%d", tc.wantFinishLimit, err, d.state.Limit)
				}
			})
		}
	})

	t.Run("R11-P1-2 Partial+InFlight retains Original restore ownership when late helper leaves 3rd intermediate value", func(t *testing.T) {
		limitPath := filepath.Join(t.TempDir(), "partial-3rd-value.json")
		d := newFakeAdapter(80)
		d.state.Backend = battery.BackendSMCFirmware
		d.state.CustomMin = 50
		d.state.Helper = ""
		d.helperReg = "enabled"
		helperBusy := true
		d.probeFn = func(int) bool {
			if helperBusy {
				return false
			}
			// Failed multi-stage write + failed rollback left hardware at 3rd value 100% (neither Original 80% nor requested 65%)!
			d.state.Limit = 100
			return true
		}

		c1 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c1.LoadLimit(limitPath)
		d.writeErr = errors.Join(battery.ErrHelperOffline, battery.ErrWriteInFlight, battery.ErrWriteUncertain)
		if err := c1.ControlCharge("limit", 65, 80, b); !errors.Is(err, battery.ErrWriteInFlight) {
			t.Fatalf("expected ErrWriteInFlight, got %v", err)
		}
		d.writeErr = nil
		if err := c1.PersistPendingOnForcedExit(); err != nil {
			t.Fatalf("PersistPendingOnForcedExit failed: %v", err)
		}

		c2 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c2.LoadLimit(limitPath)
		c2.Sample(b, false) // still busy
		helperBusy = false
		c2.Sample(b, false) // helper drained at 3rd value 100%!

		st2 := c2.Policy(b, 1, nil)
		if st2.Original != 80 || st2.Limit != 100 {
			t.Fatalf("R11-P1-2: Controller 2 lost Original=80%% restore ownership on 3rd intermediate value 100%%! got %+v", st2)
		}
		d.probeFn = func(int) bool { return true }
		if err := c2.Finish(nil); err != nil || d.state.Limit != 80 {
			t.Fatalf("R11-P1-2: Finish did not restore Original 80%% from 3rd value! err=%v hw=%d", err, d.state.Limit)
		}
		// Partial record MUST be cleared to zero values after clean restore (never replayed as a user target)!
		rawCleared, err := os.ReadFile(limitPath)
		if err != nil || !strings.Contains(string(rawCleared), `"limit":0`) || !strings.Contains(string(rawCleared), `"original":0`) ||
			strings.Contains(string(rawCleared), `"partial"`) || strings.Contains(string(rawCleared), `"inFlight"`) {
			t.Fatalf("R11-P1-2: expected Partial record cleared after clean restore, got %q err=%v", string(rawCleared), err)
		}
		// Controller 3 starting fresh MUST leave hardware at Original 80% without replaying 100% or 65%!
		c3 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c3.LoadLimit(limitPath)
		c3.Sample(b, false)
		if d.state.Limit != 80 || c3.Policy(b, 1, nil).Original != 0 {
			t.Fatalf("R11-P1-2: Controller 3 replayed cleared Partial record! hw=%d st=%+v", d.state.Limit, c3.Policy(b, 1, nil))
		}
	})

	t.Run("R12-P1-A PowerUI Top Up restore or auto-end timeout preserves Temporary 100% ownership across restart", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			autoEndFail bool
		}{
			{name: "Finish_restore_to_custom_87_times_out_leaving_Temporary_100", autoEndFail: false},
			{name: "Sample_auto_end_TopUp_to_75_times_out_leaving_Temporary_100", autoEndFail: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				limitPath := filepath.Join(t.TempDir(), "topup-inflight.json")
				d := newFakeAdapter(87)
				d.state.Backend = battery.BackendPowerUI
				d.state.CustomMin = 50
				d.state.Helper = ""
				d.helperReg = "enabled"
				helperBusy := true
				d.probeFn = func(int) bool { return !helperBusy }

				c1 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
				c1.LoadLimit(limitPath)
				// Original=87 -> set 75 -> activate Top Up (Temporary=true, Limit=100, TopUpFrom=75)!
				if err := c1.ControlCharge("limit", 75, 87, b); err != nil {
					t.Fatalf("set 75 failed: %v", err)
				}
				if err := c1.ControlCharge("topUp", 0, 75, b); err != nil {
					t.Fatalf("topUp failed: %v", err)
				}
				if !d.state.Temporary || d.state.Limit != 100 {
					t.Fatalf("expected Temporary=true Limit=100 during Top Up, got %+v", d.state)
				}

				// XPC helper write times out leaving hardware at Temporary=true, Limit=100!
				d.writeErr = errors.Join(battery.ErrHelperOffline, battery.ErrWriteInFlight, battery.ErrWriteUncertain)
				if tc.autoEndFail {
					unplugged := metrics.Battery{Present: true, ExternalPower: false, Percent: 60}
					c1.Sample(unplugged, false)
				} else {
					if err := c1.Finish(nil); !errors.Is(err, battery.ErrWriteInFlight) {
						t.Fatalf("expected Finish ErrWriteInFlight, got %v", err)
					}
				}
				d.writeErr = nil
				if err := c1.PersistPendingOnForcedExit(); err != nil {
					t.Fatalf("PersistPendingOnForcedExit failed: %v", err)
				}
				raw, err := os.ReadFile(limitPath)
				if err != nil || !strings.Contains(string(raw), `"inFlight":true`) || !strings.Contains(string(raw), `"topUpFrom":75`) {
					t.Fatalf("R12-P1-A: expected inFlight+topUpFrom=75 persisted, got %q err=%v", string(raw), err)
				}

				// Controller #2 starts while helper is still busy, then drains while hardware remains Temporary=true, Limit=100!
				c2 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
				c2.LoadLimit(limitPath)
				c2.Sample(b, false) // busy: must keep record!
				helperBusy = false
				if tc.autoEndFail {
					// Stay plugged in first: must reclaim Top Up (Original=87, TopUpFrom=75, Limit=100) without clearing charge-limit.json!
					c2.Sample(b, false)
					st2 := c2.Policy(b, 1, nil)
					if st2.Original != 87 || st2.TopUpFrom != 75 || st2.Limit != 100 || !st2.Temporary {
						t.Fatalf("R12-P1-A: Controller 2 lost Top Up ownership! got %+v", st2)
					}
					// Now unplug: automatic Top Up end restores 75%!
					c2.Sample(metrics.Battery{Present: true, ExternalPower: false, Percent: 60}, false)
					if d.state.Limit != 75 || d.state.Temporary {
						t.Fatalf("R12-P1-A: unplug did not end reclaimed Top Up to 75%%! hw=%+v", d.state)
					}
				} else {
					// Unplugged immediately on first Sample after drain: must reclaim AND immediately end Top Up to 75%!
					c2.Sample(metrics.Battery{Present: true, ExternalPower: false, Percent: 60}, false)
					if d.state.Limit != 75 || d.state.Temporary {
						t.Fatalf("R12-P1-A: first unplugged Sample did not reclaim & end Top Up to 75%%! hw=%+v", d.state)
					}
				}
				// Finally Finish(nil) MUST restore custom Original=87%!
				if err := c2.Finish(nil); err != nil || d.state.Limit != 87 || d.state.Temporary {
					t.Fatalf("R12-P1-A: Finish did not restore Original 87%%! err=%v hw=%+v", err, d.state)
				}
			})
		}
	})

	t.Run("R13-P1-1 Top Up takeover survives second crash (3rd Controller) and direct Top Up from Original", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			customLimit int // 0 means Top Up directly from Original=87
		}{
			{name: "custom_75_then_TopUp_crashes_twice", customLimit: 75},
			{name: "direct_TopUp_from_Original_87_crashes_twice", customLimit: 0},
		} {
			t.Run(tc.name, func(t *testing.T) {
				limitPath := filepath.Join(t.TempDir(), "topup-second-crash.json")
				d := newFakeAdapter(87)
				d.state.Backend = battery.BackendPowerUI
				d.state.CustomMin = 50
				d.state.Helper = ""
				d.helperReg = "enabled"
				helperBusy := true
				d.probeFn = func(int) bool { return !helperBusy }

				c1 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
				c1.LoadLimit(limitPath)
				wantTopUpFrom := 87
				if tc.customLimit != 0 {
					wantTopUpFrom = tc.customLimit
					if err := c1.ControlCharge("limit", tc.customLimit, 87, b); err != nil {
						t.Fatalf("set %d failed: %v", tc.customLimit, err)
					}
				}
				if err := c1.ControlCharge("topUp", 0, wantTopUpFrom, b); err != nil {
					t.Fatalf("topUp failed: %v", err)
				}
				// Finish restore-to-87 times out in-flight leaving hardware at Temporary=true, Limit=100!
				d.writeErr = errors.Join(battery.ErrHelperOffline, battery.ErrWriteInFlight, battery.ErrWriteUncertain)
				if err := c1.Finish(nil); !errors.Is(err, battery.ErrWriteInFlight) {
					t.Fatalf("expected Finish ErrWriteInFlight, got %v", err)
				}
				d.writeErr = nil
				if err := c1.PersistPendingOnForcedExit(); err != nil {
					t.Fatalf("PersistPendingOnForcedExit failed: %v", err)
				}

				// Controller #2 drains helper while plugged in, takes over Top Up, and then CRASHES (no Finish)!
				helperBusy = false
				c2 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
				c2.LoadLimit(limitPath)
				c2.Sample(b, false)
				st2 := c2.Policy(b, 1, nil)
				if st2.Original != 87 || st2.TopUpFrom != wantTopUpFrom || st2.Limit != 100 || !st2.Temporary {
					t.Fatalf("R13-P1-1: Controller 2 did not reclaim Top Up: got %+v", st2)
				}
				rawAfterC2, err := os.ReadFile(limitPath)
				if err != nil || !strings.Contains(string(rawAfterC2), fmt.Sprintf(`"topUpFrom":%d`, wantTopUpFrom)) {
					t.Fatalf("R13-P1-1: Controller 2 dropped topUpFrom=%d on disk! raw=%q err=%v", wantTopUpFrom, string(rawAfterC2), err)
				}

				// Controller #3 launches after second crash while hardware is STILL Temporary=true, Limit=100!
				c3 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
				c3.LoadLimit(limitPath)
				c3.Sample(b, false)
				st3 := c3.Policy(b, 1, nil)
				if st3.Original != 87 || st3.TopUpFrom != wantTopUpFrom || st3.Limit != 100 || !st3.Temporary {
					t.Fatalf("R13-P1-1: Controller 3 lost Top Up / Original restore ownership after second crash! got %+v", st3)
				}
				// Unplugging ends Top Up back to wantTopUpFrom; Finish restores Original 87%!
				c3.Sample(metrics.Battery{Present: true, ExternalPower: false, Percent: 60}, false)
				if d.state.Limit != wantTopUpFrom || d.state.Temporary {
					t.Fatalf("R13-P1-1: Controller 3 unplug did not restore %d%%! hw=%+v", wantTopUpFrom, d.state)
				}
				if err := c3.Finish(nil); err != nil || d.state.Limit != 87 || d.state.Temporary {
					t.Fatalf("R13-P1-1: Controller 3 Finish did not restore Original 87%%! err=%v hw=%+v", err, d.state)
				}
				if tc.customLimit == 0 {
					// Direct Top Up from Original has no separate target to replay on next launch.
					c4 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
					c4.LoadLimit(limitPath)
					writesBefore := len(d.writes)
					c4.Sample(b, false)
					if len(d.writes) != writesBefore || d.state.Limit != 87 || d.state.Temporary {
						t.Fatalf("R13-P1-1: direct Top Up replayed spurious write after clean quit! writes=%v hw=%+v", d.writes[writesBefore:], d.state)
					}
				}
			})
		}
	})

	t.Run("R13-P1-2 timed-out Top Up restore that succeeds to Original reapplies user target instead of non-temporary 100%", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			customLimit int // 0 means direct Top Up from Original=87
			wantFinal   int
		}{
			{name: "custom_75_restored_to_87_reapplies_75_never_100", customLimit: 75, wantFinal: 75},
			{name: "direct_TopUp_restored_to_87_stays_at_87_clears_file", customLimit: 0, wantFinal: 87},
		} {
			t.Run(tc.name, func(t *testing.T) {
				limitPath := filepath.Join(t.TempDir(), "topup-restore-succeeded.json")
				d := newFakeAdapter(87)
				d.state.Backend = battery.BackendPowerUI
				d.state.CustomMin = 50
				d.state.Helper = ""
				d.helperReg = "enabled"
				helperBusy := true
				d.probeFn = func(int) bool { return !helperBusy }

				c1 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
				c1.LoadLimit(limitPath)
				wantTopUpFrom := 87
				if tc.customLimit != 0 {
					wantTopUpFrom = tc.customLimit
					if err := c1.ControlCharge("limit", tc.customLimit, 87, b); err != nil {
						t.Fatalf("set %d failed: %v", tc.customLimit, err)
					}
				}
				if err := c1.ControlCharge("topUp", 0, wantTopUpFrom, b); err != nil {
					t.Fatalf("topUp failed: %v", err)
				}
				// Finish restore-to-87 times out on XPC client, then PersistPendingOnForcedExit runs!
				d.writeErr = errors.Join(battery.ErrHelperOffline, battery.ErrWriteInFlight, battery.ErrWriteUncertain)
				if err := c1.Finish(nil); !errors.Is(err, battery.ErrWriteInFlight) {
					t.Fatalf("expected Finish ErrWriteInFlight, got %v", err)
				}
				d.writeErr = nil
				if err := c1.PersistPendingOnForcedExit(); err != nil {
					t.Fatalf("PersistPendingOnForcedExit failed: %v", err)
				}

				// Helper finishes executing the queued restore AFTER process exit -> hardware becomes non-temporary 87%!
				d.state.Limit = 87
				d.state.Temporary = false
				helperBusy = false
				writesBefore := len(d.writes)

				c2 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
				c2.LoadLimit(limitPath)
				c2.Sample(b, false)
				for _, w := range d.writes[writesBefore:] {
					if w == 100 {
						t.Fatalf("R13-P1-2: Controller 2 replayed temporary 100%% as a normal charge limit! writes=%v", d.writes[writesBefore:])
					}
				}
				if d.state.Limit != tc.wantFinal || d.state.Temporary {
					t.Fatalf("R13-P1-2: expected final limit %d%% (Temporary=false), got %+v (writes=%v)", tc.wantFinal, d.state, d.writes[writesBefore:])
				}
				st2 := c2.Policy(b, 1, nil)
				if tc.customLimit != 0 {
					if st2.Original != 87 || st2.TopUpFrom != 0 || st2.Limit != 75 {
						t.Fatalf("R13-P1-2: unexpected policy after reapplying 75%%: %+v", st2)
					}
					if err := c2.Finish(nil); err != nil || d.state.Limit != 87 || d.state.Temporary {
						t.Fatalf("R13-P1-2: Finish did not restore Original 87%%: err=%v hw=%+v", err, d.state)
					}
				} else if st2.Original != 0 || len(d.writes) != writesBefore {
					t.Fatalf("R13-P1-2: direct Top Up after restored 87%% should clear record with zero writes, got st=%+v writes=%v", st2, d.writes[writesBefore:])
				}
			})
		}
	})

	t.Run("R14-P1-1 SMC firmware and SMC inhibit reclaim active Top Up across crashes", func(t *testing.T) {
		t.Run("SMCFirmware", func(t *testing.T) {
			limitPath := filepath.Join(t.TempDir(), "charge-limit.json")
			bPlugged := metrics.Battery{Present: true, ExternalPower: true, Percent: 72}
			bUnplugged := metrics.Battery{Present: true, ExternalPower: false, Percent: 72}
			d := newFakeAdapter(95)
			d.state.Backend = battery.BackendSMCFirmware
			d.state.CustomMin = 50

			c1 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
			c1.LoadLimit(limitPath)
			if err := c1.ControlCharge("limit", 80, 95, bPlugged); err != nil {
				t.Fatalf("set 80%% failed: %v", err)
			}
			if err := c1.ControlCharge("topUp", 0, 80, bPlugged); err != nil {
				t.Fatalf("topUp failed: %v", err)
			}
			// Native SMC firmware reads have NO Temporary bit!
			d.state.Temporary = false
			if d.state.Limit != 100 {
				t.Fatalf("expected SMCFirmware limit 100, got %+v", d.state)
			}

			// Crash 1 -> Controller 2 must reclaim Top Up (Original=95, TopUpFrom=80) without clearing file!
			c2 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
			c2.LoadLimit(limitPath)
			c2.Sample(bPlugged, false)
			if st2 := c2.Policy(bPlugged, 1, nil); st2.Original != 95 || st2.TopUpFrom != 80 || st2.Limit != 100 {
				t.Fatalf("R14-P1-1: SMCFirmware Controller 2 failed to reclaim Top Up: %+v", st2)
			}
			if _, err := os.Stat(limitPath); err != nil {
				t.Fatalf("R14-P1-1: SMCFirmware charge-limit.json cleared after takeover: %v", err)
			}

			// Crash 2 -> Controller 3 must ALSO reclaim Top Up, then auto-end to 80% on unplug and restore 95% on Finish!
			c3 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
			c3.LoadLimit(limitPath)
			c3.Sample(bUnplugged, false)
			if d.state.Limit != 80 {
				t.Fatalf("R14-P1-1: SMCFirmware unplug after crash did not restore TopUpFrom 80%%: %+v", d.state)
			}
			if err := c3.Finish(nil); err != nil || d.state.Limit != 95 {
				t.Fatalf("R14-P1-1: SMCFirmware Finish did not restore Original 95%%: err=%v hw=%+v", err, d.state)
			}
		})

		t.Run("SMCInhibit", func(t *testing.T) {
			limitPath := filepath.Join(t.TempDir(), "charge-limit.json")
			bPlugged := metrics.Battery{Present: true, ExternalPower: true, Percent: 85}
			bUnplugged := metrics.Battery{Present: true, ExternalPower: false, Percent: 85}
			d := newFakeAdapter(100)
			d.state.Backend = battery.BackendSMCInhibit
			d.state.CustomMin = 50

			c1 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
			c1.LoadLimit(limitPath)
			if err := c1.ControlCharge("limit", 80, 100, bPlugged); err != nil {
				t.Fatalf("set 80%% failed: %v", err)
			}
			if !d.state.Inhibited {
				t.Fatalf("expected SMCInhibit inhibited=true at 85%% >= 80%%")
			}
			if err := c1.ControlCharge("topUp", 0, 80, bPlugged); err != nil {
				t.Fatalf("topUp failed: %v", err)
			}
			if d.state.Inhibited || d.state.Temporary {
				t.Fatalf("expected SMCInhibit un-inhibited with Temporary=false during Top Up, got %+v", d.state)
			}

			// Crash 1 -> Controller 2 must reclaim Top Up (Original=100, TopUpFrom=80)!
			c2 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
			c2.LoadLimit(limitPath)
			c2.Sample(bPlugged, false)
			if st2 := c2.Policy(bPlugged, 1, nil); st2.Original != 100 || st2.TopUpFrom != 80 || st2.Limit != 100 {
				t.Fatalf("R14-P1-1: SMCInhibit Controller 2 failed to reclaim Top Up: %+v", st2)
			}

			// Crash 2 -> Controller 3 unplugs -> restores 80% (re-inhibits at 85% >= 80%), Finish restores un-inhibited!
			c3 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
			c3.LoadLimit(limitPath)
			c3.Sample(bUnplugged, false)
			if st3 := c3.Policy(bUnplugged, 1, nil); st3.TopUpFrom != 0 || st3.Limit != 80 || !d.state.Inhibited {
				t.Fatalf("R14-P1-1: SMCInhibit unplug after crash did not restore 80%% inhibit: st=%+v hw=%+v", st3, d.state)
			}
			if err := c3.Finish(nil); err != nil || d.state.Inhibited {
				t.Fatalf("R14-P1-1: SMCInhibit Finish did not restore un-inhibited: err=%v hw=%+v", err, d.state)
			}
		})
	})

	t.Run("R14-P1-2 crash window between Top Up hardware write and rememberLimitLocked preserves ownership via WAL", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			backend     string
			orig        int
			customLimit int
			pct         float64
		}{
			{"PowerUI custom 75", battery.BackendPowerUI, 87, 75, 70},
			{"PowerUI direct from Original", battery.BackendPowerUI, 87, 0, 70},
			{"SMCFirmware custom 80", battery.BackendSMCFirmware, 95, 80, 70},
			{"SMCInhibit custom 80", battery.BackendSMCInhibit, 100, 80, 85},
		} {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				limitPath := filepath.Join(dir, "charge-limit.json")
				crashAfterHWPath := filepath.Join(dir, "crash-after-hw.json")
				crashBeforeHWPath := filepath.Join(dir, "crash-before-hw.json")
				bPlugged := metrics.Battery{Present: true, ExternalPower: true, Percent: tc.pct}
				bUnplugged := metrics.Battery{Present: true, ExternalPower: false, Percent: tc.pct}

				d := newFakeAdapter(tc.orig)
				d.state.Backend = tc.backend
				d.state.CustomMin = 50
				c1 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
				c1.LoadLimit(limitPath)
				wantTopUpFrom := tc.orig
				if tc.customLimit != 0 {
					wantTopUpFrom = tc.customLimit
					if err := c1.ControlCharge("limit", tc.customLimit, tc.orig, bPlugged); err != nil {
						t.Fatalf("set %d%% failed: %v", tc.customLimit, err)
					}
				}
				preHWState := d.state

				var capturedAfterHW []byte
				var capturedBeforeHW []byte
				if tc.backend == battery.BackendSMCInhibit {
					d.inhibitFn = func(inhibit bool) error {
						data, err := os.ReadFile(limitPath)
						if err != nil {
							return fmt.Errorf("R14-P1-2: WAL missing before WriteInhibit: %w", err)
						}
						capturedBeforeHW = append([]byte(nil), data...)
						d.state.Inhibited = inhibit
						capturedAfterHW = append([]byte(nil), data...)
						return nil
					}
				} else {
					d.writeFn = func(before battery.Care, n int, temporary bool) error {
						data, err := os.ReadFile(limitPath)
						if err != nil {
							return fmt.Errorf("R14-P1-2: WAL missing before WriteCharge: %w", err)
						}
						capturedBeforeHW = append([]byte(nil), data...)
						d.state.Limit = n
						d.state.Temporary = temporary && tc.backend == battery.BackendPowerUI
						capturedAfterHW = append([]byte(nil), data...)
						return nil
					}
				}
				if err := c1.ControlCharge("topUp", 0, wantTopUpFrom, bPlugged); err != nil {
					t.Fatalf("topUp failed: %v", err)
				}
				d.writeFn, d.inhibitFn = nil, nil
				if len(capturedAfterHW) == 0 || len(capturedBeforeHW) == 0 {
					t.Fatal("R14-P1-2: write hook did not observe pre-commit WAL")
				}

				// Scenario 1: Crash IMMEDIATELY AFTER hardware write lands, BEFORE rememberLimitLocked!
				if err := os.WriteFile(crashAfterHWPath, capturedAfterHW, 0600); err != nil {
					t.Fatal(err)
				}
				dAfter := newFakeAdapter(d.state.Limit)
				dAfter.state = d.state
				cAfter := battery.NewController(dAfter, battery.Config{CustomMin: 50}, true)
				cAfter.LoadLimit(crashAfterHWPath)
				cAfter.Sample(bPlugged, false)
				if st := cAfter.Policy(bPlugged, 1, nil); st.Original != tc.orig || st.TopUpFrom != wantTopUpFrom || st.Limit != 100 {
					t.Fatalf("R14-P1-2: crash-after-HW failed to reclaim Top Up: got %+v (want orig=%d topUpFrom=%d)", st, tc.orig, wantTopUpFrom)
				}
				cAfter.Sample(bUnplugged, false)
				if st := cAfter.Policy(bUnplugged, 1, nil); st.TopUpFrom != 0 || st.Limit != wantTopUpFrom {
					t.Fatalf("R14-P1-2: crash-after-HW unplug failed to restore %d%%: %+v", wantTopUpFrom, st)
				}
				if err := cAfter.Finish(nil); err != nil {
					t.Fatalf("R14-P1-2: crash-after-HW Finish failed: %v", err)
				}
				if tc.backend == battery.BackendSMCInhibit {
					if dAfter.state.Inhibited {
						t.Fatalf("R14-P1-2: crash-after-HW Finish left inhibit true")
					}
				} else if dAfter.state.Limit != tc.orig || dAfter.state.Temporary {
					t.Fatalf("R14-P1-2: crash-after-HW Finish failed to restore Original %d%%: %+v", tc.orig, dAfter.state)
				}

				// Scenario 2: Crash AFTER WAL write, BEFORE hardware write landed (hardware still at preHWState)!
				if err := os.WriteFile(crashBeforeHWPath, capturedBeforeHW, 0600); err != nil {
					t.Fatal(err)
				}
				dBefore := newFakeAdapter(preHWState.Limit)
				dBefore.state = preHWState
				cBefore := battery.NewController(dBefore, battery.Config{CustomMin: 50}, true)
				cBefore.LoadLimit(crashBeforeHWPath)
				cBefore.Sample(bPlugged, false)
				stBefore := cBefore.Policy(bPlugged, 1, nil)
				if tc.customLimit != 0 {
					if stBefore.Original != tc.orig || stBefore.TopUpFrom != 0 || stBefore.Limit != tc.customLimit {
						t.Fatalf("R14-P1-2: crash-before-HW lost pre-TopUp limit %d%%: %+v", tc.customLimit, stBefore)
					}
				} else if stBefore.Original != 0 || len(dBefore.writes) != 0 {
					t.Fatalf("R14-P1-2: crash-before-HW direct Top Up should clear record with zero writes: st=%+v writes=%v", stBefore, dBefore.writes)
				}
			})
		}

		// Scenario 3: Definitive hardware write failure must roll back WAL to previous saved record!
		t.Run("definitive write error rolls back WAL", func(t *testing.T) {
			limitPath := filepath.Join(t.TempDir(), "charge-limit.json")
			b := metrics.Battery{Present: true, ExternalPower: true, Percent: 70}
			d := newFakeAdapter(87)
			d.state.CustomMin = 50
			c := battery.NewController(d, battery.Config{CustomMin: 50}, true)
			c.LoadLimit(limitPath)
			if err := c.ControlCharge("limit", 75, 87, b); err != nil {
				t.Fatalf("set 75 failed: %v", err)
			}
			beforeErr, err := os.ReadFile(limitPath)
			if err != nil {
				t.Fatal(err)
			}
			d.writeErr = errors.New("authorization denied")
			if err := c.ControlCharge("topUp", 0, 75, b); err == nil {
				t.Fatal("expected topUp error")
			}
			afterErr, err := os.ReadFile(limitPath)
			if err != nil {
				t.Fatal(err)
			}
			if string(afterErr) != string(beforeErr) {
				t.Fatalf("R14-P1-2: WAL was not rolled back after definitive write error!\nbefore=%s\nafter=%s", beforeErr, afterErr)
			}
		})

		// R15-P1-1: Unwritable WAL path must abort Top Up BEFORE mutating hardware on all backends!
		t.Run("R15-P1-1 WAL write failure aborts Top Up before hardware mutation", func(t *testing.T) {
			for _, tc := range []struct {
				name    string
				backend string
				orig    int
			}{
				{"PowerUI", battery.BackendPowerUI, 87},
				{"SMCFirmware", battery.BackendSMCFirmware, 95},
				{"SMCInhibit", battery.BackendSMCInhibit, 100},
			} {
				t.Run(tc.name, func(t *testing.T) {
					limitPath := filepath.Join(t.TempDir(), "charge-limit.json")
					b := metrics.Battery{Present: true, ExternalPower: true, Percent: 85}
					d := newFakeAdapter(tc.orig)
					d.state.Backend = tc.backend
					d.state.CustomMin = 50
					if tc.backend == battery.BackendSMCInhibit {
						d.state.Inhibited = true
					}
					c := battery.NewController(d, battery.Config{CustomMin: 50}, true)
					c.LoadLimit(limitPath)
					if err := os.Mkdir(limitPath, 0700); err != nil {
						t.Fatal(err)
					}
					if err := c.ControlCharge("topUp", 0, tc.orig, b); err == nil {
						t.Fatal("R15-P1-1: expected Top Up to fail when WAL cannot be persisted")
					}
					if len(d.writes) != 0 || len(d.inhibits) != 0 {
						t.Fatalf("R15-P1-1: Top Up mutated hardware despite WAL failure! writes=%v inhibits=%v", d.writes, d.inhibits)
					}
				})
			}
		})

		// R15-P1-2: PowerUI native Top Up WAL must NOT require charge helper when no helper is installed!
		t.Run("R15-P1-2 PowerUI Top Up WAL recovers without helper installed", func(t *testing.T) {
			dir := t.TempDir()
			limitPath := filepath.Join(dir, "charge-limit.json")
			crashAfterPath := filepath.Join(dir, "after.json")
			bPlugged := metrics.Battery{Present: true, ExternalPower: true, Percent: 70}
			d := newFakeAdapter(80)
			d.state.Backend = battery.BackendPowerUI
			d.helperReg = "not-registered"
			d.helperReachable = false
			d.probeFn = func(int) bool { return false }

			c1 := battery.NewController(d, battery.Config{}, true)
			c1.LoadLimit(limitPath)
			var walBytes []byte
			d.writeFn = func(before battery.Care, n int, temporary bool) error {
				data, err := os.ReadFile(limitPath)
				if err != nil {
					return err
				}
				walBytes = append([]byte(nil), data...)
				d.state.Limit = n
				d.state.Temporary = temporary
				return nil
			}
			if err := c1.ControlCharge("topUp", 0, 80, bPlugged); err != nil {
				t.Fatalf("PowerUI native topUp without helper failed: %v", err)
			}
			if err := os.WriteFile(crashAfterPath, walBytes, 0600); err != nil {
				t.Fatal(err)
			}
			d2 := newFakeAdapter(100)
			d2.state = d.state
			d2.helperReg = "not-registered"
			d2.helperReachable = false
			d2.probeFn = func(int) bool { return false }
			c2 := battery.NewController(d2, battery.Config{}, true)
			c2.LoadLimit(crashAfterPath)
			c2.Sample(bPlugged, false)
			if st2 := c2.Policy(bPlugged, 1, nil); st2.Original != 80 || st2.TopUpFrom != 80 || st2.Limit != 100 {
				t.Fatalf("R15-P1-2: PowerUI WAL blocked on helper probe instead of reclaiming Top Up: %+v", st2)
			}
			if d2.probes != 0 {
				t.Fatalf("R15-P1-2: PowerUI native Top Up WAL should not probe helper, got probes=%d", d2.probes)
			}

			// Also verify crash-BEFORE-hardware-write with no helper installed (hardware still 80%, Temporary=false):
			dBefore := newFakeAdapter(80)
			dBefore.state.Backend = battery.BackendPowerUI
			dBefore.helperReg = "not-registered"
			dBefore.helperReachable = false
			dBefore.probeFn = func(int) bool { return false }
			crashBeforePath := filepath.Join(dir, "before.json")
			if err := os.WriteFile(crashBeforePath, walBytes, 0600); err != nil {
				t.Fatal(err)
			}
			cBefore := battery.NewController(dBefore, battery.Config{}, true)
			cBefore.LoadLimit(crashBeforePath)
			cBefore.Sample(bPlugged, false)
			if stBefore := cBefore.Policy(bPlugged, 1, nil); stBefore.Original != 0 || dBefore.probes != 0 || len(dBefore.writes) != 0 {
				t.Fatalf("R15-P1-2: PowerUI crash-before-HW without helper should clear direct Top Up record with zero probes/writes: st=%+v probes=%d writes=%v",
					stBefore, dBefore.probes, dBefore.writes)
			}
		})

		// R16-P1-1: SMCInhibit below limit (Inhibited==false already) crashing BEFORE WriteInhibit(false)
		// must NOT falsely commit Top Up; when battery later reaches >=80%, normal 80% inhibit MUST apply!
		t.Run("R16-P1-1 SMCInhibit below limit crash before commit preserves 80% limit instead of false Top Up", func(t *testing.T) {
			dir := t.TempDir()
			limitPath := filepath.Join(dir, "charge-limit.json")
			crashPath := filepath.Join(dir, "crash.json")
			bBelow := metrics.Battery{Present: true, ExternalPower: true, Percent: 70}
			bAtLimit := metrics.Battery{Present: true, ExternalPower: true, Percent: 82}
			d := newFakeAdapter(100)
			d.state.Backend = battery.BackendSMCInhibit
			d.state.CustomMin = 50

			c1 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
			c1.LoadLimit(limitPath)
			if err := c1.ControlCharge("limit", 80, 100, bBelow); err != nil {
				t.Fatalf("set 80%% below limit failed: %v", err)
			}
			if d.state.Inhibited {
				t.Fatal("expected Inhibited=false when 70% < 80%")
			}
			var diskBeforeWrite []byte
			d.inhibitFn = func(inhibit bool) error {
				data, err := os.ReadFile(limitPath)
				if err != nil {
					return err
				}
				diskBeforeWrite = append([]byte(nil), data...)
				d.state.Inhibited = inhibit
				return nil
			}
			if err := c1.ControlCharge("topUp", 0, 80, bBelow); err != nil {
				t.Fatalf("topUp failed: %v", err)
			}
			if err := os.WriteFile(crashPath, diskBeforeWrite, 0600); err != nil {
				t.Fatal(err)
			}

			// Restart from pre-WriteInhibit disk state while hardware is still Inhibited=false,
			// then sample as battery rises past 80% while still plugged in:
			d2 := newFakeAdapter(100)
			d2.state.Backend = battery.BackendSMCInhibit
			d2.state.CustomMin = 50
			d2.state.Inhibited = false
			c2 := battery.NewController(d2, battery.Config{CustomMin: 50}, true)
			c2.LoadLimit(crashPath)
			c2.Sample(bBelow, false)
			c2.Sample(bAtLimit, false)
			if st2 := c2.Policy(bAtLimit, 1, nil); st2.TopUpFrom != 0 || st2.Limit != 80 || !d2.state.Inhibited {
				t.Fatalf("R16-P1-1: SMCInhibit crash before commit falsely entered Top Up instead of enforcing 80%% inhibit: st=%+v hw=%+v", st2, d2.state)
			}
		})

		// R15-P1-3: SMCFirmware Original=100 Finish skips redundant write and Restoring+InFlight record
		// after restore-to-100 succeeds must NOT be misclassified as active Top Up!
		t.Run("R15-P1-3 SMCFirmware Original=100 Finish and Restoring+InFlight do not misclassify as Top Up", func(t *testing.T) {
			limitPath := filepath.Join(t.TempDir(), "charge-limit.json")
			bPlugged := metrics.Battery{Present: true, ExternalPower: true, Percent: 72}
			d := newFakeAdapter(100)
			d.state.Backend = battery.BackendSMCFirmware
			d.state.CustomMin = 50
			c1 := battery.NewController(d, battery.Config{CustomMin: 50}, true)
			c1.LoadLimit(limitPath)
			if err := c1.ControlCharge("limit", 80, 100, bPlugged); err != nil {
				t.Fatalf("set 80%% failed: %v", err)
			}
			if err := c1.ControlCharge("topUp", 0, 80, bPlugged); err != nil {
				t.Fatalf("topUp failed: %v", err)
			}
			d.state.Temporary = false
			// Even if helper XPC would fail, hardware is ALREADY at Original=100 so Finish skips redundant write!
			d.writeErr = errors.Join(battery.ErrHelperOffline, battery.ErrWriteInFlight, battery.ErrWriteUncertain)
			writesBefore := len(d.writes)
			if err := c1.Finish(nil); err != nil {
				t.Fatalf("R15-P1-3: SMCFirmware Finish with Original=100 and hw=100 failed: %v", err)
			}
			if len(d.writes) != writesBefore {
				t.Fatalf("R15-P1-3: SMCFirmware Finish issued redundant write when hw already 100%%: %v", d.writes[writesBefore:])
			}
			d.writeErr = nil

			// Also verify persisted Restoring+InFlight+TopUpFrom=80 with Original=100 on SMCFirmware:
			// once helper drains and hw=100, restart MUST reapply user target 80% instead of claiming Top Up!
			restoringPath := filepath.Join(t.TempDir(), "restoring.json")
			raw := `{"version":2,"backend":"smc-firmware","original":100,"limit":80,"restoring":true,"inFlight":true,"topUpFrom":80}`
			if err := os.WriteFile(restoringPath, []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			d2 := newFakeAdapter(100)
			d2.state.Backend = battery.BackendSMCFirmware
			d2.state.CustomMin = 50
			c2 := battery.NewController(d2, battery.Config{CustomMin: 50}, true)
			c2.LoadLimit(restoringPath)
			c2.Sample(bPlugged, false)
			if st2 := c2.Policy(bPlugged, 1, nil); st2.TopUpFrom != 0 || st2.Limit != 80 || d2.state.Limit != 80 {
				t.Fatalf("R15-P1-3: Restoring+InFlight Original=100 misclassified as Top Up instead of reapplying 80%%: st=%+v hw=%+v", st2, d2.state)
			}
		})
	})
}

func TestSMCInhibitCrashRecoveryReclaimsOwnLimit(t *testing.T) {
	below := metrics.Battery{Present: true, ExternalPower: true, Percent: 75}
	atLimit := metrics.Battery{Present: true, ExternalPower: true, Percent: 85}
	newSession := func(t *testing.T) (*fakePowerAdapter, string) {
		d := newFakeAdapter(100)
		d.state.Backend = battery.BackendSMCInhibit
		d.state.CustomMin = 50
		d.state.Helper = "enabled"
		limitPath := filepath.Join(t.TempDir(), "charge-limit.json")
		c := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c.LoadLimit(limitPath)
		if err := c.ControlCharge("limit", 80, 100, below); err != nil {
			t.Fatal(err)
		}
		if d.state.Inhibited {
			t.Fatal("expected charging allowed below the 80% limit")
		}
		return d, limitPath
	}
	relaunch := func(d *fakePowerAdapter, path string) battery.Care {
		c := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c.LoadLimit(path)
		c.Sample(atLimit, false)
		return c.Policy(atLimit, 1, nil)
	}

	t.Run("crash after automatic inhibit write before persisting it", func(t *testing.T) {
		d, limitPath := newSession(t)
		c := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c.LoadLimit(limitPath)
		c.Sample(below, false)
		crashPath := filepath.Join(t.TempDir(), "crash.json")
		d.inhibitFn = func(inhibit bool) error {
			raw, err := os.ReadFile(limitPath)
			if err != nil {
				return err
			}
			if err := os.WriteFile(crashPath, raw, 0o600); err != nil {
				return err
			}
			d.state.Inhibited = inhibit
			return nil
		}
		c.Sample(atLimit, false)
		d.inhibitFn = nil
		if !d.state.Inhibited {
			t.Fatal("expected the automatic write to inhibit charging at 85%")
		}
		if st := relaunch(d, crashPath); st.Original != 100 || st.Limit != 80 || !d.state.Inhibited {
			t.Fatalf("crash recovery dropped the app's own inhibit write: st=%+v inhibited=%v", st, d.state.Inhibited)
		}
	})

	t.Run("external inhibit without a pending write still releases ownership", func(t *testing.T) {
		d, limitPath := newSession(t)
		d.state.Inhibited = true
		if st := relaunch(d, limitPath); st.Original != 0 {
			t.Fatalf("external inhibit was claimed as the app's session: %+v", st)
		}
	})

	t.Run("inhibit released while crashed is kept and reported", func(t *testing.T) {
		d, limitPath := newSession(t)
		c := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c.LoadLimit(limitPath)
		c.Sample(below, false)
		c.Sample(atLimit, false)
		if !d.state.Inhibited {
			t.Fatal("expected charging inhibited at 85%")
		}
		d.state.Inhibited = false
		if st := relaunch(d, limitPath); st.Original != 0 || d.state.Inhibited || st.Error == "" {
			t.Fatalf("external release was overridden or not reported: st=%+v inhibited=%v", st, d.state.Inhibited)
		}
	})

	t.Run("uncertain automatic write that never landed drops the pending flip", func(t *testing.T) {
		d, limitPath := newSession(t)
		c := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c.LoadLimit(limitPath)
		c.Sample(below, false)
		d.inhibitFn = func(bool) error { return battery.ErrWriteUncertain }
		c.Sample(atLimit, false)
		d.inhibitFn = nil
		_ = c.Policy(atLimit, 1, nil) // reconciles: hardware is still at the pre-write state
		raw, err := os.ReadFile(limitPath)
		if err != nil || strings.Contains(string(raw), "inhibitPending") {
			t.Fatalf("unlanded uncertain write left a pending flip: %q err=%v", raw, err)
		}
	})

	t.Run("helper removal is blocked before a crashed session resumes", func(t *testing.T) {
		d, limitPath := newSession(t)
		removed := false
		d.configureFn = func(enable, repair bool) error {
			removed = !enable && !repair
			return nil
		}
		c := battery.NewController(d, battery.Config{CustomMin: 50, HelperCheckSeconds: 10, MachineInfoTimeoutSeconds: 1}, true)
		c.LoadLimit(limitPath)
		if err := c.ConfigureHelper(false, below); err == nil || removed {
			t.Fatalf("helper removed before the crashed session resumed: removed=%v err=%v", removed, err)
		}
	})

	t.Run("rejected automatic write does not leave a pending flip on disk", func(t *testing.T) {
		d, limitPath := newSession(t)
		c := battery.NewController(d, battery.Config{CustomMin: 50}, true)
		c.LoadLimit(limitPath)
		c.Sample(below, false)
		d.inhibitFn = func(bool) error { return errors.New("denied") }
		c.Sample(atLimit, false)
		d.inhibitFn = nil
		raw, err := os.ReadFile(limitPath)
		if err != nil || strings.Contains(string(raw), "inhibitPending") {
			t.Fatalf("rejected write left a pending flip: %q err=%v", raw, err)
		}
		// An external inhibit after the rejected write must not be claimed as this app's write.
		d.state.Inhibited = true
		if st := relaunch(d, limitPath); st.Original != 0 {
			t.Fatalf("external inhibit was claimed after a rejected write: %+v", st)
		}
	})
}
