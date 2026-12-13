package metrics

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestLinuxBatteryUnitsAndAbsentHardware(t *testing.T) {
	root := t.TempDir()
	if b := readLinuxBattery(root); b.Present || b.Error != "" {
		t.Fatalf("empty sysfs: %+v", b)
	}
	dir := filepath.Join(root, "BAT0")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data := "POWER_SUPPLY_TYPE=Battery\nPOWER_SUPPLY_PRESENT=1\nPOWER_SUPPLY_CAPACITY=50\nPOWER_SUPPLY_STATUS=Discharging\nPOWER_SUPPLY_ENERGY_NOW=20000000\nPOWER_SUPPLY_ENERGY_FULL=40000000\nPOWER_SUPPLY_ENERGY_FULL_DESIGN=50000000\nPOWER_SUPPLY_POWER_NOW=10000000\nPOWER_SUPPLY_TEMP=325\nPOWER_SUPPLY_CYCLE_COUNT=20\n"
	if err := os.WriteFile(filepath.Join(dir, "uevent"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "USB0"), 0700); err != nil {
		t.Fatal(err)
	}
	b := readLinuxBattery(root)
	if b.Error != "" || !b.Present || b.Percent != 50 || b.Minutes != 120 || b.Watts == nil || *b.Watts != -10 || b.Health == nil || *b.Health != 80 || b.Temperature == nil || *b.Temperature != 32.5 {
		t.Fatalf("battery units: %+v", b)
	}
	if err := os.WriteFile(filepath.Join(dir, "uevent"), []byte("POWER_SUPPLY_TYPE=Battery\nPOWER_SUPPLY_CAPACITY=unknown\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if b := readLinuxBattery(root); b.Error == "" {
		t.Fatal("unknown charge must not become zero")
	}
}

func TestLinuxSignedBatteryReadings(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "BAT0")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const base = "POWER_SUPPLY_TYPE=Battery\nPOWER_SUPPLY_CAPACITY=50\nPOWER_SUPPLY_STATUS=Discharging\nPOWER_SUPPLY_TEMP=-35\nPOWER_SUPPLY_ENERGY_NOW=20000000\n"
	for _, extra := range []string{"POWER_SUPPLY_POWER_NOW=-10000000\n", "POWER_SUPPLY_CURRENT_NOW=-2000000\nPOWER_SUPPLY_VOLTAGE_NOW=5000000\n"} {
		if err := os.WriteFile(filepath.Join(dir, "uevent"), []byte(base+extra), 0600); err != nil {
			t.Fatal(err)
		}
		b := readLinuxBattery(root)
		if b.Watts == nil || *b.Watts != -10 || b.Minutes != 120 || b.Temperature == nil || *b.Temperature != -3.5 {
			t.Errorf("lost signed readings: %+v", b)
		}
	}
}

func TestLinuxNonfiniteCountersCannotBreakSnapshot(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "BAT0")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"NaN", "+Inf", "-Inf"} {
		path := filepath.Join(dir, "gpu_busy_percent")
		if err := os.WriteFile(path, []byte(invalid), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readSysNumber(path); err == nil {
			t.Errorf("accepted invalid GPU sample %s", invalid)
		}
		for _, capacity := range []string{"50", invalid} {
			data := "POWER_SUPPLY_TYPE=Battery\nPOWER_SUPPLY_STATUS=Discharging\nPOWER_SUPPLY_CAPACITY=" + capacity + "\nPOWER_SUPPLY_POWER_NOW=" + invalid + "\n"
			if err := os.WriteFile(filepath.Join(dir, "uevent"), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			b := readLinuxBattery(root)
			if (capacity == "50") != (b.Error == "") || b.Watts != nil {
				t.Errorf("invalid battery counter %s: %+v", invalid, b)
			}
			if _, err := json.Marshal(b); err != nil {
				t.Error(err)
			}
		}
	}
}

func TestLinuxBatteryPowerAndTimeFollowStatus(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "BAT0")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"Full", "Not charging", "Unknown", "Charging", "Discharging"} {
		data := "POWER_SUPPLY_TYPE=Battery\nPOWER_SUPPLY_CAPACITY=50\nPOWER_SUPPLY_STATUS=" + status +
			"\nPOWER_SUPPLY_POWER_NOW=12000000\nPOWER_SUPPLY_TIME_TO_EMPTY_NOW=3600\nPOWER_SUPPLY_TIME_TO_FULL_NOW=1800\n"
		if err := os.WriteFile(filepath.Join(dir, "uevent"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		b := readLinuxBattery(root)
		switch status {
		case "Charging":
			if b.Minutes != 30 || b.Watts == nil || *b.Watts != 12 || !b.ExternalPower {
				t.Errorf("charging: %+v", b)
			}
		case "Discharging":
			if b.Minutes != 60 || b.Watts == nil || *b.Watts != -12 {
				t.Errorf("discharging: %+v", b)
			}
		case "Unknown":
			if b.Error == "" {
				t.Errorf("unknown status reported as valid: %+v", b)
			}
		default:
			if b.Minutes != -1 || b.Watts != nil {
				t.Errorf("%s: published directional power or stale time: %+v", status, b)
			}
		}
	}
}

func TestLinuxBatteryInvalidDerivedCounters(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "BAT0")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data := "POWER_SUPPLY_TYPE=Battery\nPOWER_SUPPLY_CAPACITY=50\nPOWER_SUPPLY_STATUS=Discharging\nPOWER_SUPPLY_CURRENT_NOW=1e250\nPOWER_SUPPLY_VOLTAGE_NOW=1e250\nPOWER_SUPPLY_ENERGY_FULL=1e250\nPOWER_SUPPLY_ENERGY_FULL_DESIGN=1e-250\nPOWER_SUPPLY_CYCLE_COUNT=1e100\n"
	if err := os.WriteFile(filepath.Join(dir, "uevent"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	b := readLinuxBattery(root)
	if _, err := json.Marshal(b); err != nil || b.Cycles != nil || b.Watts != nil || b.Health != nil {
		t.Fatalf("out-of-range derived battery counters: %+v, %v", b, err)
	}
}

func TestLinuxDevicePowerDoesNotSuppressSystemDischarge(t *testing.T) {
	root := t.TempDir()
	for name, data := range map[string]string{
		"BAT0": "TYPE=Battery\nSTATUS=Discharging\nCAPACITY=40\nPOWER_NOW=29000000\n",
		"USB":  "TYPE=USB\nSCOPE=Device\nONLINE=1\n",
	} {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "uevent"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if b := readLinuxBattery(root); b.ExternalPower || b.Watts == nil || *b.Watts != -29 {
		t.Fatalf("peripheral counted as external power: %+v", b)
	}
}

func TestLinuxBatteryEstimatesFromMatchingUnits(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "BAT0")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		data    string
		minutes int
	}{
		{"STATUS=Discharging\nCHARGE_NOW=3000000\nCURRENT_NOW=-2000000", 90},
		{"STATUS=Discharging\nCHARGE_NOW=3000000\nCURRENT_NOW=0", -1},
		{"STATUS=Discharging\nCHARGE_NOW=3000000\nCURRENT_NOW=2000000\nTIME_TO_EMPTY_NOW=120", 2},
		{"STATUS=Charging\nCHARGE_NOW=3000000\nCHARGE_FULL=5000000\nCURRENT_NOW=1000000", 120},
		{"STATUS=Charging\nENERGY_NOW=15000000\nENERGY_FULL=18000000\nPOWER_NOW=6000000", 30},
		{"STATUS=Charging\nENERGY_NOW=15000000\nENERGY_FULL=14000000\nPOWER_NOW=6000000", -1},
	} {
		if err := os.WriteFile(filepath.Join(dir, "uevent"), []byte("TYPE=Battery\nCAPACITY=50\n"+tc.data+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if b := readLinuxBattery(root); b.Minutes != tc.minutes {
			t.Errorf("%q: got %d minutes, want %d", tc.data, b.Minutes, tc.minutes)
		}
	}
}
