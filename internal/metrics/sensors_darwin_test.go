package metrics

import (
	"math"
	"testing"
)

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
