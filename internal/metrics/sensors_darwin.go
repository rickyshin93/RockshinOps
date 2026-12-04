package metrics

/*
#include "sensors_darwin.h"
#include "native_darwin.h"
*/
import "C"

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"syscall"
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
		result = append(result, hidReading{C.GoString(&item.name[0]), float64(item.celsius), item.valid != 0})
	}
	return result, true
}

var (
	sensorMu   sync.Mutex
	hidMu      sync.Mutex
	sensorInfo = map[string]smcEntry{}
)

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

type resolvedElectrical struct {
	key, kind string
	entry     smcEntry
}

type resolvedFan struct {
	index        int
	source       string
	ac, tg, mn, mx int // index into fullSMCPlan.entries, or -1 if absent
}

type fullSMCPlan struct {
	entries    []smcEntry
	temps      []resolvedTempChannel
	tempIdx    []int
	powerKeys  []string
	powerIdx   []int
	electrical []resolvedElectrical
	elecIdx    []int
	fans       []resolvedFan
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
		for _, key := range powerRailKeys {
			if _, idx := addEntry(key); idx >= 0 {
				fullPlan.powerKeys = append(fullPlan.powerKeys, key)
				fullPlan.powerIdx = append(fullPlan.powerIdx, idx)
			}
		}
		for _, key := range electricalKeys {
			if entry, idx := addEntry(key); idx >= 0 {
				kind := "current"
				if key[0] == 'V' {
					kind = "voltage"
				}
				fullPlan.electrical = append(fullPlan.electrical, resolvedElectrical{key: key, kind: kind, entry: entry})
				fullPlan.elecIdx = append(fullPlan.elecIdx, idx)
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

// CollectSensors reads the SMC and HID clients concurrently; each client is
// serialized internally for process-lifetime safety.
func CollectSensors() Sensors {
	var (
		dieVal float64
		dieOK  bool
		wg     sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		hidMu.Lock()
		defer hidMu.Unlock()
		var die C.double
		if C.lo_hid_hottest_die(&die) == 0 {
			dieVal = float64(die)
			dieOK = true
		}
	}()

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
		if len(plan.powerKeys) > 0 {
			result.PowerRails = make([]SensorReading, 0, len(plan.powerKeys))
			for i, key := range plan.powerKeys {
				if v, ok := decodeAt(plan.powerIdx[i]); ok && v >= 0 {
					result.PowerRails = append(result.PowerRails, SensorReading{key, v, "AppleSMC"})
				}
			}
		}
		if len(plan.electrical) > 0 {
			result.Electrical = make([]ElectricalReading, 0, len(plan.electrical))
			for i, el := range plan.electrical {
				var value *float64
				if v, ok := decodeAt(plan.elecIdx[i]); ok {
					if el.kind != "voltage" || v >= 0 {
						val := v
						value = &val
					}
				}
				result.Electrical = append(result.Electrical, ElectricalReading{el.key, el.kind, value, "AppleSMC"})
			}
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

	wg.Wait()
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
