package metrics

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"rockshinops/internal/localization"
	"rockshinops/internal/storage"
)

type Options struct {
	Interval        time.Duration
	DiskInterval    time.Duration
	ProcessInterval time.Duration
	HistorySeconds  int

	PowerAssertionInterval time.Duration
}

type Monitor struct {
	mu              sync.RWMutex
	sampleMu        sync.Mutex
	options         Options
	read            func() rawSample
	readProcesses   func() ([]rawProcess, int, error)
	readVolume      func() (storage.Volume, error)
	previous        rawSample
	previousAt      time.Time
	capacityAt      time.Time
	processAt            time.Time
	processPrevious      map[int]processCounters
	processPreviousSpare map[int]processCounters
	processes            ProcessList
	snapshot        Snapshot
	history         []Trend

	readSensors              func() Sensors
	readSensorsActiveSummary func() Sensors
	readSensorsBackground    func() Sensors
	readThermal              func() Thermal
	readAssertions           func() PowerAssertions
	assertionsAt             time.Time
	active                   atomic.Bool
	sensorsDetailed          atomic.Bool
	backgroundProcesses      atomic.Bool
}

func NewMonitor(options Options) *Monitor {
	m := &Monitor{options: options, read: func() rawSample { return readNative(options.Interval) }, readProcesses: readProcesses, readVolume: storage.Read,
		processPrevious: make(map[int]processCounters), processPreviousSpare: make(map[int]processCounters), history: []Trend{}, processes: ProcessList{Items: []Process{}},
		snapshot:                 Snapshot{CPU: CPU{Cores: []float64{}}, TopCPU: []Process{}, TopMemory: []AppUsage{}, PowerAssertions: PowerAssertions{Items: []PowerAssertion{}}},
		readSensors:              CollectSensors,
		readSensorsActiveSummary: CollectSensorsActiveSummary,
		readSensorsBackground:    CollectSensorsSummary,
		readThermal:              readThermal,
		readAssertions:           readPowerAssertions}
	m.active.Store(true)
	m.sensorsDetailed.Store(true)
	return m
}

// SetActive enables the full set of collectors while the main window is open.
func (m *Monitor) SetActive(active bool) { m.active.Store(active) }

// SetSensorsDetailed toggles full fan/channel sensor reads for the Sensors page.
func (m *Monitor) SetSensorsDetailed(detailed bool) { m.sensorsDetailed.Store(detailed) }

// SetBackgroundProcesses keeps process counters live for CPU alerts only.
func (m *Monitor) SetBackgroundProcesses(enabled bool) { m.backgroundProcesses.Store(enabled) }

func (m *Monitor) Current() Snapshot { m.mu.RLock(); defer m.mu.RUnlock(); return m.snapshot }
func (m *Monitor) History() []Trend {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.Clone(m.history)
}
func (m *Monitor) Processes() ProcessList { m.mu.RLock(); defer m.mu.RUnlock(); return m.processes }

// HistorySince returns only samples newer than the caller's last accepted point.
func (m *Monitor) HistorySince(after time.Time) []Trend {
	m.mu.RLock()
	defer m.mu.RUnlock()
	first := len(m.history)
	for first > 0 && m.history[first-1].At.After(after) {
		first--
	}
	return slices.Clone(m.history[first:])
}

func ptr(value float64) *float64 { return &value }

func (m *Monitor) Refresh(force bool) Snapshot { return m.refreshAt(time.Now(), force) }

func (m *Monitor) refreshAt(now time.Time, force bool) Snapshot {
	// Native I/O is serialized separately from reads of the last published data.
	m.sampleMu.Lock()
	defer m.sampleMu.Unlock()
	raw := m.read()
	rolledBack := now.Before(m.snapshot.UpdatedAt)
	if rolledBack {
		m.previousAt, m.capacityAt, m.processAt, m.assertionsAt = time.Time{}, time.Time{}, time.Time{}, time.Time{}
	}
	seconds := now.Sub(m.previousAt).Seconds()
	continuous := !m.previousAt.IsZero() && seconds > 0 && now.Sub(m.previousAt) <= m.options.Interval*3
	s := Snapshot{UpdatedAt: now.UTC(), Memory: raw.memory, GPU: raw.gpu, Battery: raw.battery, UptimeSeconds: raw.uptime}
	s.CPU = CPU{Cores: []float64{}, Error: raw.cpuError}
	if continuous && raw.cpuError == "" && m.previous.cpuError == "" && len(raw.cpu) == len(m.previous.cpu) {
		if len(raw.cpu) > 0 {
			s.CPU.Cores = make([]float64, 0, len(raw.cpu))
		}
		var user, system, total uint64
		for i, current := range raw.cpu {
			prev := m.previous.cpu[i]
			if !raw.cpuWrap32 && (current.user < prev.user || current.system < prev.system || current.idle < prev.idle || current.nice < prev.nice) {
				total = 0
				s.CPU.Cores = []float64{}
				break
			}
			delta := func(a, b uint64) uint64 {
				if raw.cpuWrap32 {
					return uint64(uint32(a) - uint32(b))
				}
				return a - b
			}
			u, sys := delta(current.user, prev.user)+delta(current.nice, prev.nice), delta(current.system, prev.system)
			all := u + sys + delta(current.idle, prev.idle)
			usage := float64(0)
			if all > 0 {
				usage = float64(u+sys) / float64(all) * 100
			}
			s.CPU.Cores = append(s.CPU.Cores, usage)
			user += u
			system += sys
			total += all
		}
		if total > 0 {
			s.CPU.Ready = true
			s.CPU.User = float64(user) / float64(total) * 100
			s.CPU.System = float64(system) / float64(total) * 100
			s.CPU.Usage = float64(user+system) / float64(total) * 100
		}
	}
	s.Disk = Disk{Volume: m.snapshot.Disk.Volume, CapacityError: m.snapshot.Disk.CapacityError, Error: raw.diskError}
	if force || m.capacityAt.IsZero() || now.Sub(m.capacityAt) >= m.options.DiskInterval {
		volume, err := m.readVolume()
		s.Disk.CapacityFresh = true
		s.Disk.Volume = volume
		s.Disk.CapacityError = ""
		if err != nil {
			s.Disk.CapacityError = err.Error()
		} else if volume.Total == 0 || volume.Available > volume.Total {
			s.Disk.CapacityError = localization.T("系统返回了无效的磁盘容量")
		}
		m.capacityAt = now
	}
	s.Disk.Ready = continuous && raw.diskError == "" && m.previous.diskError == "" && len(raw.disks) > 0
	for i, device := range raw.disks {
		s.Disk.ReadBytes += device.read
		s.Disk.WriteBytes += device.write
		if s.Disk.Ready {
			read, write, ok := rateFromSlice(device, m.previous.disks, i, seconds)
			s.Disk.Ready = ok
			s.Disk.ReadRate += read
			s.Disk.WriteRate += write
		}
	}
	if !s.Disk.Ready {
		s.Disk.ReadRate, s.Disk.WriteRate = 0, 0
	}
	s.Network = Network{Interfaces: make([]NetworkInterface, 0, len(raw.networks)), Error: raw.networkError}
	var included, measured int
	for i, device := range raw.networks {
		n := NetworkInterface{Name: device.id, Received: device.read, Sent: device.write, Up: device.up, Included: device.included}
		if continuous && raw.networkError == "" && m.previous.networkError == "" {
			n.Download, n.Upload, n.Ready = rateFromSlice(device, m.previous.networks, i, seconds)
		}
		s.Network.Interfaces = append(s.Network.Interfaces, n)
		if n.Included {
			included++
			if n.Ready {
				measured++
			}
			s.Network.Received += n.Received
			s.Network.Sent += n.Sent
			s.Network.Download += n.Download
			s.Network.Upload += n.Upload
		}
	}
	s.Network.Ready = included > 0 && included == measured
	if !s.Network.Ready {
		s.Network.Download, s.Network.Upload = 0, 0
	}
	active := force || m.active.Load()
	processes := m.processes
	processChanged := (active || m.backgroundProcesses.Load()) && (force || m.processAt.IsZero() || now.Sub(m.processAt) >= m.options.ProcessInterval)
	if processChanged {
		processes = m.refreshProcesses(now)
	}
	s.ProcessUpdatedAt = processes.UpdatedAt
	s.ProcessCount = processes.Total
	s.ProcessSkipped = processes.Skipped
	s.ProcessError = processes.Error
	s.TopCPU, s.TopMemory = m.snapshot.TopCPU, m.snapshot.TopMemory
	if processChanged {
		s.TopCPU = topCPUProcesses(processes.Items, 6)
		s.TopMemory = GroupApps(processes.Items)
		s.TopMemory = s.TopMemory[:min(6, len(s.TopMemory))]
	}
	if !active && m.readSensorsBackground != nil {
		s.Sensors = m.readSensorsBackground()
	} else if !m.sensorsDetailed.Load() && m.readSensorsActiveSummary != nil {
		s.Sensors = m.readSensorsActiveSummary()
	} else {
		s.Sensors = m.readSensors()
	}
	s.Thermal = m.readThermal()
	s.PowerAssertions = m.snapshot.PowerAssertions
	if active && (force || m.assertionsAt.IsZero() || now.Sub(m.assertionsAt) >= m.options.PowerAssertionInterval) {
		s.PowerAssertions = m.readAssertions()
		s.PowerAssertions.UpdatedAt = now.UTC()
		m.assertionsAt = now
	}
	m.previous, m.previousAt = raw, now
	t := Trend{At: s.UpdatedAt,
		CPUTemperature: s.Sensors.TemperatureSummary.CPU, GPUTemperature: s.Sensors.TemperatureSummary.GPU,
		SSDTemperature: s.Sensors.TemperatureSummary.SSD, BatteryTemperature: s.Sensors.TemperatureSummary.Battery,
	}
	if s.CPU.Ready {
		t.CPU = ptr(s.CPU.Usage)
	}
	if s.Memory.Error == "" && s.Memory.Total > 0 {
		t.Memory = ptr(float64(s.Memory.Used) / float64(s.Memory.Total) * 100)
	}
	if s.GPU.Available {
		t.GPU = ptr(s.GPU.Usage)
	}
	if s.Disk.Ready {
		t.DiskRead, t.DiskWrite = ptr(s.Disk.ReadRate), ptr(s.Disk.WriteRate)
	}
	if s.Network.Ready {
		t.Download, t.Upload = ptr(s.Network.Download), ptr(s.Network.Upload)
	}
	if s.Battery.Present && s.Battery.Error == "" {
		t.Battery = ptr(s.Battery.Percent)
		t.Power = s.Battery.SystemWatts
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s.Sequence = m.snapshot.Sequence + 1
	s.HistoryGeneration = m.snapshot.HistoryGeneration
	if rolledBack {
		// Epochs keep the chart's wall-clock cursor ordered across clock changes.
		s.HistoryGeneration++
		clear(m.history)
		m.history = m.history[:0]
	}
	trendCopy := t
	s.LatestTrend = &trendCopy
	m.snapshot, m.processes = s, processes
	m.history = append(m.history, t)
	cutoff := now.Add(-time.Duration(m.options.HistorySeconds) * time.Second)
	first := 0
	for first < len(m.history) && m.history[first].At.Before(cutoff) {
		first++
	}
	if first > 0 {
		// Public reads clone the history, so rolling it can reuse this storage.
		m.history = slices.Delete(m.history, 0, first)
	}
	return s
}

func rateFromSlice(current ioCounter, previous []ioCounter, hint int, seconds float64) (float64, float64, bool) {
	var old ioCounter
	found := false
	if hint >= 0 && hint < len(previous) && previous[hint].id == current.id {
		old = previous[hint]
		found = true
	} else {
		for j := len(previous) - 1; j >= 0; j-- {
			if previous[j].id == current.id {
				old = previous[j]
				found = true
				break
			}
		}
	}
	if !found || current.read < old.read || current.write < old.write {
		return 0, 0, false
	}
	return float64(current.read-old.read) / seconds, float64(current.write-old.write) / seconds, true
}

func cpuHigher(a, b Process) bool {
	if a.CPUReady != b.CPUReady {
		return a.CPUReady
	}
	if a.CPU != b.CPU {
		return a.CPU > b.CPU
	}
	return a.PID < b.PID
}

func topCPUProcesses(items []Process, limit int) []Process {
	if len(items) == 0 || limit <= 0 {
		return []Process{}
	}
	top := make([]Process, 0, min(limit, len(items)))
	for _, p := range items {
		if len(top) == limit && !cpuHigher(p, top[limit-1]) {
			continue
		}
		pos := len(top)
		for pos > 0 && cpuHigher(p, top[pos-1]) {
			pos--
		}
		if len(top) < limit {
			top = append(top, p)
		}
		copy(top[pos+1:], top[pos:])
		top[pos] = p
	}
	return top
}

type processCounters struct {
	start, cpuTime, read, write uint64
	ioValid                     bool
	identity                    string
}

func (m *Monitor) refreshProcesses(now time.Time) ProcessList {
	items, total, err := m.readProcesses()
	result := ProcessList{Items: make([]Process, 0, len(items)), Total: total, UpdatedAt: now.UTC()}
	seconds := now.Sub(m.processAt).Seconds()
	continuous := !m.processAt.IsZero() && seconds > 0 && now.Sub(m.processAt) <= max(m.options.Interval, m.options.ProcessInterval)*3
	previous := m.processPreviousSpare
	if previous == nil {
		previous = make(map[int]processCounters, len(items))
	} else {
		clear(previous)
	}
	if err != nil {
		result.Error = err.Error()
	}
	for _, raw := range items {
		p := raw.Process
		old, exists := m.processPrevious[p.PID]
		if exists && old.start == raw.start && old.identity != "" {
			p.Identity = old.identity
		} else {
			p.Identity = strconv.FormatUint(raw.start, 10)
		}
		if exists && raw.start != 0 && old.start == raw.start && continuous {
			if raw.cpuTime >= old.cpuTime {
				p.CPU = float64(raw.cpuTime-old.cpuTime) / 1e9 / seconds * 100
				p.CPUReady = true
			}
			if raw.IOError == "" && old.ioValid && raw.ReadBytes >= old.read && raw.WriteBytes >= old.write {
				p.ReadRate = float64(raw.ReadBytes-old.read) / seconds
				p.WriteRate = float64(raw.WriteBytes-old.write) / seconds
				p.IOReady = true
			}
		}
		result.Items = append(result.Items, p)
		previous[p.PID] = processCounters{raw.start, raw.cpuTime, raw.ReadBytes, raw.WriteBytes, raw.IOError == "", p.Identity}
	}
	result.Skipped = total - len(items)
	m.processAt = now
	m.processPrevious, m.processPreviousSpare = previous, m.processPrevious
	return result
}

func GroupApps(processes []Process) []AppUsage {
	result := make([]AppUsage, 0, 32)
	groups := make(map[string]int, 32)
	for _, p := range processes {
		if p.App == "" {
			continue
		}
		idx, ok := groups[p.App]
		if !ok {
			name := filepath.Base(p.App)
			if ext := filepath.Ext(name); strings.EqualFold(ext, ".app") {
				name = strings.TrimSuffix(name, ext)
			}
			idx = len(result)
			groups[p.App] = idx
			result = append(result, AppUsage{Name: name, Path: p.App, CPUReady: true})
		}
		app := &result[idx]
		app.Processes++
		app.CPU += p.CPU
		app.Memory += p.Memory
		app.CPUReady = app.CPUReady && p.CPUReady
	}
	slices.SortFunc(result, func(a, b AppUsage) int {
		if a.Memory > b.Memory {
			return -1
		}
		if a.Memory < b.Memory {
			return 1
		}
		return strings.Compare(a.Path, b.Path)
	})
	return result
}
