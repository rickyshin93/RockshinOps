package main

import (
	"slices"
	"testing"
	"time"

	"rockshinops/internal/localization"
)

func TestAwakeCountdownShowsRemainingAndLocalEnd(t *testing.T) {
	t.Cleanup(func() { localization.SetLanguage("en") })
	now := time.Date(2026, 11, 24, 21, 30, 0, 100_000_000, time.Local)
	for _, tc := range []struct {
		language string
		end      time.Time
		want     string
	}{
		{"en", now.Add(time.Hour + 30*time.Minute + 30*time.Second), "01:30:30 remaining · Ends at 23:00"},
		{"zh", now.Add(time.Hour), "剩余 01:00:00 · 22:30 结束"},
		{"zh", now.Add(59*time.Minute + 59*time.Second), "剩余 00:59:59 · 22:29 结束"},
		{"en", now.Add(59 * time.Second), "00:00:59 remaining · Ends at 21:30"},
		{"zh", now.Add(200 * time.Millisecond), "剩余 00:00:01 · 21:30 结束"},
		{"zh", now.Add(3 * time.Hour), "剩余 03:00:00 · 11月25日 00:30 结束"},
		{"en", now.Add(3 * time.Hour), "03:00:00 remaining · Ends at Nov 25, 00:30"},
	} {
		localization.SetLanguage(tc.language)
		if got := awakeCountdownLabel(now, tc.end); got != tc.want {
			t.Errorf("%s countdown = %q, want %q", tc.language, got, tc.want)
		}
	}
}

func TestKeepAwakeListsAllPresetsDirectly(t *testing.T) {
	localization.SetLanguage("en")
	cfg, err := parseConfig(configJSON)
	if err != nil {
		t.Fatal(err)
	}
	awake := newKeepAwake(cfg.KeepAwakeMinutes, cfg.KeepAwakeExtendMinutes)
	awake.localize()
	var entries []string
	for _, item := range awake.menu.Submenu {
		if len(item.Submenu) != 0 {
			t.Errorf("%q opens a third column", item.Label)
		}
		if slices.Contains(awake.presets, item) && item.IsVisible() && item.Click != nil {
			entries = append(entries, item.Label)
		}
	}
	want := []string{"15 min", "30 min", "1 hour", "2 hours", "3 hours", "4 hours", "5 hours", "6 hours", "7 hours",
		"8 hours", "9 hours", "10 hours", "11 hours", "12 hours", "24 hours"}
	if !slices.Equal(entries, want) {
		t.Errorf("direct presets = %v, want %v", entries, want)
	}
	if cfg.DefaultAwakeRules.enabled() {
		t.Fatal("first launch must not keep the Mac awake")
	}
}

func TestKeepAwakeTickerRunsOnlyForTimedSessions(t *testing.T) {
	awake := newKeepAwake([]int{30}, 15)
	awake.dispatch = func(fn func()) {}
	awake.syncTicker()
	if awake.stopTick != nil {
		t.Fatal("idle keepAwake started a ticker")
	}
	awake.assertion = 1
	awake.deadline = 0
	awake.syncTicker()
	if awake.stopTick != nil {
		t.Fatal("indefinite keepAwake started a ticker")
	}
	awake.deadline = time.Minute
	awake.syncTicker()
	if awake.stopTick == nil {
		t.Fatal("timed keepAwake did not start a ticker")
	}
	awake.clearSession()
	if awake.stopTick != nil {
		t.Fatal("clearSession did not stop the ticker")
	}
}

func TestKeepAwakeTickDefersSubtitleWhileMenuOpen(t *testing.T) {
	t.Cleanup(func() { localization.SetLanguage("en") })
	localization.SetLanguage("zh")
	awake := newKeepAwake([]int{30}, 15)
	open := false
	awake.menuOpen = func() bool { return open }
	awake.assertion = 1
	awake.deadline = 10 * time.Minute

	now := time.Date(2026, 11, 24, 21, 30, 0, 0, time.Local)
	awake.refreshWith(now, 0, false)
	initial := awakeCountdownLabel(now, now.Add(10*time.Minute))
	if awake.menu.Subtitle != initial || awake.lastStatus != initial {
		t.Fatalf("initial subtitle = %q, want %q", awake.menu.Subtitle, initial)
	}

	open = true
	awake.refreshWith(now.Add(5*time.Second), 5*time.Second, awake.menuOpen())
	if awake.menu.Subtitle != initial || awake.lastStatus != initial {
		t.Fatalf("subtitle mutated while menu open: got %q, want %q", awake.menu.Subtitle, initial)
	}

	open = false
	later := now.Add(10 * time.Second)
	awake.refreshWith(later, 10*time.Second, awake.menuOpen())
	want := awakeCountdownLabel(later, later.Add(10*time.Minute-10*time.Second))
	if awake.menu.Subtitle != want || awake.lastStatus != want {
		t.Fatalf("subtitle after menu close = %q, want %q", awake.menu.Subtitle, want)
	}
}
