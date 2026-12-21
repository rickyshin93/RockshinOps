package metrics

/*
#cgo LDFLAGS: -framework CoreFoundation -framework IOKit
#include "native_darwin.h"
*/
import "C"

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"rockshinops/internal/localization"
)

var (
	hwPool = sync.Pool{New: func() any { return new(C.lo_hardware) }}

	hwStrMu sync.RWMutex
	hwStrs  = map[string]string{}
)

func internCString(ptr *C.char, maxLen int) string {
	b := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), maxLen)
	n := 0
	for n < maxLen && b[n] != 0 {
		n++
	}
	if n == 0 {
		return ""
	}
	key := unsafe.String(&b[0], n)
	hwStrMu.RLock()
	s, ok := hwStrs[key]
	hwStrMu.RUnlock()
	if ok {
		return s
	}
	owned := string(b[:n])
	hwStrMu.Lock()
	if existing, exists := hwStrs[owned]; exists {
		owned = existing
	} else if len(hwStrs) < 512 {
		hwStrs[owned] = owned
	}
	hwStrMu.Unlock()
	return owned
}

type batteryExtras struct {
	health, watts, systemWatts, temperature, adapterWatts, inputWatts, volts, amps float64
	cycles                                                                         int
}

func readNative(timeout time.Duration) rawSample {
	hw := hwPool.Get().(*C.lo_hardware)
	defer hwPool.Put(hw)
	C.lo_read_hardware(hw)

	raw := rawSample{cpuWrap32: true}
	if hw.cpu_error != 0 {
		raw.cpuError = fmt.Sprintf(localization.T("CPU 采集失败（Mach %d）"), hw.cpu_error)
	} else if count := int(hw.cpu_count); count > 0 {
		raw.cpu = make([]cpuTicks, count)
		for i := range count {
			c := hw.cpus[i]
			raw.cpu[i] = cpuTicks{uint64(c.user), uint64(c.system), uint64(c.idle), uint64(c.nice)}
		}
	}
	m := hw.memory
	if m.error != 0 {
		raw.memory.Error = fmt.Sprintf(localization.T("内存采集失败（%d）"), m.error)
	} else {
		// Anonymous application pages, wired pages and the compressed pager.
		app := int64(m.active) + int64(m.inactive) + int64(m.speculative) - int64(m.purgeable) - int64(m.external)
		used := app + int64(m.wired) + int64(m.compressed)
		if app < 0 || used < 0 || uint64(used) > uint64(m.total) {
			raw.memory.Error = localization.T("系统返回了不一致的内存计数")
		} else {
			raw.memory = Memory{Total: uint64(m.total), Used: uint64(used), App: uint64(app), Wired: uint64(m.wired),
				Compressed: uint64(m.compressed), Cached: uint64(m.purgeable + m.external), Available: uint64(m.total) - uint64(used),
				SwapUsed: uint64(m.swap_used), SwapTotal: uint64(m.swap_total)}
			switch m.pressure {
			case 1:
				raw.memory.Pressure = "normal"
			case 2:
				raw.memory.Pressure = "elevated"
			case 4:
				raw.memory.Pressure = "critical"
			default:
				raw.memory.Pressure = "unavailable"
			}
			if m.swap_error != 0 {
				raw.memory.SwapError = fmt.Sprintf(localization.T("交换空间采集失败（%d）"), m.swap_error)
			}
		}
	}
	gpu := hw.gpu
	raw.gpu = GPU{Name: internCString(&gpu.name[0], len(gpu.name)), Source: "IOAccelerator", Usage: float64(gpu.usage), Memory: uint64(gpu.memory), Available: gpu.available != 0}
	if !raw.gpu.Available {
		raw.gpu.Error = localization.T("当前系统未提供可读取的 GPU 性能计数")
	}
	if hw.disk_error != 0 {
		raw.diskError = fmt.Sprintf(localization.T("磁盘 I/O 采集失败（%d）"), hw.disk_error)
	}
	if count := int(hw.disk_count); count > 0 {
		raw.disks = make([]ioCounter, count)
		for i := range count {
			d := &hw.disks[i]
			raw.disks[i] = ioCounter{id: internCString(&d.id[0], len(d.id)), read: uint64(d.read), write: uint64(d.write), up: true}
		}
	}
	if hw.network_error != 0 {
		raw.networkError = fmt.Sprintf(localization.T("网络接口采集失败（%d）"), hw.network_error)
	}
	if count := int(hw.network_count); count > 0 {
		raw.networks = make([]ioCounter, count)
		for i := range count {
			n := &hw.networks[i]
			id := internCString(&n.id[0], len(n.id))
			raw.networks[i] = ioCounter{id: id, read: uint64(n.read), write: uint64(n.write), up: n.up != 0, included: strings.HasPrefix(id, "en")}
		}
	}
	b := hw.battery
	raw.battery = Battery{Present: b.present != 0, Percent: float64(b.percent), Charging: b.charging != 0, ExternalPower: b.external != 0, Minutes: int(b.minutes)}
	if b.error != 0 {
		raw.battery.Error = fmt.Sprintf(localization.T("电池采集失败（%d）"), b.error)
	}
	if b.health_valid != 0 || b.cycles_valid != 0 || b.watts_valid != 0 || b.system_watts_valid != 0 || b.temperature_valid != 0 || b.external != 0 {
		ex := new(batteryExtras)
		if b.adapter_watts > 0 {
			ex.adapterWatts = float64(b.adapter_watts)
			raw.battery.AdapterWatts = &ex.adapterWatts
		}
		if b.input_watts >= 0 {
			ex.inputWatts = float64(b.input_watts)
			raw.battery.InputWatts = &ex.inputWatts
		}
		if b.health_valid != 0 {
			ex.health = float64(b.health)
			raw.battery.Health = &ex.health
		}
		if b.cycles_valid != 0 {
			ex.cycles = int(b.cycles)
			raw.battery.Cycles = &ex.cycles
		}
		if b.watts_valid != 0 {
			ex.volts, ex.amps = float64(b.volts), float64(b.amps)
			raw.battery.Volts, raw.battery.Amps = &ex.volts, &ex.amps
			ex.watts = float64(b.watts)
			raw.battery.Watts = &ex.watts
		}
		if b.system_watts_valid != 0 {
			ex.systemWatts = float64(b.system_watts)
			raw.battery.SystemWatts = &ex.systemWatts
		}
		if b.temperature_valid != 0 {
			ex.temperature = float64(b.temperature)
			raw.battery.Temperature = &ex.temperature
		}
		if b.watts_valid != 0 || b.system_watts_valid != 0 || b.input_watts >= 0 {
			raw.battery.PowerTelemetry = "AppleSmartBattery"
		}
		if runtime.GOARCH == "arm64" && raw.battery.Present && raw.battery.Error == "" {
			readBatteryPower(&raw.battery, ex)
		}
	}
	raw.uptime = float64(hw.uptime)
	return raw
}

type procMetaEntry struct {
	start uint64
	comm  [32]byte
	name  string
	path  string
	app   string
}

var (
	procMetaMu    sync.Mutex
	procMetaCache = map[int]procMetaEntry{}
	procMetaSpare = map[int]procMetaEntry{}
	procStatBuf   = make([]C.lo_process_stat, 1024)
	ownUID        = uint32(os.Getuid())
)

func readProcesses() ([]rawProcess, int, error) {
	procMetaMu.Lock()
	defer procMetaMu.Unlock()

	var count, total C.int
	for {
		code := C.lo_read_processes_into(&procStatBuf[0], C.int(len(procStatBuf)), &count, &total)
		if code == C.int(syscall.ENOBUFS) {
			need := max(int(total), len(procStatBuf)) * 2
			procStatBuf = make([]C.lo_process_stat, need)
			continue
		}
		if code != 0 {
			return nil, 0, fmt.Errorf(localization.T("进程采集失败（%d）"), code)
		}
		break
	}

	native := procStatBuf[:int(count)]
	result := make([]rawProcess, len(native))
	var nameBuf [256]C.char
	var pathBuf [4096]C.char

	prevCache := procMetaCache
	nextCache := procMetaSpare
	clear(nextCache)

	for i := range native {
		p := &native[i]
		pid := int(p.pid)
		start := uint64(p.start)
		comm := *(*[32]byte)(unsafe.Pointer(&p.comm[0]))
		meta, ok := prevCache[pid]
		if !ok || meta.start != start || meta.comm != comm {
			C.lo_read_process_identity(p.pid, &nameBuf[0], C.size_t(len(nameBuf)), &pathBuf[0], C.size_t(len(pathBuf)))
			name := C.GoString(&nameBuf[0])
			if name == "" {
				name = C.GoString(&p.comm[0])
			}
			path := C.GoString(&pathBuf[0])
			app := ""
			for j := 4; j < len(path); j++ {
				if path[j] == '/' && strings.EqualFold(path[j-4:j], ".app") {
					app = path[:j]
					break
				}
			}
			meta = procMetaEntry{start: start, comm: comm, name: name, path: path, app: app}
		}
		nextCache[pid] = meta
		result[i] = rawProcess{Process: Process{PID: pid, Name: meta.name, Path: meta.path, App: meta.app,
			Memory: uint64(p.memory), ReadBytes: uint64(p.read), WriteBytes: uint64(p.write), Threads: int(p.threads), UserID: int64(p.uid), Own: uint32(p.uid) == ownUID},
			start: start, cpuTime: uint64(p.cpu_time)}
	}

	procMetaCache, procMetaSpare = nextCache, prevCache
	return result, int(total), nil
}

func ReadMachine(timeout time.Duration) Machine {
	info := Machine{Platform: runtime.GOOS, Architecture: runtime.GOARCH}
	var failures []string
	var err error
	if info.Hostname, err = os.Hostname(); err != nil {
		failures = append(failures, err.Error())
	}
	if info.Model, err = syscall.Sysctl("hw.model"); err != nil {
		failures = append(failures, err.Error())
	}
	if info.Chip, err = syscall.Sysctl("machdep.cpu.brand_string"); err != nil {
		failures = append(failures, err.Error())
	}
	if version, err := syscall.Sysctl("kern.osproductversion"); err == nil && strings.TrimSpace(version) != "" {
		info.OS = "macOS " + strings.TrimSpace(version)
	} else if out, err := exec.Command("/usr/bin/sw_vers", "-productVersion").Output(); err == nil {
		info.OS = "macOS " + strings.TrimSpace(string(out))
	} else {
		failures = append(failures, err.Error())
	}
	info.LogicalCPUs = int(sysNumber("hw.logicalcpu"))
	info.PhysicalCPUs = int(sysNumber("hw.physicalcpu"))
	info.Memory = sysNumber("hw.memsize")
	if info.LogicalCPUs == 0 || info.Memory == 0 {
		failures = append(failures, localization.T("本机硬件信息读取不完整"))
	}
	info.OSBuild, err = syscall.Sysctl("kern.osversion")
	if err != nil {
		failures = append(failures, err.Error())
	}
	if release, err := syscall.Sysctl("kern.osrelease"); err == nil {
		info.Kernel = "Darwin " + release
	} else {
		failures = append(failures, err.Error())
	}
	for level := 0; level < int(sysNumber("hw.nperflevels")); level++ {
		prefix := fmt.Sprintf("hw.perflevel%d.", level)
		name, err := syscall.Sysctl(prefix + "name")
		if err != nil {
			continue
		}
		count := int(sysNumber(prefix + "physicalcpu"))
		if count <= 0 {
			continue
		}
		switch name {
		case "Performance":
			info.PerformanceCores = &count
		case "Efficiency":
			info.EfficiencyCores = &count
		}
	}
	identity := C.lo_read_machine_identity()
	info.Name, info.SerialNumber = C.GoString(&identity.name[0]), C.GoString(&identity.serial[0])
	if identity.gpu_cores > 0 {
		cores := int(identity.gpu_cores)
		info.GPUCores = &cores
	}
	var args []string
	if info.GPUCores == nil {
		args = append(args, "SPDisplaysDataType")
	}
	if info.Name == "" || info.SerialNumber == "" {
		args = append(args, "SPHardwareDataType")
	}
	if len(args) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		output, err := exec.CommandContext(ctx, "/usr/sbin/system_profiler", append([]string{"-json"}, args...)...).Output()
		if err != nil {
			failures = append(failures, "system_profiler: "+err.Error())
		} else if err := decodeMachineProfile(output, &info); err != nil {
			failures = append(failures, err.Error())
		}
	}
	info.Error = strings.Join(failures, "; ")
	return info
}

func sysNumber(key string) uint64 {
	name := C.CString(key)
	defer C.lo_free(unsafe.Pointer(name))
	return uint64(C.lo_sysctl_number(name))
}

func decodeMachineProfile(data []byte, info *Machine) error {
	var profile struct {
		Hardware []struct {
			Name   string `json:"machine_name"`
			Serial string `json:"serial_number"`
		} `json:"SPHardwareDataType"`
		Displays []struct {
			Cores string `json:"sppci_cores"`
		} `json:"SPDisplaysDataType"`
	}
	if err := json.Unmarshal(data, &profile); err != nil {
		return fmt.Errorf("system_profiler: %w", err)
	}
	if len(profile.Hardware) > 0 {
		info.Name, info.SerialNumber = profile.Hardware[0].Name, profile.Hardware[0].Serial
	} else if info.Name == "" || info.SerialNumber == "" {
		return fmt.Errorf("system_profiler: missing hardware information")
	}
	if len(profile.Displays) > 0 && profile.Displays[0].Cores != "" {
		cores, err := strconv.Atoi(profile.Displays[0].Cores)
		if err != nil || cores <= 0 {
			return fmt.Errorf("system_profiler: invalid GPU core count")
		}
		info.GPUCores = &cores
	}
	return nil
}
