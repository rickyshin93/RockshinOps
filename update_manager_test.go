package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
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
