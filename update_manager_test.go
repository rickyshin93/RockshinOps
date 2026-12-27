package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"rockshinops/internal/battery"
	"rockshinops/internal/metrics"
)

type fakeUpdateProgress struct {
	sets   [][3]any
	closed bool
}

func (p *fakeUpdateProgress) Set(title, message string, progress float64) {
	p.sets = append(p.sets, [3]any{title, message, progress})
}

func (p *fakeUpdateProgress) Close() { p.closed = true }

func testUpdateManager(t *testing.T, state updateState, check func(context.Context) (*availableUpdate, error), dialog func(mygo.MessageOptions) (mygo.MessageResult, error), relaunch func()) (*updateManager, *fakeUpdateProgress) {
	t.Helper()
	progress := &fakeUpdateProgress{}
	return &updateManager{
		file:     filepath.Join(t.TempDir(), "state", "updater.json"),
		state:    state,
		enabled:  func() bool { return true },
		check:    check,
		version:  func() string { return "0.2.2" },
		relaunch: relaunch,
		isActive: func() bool { return true },
		onActive: func(func()) func() { return func() {} },
		now:      time.Now,
		newProgress: func(string, context.CancelFunc) updateProgressUI {
			return progress
		},
		dialog: dialog,
	}, progress
}

func useTestUpdateLocale(t *testing.T, locale string) {
	t.Helper()
	old := updateLocale
	updateLocale = func() string { return locale }
	t.Cleanup(func() { updateLocale = old })
}

func TestChargeManagementOffPreservesUpdateHandoff(t *testing.T) {
	u, _ := testUpdateManager(t, updateState{}, nil, nil, nil)
	const tok = "test-handoff-token-1"
	u.launchToken = tok
	if err := u.updateState(func(state *updateState) {
		state.Charge = &battery.Handoff{Version: u.version(), Token: tok, Original: 95, Applied: 80}
	}); err != nil {
		t.Fatal(err)
	}
	d := &fakeBatteryAdapter{state: battery.Care{Limit: 80, Levels: []int{80, 85, 90, 95, 100}}}
	c := battery.NewController(d, battery.Config{CustomMin: 20}, false)
	u.resumeCharge(c, func() error { return errors.New("cannot save preference") })
	if c.Enabled() || u.state.Charge == nil {
		t.Fatal("failed preference save must retain the handoff")
	}
	u.resumeCharge(c, func() error { return nil })
	st := c.Policy(metrics.Battery{Present: true}, 1, nil)
	if !c.Enabled() || st.Original != 95 || st.Limit != 80 || u.state.Charge != nil {
		t.Fatalf("active legacy limit was not preserved: enabled=%v st=%+v charge=%v", c.Enabled(), st, u.state.Charge)
	}
}

func TestUpdateHandoffRefusesOwnershipWhenConsumptionWriteFails(t *testing.T) {
	u, _ := testUpdateManager(t, updateState{}, nil, nil, nil)
	const tok = "test-handoff-token-consume-fail"
	u.launchToken = tok
	if err := u.updateState(func(state *updateState) {
		state.Charge = &battery.Handoff{Version: u.version(), Token: tok, Backend: battery.BackendPowerUI, Original: 100, Applied: 80}
	}); err != nil {
		t.Fatal(err)
	}
	// Load the real handoff, then force its consumption write to fail on rename.
	u.load()
	savedPath := u.file
	u.file = t.TempDir()

	d := &fakeBatteryAdapter{state: battery.Care{Backend: battery.BackendPowerUI, Limit: 80, Levels: []int{80, 85, 90, 95, 100}}}
	c1 := battery.NewController(d, battery.Config{CustomMin: 20}, true)
	u.resumeCharge(c1, nil)
	st1 := c1.Policy(metrics.Battery{Present: true}, 1, nil)
	if st1.Original != 0 {
		t.Fatalf("N-P1-07: launch 1 claimed cross-process update handoff despite failing to consume updater state on disk! st=%+v", st1)
	}

	// R10-P1-7: Launch 1 exits, external tool sets hardware to 80%, disk becomes writable again,
	// and Launch 2 starts normally (no --charge-handoff=<tok> CLI arg!).
	// Launch 2 MUST discard the stale on-disk handoff and MUST NOT claim ownership!
	d.state.Limit = 80
	launch2 := &updateManager{file: savedPath, version: u.version, launchToken: ""}
	c2 := battery.NewController(d, battery.Config{CustomMin: 20}, true)
	launch2.resumeCharge(c2, nil)
	st2 := c2.Policy(metrics.Battery{Present: true}, 1, nil)
	if st2.Original != 0 || launch2.state.Charge != nil {
		t.Fatalf("R10-P1-7: manual launch 2 re-claimed stale unconsumed update handoff! st=%+v charge=%+v", st2, launch2.state.Charge)
	}
}

func TestChargeLimitAcrossInstalledUpdate(t *testing.T) {
	useTestUpdateLocale(t, "en")
	up := &availableUpdate{Version: "0.2.3", install: func(context.Context, func(int64, int64)) error { return nil }}
	u, _ := testUpdateManager(t, updateState{AutomaticDownloads: true},
		func(context.Context) (*availableUpdate, error) { return up, nil },
		func(mygo.MessageOptions) (mygo.MessageResult, error) { return mygo.MessageResult{}, nil }, nil)
	c, d := batteryTestFixture(100)
	d.state.CustomMin, d.state.Helper = 20, "enabled"
	b := metrics.Battery{Present: true, Percent: 59}
	if err := c.ControlCharge("limit", 75, 100, b); err != nil {
		t.Fatal(err)
	}
	var relaunchedArgs []string
	u.relaunch = func() {
		relaunchedArgs = u.relaunchArgs()
		if err := c.Finish(u.chargeHandoff()); err != nil {
			t.Fatal(err)
		}
	}
	u.run(false)
	if d.state.Limit != 75 || len(d.writes) != 1 || c.ControlCharge("limit", 80, 75, b) == nil {
		t.Fatalf("updater exit changed the charge limit or left controller open: %v", d.writes)
	}
	next := &updateManager{file: u.file, version: func() string { return up.Version }, launchToken: parseChargeHandoffToken(relaunchedArgs)}
	resumed := battery.NewController(d, battery.Config{CustomMin: 20}, true)
	next.resumeCharge(resumed, nil)
	limitPath := filepath.Join(filepath.Dir(u.file), "charge-limit.json")
	resumed.LoadLimit(limitPath)
	st := resumed.Policy(b, 1, nil)
	if st.Error != "" || st.Original != 100 || st.Limit != 75 || len(d.writes) != 1 {
		t.Fatalf("charge after update: %+v, writes %v", st, d.writes)
	}
	if !next.state.AutomaticDownloads || next.state.LastCheck.IsZero() {
		t.Fatal("lost update preferences")
	}
	if err := resumed.Finish(next.chargeHandoff()); err != nil || d.state.Limit != 100 {
		t.Fatalf("ordinary quit after update: %v, writes %v", err, d.writes)
	}
	again := &updateManager{file: u.file, version: next.version}
	again.load()
	if again.state.Charge != nil {
		t.Fatal("charge handoff was not consumed")
	}
	restarted := battery.NewController(d, battery.Config{CustomMin: 20}, true)
	restarted.LoadLimit(limitPath)
	if restarted.Sample(b, false) != 75 || d.state.Limit != 75 {
		t.Fatalf("ordinary restart lost the limit from the previous version: %v", d.writes)
	}
}

func TestChargeUpdateDeferredRelaunch(t *testing.T) {
	useTestUpdateLocale(t, "en")

	// R11-P1-6: Install -> user chooses "Later" -> later manual Quit (NOT Relaunch!) MUST cleanly
	// restore Original hardware baseline instead of writing a tokenized handoff that a manual launch
	// without CLI args would discard; manual relaunch then resumes saved 80% from charge-limit.json!
	t.Run("Later then manual Quit restores original cleanly without writing mismatched token handoff", func(t *testing.T) {
		u, _ := testUpdateManager(t, updateState{}, nil, func(mygo.MessageOptions) (mygo.MessageResult, error) {
			return mygo.MessageResult{Button: 1}, nil
		}, func() { t.Fatal("unexpected relaunch") })
		u.install(&availableUpdate{Version: "0.2.3", install: func(context.Context, func(int64, int64)) error { return nil }}, false)
		c, d := batteryTestFixture(95)
		limitPath := filepath.Join(filepath.Dir(u.file), "charge-limit.json")
		c.LoadLimit(limitPath)
		b := metrics.Battery{Present: true, ExternalPower: true, Percent: 60}
		if err := c.ControlCharge("limit", 80, 95, b); err != nil {
			t.Fatal(err)
		}
		if err := c.ControlCharge("topUp", 0, 80, b); err != nil {
			t.Fatal(err)
		}
		if u.chargeHandoff() != nil || u.isRelaunching() {
			t.Fatal("R11-P1-6: manual Quit after clicking Later must NOT produce a relaunch handoff")
		}
		if err := c.Finish(u.chargeHandoff()); err != nil || d.state.Limit != 95 || d.state.Temporary {
			t.Fatalf("R11-P1-6: manual Quit after Later did not restore Original 95%%! err=%v state=%+v", err, d.state)
		}
		// Manual launch of new version (zero CLI args!) MUST safely resume saved 80% onto restored 95% baseline!
		next := &updateManager{file: u.file, version: func() string { return "0.2.3" }}
		resumed := battery.NewController(d, battery.Config{CustomMin: 20}, true)
		next.resumeCharge(resumed, nil)
		resumed.LoadLimit(limitPath)
		resumed.Sample(b, false)
		st := resumed.Policy(b, 1, nil)
		if st.Error != "" || st.Original != 95 || st.Limit != 80 {
			t.Fatalf("R11-P1-6: manual launch after Later+Quit failed to resume saved 80%%! st=%+v", st)
		}
	})

	// Immediate Relaunch ("Relaunch Now") preserves Top Up and all 4 hardware transition cases via --charge-handoff=<token>.
	for _, tc := range []struct {
		name         string
		limit        int
		temporary    bool
		wantOriginal int
	}{
		{"temporary top-up", 100, true, 95},
		{"macOS resumed limit", 80, false, 95},
		{"external change", 85, false, 0},
		{"external full charge", 100, false, 0},
	} {
		t.Run("relaunch_"+tc.name, func(t *testing.T) {
			u, _ := testUpdateManager(t, updateState{}, nil, func(mygo.MessageOptions) (mygo.MessageResult, error) {
				return mygo.MessageResult{Button: 1}, nil
			}, func() {})
			u.install(&availableUpdate{Version: "0.2.3", install: func(context.Context, func(int64, int64)) error { return nil }}, false)
			c, d := batteryTestFixture(95)
			limitPath := filepath.Join(filepath.Dir(u.file), "charge-limit.json")
			c.LoadLimit(limitPath)
			b := metrics.Battery{Present: true, ExternalPower: true, Percent: 60}
			if err := c.ControlCharge("limit", 80, 95, b); err != nil {
				t.Fatal(err)
			}
			if err := c.ControlCharge("topUp", 0, 80, b); err != nil {
				t.Fatal(err)
			}
			u.requestRelaunch()
			if err := c.Finish(u.chargeHandoff()); err != nil || !d.state.Temporary || len(d.writes) != 2 {
				t.Fatalf("lost top-up on update relaunch: %v %v", err, d.writes)
			}
			d.state.Limit, d.state.Temporary = tc.limit, tc.temporary
			next := &updateManager{file: u.file, version: func() string { return "0.2.3" }, launchToken: parseChargeHandoffToken(u.relaunchArgs())}
			resumed := battery.NewController(d, battery.Config{CustomMin: 20}, true)
			next.resumeCharge(resumed, nil)
			resumed.LoadLimit(limitPath)
			st := resumed.Policy(b, 1, nil)
			if st.Error != "" || st.Original != tc.wantOriginal || (st.TopUpFrom == 80) != tc.temporary || len(d.writes) != 2 {
				t.Fatalf("top-up after relaunch: %+v, writes %v", st, d.writes)
			}
			b.ExternalPower = false
			resumed.Sample(b, false)
			if tc.wantOriginal != 0 && (d.state.Limit != 80 || d.state.Temporary) {
				t.Fatal("unplug did not resume 80%")
			}
			if err := resumed.Finish(next.chargeHandoff()); err != nil || (tc.wantOriginal == 0 && len(d.writes) != 2) || (tc.wantOriginal != 0 && d.state.Limit != 95) {
				t.Fatalf("unexpected exit writes %v, error %v", d.writes, err)
			}
			again := battery.NewController(d, battery.Config{CustomMin: 20}, true)
			again.LoadLimit(limitPath)
			again.Sample(b, false)
			if again.Policy(b, 1, nil).Original != tc.wantOriginal || (tc.wantOriginal != 0 && d.state.Limit != 80) || (tc.wantOriginal == 0 && len(d.writes) != 2) {
				t.Fatalf("unexpected restart after update: %v", d.writes)
			}
		})
	}
}

func TestChargeUpdateRequiresSuccessfulInstallAndSave(t *testing.T) {
	useTestUpdateLocale(t, "en")
	u, _ := testUpdateManager(t, updateState{}, nil, func(mygo.MessageOptions) (mygo.MessageResult, error) {
		return mygo.MessageResult{}, nil
	}, nil)
	u.install(&availableUpdate{Version: "0.2.3", install: func(context.Context, func(int64, int64)) error { return context.Canceled }}, false)
	c, d := batteryTestFixture(100)
	b := metrics.Battery{Present: true}
	if err := c.ControlCharge("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	if err := c.Finish(u.chargeHandoff()); err != nil || d.state.Limit != 100 || u.state.Charge != nil {
		t.Fatalf("failed install should restore on quit: %v %v", err, d.writes)
	}
	c, d = batteryTestFixture(100)
	if err := c.ControlCharge("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	u.installed = &availableUpdate{Version: "0.2.3"}
	u.relaunchToken = "tok-save-test"
	u.file = t.TempDir()
	if err := c.Finish(u.chargeHandoff()); err == nil || d.state.Limit != 80 || u.state.Charge != nil {
		t.Fatalf("failed save closed controller or changed policy: %v %v", err, d.writes)
	}
	u.file = filepath.Join(u.file, "updater.json")
	if err := c.Finish(u.chargeHandoff()); err != nil {
		t.Fatal(err)
	}
	other := &updateManager{file: u.file, version: func() string { return "0.2.4" }}
	resumed := battery.NewController(d, battery.Config{CustomMin: 20}, true)
	other.resumeCharge(resumed, nil)
	if resumed.Policy(b, 1, nil).Original != 0 || other.state.Charge != nil {
		t.Fatal("different version kept a stale charge handoff")
	}
}

func TestBackgroundAutomaticUpdateOffersRelaunch(t *testing.T) {
	useTestUpdateLocale(t, "en")
	installed := false
	up := &availableUpdate{Version: "0.2.3", install: func(context.Context, func(int64, int64)) error {
		installed = true
		return nil
	}}
	relaunched := false
	var dialogs []mygo.MessageOptions
	u, _ := testUpdateManager(t, updateState{AutomaticDownloads: true},
		func(context.Context) (*availableUpdate, error) { return up, nil },
		func(opts mygo.MessageOptions) (mygo.MessageResult, error) {
			dialogs = append(dialogs, opts)
			return mygo.MessageResult{Button: 0}, nil
		},
		func() { relaunched = true },
	)

	u.run(false)

	if !installed {
		t.Fatal("automatic update was not installed")
	}
	if len(dialogs) != 1 || dialogs[0].Title != "Ready to Relaunch" || len(dialogs[0].Buttons) != 2 || dialogs[0].Buttons[0] != "Relaunch Now" {
		t.Fatalf("automatic install did not finish with a native relaunch alert: %+v", dialogs)
	}
	if !relaunched {
		t.Fatal("accepting the relaunch alert did not relaunch")
	}
}

func TestBackgroundUpdateRespectsSkippedVersion(t *testing.T) {
	installed := false
	up := &availableUpdate{Version: "0.2.3", install: func(context.Context, func(int64, int64)) error {
		installed = true
		return nil
	}}
	var dialogs []mygo.MessageOptions
	u, _ := testUpdateManager(t, updateState{SkippedVersion: "0.2.3"},
		func(context.Context) (*availableUpdate, error) { return up, nil },
		func(opts mygo.MessageOptions) (mygo.MessageResult, error) {
			dialogs = append(dialogs, opts)
			return mygo.MessageResult{}, nil
		},
		func() {},
	)

	u.run(false)

	if installed || len(dialogs) != 0 {
		t.Fatalf("skipped update installed or prompted: installed %v dialogs %+v", installed, dialogs)
	}
}

func TestManualUpdateInstallShowsProgressAndSavesChoice(t *testing.T) {
	useTestUpdateLocale(t, "en")
	up := &availableUpdate{
		Version: "0.2.3",
		Notes:   "- Faster updates",
		install: func(ctx context.Context, progress func(downloaded, total int64)) error {
			progress(5_000_000, 10_000_000)
			progress(10_000_000, 10_000_000)
			return nil
		},
	}
	relaunched := false
	var dialogs []mygo.MessageOptions
	u, progress := testUpdateManager(t, updateState{},
		func(context.Context) (*availableUpdate, error) { return up, nil },
		func(opts mygo.MessageOptions) (mygo.MessageResult, error) {
			dialogs = append(dialogs, opts)
			if len(opts.Buttons) == 3 {
				return mygo.MessageResult{Button: updateButtonInstall, CheckboxChecked: true}, nil
			}
			return mygo.MessageResult{Button: 0}, nil
		},
		func() { relaunched = true },
	)

	u.run(true)

	if len(dialogs) != 2 {
		t.Fatalf("dialogs = %d, want update offer and relaunch offer", len(dialogs))
	}
	offer := dialogs[0]
	if offer.Type != mygo.MessageInfo || offer.CheckboxLabel == "" || len(offer.Buttons) != 3 || offer.DefaultButton != updateButtonInstall || offer.CancelButton != updateButtonLater {
		t.Fatalf("update offer is not the expected native alert: %+v", offer)
	}
	if !strings.Contains(offer.Detail, "Release Notes:") || !strings.Contains(offer.Detail, "Faster updates") {
		t.Fatalf("update offer lacks release notes: %q", offer.Detail)
	}
	if !progress.closed || len(progress.sets) != 2 {
		t.Fatalf("progress did not track and close: %+v", progress)
	}
	if !relaunched {
		t.Fatal("manual install did not relaunch after the native alert")
	}
	data, err := os.ReadFile(u.file)
	if err != nil {
		t.Fatal(err)
	}
	var state updateState
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	if !state.AutomaticDownloads || state.LastCheck.IsZero() {
		t.Fatalf("checkbox and check time were not kept: %+v", state)
	}
}

func TestUpdateManagerConfiguredInterval(t *testing.T) {
	u := &updateManager{}
	u.setCheckInterval(2 * time.Hour)
	if got := u.checkInterval(); got != 2*time.Hour {
		t.Fatalf("configured interval = %v", got)
	}
	u.setCheckInterval(0)
	if got := u.checkInterval(); got != 2*time.Hour {
		t.Fatalf("zero interval replaced the configured interval: %v", got)
	}
}

func TestUpdateManagerZeroIntervalFallsBackToDaily(t *testing.T) {
	if got := (&updateManager{}).checkInterval(); got != updateCheckInterval {
		t.Fatalf("zero interval = %v", got)
	}
}

func TestInitialUpdateDelayUsesLastSuccessfulCheck(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	if got := initialUpdateDelay(time.Time{}, now, updateCheckInterval); got != 10*time.Second {
		t.Fatalf("first launch delay = %v", got)
	}
	if got := initialUpdateDelay(now.Add(-time.Hour), now, updateCheckInterval); got != 23*time.Hour {
		t.Fatalf("recent check delay = %v", got)
	}
	if got := initialUpdateDelay(now.Add(time.Hour), now, updateCheckInterval); got != updateCheckInterval {
		t.Fatalf("future check delay = %v", got)
	}

	if got := initialUpdateDelay(now.Add(-time.Hour), now, 2*time.Hour); got != time.Hour {
		t.Fatalf("custom interval delay = %v", got)
	}
}

func TestLegacyUpdateHandoffWithoutToken(t *testing.T) {
	// R11-P1-5: Upgrading from <=v0.5.20 writes a pre-token updater.json handoff (Token=="") and
	// launches the new version without --charge-handoff. Must preserve ownership (including active
	// Top Up, missing charge-limit.json, and disabled charge pref) and consume the handoff on disk!
	t.Run("active Top Up without charge-limit.json", func(t *testing.T) {
		dir := t.TempDir()
		updaterPath := filepath.Join(dir, "updater.json")
		legacy := updateState{
			Charge: &battery.Handoff{
				Version:   "0.5.21",
				Backend:   battery.BackendPowerUI,
				Original:  95,
				Applied:   100,
				TopUpFrom: 80,
			},
		}
		raw, err := json.Marshal(legacy)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(updaterPath, raw, 0o644); err != nil {
			t.Fatal(err)
		}

		c, d := batteryTestFixture(100)
		d.state.Backend = battery.BackendPowerUI
		d.state.Temporary = true
		next := &updateManager{file: updaterPath, version: func() string { return "0.5.21" }}
		next.resumeCharge(c, nil)

		b := metrics.Battery{Present: true, ExternalPower: true, Percent: 60}
		st := c.Policy(b, 1, nil)
		if st.Error != "" || st.Original != 95 || st.TopUpFrom != 80 {
			t.Fatalf("R11-P1-5: legacy pre-token Top Up handoff dropped! st=%+v", st)
		}
		// Unplug MUST resume 80%, and Finish MUST restore Original 95%!
		b.ExternalPower = false
		c.Sample(b, false)
		if d.state.Limit != 80 || d.state.Temporary {
			t.Fatalf("R11-P1-5: unplug after legacy handoff did not resume 80%%: %+v", d.state)
		}
		if err := c.Finish(nil); err != nil || d.state.Limit != 95 {
			t.Fatalf("R11-P1-5: Finish after legacy handoff did not restore 95%%: err=%v hw=%d", err, d.state.Limit)
		}
		verify := &updateManager{file: updaterPath, version: func() string { return "0.5.21" }}
		verify.load()
		if verify.state.Charge != nil {
			t.Fatal("R11-P1-5: legacy handoff was not consumed from updater.json")
		}
	})

	t.Run("charge management initially off activates and preserves Original", func(t *testing.T) {
		dir := t.TempDir()
		updaterPath := filepath.Join(dir, "updater.json")
		legacy := updateState{
			Charge: &battery.Handoff{
				Version:  "0.5.21",
				Backend:  battery.BackendPowerUI,
				Original: 100,
				Applied:  80,
			},
		}
		raw, err := json.Marshal(legacy)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(updaterPath, raw, 0o644); err != nil {
			t.Fatal(err)
		}

		_, d := batteryTestFixture(80)
		d.state.Backend = battery.BackendPowerUI
		c := battery.NewController(d, battery.Config{CustomMin: 20}, false) // disabled preference!
		activated := false
		next := &updateManager{file: updaterPath, version: func() string { return "0.5.21" }}
		next.resumeCharge(c, func() error {
			activated = true
			c.SetEnabled(true)
			return nil
		})
		if !activated {
			t.Fatal("R11-P1-5: expected activate callback to enable charge management for legacy handoff")
		}
		b := metrics.Battery{Present: true, Percent: 60}
		if st := c.Policy(b, 1, nil); st.Original != 100 || st.Limit != 80 {
			t.Fatalf("R11-P1-5: legacy handoff with disabled pref lost ownership! st=%+v", st)
		}
		if err := c.Finish(nil); err != nil || d.state.Limit != 100 {
			t.Fatalf("R11-P1-5: Finish did not restore Original 100%%! err=%v hw=%d", err, d.state.Limit)
		}
	})
}
