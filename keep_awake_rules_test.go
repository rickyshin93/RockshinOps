package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"rockshinops/internal/localjson"
	"rockshinops/internal/metrics"
)

func TestAwakeRulesMatchLocalTimesAndConditions(t *testing.T) {
	r := awakeRules{Daily: true, From: 22*60 + 15, To: 7*60 + 30, OnPower: true, WhileApp: true}
	now := func(h, m int) time.Time { return time.Date(2026, 12, 12, h, m, 0, 0, time.Local) }
	battery := metrics.Battery{Present: true}
	external := metrics.Battery{Present: true, ExternalPower: true}
	for _, tc := range []struct {
		at      time.Time
		battery metrics.Battery
		running bool
		any     awakeMatch
	}{
		{now(22, 14), battery, false, 0},
		{now(22, 15), battery, false, matchTime},
		{now(0, 0), external, true, matchTime | matchPower | matchApp},
		{now(7, 29), battery, true, matchTime | matchApp},
		{now(7, 30), external, false, matchPower},
		{now(8, 0), external, true, matchPower | matchApp},
		{now(8, 0), metrics.Battery{ExternalPower: true, Present: true, Error: "unavailable"}, true, matchApp},
		{now(8, 0), metrics.Battery{}, false, 0},
	} {
		r.RequireAll = false
		if got := r.match(tc.at, tc.battery, tc.running, 0); got != tc.any {
			t.Errorf("any at %v: got %b, want %b", tc.at, got, tc.any)
		}
		r.RequireAll = true
		if got := r.match(tc.at, tc.battery, tc.running, 0); (got != 0) != (tc.any == matchTime|matchPower|matchApp) {
			t.Errorf("all at %v: got %b", tc.at, got)
		}
	}
	r = awakeRules{Daily: true, From: 540, To: 1080}
	if r.match(now(9, 0), battery, false, 0) != matchTime || r.match(now(18, 0), battery, false, 0) != 0 {
		t.Fatal("daily range must include start and exclude end")
	}
}

func TestAwakeRulesPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keep-awake.json")
	defaults := awakeRules{From: 540, To: 1080}
	if got, err := readAwakeRules(path, defaults); err != nil || got != defaults {
		t.Fatalf("first run = %+v, %v", got, err)
	}
	want := awakeRules{Daily: true, From: 1380, To: 0, WhileApp: true, BundleID: "dev.example", AppName: "Example", RequireAll: true}
	if err := localjson.Write(path, want); err != nil {
		t.Fatal(err)
	}
	if got, err := readAwakeRules(path, defaults); err != nil || got != want {
		t.Fatalf("saved = %+v, %v", got, err)
	}
	for _, input := range []string{`{`, `{"daily":true,"from":5,"to":5}`, `{"from":-1,"to":500}`, `{"from":60,"to":1440}`, `{"from":9,"to":20,"whileApp":true}`} {
		if err := os.WriteFile(path, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readAwakeRules(path, defaults); err == nil {
			t.Errorf("accepted invalid rules: %s", input)
		}
	}
}

func TestAwakePausedPowerSurvivesUnavailableReadings(t *testing.T) {
	rules := awakeRules{OnPower: true, WhileApp: true, RequireAll: true}
	paused := matchPower | matchApp
	unavailable := metrics.Battery{Error: "reading failed"}
	if rules.match(time.Now(), unavailable, true, paused) != paused || rules.match(time.Now(), unavailable, false, paused) != 0 {
		t.Fatal("a failed power read must preserve a combined pause only while the app is still running")
	}
	for _, all := range []bool{false, true} {
		a := newKeepAwake(nil, 15)
		a.rules = awakeRules{OnPower: true, RequireAll: all}
		a.matched, a.paused = matchPower, matchPower
		a.evaluate(unavailable)
		if a.paused != matchPower {
			t.Errorf("requireAll=%t: failed sample cleared manual pause", all)
			continue
		}
		a.evaluate(metrics.Battery{Present: true, ExternalPower: true})
		if a.paused != matchPower || a.assertion != 0 {
			t.Fatal("resumed without a power transition")
		}
		a.evaluate(metrics.Battery{Present: true})
		if a.paused != 0 {
			t.Fatal("actual disconnection should rearm the rule")
		}
	}
}
