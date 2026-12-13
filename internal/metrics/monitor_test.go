package metrics

import (
	"errors"
	"testing"
	"time"

	"rockshinops/internal/storage"
)

func TestCounterDeltasBaselineResetAndSleep(t *testing.T) {
	m := NewMonitor(Options{Interval: 2 * time.Second, DiskInterval: 30 * time.Second, ProcessInterval: 5 * time.Second, HistorySeconds: 60})
	raw := rawSample{cpu: []cpuTicks{{user: 100, system: 50, idle: 850}}, disks: []ioCounter{{id: "one", read: 1000, write: 2000}}, networks: []ioCounter{{id: "en0", included: true, read: 3000, write: 4000}, {id: "utun0", read: 9000, write: 9000}}, memory: Memory{Total: 1000, Used: 600}}
	m.read = func() rawSample { return raw }
	m.readProcesses = func() ([]rawProcess, int, error) { return nil, 0, nil }
	m.readVolume = func() (storage.Volume, error) { return storage.Volume{Total: 10000, Available: 5000}, nil }
	now := time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC)
	first := m.refreshAt(now, false)
	if first.CPU.Ready || first.Disk.Ready || first.Network.Ready {
		t.Fatal("first counters must be a baseline")
	}
	raw.cpu = []cpuTicks{{user: 120, system: 60, idle: 920}}
	raw.disks = []ioCounter{{id: "one", read: 1400, write: 2200}}
	raw.networks = []ioCounter{{id: "en0", included: true, read: 3400, write: 4200}, {id: "utun0", read: 9500, write: 9500}}
	second := m.refreshAt(now.Add(2*time.Second), false)
	if second.CPU.Usage != 30 || second.Disk.ReadRate != 200 || second.Network.Download != 200 || second.Network.Received != 3400 {
		t.Fatalf("bad delta or duplicate tunnel traffic: %+v", second)
	}
	raw.disks = []ioCounter{{id: "one", read: 1, write: 1}}
	reset := m.refreshAt(now.Add(4*time.Second), false)
	if reset.Disk.Ready || reset.Disk.ReadRate != 0 {
		t.Fatal("counter reset produced throughput")
	}
	sleep := m.refreshAt(now.Add(time.Minute), false)
	if sleep.CPU.Ready || sleep.Network.Ready {
		t.Fatal("sleep gap must rebaseline rates")
	}
}

func TestTotalCPUUsageAtFullUtilization(t *testing.T) {
	m := NewMonitor(Options{Interval: time.Second})
	raw := rawSample{cpu: []cpuTicks{{user: 100, system: 100}}}
	m.read = func() rawSample { return raw }
	m.readVolume = func() (storage.Volume, error) { return storage.Volume{}, nil }
	m.readProcesses = func() ([]rawProcess, int, error) { return nil, 0, nil }
	m.readSensors = func() Sensors { return Sensors{} }
	now := time.Now()
	m.refreshAt(now, false)
	raw.cpu = []cpuTicks{{user: 134, system: 113}}
	cpu := m.refreshAt(now.Add(time.Second), false).CPU
	if !cpu.Ready || cpu.Usage != 100 {
		t.Fatalf("fully busy CPU should report exactly 100%%: %+v", cpu)
	}
}

func TestHistoryRestartsWhenWallClockMovesBackwards(t *testing.T) {
	m := performanceMonitor()
	now := time.Date(2026, 11, 26, 1, 0, 0, 0, time.UTC)
	before := m.refreshAt(now, false)
	rolledBack := now.Add(-time.Hour)
	first := m.refreshAt(rolledBack, false)
	latest := m.refreshAt(rolledBack.Add(time.Second), false)
	if first.Sequence != before.Sequence+1 || latest.Sequence != first.Sequence+1 || first.HistoryGeneration != before.HistoryGeneration+1 || latest.HistoryGeneration != first.HistoryGeneration {
		t.Fatalf("clock rollback changed ordering: before=%d/%d first=%d/%d latest=%d/%d", before.Sequence, before.HistoryGeneration, first.Sequence, first.HistoryGeneration, latest.Sequence, latest.HistoryGeneration)
	}
	if history := m.History(); len(history) != 2 || !history[0].At.Equal(rolledBack) || !history[1].At.Equal(latest.UpdatedAt) {
		t.Fatalf("history kept samples from before the clock rollback: %+v", history)
	}
	if after := m.HistorySince(rolledBack); len(after) != 1 || !after[0].At.Equal(latest.UpdatedAt) {
		t.Fatalf("incremental history did not resume after clock rollback: %+v", after)
	}
}

func TestProcessPIDReuseAndFailuresClearCurrentValues(t *testing.T) {
	m := NewMonitor(Options{Interval: 2 * time.Second, DiskInterval: time.Second, ProcessInterval: 5 * time.Second, HistorySeconds: 60})
	raw := rawSample{cpuError: "no cpu"}
	m.read = func() rawSample { return raw }
	proc := rawProcess{Process: Process{PID: 10, App: "/Applications/Test.app", Memory: 400}, start: 100, cpuTime: 1e9}
	var failure error
	m.readProcesses = func() ([]rawProcess, int, error) {
		if failure != nil {
			return nil, 0, failure
		}
		return []rawProcess{proc}, 2, nil
	}
	m.readVolume = func() (storage.Volume, error) {
		if failure != nil {
			return storage.Volume{}, failure
		}
		return storage.Volume{Total: 1000, Available: 100}, nil
	}
	now := time.Now()
	m.refreshAt(now, false)
	proc.cpuTime += 5e9
	m.refreshAt(now.Add(5*time.Second), false)
	if p := m.Processes(); p.Items[0].CPU != 100 || p.Skipped != 1 {
		t.Fatalf("wrong process percent/count: %+v", p)
	}
	proc.start = 200
	m.refreshAt(now.Add(10*time.Second), false)
	if m.Processes().Items[0].CPUReady {
		t.Fatal("reused PID inherited another process's counters")
	}
	failure = errors.New("denied")
	s := m.refreshAt(now.Add(15*time.Second), true)
	if s.Disk.Volume.Available != 0 || s.Disk.CapacityError != "denied" || len(s.TopCPU) != 0 || s.ProcessError != "denied" {
		t.Fatalf("stale value survived failure: %+v", s)
	}
}

func TestHistoryRetentionKeepsGapsAndGroupsApps(t *testing.T) {
	m := NewMonitor(Options{Interval: time.Second, DiskInterval: time.Second, ProcessInterval: time.Second, HistorySeconds: 2})
	m.read = func() rawSample { return rawSample{cpuError: "denied", memory: Memory{Error: "denied"}} }
	m.readVolume = func() (storage.Volume, error) { return storage.Volume{}, errors.New("denied") }
	m.readProcesses = func() ([]rawProcess, int, error) { return nil, 0, nil }
	now := time.Now()
	for i := 0; i < 5; i++ {
		m.refreshAt(now.Add(time.Duration(i)*time.Second), false)
	}
	history := m.History()
	if len(history) != 3 || history[0].CPU != nil || history[0].Memory != nil {
		t.Fatalf("invalid retained history: %+v", history)
	}
	apps := GroupApps([]Process{{App: "/A.app", Memory: 200, CPU: 10, CPUReady: true}, {App: "/A.app", Memory: 300, CPU: 20, CPUReady: true}, {App: "/B.app", Memory: 100}, {Name: "daemon", Memory: 999}})
	if len(apps) != 2 || apps[0].Memory != 500 || apps[0].CPU != 30 || apps[0].Processes != 2 {
		t.Fatalf("invalid app grouping: %+v", apps)
	}
}

func TestCPUCounterWidthAndProcessIOAvailability(t *testing.T) {
	m := NewMonitor(Options{Interval: time.Second, DiskInterval: time.Second, ProcessInterval: time.Second, HistorySeconds: 60})
	raw := rawSample{cpu: []cpuTicks{{user: 1<<32 - 5, idle: 100}}, cpuWrap32: true}
	p := rawProcess{Process: Process{PID: 1, IOError: "denied"}, start: 1, cpuTime: 1}
	m.read = func() rawSample { return raw }
	m.readProcesses = func() ([]rawProcess, int, error) { return []rawProcess{p}, 1, nil }
	m.readVolume = func() (storage.Volume, error) { return storage.Volume{}, nil }
	now := time.Now()
	m.refreshAt(now, true)
	raw.cpu = []cpuTicks{{user: 5, idle: 110}}
	p.cpuTime += 1e9
	s := m.refreshAt(now.Add(time.Second), true)
	if !s.CPU.Ready || s.CPU.Usage != 50 {
		t.Fatalf("Mach wrap: %+v", s.CPU)
	}
	if !m.Processes().Items[0].CPUReady || m.Processes().Items[0].IOReady {
		t.Fatal("optional I/O failure must preserve CPU and hide I/O")
	}
	raw.cpuWrap32 = false
	raw.cpu = []cpuTicks{{user: 2, idle: 120}}
	s = m.refreshAt(now.Add(2*time.Second), true)
	if s.CPU.Ready {
		t.Fatal("64-bit counter reset must establish a new baseline")
	}
	p.IOError = ""
	p.ReadBytes = 100
	p.WriteBytes = 200
	p.cpuTime += 1e9
	m.refreshAt(now.Add(3*time.Second), true)
	if m.Processes().Items[0].IOReady {
		t.Fatal("I/O recovery needs a new baseline")
	}
	p.ReadBytes = 200
	p.WriteBytes = 300
	p.cpuTime += 1e9
	m.refreshAt(now.Add(4*time.Second), true)
	if got := m.Processes().Items[0]; !got.IOReady || got.ReadRate != 100 {
		t.Fatalf("I/O recovered: %+v", got)
	}
}

func TestBackgroundModeSkipsProcessesAndAssertions(t *testing.T) {
	m := NewMonitor(Options{Interval: 2 * time.Second, DiskInterval: 30 * time.Second, ProcessInterval: 5 * time.Second, PowerAssertionInterval: 10 * time.Second, HistorySeconds: 60})
	raw := rawSample{cpu: []cpuTicks{{user: 100, system: 50, idle: 850}}, memory: Memory{Total: 1000, Used: 600}}
	m.read = func() rawSample { return raw }
	m.readVolume = func() (storage.Volume, error) { return storage.Volume{Total: 10000, Available: 5000}, nil }
	var processCalls, assertionCalls, fullSensorsCalls, bgSensorsCalls int
	m.readProcesses = func() ([]rawProcess, int, error) { processCalls++; return nil, 0, nil }
	m.readAssertions = func() PowerAssertions { assertionCalls++; return PowerAssertions{Items: []PowerAssertion{}} }
	m.readSensors = func() Sensors { fullSensorsCalls++; return Sensors{TemperatureSummary: TemperatureSummary{CPU: ptr(55)}} }
	m.readSensorsBackground = func() Sensors { bgSensorsCalls++; return Sensors{TemperatureSummary: TemperatureSummary{CPU: ptr(54)}} }

	now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	m.SetActive(false)
	m.refreshAt(now, false)
	raw.cpu = []cpuTicks{{user: 120, system: 60, idle: 920}}
	s := m.refreshAt(now.Add(12*time.Second), false)
	if processCalls != 0 || assertionCalls != 0 || fullSensorsCalls != 0 || bgSensorsCalls != 2 {
		t.Fatalf("background mode ran UI-only collectors: proc=%d assert=%d full=%d bg=%d", processCalls, assertionCalls, fullSensorsCalls, bgSensorsCalls)
	}
	if len(m.History()) != 2 || s.Sensors.TemperatureSummary.CPU == nil || *s.Sensors.TemperatureSummary.CPU != 54 {
		t.Fatalf("background mode lost trend history or temperature summary: %+v", m.History())
	}

	m.SetActive(true)
	m.SetSensorsDetailed(false)
	var activeSummaryCalls int
	m.readSensorsActiveSummary = func() Sensors {
		activeSummaryCalls++
		return Sensors{TemperatureSummary: TemperatureSummary{CPU: ptr(53)}, DieTemperature: ptr(41)}
	}
	summarySnap := m.refreshAt(now.Add(13*time.Second), false)
	if activeSummaryCalls != 1 || fullSensorsCalls != 0 || summarySnap.LatestTrend == nil || !summarySnap.LatestTrend.At.Equal(summarySnap.UpdatedAt) {
		t.Fatalf("non-sensor active page should use summary sensors and emit LatestTrend: activeSummary=%d full=%d latest=%+v", activeSummaryCalls, fullSensorsCalls, summarySnap.LatestTrend)
	}
	m.SetSensorsDetailed(true)
	m.refreshAt(now.Add(14*time.Second), false)
	if processCalls != 1 || assertionCalls != 1 || fullSensorsCalls != 1 {
		t.Fatalf("active mode did not resume collectors: proc=%d assert=%d full=%d", processCalls, assertionCalls, fullSensorsCalls)
	}

	m.SetActive(false)
	m.SetBackgroundProcesses(true)
	bg := m.refreshAt(now.Add(20*time.Second), false)
	if processCalls != 2 || !bg.ProcessUpdatedAt.Equal(bg.UpdatedAt) || bg.Disk.CapacityFresh || assertionCalls != 1 || fullSensorsCalls != 1 {
		t.Fatalf("CPU alerts should only resume process sampling: proc=%d assert=%d full=%d", processCalls, assertionCalls, fullSensorsCalls)
	}
	m.SetBackgroundProcesses(false)
	bg = m.refreshAt(now.Add(30*time.Second), false)
	if processCalls != 2 || !bg.Disk.CapacityFresh || bg.ProcessUpdatedAt.Equal(bg.UpdatedAt) {
		t.Fatal("disabling CPU alerts should leave only the scheduled capacity refresh")
	}
}

func TestAppGroupRecognizesBundleExtensionCase(t *testing.T) {
	groups := GroupApps([]Process{{App: "/Applications/Fixture.APP"}})
	if len(groups) != 1 || groups[0].Name != "Fixture" {
		t.Fatalf("inconsistent app name: %+v", groups)
	}
}

func TestProcessRatesRequireKnownIdentity(t *testing.T) {
	m := performanceMonitor()
	p := rawProcess{Process: Process{PID: 42}}
	m.readProcesses = func() ([]rawProcess, int, error) { return []rawProcess{p}, 1, nil }
	at := time.Now()
	m.refreshProcesses(at)
	p.cpuTime, p.ReadBytes = 1e9, 1000
	if got := m.refreshProcesses(at.Add(time.Second)).Items[0]; got.CPUReady || got.IOReady {
		t.Fatalf("unknown identity retained rates: %+v", got)
	}
}

func TestTopCPUPlacesBaselinesAfterMeasuredZero(t *testing.T) {
	m := performanceMonitor()
	m.options.ProcessInterval = time.Second
	ps := []rawProcess{{Process: Process{PID: 90}, start: 100}}
	m.readProcesses = func() ([]rawProcess, int, error) { return ps, len(ps), nil }
	now := time.Unix(100, 0)
	m.refreshAt(now, false)
	for i := 1; i <= 6; i++ {
		ps = append(ps, rawProcess{Process: Process{PID: i}, start: uint64(i)})
	}
	if top := m.refreshAt(now.Add(time.Second), false).TopCPU; len(top) == 0 || top[0].PID != 90 || !top[0].CPUReady {
		t.Fatalf("measured idle process displaced by newly sampled PIDs: %+v", top)
	}
}

func TestProcessRatesIndependentOfCPUReset(t *testing.T) {
	m := NewMonitor(Options{ProcessInterval: time.Second})
	p := rawProcess{Process: Process{PID: 8}, start: 42, cpuTime: 10}
	m.readProcesses = func() ([]rawProcess, int, error) { return []rawProcess{p}, 1, nil }
	m.refreshProcesses(time.Unix(100, 0))
	p.cpuTime, p.ReadBytes, p.WriteBytes = 1, 500, 300
	got := m.refreshProcesses(time.Unix(101, 0)).Items[0]
	if got.CPUReady || !got.IOReady || got.ReadRate != 500 || got.WriteRate != 300 {
		t.Fatalf("unrelated CPU reset hid valid I/O: %+v", got)
	}
}

func TestProcessRatesFollowSamplingTicker(t *testing.T) {
	m := performanceMonitor()
	m.options.Interval, m.options.ProcessInterval = 10*time.Second, time.Second
	p := rawProcess{Process: Process{PID: 8}, start: 42}
	m.readProcesses = func() ([]rawProcess, int, error) { return []rawProcess{p}, 1, nil }
	m.refreshAt(time.Unix(100, 0), false)
	p.cpuTime, p.ReadBytes = 10e9, 200
	next := m.refreshAt(time.Unix(110, 0), false).TopCPU[0]
	if !next.CPUReady || next.CPU != 100 || !next.IOReady || next.ReadRate != 20 {
		t.Fatalf("normal ticker interval treated as a sleep gap: %+v", next)
	}
	if afterSleep := m.refreshAt(time.Unix(200, 0), false).TopCPU[0]; afterSleep.CPUReady || afterSleep.IOReady {
		t.Fatal("real sleep gap still requires a new baseline")
	}
}

func TestClockRollbackRebasesTimedCollectors(t *testing.T) {
	m := performanceMonitor()
	m.options.PowerAssertionInterval = time.Minute
	m.refreshAt(time.Unix(4000, 0), false)
	s := m.refreshAt(time.Unix(400, 0), false)
	if !s.Disk.CapacityFresh || !s.PowerAssertions.UpdatedAt.Equal(s.UpdatedAt) || !s.ProcessUpdatedAt.Equal(s.UpdatedAt) || s.TopCPU[0].CPUReady {
		t.Fatalf("future samples after rollback: disk fresh=%t assertions=%s processes=%s now=%s", s.Disk.CapacityFresh, s.PowerAssertions.UpdatedAt, s.ProcessUpdatedAt, s.UpdatedAt)
	}
}

func TestTotalsRequireEveryIncludedCounter(t *testing.T) {
	m := performanceMonitor()
	now := time.Unix(100, 0)
	a := ioCounter{id: "a", included: true, read: 50, write: 25}
	b := ioCounter{id: "b", included: true, read: 80, write: 30}
	v := ioCounter{id: "virtual", read: 5}
	m.read = func() rawSample { return rawSample{disks: []ioCounter{a, b}, networks: []ioCounter{b, a, v}} }
	m.refreshAt(now, false)
	a.read += 20
	b.write = 0
	s := m.refreshAt(now.Add(2*time.Second), false)
	if s.Disk.Ready || s.Disk.ReadRate != 0 || m.History()[1].DiskRead != nil {
		t.Errorf("partial disk total was published: %+v", s.Disk)
	}
	if s.Network.Ready || s.Network.Download != 0 || m.History()[1].Download != nil {
		t.Errorf("partial network total was published: %+v", s.Network)
	}
	if got := s.Network.Interfaces[1]; !got.Ready || got.Download != 10 || s.Network.Received != 150 {
		t.Errorf("lost individual rate or cumulative bytes: %+v", s.Network)
	}
	a.read += 8
	b.write += 6
	v.read = 0
	s = m.refreshAt(now.Add(4*time.Second), false)
	if !s.Disk.Ready || !s.Network.Ready || s.Network.Download != 4 || s.Disk.WriteRate != 3 {
		t.Fatalf("valid totals did not resume: %+v %+v", s.Disk, s.Network)
	}
}

func TestNetworkTotalsRebaseWhenInterfacesJoin(t *testing.T) {
	m := performanceMonitor()
	now := time.Unix(100, 0)
	items := []ioCounter{{id: "en0", included: true}}
	m.read = func() rawSample { return rawSample{networks: items} }
	m.refreshAt(now, false)
	items = []ioCounter{{id: "en0", included: true, read: 20}, {id: "en1", included: true, read: 5000}}
	if got := m.refreshAt(now.Add(time.Second), false).Network; got.Ready || !got.Interfaces[0].Ready || got.Interfaces[1].Ready {
		t.Fatalf("new interface incorrectly counted as idle: %+v", got)
	}
}

func TestInvalidCapacityIsNotAReading(t *testing.T) {
	m := performanceMonitor()
	for _, v := range []storage.Volume{{}, {Total: 100, Available: 101}, {Total: 100}} {
		m.readVolume = func() (storage.Volume, error) { return v, nil }
		s := m.refreshAt(time.Now(), true)
		if (s.Disk.CapacityError == "") != (v.Total > 0 && v.Available <= v.Total) {
			t.Fatalf("capacity %+v got error %q", v, s.Disk.CapacityError)
		}
	}
}
