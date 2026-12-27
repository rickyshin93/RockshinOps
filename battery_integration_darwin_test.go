//go:build darwin

package main

import (
	"context"
	"testing"
	"time"

	"rockshinops/internal/battery"
	"rockshinops/internal/metrics"
	"rockshinops/internal/tray"
)

func TestPowerSourceChangeRefreshesTrayBeforeNextTick(t *testing.T) {
	const interval = 2 * time.Second
	s := &System{monitor: metrics.NewMonitor(metrics.Options{Interval: interval, DiskInterval: time.Minute, HistorySeconds: 60})}
	s.monitor.SetActive(false)
	ctx, cancel := context.WithTimeout(t.Context(), 2*interval)
	defer cancel()
	var start time.Time
	s.publishTray = func(frame tray.Frame) {
		if start.IsZero() {
			start = time.Now()
			battery.NotifyPowerSourceChanged()
			return
		}
		cancel()
		elapsed := time.Since(start)
		t.Logf("power change callback to tray frame: %v", elapsed)
		if elapsed >= interval/2 || frame.Snapshot.UpdatedAt.Before(start) {
			t.Error("power source change did not trigger a fresh sample before the periodic tick")
		}
	}
	s.sampleUntil(ctx, interval, false)
	if ctx.Err() == context.DeadlineExceeded {
		t.Fatal("no tray update after power source change")
	}
}
