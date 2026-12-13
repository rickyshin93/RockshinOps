package metrics

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"rockshinops/internal/localization"
)

func readBattery() Battery { return readLinuxBattery("/sys/class/power_supply") }

func readLinuxBattery(root string) Battery {
	b := Battery{Minutes: -1}
	supplies, err := os.ReadDir(root)
	if err != nil {
		b.Error = err.Error()
		return b
	}
	var battery map[string]string
	for _, supply := range supplies {
		data, err := os.ReadFile(filepath.Join(root, supply.Name(), "uevent"))
		if err != nil {
			b.Error = err.Error()
			continue
		}
		fields := map[string]string{}
		for _, line := range strings.Split(string(data), "\n") {
			key, value, ok := strings.Cut(line, "=")
			if ok {
				fields[strings.TrimPrefix(key, "POWER_SUPPLY_")] = value
			}
		}
		if fields["SCOPE"] == "Device" || fields["PRESENT"] == "0" {
			continue
		}
		if fields["TYPE"] == "Battery" {
			// One battery panel: select the first system battery in sysfs name order.
			if battery == nil {
				battery = fields
			}
		} else if fields["ONLINE"] == "1" {
			b.ExternalPower = true
		}
	}
	if battery == nil {
		return b
	}
	// A disconnected supply can disappear during enumeration. Keep the reading
	// from the system battery that was read successfully.
	b.Error = ""
	b.Present = true
	percent, err := parseSysNumber(battery["CAPACITY"])
	if err != nil || percent < 0 || percent > 100 {
		b.Error = localization.T("Battery charge unavailable")
		return b
	}
	b.Percent = percent
	status := battery["STATUS"]
	switch status {
	case "Charging":
		b.Charging, b.ExternalPower = true, true
	case "Discharging", "Full", "Not charging":
	default:
		b.Error = localization.T("Battery status unavailable")
	}
	optional := func(key string) *float64 {
		// These uevent fields are integral micro-units, counts or seconds.
		n, err := strconv.ParseInt(battery[key], 10, 64)
		value := float64(n)
		if err != nil {
			return nil
		}
		// Use a positive magnitude for the time estimate. STATUS determines
		// the direction of the published power, even on signed drivers.
		if key == "POWER_NOW" || key == "CURRENT_NOW" {
			value = math.Abs(value)
		} else if key != "TEMP" && value < 0 {
			return nil
		}
		return &value
	}
	if value := optional("TEMP"); value != nil {
		b.Temperature = ptr(*value / 10)
	}
	if v, err := strconv.Atoi(battery["CYCLE_COUNT"]); err == nil && v >= 0 {
		b.Cycles = &v
	}
	for _, unit := range []string{"ENERGY", "CHARGE"} {
		full, design := optional(unit+"_FULL"), optional(unit+"_FULL_DESIGN")
		if full != nil && design != nil && *design > 0 {
			b.Health = ptr(*full / *design * 100)
			break
		}
	}
	if !b.Charging && status != "Discharging" {
		return b
	}
	current, power := optional("CURRENT_NOW"), optional("POWER_NOW")
	if voltage := optional("VOLTAGE_NOW"); power == nil && current != nil && voltage != nil {
		power = ptr(*current * *voltage / 1e6)
	}
	if power != nil {
		b.Watts = ptr(*power / 1e6)
		if !b.Charging {
			*b.Watts = -*b.Watts
		}
	}
	timeKey := "TIME_TO_EMPTY_NOW"
	if b.Charging {
		timeKey = "TIME_TO_FULL_NOW"
	}
	if seconds := optional(timeKey); seconds != nil {
		b.Minutes = int(*seconds / 60)
		return b
	}
	// Estimate only from matching micro-units (Wh/W or Ah/A).
	for _, pair := range []struct {
		unit string
		rate *float64
	}{{"ENERGY", power}, {"CHARGE", current}} {
		now := optional(pair.unit + "_NOW")
		if now == nil || pair.rate == nil || *pair.rate == 0 {
			continue
		}
		remaining := *now
		if b.Charging {
			full := optional(pair.unit + "_FULL")
			if full == nil || *full < *now {
				continue
			}
			remaining = *full - *now
		}
		if minutes := remaining / *pair.rate * 60; minutes < math.MaxInt {
			b.Minutes = int(minutes)
			break
		}
	}
	return b
}

func parseSysNumber(text string) (float64, error) {
	value, err := strconv.ParseFloat(text, 64)
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, strconv.ErrRange
	}
	return value, err
}

func readSysNumber(path string) (float64, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	value, err := parseSysNumber(strings.TrimSpace(string(data)))
	if err != nil {
		return 0, fmt.Errorf("%s: %w", path, err)
	}
	return value, nil
}
