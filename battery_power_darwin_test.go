package main

import (
	"errors"
	"path/filepath"
	"testing"

	"rockshinops/internal/metrics"
)

func TestBatteryLowPowerUsesSavedModeOnlyForRestore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "battery-power-mode.json")
	var power batteryPower
	power.load(path)
	mode := 2
	writes := 0
	switchTo := func(enabled bool, want int) {
		t.Helper()
		err := power.change(enabled, mode, func(target, expected int) error {
			if expected != mode {
				t.Fatalf("expected %d, actual %d", expected, mode)
			}
			mode = target
			writes++
			return nil
		})
		if err != nil || mode != want {
			t.Fatalf("low power %v: got %d, want %d: %v", enabled, mode, want, err)
		}
	}
	switchTo(true, 1)
	power = batteryPower{}
	power.load(path)
	switchTo(true, 1)
	if writes != 1 {
		t.Fatalf("duplicate writes: %d", writes)
	}
	denied := errors.New("denied")
	if err := power.change(false, mode, func(int, int) error { return denied }); !errors.Is(err, denied) {
		t.Fatalf("lost write error: %v", err)
	}
	switchTo(false, 2)
	mode = 1 // Turned on in Control Center, with no app-owned restore target.
	switchTo(false, 0)
	if err := power.change(true, 2, func(int, int) error { return denied }); !errors.Is(err, denied) {
		t.Fatalf("lost enable error: %v", err)
	}
	mode = 1 // The rejected write must not leave a High Power restore target.
	switchTo(false, 0)
	switchTo(true, 1)
	switchTo(false, 0)
	mode = 2
	switchTo(true, 1)
	mode = 0 // External change replaces our previous High Power policy.
	switchTo(true, 1)
	switchTo(false, 0)
}

func TestBatteryLowPowerUnavailable(t *testing.T) {
	var power batteryPower
	if err := power.change(true, -1, func(int, int) error {
		t.Fatal("wrote unavailable mode")
		return nil
	}); err == nil {
		t.Fatal("unavailable mode succeeded")
	}
}

func TestBatteryLowPowerExternalOverride(t *testing.T) {
	path := filepath.Join(t.TempDir(), "battery-power-mode.json")
	var power batteryPower
	power.load(path)
	current := 2
	write := func(target, expected int) error {
		current = target
		return nil
	}
	if err := power.change(true, current, write); err != nil {
		t.Fatal(err)
	}
	// An adapter reading must not revoke a battery-mode restore.
	power.observe(metrics.Battery{Present: true, ExternalPower: true}, false)
	power.observe(metrics.Battery{Present: true, Error: "unavailable"}, false)
	power.observe(metrics.Battery{Present: true}, true)
	if power.restore != batteryModeHigh {
		t.Fatal("lost battery restore while charging")
	}
	// Control Center selects Automatic, then later Low Power. No app write in between.
	power.observe(metrics.Battery{Present: true}, false)
	power.observe(metrics.Battery{Present: true}, true)
	var restarted batteryPower
	restarted.load(path)
	if err := restarted.change(false, current, write); err != nil {
		t.Fatal(err)
	}
	if current != batteryModeAutomatic {
		t.Fatalf("restored stale mode %d after an external override", current)
	}
}

func TestBatteryLowPowerDelayedSystemActivation(t *testing.T) {
	var power batteryPower
	power.load(filepath.Join(t.TempDir(), "battery-power-mode.json"))
	current := batteryModeHigh
	write := func(target, expected int) error {
		current = target
		return nil
	}
	if err := power.change(true, current, write); err != nil {
		t.Fatal(err)
	}
	// pmset has acknowledged the new policy but the live indicator still shows the old value.
	battery := metrics.Battery{Present: true}
	power.observe(battery, false)
	power.observe(battery, true)
	if err := power.change(false, current, write); err != nil || current != batteryModeHigh {
		t.Fatalf("lost the original mode before activation: mode=%d err=%v", current, err)
	}
}
