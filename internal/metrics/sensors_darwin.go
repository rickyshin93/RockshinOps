package metrics

/*
#include "sensors_darwin.h"
#include "native_darwin.h"
*/
import "C"

import (
	"encoding/binary"
	"fmt"
	"log"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

func smcKey(name string) uint32 {
	return uint32(name[0])<<24 | uint32(name[1])<<16 | uint32(name[2])<<8 | uint32(name[3])
}

func smcName(key uint32) string {
	return string([]byte{byte(key >> 24), byte(key >> 16), byte(key >> 8), byte(key)})
}

type smcEntry struct {
	key, size uint32
	kind      string
	present   bool
}

func smcInfo(key uint32) (smcEntry, bool) {
	var kind, size C.uint32_t
	if C.lo_smc_key_info(C.uint32_t(key), &kind, &size) != 0 || size == 0 || size > 32 {
		return smcEntry{}, false
	}
	return smcEntry{key: key, size: uint32(size), kind: smcName(uint32(kind)), present: true}, true
}

func smcValue(entry smcEntry) (float64, bool) {
	var bytes [32]byte
	if C.lo_smc_read(C.uint32_t(entry.key), C.uint32_t(entry.size), (*C.uint8_t)(unsafe.Pointer(&bytes[0]))) != 0 {
		return 0, false
	}
	return decodeSMC(entry.kind, bytes[:entry.size])
}

type hidReading struct {
	name    string
	celsius float64
	valid   bool
}

func hidTemperatures() ([]hidReading, bool) {
	var items *C.lo_hid_temperature
	var count C.int
	if C.lo_hid_temperatures(&items, &count) != 0 {
		return nil, false
	}
	defer C.lo_free(unsafe.Pointer(items))
	result := make([]hidReading, 0, int(count))
	for _, item := range unsafe.Slice(items, int(count)) {
		result = append(result, hidReading{internCString(&item.name[0], len(item.name)), float64(item.celsius), item.valid != 0})
	}
	return result, true
}

const (
	dieDetailedRefreshInterval = 4 * time.Second
	dieSummaryRefreshInterval  = 8 * time.Second
	dieReadingMaxAge           = 60 * time.Second
)

var (
	sensorMu   sync.Mutex
	hidMu      sync.Mutex
	sensorInfo = map[string]smcEntry{}
	dieCache   struct {
		mu         sync.Mutex
		value      float64
		valid      bool
		updatedAt  time.Time
		refreshing bool
	}
)

func readCachedHottestDie(refreshInterval time.Duration) (float64, bool) {
	now := time.Now()
	dieCache.mu.Lock()
	val, valid, updatedAt := dieCache.value, dieCache.valid, dieCache.updatedAt
	needRefresh := !dieCache.refreshing && (updatedAt.IsZero() || now.Sub(updatedAt) >= refreshInterval)
	if needRefresh {
		dieCache.refreshing = true
	}
	dieCache.mu.Unlock()
	if needRefresh {
		go func() {
			hidMu.Lock()
			var die C.double
			ok := C.lo_hid_hottest_die(&die) == 0
			hidMu.Unlock()
			dieCache.mu.Lock()
			if ok {
				dieCache.value = float64(die)
				dieCache.valid = true
			} else {
				dieCache.valid = false
			}
			dieCache.updatedAt = time.Now()
			dieCache.refreshing = false
			dieCache.mu.Unlock()
		}()
	}
	if valid && !updatedAt.IsZero() && now.Sub(updatedAt) <= dieReadingMaxAge {
		return val, true
	}
	return 0, false
}

var sensorChip = sync.OnceValue(func() string {
	chip, err := syscall.Sysctl("machdep.cpu.brand_string")
	if err != nil {
		log.Printf("sensor chip identification: %v", err)
	}
	return chip // An unknown model leaves component temperatures unavailable.
})

var sensorChannels = sync.OnceValue(func() []temperatureChannel {
	return temperatureChannels(sensorChip())
})

var summaryChannels = sync.OnceValue(func() []temperatureChannel {
	var out []temperatureChannel
	for _, ch := range sensorChannels() {
		switch ch.component {
		case "cpu", "gpu", "ssd", "battery":
			out = append(out, ch)
		}
	}
	return out
})

var powerRailKeys = []string{"PSTR", "PDTR", "PPBR", "PMVC"}
var electricalKeys = []string{"VD0R", "VC0C", "VG0C", "VM0R", "ID0R", "IBAC", "IC0R", "IG0R"}

func lookupSMC(name string) smcEntry {
	entry, known := sensorInfo[name]
	if !known {
		entry, _ = smcInfo(smcKey(name))
		sensorInfo[name] = entry
	}
	return entry
}

// AppleSmartBattery can keep the previous current for a minute. Sample all
// four Apple silicon rails together so a new current never meets an old load.
func readBatteryPower(b *Battery, ex *batteryExtras) {
	sensorMu.Lock()
	defer sensorMu.Unlock()
	if C.lo_smc_open() != 0 {
		return
	}
	var items [4]C.lo_smc_batch_item
	for i, spec := range [...]struct {
		key, kind string
		size      uint32
	}{{"B0AC", "si16", 2}, {"B0AV", "ui16", 2}, {"PSTR", "flt ", 4}, {"PDTR", "flt ", 4}} {
		entry := lookupSMC(spec.key)
		if entry.kind != spec.kind || entry.size != spec.size {
			return
		}
		items[i].key, items[i].size = C.uint32_t(entry.key), C.uint32_t(entry.size)
	}
	C.lo_smc_read_batch(&items[0], C.int(len(items)))
	var data [4][]byte
	for i := range items {
		if items[i].status != 0 {
			return
		}
		data[i] = unsafe.Slice((*byte)(unsafe.Pointer(&items[i].bytes[0])), int(items[i].size))
	}
	// B0AC/B0AV use little-endian mA/mV, unlike generic SMC integer types.
	ma := int16(binary.LittleEndian.Uint16(data[0]))
	mv := binary.LittleEndian.Uint16(data[1])
	load, loadOK := decodeSMC("flt ", data[2])
	input, inputOK := decodeSMC("flt ", data[3])
	if mv > 0 && loadOK && load >= 0 && inputOK && input >= 0 {
		applyBatteryPower(b, ex, ma, mv, load, input)
	}
}

func applyBatteryPower(b *Battery, ex *batteryExtras, ma int16, mv uint16, load, input float64) {
	if !b.ExternalPower && ma > 0 {
		return
	}
	if b.Charging != (ma > 0) {
		b.Minutes = -1 // The previous time estimate is for the opposite direction.
	}
	b.Charging = ma > 0
	ex.amps, ex.volts = float64(ma)/1000, float64(mv)/1000
	ex.watts, ex.systemWatts = ex.amps*ex.volts, load
	b.Amps, b.Volts, b.Watts, b.SystemWatts = &ex.amps, &ex.volts, &ex.watts, &ex.systemWatts
	if b.ExternalPower {
		ex.inputWatts = input
		b.InputWatts = &ex.inputWatts
	}
	b.PowerTelemetry = "AppleSMC"
}

type resolvedFan struct {
	index          int
	source         string
	ac, tg, mn, mx int // index into fullSMCPlan.entries, or -1 if absent
}

type fullSMCPlan struct {
	entries []smcEntry
	temps   []resolvedTempChannel
	tempIdx []int
	fans    []resolvedFan
}

var (
	fullPlanOnce sync.Once
	fullPlan     fullSMCPlan
)

func getFullPlan() *fullSMCPlan {
	fullPlanOnce.Do(func() {
		idxByKey := map[string]int{}
		addEntry := func(name string) (smcEntry, int) {
			entry := lookupSMC(name)
			if !entry.present {
				return entry, -1
			}
			if idx, ok := idxByKey[name]; ok {
				return entry, idx
			}
			idx := len(fullPlan.entries)
			fullPlan.entries = append(fullPlan.entries, entry)
			idxByKey[name] = idx
			return entry, idx
		}
		for _, ch := range sensorChannels() {
			if entry, idx := addEntry(ch.key); idx >= 0 {
				fullPlan.temps = append(fullPlan.temps, resolvedTempChannel{channel: ch, entry: entry})
				fullPlan.tempIdx = append(fullPlan.tempIdx, idx)
			}
		}
		if fnum := lookupSMC("FNum"); fnum.present {
			if count, ok := smcValue(fnum); ok && count >= 0 && count <= 16 && count == float64(int(count)) {
				for i := 0; i < int(count); i++ {
					prefix := string([]byte{'F', "0123456789ABCDEF"[i]})
					_, ac := addEntry(prefix + "Ac")
					_, tg := addEntry(prefix + "Tg")
					_, mn := addEntry(prefix + "Mn")
					_, mx := addEntry(prefix + "Mx")
					fullPlan.fans = append(fullPlan.fans, resolvedFan{
						index:  i,
						source: fmt.Sprintf("AppleSMC: F%XAc / F%XTg / F%XMn / F%XMx", i, i, i, i),
						ac:     ac, tg: tg, mn: mn, mx: mx,
					})
				}
			}
		}
	})
	return &fullPlan
}

// CollectSensors reads the SMC batch synchronously and attaches the latest
// asynchronously refreshed HID die reading without blocking the sampling loop.
func CollectSensors() Sensors {
	dieVal, dieOK := readCachedHottestDie(dieDetailedRefreshInterval)

	result := emptySensors()
	sensorMu.Lock()
	if C.lo_smc_open() == 0 {
		plan := getFullPlan()
		var items [96]C.lo_smc_batch_item
		n := min(len(plan.entries), len(items))
		for i := 0; i < n; i++ {
			items[i] = C.lo_smc_batch_item{key: C.uint32_t(plan.entries[i].key), size: C.uint32_t(plan.entries[i].size)}
		}
		if n > 0 {
			C.lo_smc_read_batch(&items[0], C.int(n))
		}
		decodeAt := func(idx int) (float64, bool) {
			if idx < 0 || idx >= n || items[idx].status != 0 {
				return 0, false
			}
			raw := (*[32]byte)(unsafe.Pointer(&items[idx].bytes[0]))[:plan.entries[idx].size]
			return decodeSMC(plan.entries[idx].kind, raw)
		}
		if len(plan.temps) > 0 {
			result.Temperatures = make([]TemperatureReading, 0, len(plan.temps))
			for i, rt := range plan.temps {
				var value *float64
				if v, ok := decodeAt(plan.tempIdx[i]); ok && validTemperature(v) {
					val := v
					value = &val
				}
				result.Temperatures = append(result.Temperatures, TemperatureReading{rt.channel.key, rt.channel.component, rt.channel.kind, value, "AppleSMC"})
			}
			result.TemperatureSummary = summarizeTemperatures(result.Temperatures)
		}
		if len(plan.fans) > 0 {
			result.Fans = make([]FanReading, 0, len(plan.fans))
			fanVal := func(idx int) *float64 {
				if v, ok := decodeAt(idx); ok && v >= 0 {
					val := v
					return &val
				}
				return nil
			}
			for _, f := range plan.fans {
				result.Fans = append(result.Fans, FanReading{
					Index: f.index, RPM: fanVal(f.ac), TargetRPM: fanVal(f.tg),
					MinRPM: fanVal(f.mn), MaxRPM: fanVal(f.mx), Source: f.source,
				})
			}
		}
	}
	sensorMu.Unlock()

	if dieOK {
		result.DieTemperature = &dieVal
		result.TemperatureSource = "IOHIDEventSystem: PMU tdie (max)"
	}
	return result
}

// CollectSensorsActiveSummary reads only SMC summary channels plus the cached
// async HID die temperature for the sidebar badge when viewing non-sensor pages.
func CollectSensorsActiveSummary() Sensors {
	dieVal, dieOK := readCachedHottestDie(dieSummaryRefreshInterval)
	result := CollectSensorsSummary()
	if dieOK {
		result.DieTemperature = &dieVal
		result.TemperatureSource = "IOHIDEventSystem: PMU tdie (max)"
	}
	return result
}

type resolvedTempChannel struct {
	channel temperatureChannel
	entry   smcEntry
}

var (
	summaryPlanOnce sync.Once
	summaryPlan     []resolvedTempChannel
)

func getSummaryPlan() []resolvedTempChannel {
	summaryPlanOnce.Do(func() {
		for _, ch := range summaryChannels() {
			if entry := lookupSMC(ch.key); entry.present {
				summaryPlan = append(summaryPlan, resolvedTempChannel{channel: ch, entry: entry})
			}
		}
	})
	return summaryPlan
}

// CollectSensorsSummary reads only the temperature summary channels needed for
// background trend history when the main window is hidden.
func CollectSensorsSummary() Sensors {
	sensorMu.Lock()
	defer sensorMu.Unlock()
	result := emptySensors()
	if C.lo_smc_open() != 0 {
		return result
	}
	plan := getSummaryPlan()
	if len(plan) == 0 {
		return result
	}
	var items [64]C.lo_smc_batch_item
	n := min(len(plan), len(items))
	for i := 0; i < n; i++ {
		items[i] = C.lo_smc_batch_item{key: C.uint32_t(plan[i].entry.key), size: C.uint32_t(plan[i].entry.size)}
	}
	C.lo_smc_read_batch(&items[0], C.int(n))
	result.Temperatures = make([]TemperatureReading, 0, n)
	for i := 0; i < n; i++ {
		var value *float64
		if items[i].status == 0 {
			raw := (*[32]byte)(unsafe.Pointer(&items[i].bytes[0]))[:plan[i].entry.size]
			if v, ok := decodeSMC(plan[i].entry.kind, raw); ok && validTemperature(v) {
				val := v
				value = &val
			}
		}
		ch := plan[i].channel
		result.Temperatures = append(result.Temperatures, TemperatureReading{ch.key, ch.component, ch.kind, value, "AppleSMC"})
	}
	result.TemperatureSummary = summarizeTemperatures(result.Temperatures)
	return result
}

func hottestDie(readings []hidReading) (float64, bool) {
	var max float64
	found := false
	for _, r := range readings {
		if !r.valid || !strings.HasPrefix(r.name, "PMU tdie") || !validTemperature(r.celsius) {
			continue
		}
		if !found || r.celsius > max {
			max, found = r.celsius, true
		}
	}
	return max, found
}
