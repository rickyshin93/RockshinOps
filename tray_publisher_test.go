package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"rockshinops/internal/metrics"
	"rockshinops/internal/prefs"
	"rockshinops/internal/tray"
)

var testBatteryIcon = prefs.BatteryIconPreferences{Style: "macos", ShowPercent: true, LowPowerColor: true}

func TestBatteryProjectionTracksVisibleChanges(t *testing.T) {
	frame := tray.Frame{
		MenuBarItems: []string{"disk", "battery", "cpu"},
		BatteryIcon:  tray.BatteryIconConfig{Style: "color", ShowPercent: true},
	}
	frame.Snapshot.Battery = metrics.Battery{Present: true, Percent: 72}
	plan := projectBatteryPlan(frame, false)
	if !plan.WantItem || !strings.Contains(plan.ToolTip, "72%") || !slices.Equal(plan.SplitItems, []string{"disk", "cpu"}) ||
		!slices.Equal(plan.FallbackItems, []string{"disk", "battery", "cpu"}) {
		t.Fatalf("unexpected battery projection: %+v", plan)
	}
	if projectBatteryPlan(frame, true).BatteryKey == plan.BatteryKey {
		t.Fatal("color icon did not track a change in appearance")
	}
	frame.Snapshot.Battery.Percent = 72.2
	if projectBatteryPlan(frame, false).BatteryKey != plan.BatteryKey {
		t.Fatal("unseen fractional change invalidated the same icon")
	}
	frame.Snapshot.Battery.Charging = true
	if projectBatteryPlan(frame, false).BatteryKey == plan.BatteryKey {
		t.Fatal("charging symbol change ignored")
	}
	frame.Snapshot.Battery.Charging = false
	frame.ChargeManagement = true
	if projectBatteryPlan(frame, false).BatteryKey == plan.BatteryKey {
		t.Fatal("charge management label change ignored")
	}
}

func BenchmarkTrayProjection(b *testing.B) {
	frame := tray.Frame{
		MenuBarItems:     []string{"disk", "cpu", "memory", "network", "battery"},
		ChargeManagement: true,
		BatteryIcon:      tray.BatteryIconConfig{Style: "macos", ShowPercent: true},
	}
	s := &frame.Snapshot
	s.UpdatedAt = time.Now()
	s.Disk.Volume.Total, s.Disk.Volume.Available = 512e9, 103e9
	s.CPU.Ready, s.CPU.Usage = true, 21
	s.Memory.Total, s.Memory.Used = 32e9, 24e9
	s.Network.Ready, s.Network.Download, s.Network.Upload = true, 750000, 2500
	s.Battery.Present, s.Battery.Percent = true, 72
	b.Run("battery", func(b *testing.B) {
		for b.Loop() {
			if !projectBatteryPlan(frame, false).WantItem {
				b.Fatal("missing battery item")
			}
		}
	})
	b.Run("main", func(b *testing.B) {
		items := frame.MenuBarItems[:4]
		for b.Loop() {
			if projectMainTray(frame, items, true, false, "").Title == "" {
				b.Fatal("missing main tray title")
			}
		}
	})
}

func TestSavePreferencesReleasesLockBeforeTrayPresentation(t *testing.T) {
	system := &System{
		monitor: metrics.NewMonitor(metrics.Options{}),
	}
	system.initPrefsStore(filepath.Join(t.TempDir(), "preferences.json"), prefs.Preferences{
		BatteryIcon: testBatteryIcon, Language: "system", MenuBarItems: []string{"disk"},
	}, nil)
	painted := make(chan prefs.Preferences, 1)
	system.publishTray = func(frame tray.Frame) {
		p := system.prefs.Current()
		painted <- p
	}
	done := make(chan error, 1)
	go func() {
		_, err := system.prefs.Save(prefs.Preferences{BatteryIcon: testBatteryIcon, Language: "en", MenuBarItems: []string{"memory"}, UpdateUseSystemProxy: true})
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("tray presentation could not read preferences while the save was waiting")
	}
	if p := <-painted; p.Language != "en" || !p.UpdateUseSystemProxy || p.MenuBarItems[0] != "memory" {
		t.Fatalf("tray saw the wrong saved preferences: %+v", p)
	}
}
