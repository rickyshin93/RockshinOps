package metrics

import (
	"math"
	"testing"
)

func TestBatteryPowerReplacesStaleChargingState(t *testing.T) {
	b := Battery{Present: true, ExternalPower: true, Charging: true, Minutes: 52}
	var ex batteryExtras
	// The registry still reported +3537 mA when the battery stopped at 80%.
	applyBatteryPower(&b, &ex, 0, 12452, 34.28, 31.83)
	if b.Charging || b.Minutes != -1 || *b.Watts != 0 || *b.InputWatts != 31.83 || *b.SystemWatts != 34.28 {
		t.Fatalf("stale charge at zero current: %+v", b)
	}
	applyBatteryPower(&b, &ex, -1550, 12000, 19, 0.2)
	if b.Charging || math.Abs(*b.Watts+18.6) > 0.001 {
		t.Fatal("discharge while plugged in was reported as charging")
	}
	applyBatteryPower(&b, &ex, 5071, 12531, 14.8, 78)
	if !b.Charging || math.Abs(*b.Watts-63.54) > 0.01 || b.PowerTelemetry != "AppleSMC" {
		t.Fatalf("missed charge restart: %+v", b)
	}
	b.ExternalPower, b.Charging = false, false
	b.InputWatts = nil
	applyBatteryPower(&b, &ex, 5071, 12531, 14.8, 78)
	if b.Charging || b.InputWatts != nil {
		t.Fatal("a stale positive current must not restore the charging icon after unplugging")
	}
}

func TestHottestDie(t *testing.T) {
	readings := []hidReading{{"PMU tdie1", 40, true}, {"PMU tdie2", 57, true}, {"PMU tdev1", 90, true}, {"PMU tdie3", -9200, true}, {"PMU tdie4", 130, true}, {"PMU tdie5", math.NaN(), true}, {"PMU tdie6", 100, false}}
	if got, ok := hottestDie(readings); !ok || got != 57 {
		t.Fatalf("got %v %v", got, ok)
	}
	if _, ok := hottestDie(readings[2:]); ok {
		t.Fatal("invalid sensors must be unavailable")
	}
}

func TestSensorReadSmoke(t *testing.T) {
	s := CollectSensors()
	if s.DieTemperature != nil {
		t.Logf("die=%.2f °C source=%s", *s.DieTemperature, s.TemperatureSource)
	}
	t.Logf("power=%+v fans=%+v temps=%d electrical=%d", s.PowerRails, s.Fans, len(s.Temperatures), len(s.Electrical))
}

func BenchmarkCollectSensors(b *testing.B) {
	// Warm up SMC/HID handles and key metadata before measuring steady-state ticks.
	_ = CollectSensors()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = CollectSensors()
	}
}

func BenchmarkCollectSensorsSummary(b *testing.B) {
	_ = CollectSensorsSummary()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = CollectSensorsSummary()
	}
}
