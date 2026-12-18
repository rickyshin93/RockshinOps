package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/egoist/mygo"
	"rockshinops/internal/localization"
	"rockshinops/internal/metrics"
	"rockshinops/internal/storage"
)

type AlertPreferences struct {
	CPU         bool `json:"cpu"`
	Disk        bool `json:"disk"`
	Power       bool `json:"power"`
	BatteryHeat bool `json:"batteryHeat"`
	Charged     bool `json:"charged"`
}

type AlertRules struct {
	CPUPercent      int    `json:"cpuPercent"`
	CPUSeconds      int    `json:"cpuSeconds"`
	DiskGB          uint32 `json:"diskGB"`
	DiskSeconds     int    `json:"diskSeconds"`
	PowerWatts      int    `json:"powerWatts"`
	PowerSeconds    int    `json:"powerSeconds"`
	BatteryCelsius  int    `json:"batteryCelsius"`
	BatterySeconds  int    `json:"batterySeconds"`
	RecoverySeconds int    `json:"recoverySeconds"`
}

// A window times the transition away from its current state. A missing
// reading breaks the streak, but cannot prove an active incident recovered.
type alertWindow struct {
	active      bool
	since, last time.Time
}

func (w *alertWindow) interrupt() { w.since = time.Time{} }

func (w *alertWindow) observe(at time.Time, abnormal bool, interval, trigger, recovery int) bool {
	last := w.last
	w.last = at
	if abnormal == w.active {
		w.interrupt()
		return false
	}
	if w.since.IsZero() || !at.After(last) || at.Sub(last).Seconds() > 3*float64(interval) {
		w.since = at
	}
	if w.active {
		trigger = recovery
	}
	if at.Sub(w.since).Seconds() < float64(trigger) {
		return false
	}
	w.active = abnormal
	w.interrupt()
	return abnormal
}

type alertProcess struct {
	pid   int
	start string
}

type alertMonitor struct {
	cpu                map[alertProcess]alertWindow
	disk, power        alertWindow
	heat               alertWindow
	goal, notifiedGoal int
	pending            map[string]context.CancelFunc
}

const (
	cpuAlert     = "rockshinops-cpu"
	diskAlert    = "rockshinops-disk"
	powerAlert   = "rockshinops-power"
	heatAlert    = "rockshinops-battery-heat"
	chargedAlert = "rockshinops-charged"
)

func (a *alertMonitor) cancel(id string) {
	if cancel := a.pending[id]; cancel != nil {
		cancel()
		delete(a.pending, id)
	}
}

// Register while holding System.mu so a concurrent preference change also
// cancels a request that hasn't reached the notification center yet.
func (a *alertMonitor) begin(parent context.Context, id string) context.Context {
	if a.pending == nil {
		a.pending = make(map[string]context.CancelFunc)
	}
	a.cancel(id)
	ctx, cancel := context.WithCancel(parent)
	a.pending[id] = cancel
	return ctx
}

func (a *alertMonitor) resetDisabled(p AlertPreferences) {
	if !p.BatteryHeat {
		a.cancel(heatAlert)
		a.heat = alertWindow{}
	}
	if !p.Charged {
		a.cancel(chargedAlert)
		a.notifiedGoal = 0
	}
	if !p.CPU {
		a.cancel(cpuAlert)
		a.cpu = nil
	}
	if !p.Disk {
		a.cancel(diskAlert)
		a.disk = alertWindow{}
	}
	if !p.Power {
		a.cancel(powerAlert)
		a.power = alertWindow{}
	}
}

func (a *alertMonitor) check(p AlertPreferences, c *Config, s metrics.Snapshot, processes metrics.ProcessList) []mygo.NotificationOptions {
	var notices []mygo.NotificationOptions
	add := func(id, title, body string) {
		notices = append(notices, mygo.NotificationOptions{ID: id, Title: title, Body: body, Silent: true})
	}
	r := c.AlertRules
	if p.CPU && processes.UpdatedAt.Equal(s.UpdatedAt) {
		peak, count := a.checkCPU(c, processes)
		if count > 0 {
			title := localization.T("进程持续占用 CPU")
			if count > 1 {
				title = fmt.Sprintf(localization.T("%d 个进程持续占用 CPU"), count)
			}
			add(cpuAlert, title, fmt.Sprintf(localization.T("%s（PID %d）已持续 %d 秒占用至少 %d%%，当前 %.0f%%。"), peak.Name, peak.PID, r.CPUSeconds, r.CPUPercent, peak.CPU))
		}
	}
	if p.Disk && s.Disk.CapacityFresh {
		v := s.Disk.Volume
		if s.Disk.CapacityError != "" || v.Total == 0 {
			a.disk.interrupt()
		} else if a.disk.observe(s.UpdatedAt, v.Available < uint64(r.DiskGB)*1_000_000_000, max(c.MetricsIntervalSeconds, c.SampleIntervalSeconds), r.DiskSeconds, r.RecoverySeconds) {
			add(diskAlert, localization.T("磁盘可用空间不足"), fmt.Sprintf(localization.T("当前用户可写空间已持续 %d 秒低于 %d GB，剩余 %s。"), r.DiskSeconds, r.DiskGB, storage.FormatCapacity(v.Available)))
		}
	}
	b := s.Battery
	if p.Power {
		switch {
		case b.Error != "" || !b.Present:
			a.power.interrupt()
		case b.ExternalPower || b.Charging:
			a.power.observe(s.UpdatedAt, false, c.MetricsIntervalSeconds, r.PowerSeconds, r.RecoverySeconds)
		case b.Watts == nil:
			a.power.interrupt()
		case a.power.observe(s.UpdatedAt, -*b.Watts >= float64(r.PowerWatts), c.MetricsIntervalSeconds, r.PowerSeconds, r.RecoverySeconds):
			add(powerAlert, localization.T("电池耗电过快"), fmt.Sprintf(localization.T("放电功率已持续 %d 秒达到或超过 %d W，当前 %.1f W。"), r.PowerSeconds, r.PowerWatts, -*b.Watts))
		}
	}
	if p.BatteryHeat {
		temp := s.Sensors.TemperatureSummary.Battery
		if temp == nil {
			temp = b.Temperature
		}
		if !b.Present || b.Error != "" || temp == nil {
			a.heat.interrupt()
		} else if a.heat.observe(s.UpdatedAt, *temp >= float64(r.BatteryCelsius), c.MetricsIntervalSeconds, r.BatterySeconds, r.RecoverySeconds) {
			add(heatAlert, localization.T("电池温度偏高"), fmt.Sprintf(localization.T("电池温度已持续 %d 秒达到或超过 %d°C，当前 %.1f°C。"), r.BatterySeconds, r.BatteryCelsius, *temp))
		}
	}
	if p.Charged && b.Present && b.Error == "" {
		goal := a.goal
		if b.Percent >= 100 {
			goal = 100
		}
		if !b.ExternalPower {
			a.notifiedGoal = 0
		} else if goal > 0 && a.notifiedGoal != goal && b.Percent >= float64(goal) && (goal == 100 || !b.Charging) {
			a.notifiedGoal = goal
			add(chargedAlert, localization.T("电池已达到目标电量"), fmt.Sprintf(localization.T("当前电量为 %.0f%%，可以拔下电源。"), b.Percent))
		}
	}
	return notices
}

func (a *alertMonitor) checkCPU(c *Config, list metrics.ProcessList) (peak metrics.Process, count int) {
	if list.Error != "" {
		for key, w := range a.cpu {
			w.interrupt()
			a.cpu[key] = w
		}
		return
	}
	// Retain only processes with a pending or active incident. PID reuse
	// and process exit both discard the old streak.
	next := make(map[alertProcess]alertWindow)
	r := c.AlertRules
	for _, p := range list.Items {
		if p.Identity == "" || p.Identity == "0" {
			continue
		}
		key := alertProcess{p.PID, p.Identity}
		w := a.cpu[key]
		if !p.CPUReady {
			w.interrupt()
		} else if w.observe(list.UpdatedAt, p.CPU >= float64(r.CPUPercent), max(c.MetricsIntervalSeconds, c.ProcessIntervalSeconds), r.CPUSeconds, r.RecoverySeconds) {
			count++
			if p.CPU > peak.CPU {
				peak = p
			}
		}
		if w.active || !w.since.IsZero() {
			next[key] = w
		}
	}
	// A partial enumeration cannot distinguish an exit from a missed read.
	// Bridge short gaps for reported incidents only, never for a pending streak.
	if list.Skipped > 0 {
		for key, w := range a.cpu {
			if _, seen := next[key]; seen || !w.active || list.UpdatedAt.Sub(w.last).Seconds() > float64(r.RecoverySeconds) {
				continue
			}
			if !slices.ContainsFunc(list.Items, func(p metrics.Process) bool { return p.PID == key.pid }) {
				w.interrupt()
				next[key] = w
			}
		}
	}
	a.cpu = next
	return
}

func (s *System) AlertError() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.alertError
}

// MyGo can wait for the first notification permission prompt. Never hold
// the sampling lock or the native UI thread while waiting for delivery.
func (s *System) deliverAlert(ctx context.Context, notice mygo.NotificationOptions) {
	err := mygo.NewNotification(notice).ShowContext(ctx)
	s.finishAlert(ctx, notice.ID, err)
}

func (s *System) finishAlert(ctx context.Context, id string, err error) {
	s.mu.Lock()
	if ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	s.alerts.cancel(id)
	if errors.Is(err, context.Canceled) {
		s.mu.Unlock()
		return
	}
	status := ""
	if err != nil {
		log.Printf("show %s alert: %v", id, err)
		status = "failed"
		if errors.Is(err, mygo.ErrNotificationsDenied) {
			status = "denied"
		}
	}
	changed := s.alertError != status
	s.alertError = status
	s.mu.Unlock()
	if changed && s.mainVisible.Load() {
		if err := AlertErrorChanged.Broadcast(status); err != nil {
			log.Printf("publish alert status: %v", err)
		}
	}
}
