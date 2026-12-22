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
	if err := u.updateState(func(state *updateState) {
		state.Charge = &chargeHandoff{Version: u.version(), Original: 95, Applied: 80}
	}); err != nil {
		t.Fatal(err)
	}
	c := &chargeController{}
	u.resumeCharge(c, func() error { return errors.New("cannot save preference") })
	if c.enabled || c.original != 0 || u.state.Charge == nil {
		t.Fatal("failed preference save must retain the handoff")
	}
	u.resumeCharge(c, func() error { return nil })
	if !c.enabled || c.original != 95 || c.applied != 80 || u.state.Charge != nil {
		t.Fatal("active legacy limit was not preserved")
	}
}

func TestChargeLimitAcrossInstalledUpdate(t *testing.T) {
	useTestUpdateLocale(t, "en")
	up := &availableUpdate{Version: "0.2.3", install: func(context.Context, func(int64, int64)) error { return nil }}
	u, _ := testUpdateManager(t, updateState{AutomaticDownloads: true},
		func(context.Context) (*availableUpdate, error) { return up, nil },
		func(mygo.MessageOptions) (mygo.MessageResult, error) { return mygo.MessageResult{}, nil }, nil)
	c, d := chargerFixture(100)
	d.state.CustomMin, d.state.Helper = 20, "enabled"
	b := metrics.Battery{Present: true, Percent: 59}
	if err := c.change("limit", 75, 100, b); err != nil {
		t.Fatal(err)
	}
	u.relaunch = func() {
		if err := c.finish(u); err != nil {
			t.Fatal(err)
		}
	}
	u.run(false)
	if !c.closed || d.state.Limit != 75 || len(d.writes) != 1 {
		t.Fatalf("updater exit changed the charge limit: %v", d.writes)
	}
	next := &updateManager{file: u.file, version: func() string { return up.Version }}
	resumed := &chargeController{device: d, enabled: true}
	next.resumeCharge(resumed, nil)
	limitPath := filepath.Join(filepath.Dir(u.file), "charge-limit.json")
	resumed.loadLimit(limitPath)
	st, err := resumed.read()
	if err != nil || st.Original != 100 || st.Limit != 75 || len(d.writes) != 1 {
		t.Fatalf("charge after update: %+v %v, writes %v", st, err, d.writes)
	}
	if !next.state.AutomaticDownloads || next.state.LastCheck.IsZero() {
		t.Fatal("lost update preferences")
	}
	if err := resumed.finish(next); err != nil || d.state.Limit != 100 {
		t.Fatalf("ordinary quit after update: %v, writes %v", err, d.writes)
	}
	again := &updateManager{file: u.file, version: next.version}
	again.load()
	if again.state.Charge != nil {
		t.Fatal("charge handoff was not consumed")
	}
	restarted := &chargeController{device: d, enabled: true}
	restarted.loadLimit(limitPath)
	if restarted.sample(b, false) != 75 || d.state.Limit != 75 {
		t.Fatalf("ordinary restart lost the limit from the previous version: %v", d.writes)
	}
}

func TestChargeUpdateDeferredRelaunch(t *testing.T) {
	useTestUpdateLocale(t, "en")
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
		t.Run(tc.name, func(t *testing.T) {
			u, _ := testUpdateManager(t, updateState{}, nil, func(mygo.MessageOptions) (mygo.MessageResult, error) {
				return mygo.MessageResult{Button: 1}, nil
			}, func() { t.Fatal("unexpected relaunch") })
			u.install(&availableUpdate{Version: "0.2.3", install: func(context.Context, func(int64, int64)) error { return nil }}, false)
			c, d := chargerFixture(95)
			limitPath := filepath.Join(filepath.Dir(u.file), "charge-limit.json")
			c.loadLimit(limitPath)
			b := metrics.Battery{Present: true, ExternalPower: true, Percent: 60}
			if err := c.change("limit", 80, 95, b); err != nil {
				t.Fatal(err)
			}
			if err := c.change("topUp", 0, 80, b); err != nil {
				t.Fatal(err)
			}
			if err := c.finish(u); err != nil || !d.state.Temporary || len(d.writes) != 2 {
				t.Fatalf("lost top-up on update: %v %v", err, d.writes)
			}
			d.state.Limit, d.state.Temporary = tc.limit, tc.temporary
			next := &updateManager{file: u.file, version: func() string { return "0.2.3" }}
			resumed := &chargeController{device: d, enabled: true}
			next.resumeCharge(resumed, nil)
			resumed.loadLimit(limitPath)
			st, err := resumed.read()
			if err != nil || st.Original != tc.wantOriginal || (st.TopUpFrom == 80) != tc.temporary || len(d.writes) != 2 {
				t.Fatalf("top-up after relaunch: %+v %v, writes %v", st, err, d.writes)
			}
			b.ExternalPower = false
			resumed.sample(b, false)
			if tc.wantOriginal != 0 && (d.state.Limit != 80 || d.state.Temporary) {
				t.Fatal("unplug did not resume 80%")
			}
			if err := resumed.finish(next); err != nil || (tc.wantOriginal == 0 && len(d.writes) != 2) || (tc.wantOriginal != 0 && d.state.Limit != 95) {
				t.Fatalf("unexpected exit writes %v, error %v", d.writes, err)
			}
			again := &chargeController{device: d, enabled: true}
			again.loadLimit(limitPath)
			again.sample(b, false)
			if again.original != tc.wantOriginal || (tc.wantOriginal != 0 && d.state.Limit != 80) || (tc.wantOriginal == 0 && len(d.writes) != 2) {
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
	c, d := chargerFixture(100)
	b := metrics.Battery{Present: true}
	if err := c.change("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	if err := c.finish(u); err != nil || d.state.Limit != 100 || u.state.Charge != nil {
		t.Fatalf("failed install should restore on quit: %v %v", err, d.writes)
	}
	c, d = chargerFixture(100)
	if err := c.change("limit", 80, 100, b); err != nil {
		t.Fatal(err)
	}
	u.installed = &availableUpdate{Version: "0.2.3"}
	u.file = t.TempDir()
	if err := c.finish(u); err == nil || c.closed || d.state.Limit != 80 || u.state.Charge != nil {
		t.Fatalf("failed save closed controller or changed policy: %v %v", err, d.writes)
	}
	u.file = filepath.Join(u.file, "updater.json")
	if err := c.finish(u); err != nil {
		t.Fatal(err)
	}
	other := &updateManager{file: u.file, version: func() string { return "0.2.4" }}
	resumed := &chargeController{device: d, enabled: true}
	other.resumeCharge(resumed, nil)
	if resumed.original != 0 || other.state.Charge != nil {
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
