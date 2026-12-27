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
	"rockshinops/internal/localization"
	"rockshinops/internal/metrics"
	"rockshinops/internal/prefs"
	"rockshinops/internal/storage"
)

func alertConfig(t *testing.T) Config {
	t.Helper()
	c, err := parseConfig(configJSON)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestAlertPreferencesAndConfig(t *testing.T) {
	c := alertConfig(t)
	path := filepath.Join(t.TempDir(), "preferences.json")
	if err := os.WriteFile(path, []byte(`{"menuBarItems":["cpu"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := prefs.Read(path, c.defaultPreferences())
	if err != nil || p.Alerts != (prefs.AlertPreferences{}) {
		t.Fatalf("unexpected opt-in after upgrade: %+v, %v", p, err)
	}
	s := System{config: c, monitor: metrics.NewMonitor(metrics.Options{})}
	s.initPrefsStore(path, p, nil)
	p.Alerts = prefs.AlertPreferences{CPU: true, Power: true}
	if _, err := s.prefs.Save(p); err != nil {
		t.Fatal(err)
	}
	s.alerts.cpu = map[alertProcess]alertWindow{{1, "23"}: {active: true}}
	s.alerts.power.active = true
	p.Alerts.CPU = false
	if _, err := s.prefs.Save(p); err != nil {
		t.Fatal(err)
	}
	saved, err := prefs.Read(path, c.defaultPreferences())
	if err != nil || saved.Alerts != p.Alerts || saved.MenuBarItems[0] != "cpu" || len(s.alerts.cpu) != 0 || !s.alerts.power.active {
		t.Fatalf("unrelated preference or alert lost: %+v, %v", saved, err)
	}
	var root map[string]any
	if err := json.Unmarshal(configJSON, &root); err != nil {
		t.Fatal(err)
	}
	rules := root["alertRules"].(map[string]any)
	for key, value := range rules {
		rules[key] = 0
		input, err := json.Marshal(root)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parseConfig(input); err == nil || !strings.Contains(err.Error(), "alertRules") {
			t.Errorf("accepted invalid alertRules.%s: %v", key, err)
		}
		rules[key] = value
	}
}

func TestCPUAlertsUseFreshProcessIdentityAndCoalesce(t *testing.T) {
	c := alertConfig(t)
	var a alertMonitor
	localization.SetLanguage("en")
	p := metrics.Process{PID: 42, Identity: "100", Name: "Worker", CPU: 130, CPUReady: true}
	other := metrics.Process{PID: 44, Identity: "111", Name: "Compiler", CPU: 90, CPUReady: true}
	check := func(sec int, items ...metrics.Process) []mygo.NotificationOptions {
		at := time.Unix(int64(sec), 0)
		return a.check(prefs.AlertPreferences{CPU: true}, &c, metrics.Snapshot{UpdatedAt: at}, metrics.ProcessList{UpdatedAt: at, Items: items})
	}
	for sec := 0; sec <= 150; sec += 5 {
		if sec == 30 {
			p.Identity = "200"
		}
		if sec == 50 {
			p.CPUReady = false
		}
		if sec == 55 {
			p.CPUReady = true
		}
		items := []metrics.Process{p}
		if sec >= 55 {
			items = append(items, other)
		}
		got := check(sec, items...)
		if sec == 115 {
			if len(got) != 1 || !got[0].Silent || got[0].ID != "rockshinops-cpu" || !strings.Contains(got[0].Title, "2 processes") || !strings.Contains(got[0].Body, "Worker (PID 42)") || !strings.Contains(got[0].Body, "130%") {
				t.Fatalf("wrong CPU notification: %+v", got)
			}
		} else if len(got) != 0 {
			t.Fatalf("premature or repeated at %d: %+v", sec, got)
		}
	}
	check(155)
	if len(a.cpu) != 0 {
		t.Fatal("exited process retained")
	}
	stale := metrics.ProcessList{UpdatedAt: time.Unix(160, 0), Items: []metrics.Process{p}}
	a.check(prefs.AlertPreferences{CPU: true}, &c, metrics.Snapshot{UpdatedAt: time.Unix(162, 0)}, stale)
	if len(a.cpu) != 0 {
		t.Fatal("cached process counted as live")
	}
}

func TestCPUAlertShortSpikesAndReadFailuresBreakTheStreak(t *testing.T) {
	c := alertConfig(t)
	c.AlertRules.CPUPercent, c.AlertRules.CPUSeconds = 150, 10
	var a alertMonitor
	for i, cpu := range []float64{160, 149, 160, 160, 160, 160, 160, 160, 160} {
		list := metrics.ProcessList{UpdatedAt: time.Unix(int64(5*i), 0), Items: []metrics.Process{
			{PID: 12, Identity: "123", CPUReady: true, CPU: cpu},
			{PID: 14, Identity: "0", CPUReady: true, CPU: 250},
		}}
		if i == 4 {
			list.Error = "sampling failed"
		}
		_, count := a.checkCPU(&c, list)
		if (i == 7) != (count == 1) || count > 1 {
			t.Fatalf("sample %d triggered %d alerts", i, count)
		}
	}
}

func TestDiskAlertsRequireFreshReadingsAndSustainedRecovery(t *testing.T) {
	c := alertConfig(t)
	localization.SetLanguage("zh")
	t.Cleanup(func() { localization.SetLanguage("en") })
	var a alertMonitor
	for _, tc := range []struct {
		sec                  int64
		gb                   uint64
		cached, failed, want bool
	}{
		{0, 20, false, false, false}, {30, 19, false, false, false}, {60, 19, true, false, false},
		{61, 0, false, true, false}, {90, 19, false, false, false}, {120, 19, false, false, true},
		{150, 19, false, false, false}, {180, 21, false, false, false}, {210, 19, false, false, false},
		{240, 19, false, false, false}, {270, 20, false, false, false}, {300, 22, false, false, false},
		{330, 22, false, false, false}, {360, 19, false, false, false}, {390, 18, false, false, true},
	} {
		d := metrics.Disk{Volume: storage.Volume{Total: 512e9, Available: tc.gb * 1e9}, CapacityFresh: !tc.cached}
		if tc.failed {
			d.CapacityError = "unavailable"
		}
		got := a.check(prefs.AlertPreferences{Disk: true}, &c, metrics.Snapshot{UpdatedAt: time.Unix(tc.sec, 0), Disk: d}, metrics.ProcessList{})
		if len(got) > 1 || (len(got) == 1) != tc.want || tc.want && (!got[0].Silent || got[0].Title != "磁盘可用空间不足" || !strings.Contains(got[0].Body, "20 GB")) {
			t.Fatalf("disk at %d: %+v", tc.sec, got)
		}
	}
}

func TestPowerAlertsRequireMeasuredDischargeAndContinuity(t *testing.T) {
	c := alertConfig(t)
	var a alertMonitor
	watts, load := -25.0, 70.0
	for sec := 0; sec <= 700; sec += 2 {
		b := metrics.Battery{Present: true, Watts: &watts, SystemWatts: &load}
		switch {
		case sec < 130:
			b.ExternalPower = true
		case sec < 260:
			b.Charging = true
		case sec < 390:
			b.Watts = nil
		case sec == 460:
			b.Error = "unavailable"
		case sec > 500 && sec < 530:
			continue
		}
		got := a.check(prefs.AlertPreferences{Power: true}, &c, metrics.Snapshot{UpdatedAt: time.Unix(int64(sec), 0), Battery: b}, metrics.ProcessList{})
		if sec == 650 {
			if len(got) != 1 || !got[0].Silent || got[0].ID != "rockshinops-power" || !strings.Contains(got[0].Body, "25.0 W") {
				t.Fatalf("wrong battery notice: %+v", got)
			}
		} else if len(got) != 0 {
			t.Fatalf("power at %d: %+v", sec, got)
		}
	}
}

func TestAlertDeliveryReportsFailures(t *testing.T) {
	var s System
	for _, tc := range []struct {
		err    error
		status string
	}{
		{mygo.ErrNotificationsDenied, "denied"}, {context.Canceled, "denied"}, {errors.New("unavailable"), "failed"}, {nil, ""},
	} {
		ctx := s.alerts.begin(t.Context(), diskAlert)
		s.finishAlert(ctx, diskAlert, tc.err)
		if got := s.AlertError(); got != tc.status {
			t.Fatalf("delivery error %v: %q", tc.err, got)
		}
	}
}

func TestCPUAlertPartialSampleIsNotRecovery(t *testing.T) {
	c := alertConfig(t)
	var a alertMonitor
	p := metrics.Process{PID: 42, Identity: "123", CPUReady: true, CPU: 110}
	for sec := 0; sec <= 150; sec += 5 {
		list := metrics.ProcessList{UpdatedAt: time.Unix(int64(sec), 0), Total: 1, Items: []metrics.Process{p}}
		if sec == 65 {
			list.Items, list.Skipped = nil, 1
		} else if sec == 70 {
			list.Items[0].CPUReady = false
		}
		_, count := a.checkCPU(&c, list)
		if count != 0 && sec != 60 || sec == 60 && count != 1 {
			t.Errorf("at %d seconds got %d notifications", sec, count)
		}
	}
	a.checkCPU(&c, metrics.ProcessList{UpdatedAt: time.Unix(155, 0), Skipped: 1})
	if len(a.cpu) != 1 {
		t.Fatal("partial sample discarded an active alert")
	}
	expired := a
	expired.checkCPU(&c, metrics.ProcessList{UpdatedAt: time.Unix(151+int64(c.AlertRules.RecoverySeconds), 0), Skipped: 1})
	if len(expired.cpu) != 0 {
		t.Fatal("indefinite partial samples retained an absent process")
	}
	p.Identity = "456"
	a.checkCPU(&c, metrics.ProcessList{UpdatedAt: time.Unix(160, 0), Skipped: 1, Items: []metrics.Process{p}})
	if len(a.cpu) != 1 {
		t.Fatal("reused PID retained the previous process")
	}
	a.checkCPU(&c, metrics.ProcessList{UpdatedAt: time.Unix(165, 0), Skipped: 1})
	if len(a.cpu) != 0 {
		t.Fatal("partial sample retained a pending streak")
	}
}

func TestDisabledAlertIgnoresLatePermissionError(t *testing.T) {
	c := alertConfig(t)
	p := c.defaultPreferences()
	p.Alerts = prefs.AlertPreferences{Disk: true, CPU: true}
	s := System{monitor: metrics.NewMonitor(metrics.Options{})}
	s.initPrefsStore(filepath.Join(t.TempDir(), "prefs.json"), p, nil)
	disk := s.alerts.begin(t.Context(), diskAlert)
	cpu := s.alerts.begin(t.Context(), cpuAlert)
	p.Alerts.Disk = false
	if _, err := s.prefs.Save(p); err != nil {
		t.Fatal(err)
	}
	if disk.Err() != context.Canceled || cpu.Err() != nil {
		t.Fatalf("cancel must be scoped to the disabled rule, disk=%v cpu=%v", disk.Err(), cpu.Err())
	}
	s.finishAlert(disk, diskAlert, mygo.ErrNotificationsDenied)
	if s.AlertError() != "" {
		t.Fatalf("disabled alert left a stale failure: %q", s.AlertError())
	}
	newCPU := s.alerts.begin(t.Context(), cpuAlert)
	s.finishAlert(cpu, cpuAlert, mygo.ErrNotificationsDenied)
	if newCPU.Err() != nil || s.AlertError() != "" {
		t.Fatal("previous delivery overwrote its replacement")
	}
	s.finishAlert(newCPU, cpuAlert, nil)
	if len(s.alerts.pending) != 0 {
		t.Fatal("completed delivery retained")
	}
}

func TestAlertsRespectSlowerMetricsTicker(t *testing.T) {
	c := alertConfig(t)
	c.MetricsIntervalSeconds, c.SampleIntervalSeconds, c.ProcessIntervalSeconds = 10, 1, 1
	c.AlertRules.CPUSeconds, c.AlertRules.DiskSeconds = 20, 20
	var a alertMonitor
	p := metrics.Process{PID: 42, Identity: "100", Name: "Worker", CPU: 100, CPUReady: true}
	disk := metrics.Disk{CapacityFresh: true, Volume: storage.Volume{Total: 100e9, Available: 1e9}}
	for _, second := range []int64{0, 10, 20, 30} {
		at := time.Unix(second, 0)
		got := a.check(prefs.AlertPreferences{CPU: true, Disk: true}, &c, metrics.Snapshot{UpdatedAt: at, Disk: disk}, metrics.ProcessList{UpdatedAt: at, Items: []metrics.Process{p}})
		if (second == 20 && len(got) != 2) || (second != 20 && len(got) != 0) {
			t.Errorf("at %d: expected both alerts once at 20s, got %v", second, got)
		}
	}
}
