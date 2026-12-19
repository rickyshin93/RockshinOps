package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestAppEnergyLevels(t *testing.T) {
	c, err := parseConfig(configJSON)
	if err != nil {
		t.Fatal(err)
	}
	cfg := c.AppEnergy
	if cfg.WindowSeconds != 30 || cfg.MaxGroups != 1000 || !slices.Equal(cfg.Thresholds, []float64{10000, 20000, 35000}) {
		t.Fatalf("unexpected energy query: %+v", cfg)
	}
	path := filepath.Join(t.TempDir(), "prefs.json")
	if err := os.WriteFile(path, []byte(`{"menuBarItems":["battery"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := readPreferences(path, c.defaultPreferences())
	if err != nil || p.EnergyThreshold != 1 {
		t.Fatalf("upgrading preferences should select medium: %+v, %v", p, err)
	}
	p.EnergyThreshold = 2
	if err := writePreferences(path, p); err != nil {
		t.Fatal(err)
	}
	p, err = readPreferences(path, c.defaultPreferences())
	if err != nil || p.EnergyThreshold != 2 {
		t.Fatalf("threshold did not persist: %+v, %v", p, err)
	}
	p.EnergyThreshold = 3
	if validatePreferences(p) == nil {
		t.Fatal("accepted invalid threshold")
	}
	for _, thresholds := range [][]float64{nil, {10000, 20000}, {0, 20000, 35000}, {20000, 20000, 35000}} {
		cfg.Thresholds = thresholds
		if cfg.valid() {
			t.Fatalf("accepted invalid thresholds %v", thresholds)
		}
	}
}

func TestAppEnergySharedReadAndStrictCutoffs(t *testing.T) {
	c, err := parseConfig(configJSON)
	if err != nil {
		t.Fatal(err)
	}
	var cache appEnergyCache
	release := make(chan struct{})
	done := make(chan struct{})
	read := func(appEnergyConfig) ([]EnergyApp, error) {
		<-release
		return []EnergyApp{
			{Name: "A", Path: "/A.app", Impact: 20000},
			{Name: "B", Path: "/B.app", Impact: 20001},
			{Name: "C", Path: "/C.app", Impact: 10000},
			{Name: "D", Path: "/D.app", Impact: 35000},
			{Name: "B", Path: "/B.app", Impact: 35000.1},
		}, nil
	}
	get := func(level int) *AppEnergyReport {
		return cache.current(c.AppEnergy, level, read, func() { close(done) })
	}
	if get(1) != nil || get(1) != nil {
		t.Fatal("pending reads must not return an empty report")
	}
	close(release)
	<-done
	for level, want := range []string{"BDA", "BD", "B"} {
		got := get(level)
		var names string
		for _, app := range got.Apps {
			names += app.Name
		}
		if names != want || got.Source != "macOS SystemStats" || got.Error != "" {
			t.Fatalf("level %d: %+v, want %q", level, got, want)
		}
	}
	cache.at = time.Now().Add(-time.Minute)
	failed := make(chan struct{})
	unavailable := func(appEnergyConfig) ([]EnergyApp, error) { return nil, errors.New("unavailable") }
	if got := cache.current(c.AppEnergy, 1, unavailable, func() { close(failed) }); got != nil {
		t.Fatalf("expired result still visible: %+v", got)
	}
	<-failed
	if got := get(1); got.Error != "unavailable" || len(got.Apps) != 0 {
		t.Fatalf("missing source is not an empty reading: %+v", got)
	}
}
