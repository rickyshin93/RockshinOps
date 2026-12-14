package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"rockshinops/internal/localization"
)

func TestIdleSleepAssertionNativeTimeoutAndRelease(t *testing.T) {
	for _, tc := range []struct {
		kind    string
		display bool
	}{
		{"PreventUserIdleSystemSleep", false},
		{"PreventUserIdleDisplaySleep", true},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			id, err := takeIdleSleepAssertion(2*time.Second, tc.display)
			requireAwakeOK(t, err)
			t.Cleanup(func() { requireAwakeOK(t, releaseIdleSleepAssertion(id)) })
			requireAwakeAssertion(t, tc.kind)
			until := time.Now().Add(5 * time.Second)
			for len(awakeAssertions(t)) != 0 {
				if time.Now().After(until) {
					t.Fatal("the operating system did not turn the assertion off")
				}
				time.Sleep(100 * time.Millisecond)
			}
		})
	}
}

func TestKeepAwakeSwitchExtendAndStop(t *testing.T) {
	a := newKeepAwake([]int{30, 60, 120}, 15)
	t.Cleanup(func() { requireAwakeOK(t, a.stop()) })
	requireAwakeOK(t, a.start(time.Hour))
	initialDeadline := a.deadline
	requireAwakeAssertion(t, "PreventUserIdleSystemSleep")
	if !a.extendItem.IsVisible() || !a.displayItem.IsVisible() || a.displayItem.IsChecked() {
		t.Fatal("timed session should show Extend and the unchecked display option")
	}

	requireAwakeOK(t, a.toggleDisplay())
	if a.deadline != initialDeadline || !a.displayItem.IsChecked() {
		t.Fatal("enabling the display option should keep the deadline and check the menu item")
	}
	requireAwakeKinds(t, awakeAssertions(t), "PreventUserIdleSystemSleep", "PreventUserIdleDisplaySleep")
	requireAwakeOK(t, a.extend())
	if a.deadline != initialDeadline+15*time.Minute || !a.displayItem.IsChecked() {
		t.Fatal("extension should add time to the original deadline and preserve the display option")
	}
	requireAwakeKinds(t, awakeAssertions(t), "PreventUserIdleSystemSleep", "PreventUserIdleDisplaySleep")
	requireAwakeOK(t, a.toggleDisplay())
	requireAwakeAssertion(t, "PreventUserIdleSystemSleep")

	requireAwakeOK(t, a.start(0))
	requireAwakeOK(t, a.extend())
	if a.deadline != 0 || a.extendItem.IsVisible() || a.displayItem.IsChecked() {
		t.Fatal("a new indefinite session should hide Extend and preserve the unchecked display option")
	}
	if a.menu.Subtitle != localization.T("无限期") {
		t.Fatalf("wrong indefinite subtitle: %q", a.menu.Subtitle)
	}
	requireAwakeAssertion(t, "PreventUserIdleSystemSleep")
	requireAwakeOK(t, a.toggleDisplay())
	requireAwakeKinds(t, awakeAssertions(t), "PreventUserIdleSystemSleep", "PreventUserIdleDisplaySleep")

	requireAwakeOK(t, a.stop())
	if a.menu.Subtitle != "" || a.stopItem.IsVisible() || !a.displayItem.IsVisible() || a.displayItem.IsChecked() {
		t.Fatal("stopping should clear the subtitle and session actions")
	}
	if active := awakeAssertions(t); len(active) != 0 {
		t.Fatalf("stopping left active assertions: %v", active)
	}
}

func TestKeepAwakePreservesDisplayAcrossChanges(t *testing.T) {
	a := newKeepAwake([]int{30}, 15)
	t.Cleanup(func() { requireAwakeOK(t, a.stop()) })
	requireAwakeOK(t, a.toggleDisplay())
	if len(awakeAssertions(t)) != 0 || !a.displayItem.IsChecked() {
		t.Fatal("choosing display mode before a session should not start it")
	}
	for _, duration := range []time.Duration{time.Hour, 0, time.Minute} {
		requireAwakeOK(t, a.start(duration))
		if !a.displayItem.IsChecked() {
			t.Fatal("changing time disabled display mode")
		}
		requireAwakeKinds(t, awakeAssertions(t), "PreventUserIdleSystemSleep", "PreventUserIdleDisplaySleep")
	}
	requireAwakeOK(t, a.stop())
	requireAwakeOK(t, a.start(time.Minute))
	requireAwakeAssertion(t, "PreventUserIdleSystemSleep")
}

func TestKeepAwakeExpiresByElapsedTimeAcrossClockChanges(t *testing.T) {
	a := newKeepAwake([]int{30}, 15)
	t.Cleanup(func() { requireAwakeOK(t, a.stop()) })
	requireAwakeOK(t, a.start(30*time.Minute))
	wall := time.Date(2026, 11, 25, 12, 0, 0, 0, time.Local)
	elapsed := a.deadline - 5*time.Minute
	for _, now := range []time.Time{wall.Add(time.Hour), wall.Add(-time.Hour)} {
		a.refreshAt(now, elapsed)
		if a.assertion == 0 || a.menu.Subtitle != awakeCountdownLabel(now, now.Add(5*time.Minute)) {
			t.Fatalf("wall time %v changed remaining duration: %s", now, a.menu.Subtitle)
		}
	}
	a.refreshAt(wall.Add(-time.Hour), a.deadline)
	if a.assertion != 0 || a.menu.Subtitle != "" {
		t.Fatal("elapsed deadline must end the session despite the backward clock adjustment")
	}
}

func TestKeepAwakeExpiresEvenWhileMenuOpen(t *testing.T) {
	a := newKeepAwake([]int{30}, 15)
	a.menuOpen = func() bool { return true }
	t.Cleanup(func() { requireAwakeOK(t, a.stop()) })
	requireAwakeOK(t, a.start(30*time.Minute))
	initial := a.menu.Subtitle
	if initial == "" {
		t.Fatal("start must populate the initial countdown subtitle")
	}
	wall := time.Date(2026, 11, 25, 12, 0, 0, 0, time.Local)
	a.refreshWith(wall, a.deadline-time.Minute, true)
	if a.menu.Subtitle != initial {
		t.Fatalf("deferred tick mutated subtitle while menu open: got %q, want %q", a.menu.Subtitle, initial)
	}
	a.refreshWith(wall.Add(time.Minute), a.deadline, true)
	if a.assertion != 0 || a.menu.Subtitle != "" {
		t.Fatal("expired timed session must still stop while menu tracking is active")
	}
}

func awakeAssertions(t *testing.T) []string {
	t.Helper()
	output, err := exec.Command("/usr/bin/pmset", "-g", "assertions").Output()
	requireAwakeOK(t, err)
	pid := fmt.Sprintf("pid %d(", os.Getpid())
	var active []string
	for _, line := range strings.Split(string(output), "\n") {
		if strings.Contains(line, pid) && strings.Contains(line, "RockshinOps: Keep Awake") {
			active = append(active, line)
		}
	}
	return active
}

func requireAwakeAssertion(t *testing.T, kind string) {
	t.Helper()
	active := awakeAssertions(t)
	requireAwakeKinds(t, active, kind)
}

func requireAwakeKinds(t *testing.T, active []string, kinds ...string) {
	t.Helper()
	if len(active) != len(kinds) {
		t.Fatalf("want %v assertions, got %v", kinds, active)
	}
	for _, kind := range kinds {
		if !strings.Contains(strings.Join(active, "\n"), kind+" named:") {
			t.Fatalf("missing %s assertion in %v", kind, active)
		}
	}
}

func requireAwakeOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestKeepAwakeRechecksNativeRequests(t *testing.T) {
	a := newKeepAwake([]int{30}, 15)
	t.Cleanup(func() { requireAwakeOK(t, a.stop()) })
	requireAwakeOK(t, a.start(time.Minute))
	requireAwakeOK(t, a.toggleDisplay())
	deadline, original := a.deadline, a.awakeLease
	requireAwakeOK(t, a.verify())
	if a.awakeLease != original {
		t.Fatal("healthy assertions were replaced")
	}
	for _, display := range []bool{true, false} {
		id := a.assertion
		if display {
			id = a.displayID
		}
		requireAwakeOK(t, releaseIdleSleepAssertion(id))
		requireAwakeOK(t, a.verify())
		if a.deadline != deadline || !a.displayAwake || !awakeAssertionActive(a.assertion) || !awakeAssertionActive(a.displayID) {
			t.Fatalf("failed to restore the same timed session after losing assertion %d", id)
		}
		requireAwakeKinds(t, awakeAssertions(t), "PreventUserIdleSystemSleep", "PreventUserIdleDisplaySleep")
	}
}

func TestKeepAwakeAutoLifecycle(t *testing.T) {
	a := newKeepAwake([]int{30}, 15)
	t.Cleanup(func() { requireAwakeOK(t, a.stop()) })
	a.rules = awakeRules{OnPower: true, WhileApp: true, AppName: "Example", Display: true}
	a.applyMatch(matchPower)
	original := a.awakeLease
	a.applyMatch(matchPower | matchApp)
	if !a.automatic || !a.displayAwake || a.awakeLease != original || !strings.Contains(a.lastStatus, "Example") {
		t.Fatalf("second condition should update the reason on the same session: %s", a.lastStatus)
	}
	requireAwakeKinds(t, awakeAssertions(t), "PreventUserIdleSystemSleep", "PreventUserIdleDisplaySleep")
	requireAwakeOK(t, a.endSession())
	a.applyMatch(matchApp | matchPower)
	if a.assertion != 0 || !a.resumeItem.IsVisible() {
		t.Fatal("manual stop must suppress active triggers")
	}
	a.applyMatch(matchApp)
	a.applyMatch(matchPower | matchApp)
	if !a.automatic || strings.Contains(a.lastStatus, "Example") {
		t.Fatal("only the newly reconnected power source should have resumed")
	}
	a.applyMatch(matchApp)
	if a.assertion != 0 || len(awakeAssertions(t)) != 0 {
		t.Fatal("automatic session must end when its last eligible reason goes away")
	}
	a.applyMatch(0)
	a.applyMatch(matchApp)
	requireAwakeOK(t, a.start(time.Minute))
	deadline := a.deadline
	a.applyMatch(0)
	a.applyMatch(matchPower)
	if a.automatic || a.assertion == 0 || a.deadline != deadline {
		t.Fatal("automatic conditions overrode a manual session")
	}
	a.refreshAt(time.Now(), deadline)
	a.applyMatch(matchPower)
	if !a.automatic {
		t.Fatal("manual expiry should return control to automation")
	}
	a.applyMatch(0)
	if len(awakeAssertions(t)) != 0 {
		t.Fatal("last trigger left stale assertions")
	}
}

func TestKeepAwakeEndCurrentSessionFromBothMenus(t *testing.T) {
	localization.SetLanguage("zh")
	t.Cleanup(func() { localization.SetLanguage("en") })
	a := newKeepAwake([]int{30}, 15)
	t.Cleanup(func() { requireAwakeOK(t, a.stop()) })
	a.localize()
	if a.stopItem.Label != localization.T("结束当前会话") {
		t.Fatalf("unexpected tray action %q", a.stopItem.Label)
	}
	actions := []*mygo.MenuItem{a.stopItem}
	for _, item := range a.menu.Submenu {
		if item.Label == a.stopItem.Label {
			actions = append(actions, item)
		}
	}
	if len(actions) != 2 || actions[0] == actions[1] {
		t.Fatal("the tray and session submenu need separate End Current Session actions")
	}
	for _, action := range actions {
		if action.IsVisible() {
			t.Fatal("End Current Session visible without a session")
		}
		a.applyMatch(matchPower)
		requireAwakeOK(t, a.toggleDisplay())
		if !actions[0].IsVisible() || !actions[1].IsVisible() {
			t.Fatal("missing end action during automatic session")
		}
		action.Click(action, nil)
		a.applyMatch(matchPower)
		if a.assertion != 0 || a.displayID != 0 || a.paused != matchPower || len(awakeAssertions(t)) != 0 {
			t.Fatal("end must release both requests and pause current triggers")
		}
		a.applyMatch(0)
	}
}
