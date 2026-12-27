package metrics

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"rockshinops/internal/storage"
)

func TestIncrementalHistoryRetentionAndIsolation(t *testing.T) {
	m := performanceMonitor()
	now := time.Now()
	for i := 0; i < 1800; i++ {
		m.refreshAt(now.Add(time.Duration(i)*2*time.Second), false)
	}
	last := m.History()[1798]
	delta := m.HistorySince(last.At)
	if len(delta) != 1 || !delta[0].At.After(last.At) {
		t.Fatal("delta must include only newer samples")
	}
	fullJSON, _ := json.Marshal(m.History())
	deltaJSON, _ := json.Marshal(delta)
	t.Logf("history payload: full=%d bytes delta=%d bytes", len(fullJSON), len(deltaJSON))
	delta[0].At = time.Time{}
	if m.HistorySince(last.At)[0].At.IsZero() {
		t.Fatal("returned slice changed retained history")
	}
	if len(m.HistorySince(now.Add(2*time.Hour))) != 0 {
		t.Fatal("future cursor returned old data")
	}
}

func TestRollingHistoryPreservesWindowAndEarlierReads(t *testing.T) {
	m := performanceMonitor()
	m.options.HistorySeconds = 10
	start := time.Unix(1700000000, 0)
	for i := range 6 {
		m.refreshAt(start.Add(time.Duration(i)*2*time.Second), false)
	}
	earlier := m.History()
	for i := 6; i <= 100; i++ {
		m.refreshAt(start.Add(time.Duration(i)*2*time.Second), false)
	}
	current := m.History()
	if len(current) != 6 || !current[0].At.Equal(start.Add(190*time.Second)) || !current[5].At.Equal(start.Add(200*time.Second)) {
		t.Fatalf("rolling window: %#v", current)
	}
	for i, point := range earlier {
		if !point.At.Equal(start.Add(time.Duration(i)*2*time.Second)) || point.Memory == nil {
			t.Fatalf("earlier read changed at %d: %#v", i, point)
		}
	}
	m.refreshAt(start.Add(time.Hour), false)
	if history := m.History(); len(history) != 1 || !history[0].At.Equal(start.Add(time.Hour)) {
		t.Fatalf("history after long gap: %#v", history)
	}
}

func performanceMonitor() *Monitor {
	m := NewMonitor(Options{Interval: 2 * time.Second, DiskInterval: 30 * time.Second, ProcessInterval: 5 * time.Second, HistorySeconds: 3600})
	m.read = func() rawSample { return rawSample{memory: Memory{Total: 1000, Used: 500}} }
	m.readSensors = func() Sensors { return Sensors{} }
	m.readThermal = func() Thermal { return Thermal{} }
	m.readAssertions = func() PowerAssertions { return PowerAssertions{} }
	m.readVolume = func() (storage.Volume, error) { return storage.Volume{Total: 1000}, nil }
	items := make([]rawProcess, 850)
	for i := range items {
		items[i] = rawProcess{Process: Process{PID: i + 1, App: fmt.Sprintf("/app-%d.app", i%100), Memory: uint64(i * 100)}, start: 1}
	}
	m.readProcesses = func() ([]rawProcess, int, error) { return items, len(items), nil }
	return m
}

func TestPublishedMetricsRemainReadableDuringCollection(t *testing.T) {
	m := performanceMonitor()
	now := time.Now()
	m.refreshAt(now, true)
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	m.read = func() rawSample { close(started); <-release; return rawSample{} }
	go func() { m.refreshAt(now.Add(2*time.Second), false); close(done) }()
	<-started
	defer func() { close(release); <-done }()
	read := make(chan bool, 1)
	go func() {
		read <- m.Current().UpdatedAt.Equal(now) && len(m.History()) == 1 && len(m.Processes().Items) == 850
	}()
	select {
	case ok := <-read:
		if !ok {
			t.Fatal("published data changed before collection completed")
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatal("UI reads waited for native sampling to finish")
	}
}

func TestProcessSampleOwnsRowsAndRankings(t *testing.T) {
	m := performanceMonitor()
	rows := []rawProcess{
		{Process: Process{PID: 7, App: "/A.app", Memory: 500, Own: true}, start: 1},
		{Process: Process{PID: 8, App: "/B.app", Memory: 100}, start: 2},
	}
	m.readProcesses = func() ([]rawProcess, int, error) { return rows, len(rows), nil }
	now := time.Unix(100, 0)
	first := m.refreshAt(now, true)
	earlier := m.Processes()
	rows[0].Own = false
	rows[1].Memory, rows[1].cpuTime = 800, 5e9
	next := m.refreshAt(now.Add(5*time.Second), true)

	if !earlier.Items[0].Own || earlier.Items[1].Memory != 100 || earlier.Items[1].CPUReady ||
		first.TopCPU[0].PID != 7 || first.TopMemory[0].Name != "A" || first.TopMemory[0].Memory != 500 {
		t.Fatal("a later process sample changed previously published rows or rankings")
	}
	if rows[1].CPUReady || rows[1].Identity != "" || next.TopCPU[0].PID != 8 ||
		next.TopCPU[0].CPU != 100 || next.TopMemory[0].Name != "B" || next.TopMemory[0].Memory != 800 {
		t.Fatal("process sampling changed the source rows or failed to rerank the new sample")
	}
}

func BenchmarkMonitorBetweenProcessSamples(b *testing.B) {
	m := performanceMonitor()
	now := time.Now()
	m.refreshAt(now, true)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Isolate a regular tick without resampling the process list.
		m.resetHistory()
		m.refreshAt(now.Add(time.Second), false)
	}
}

func BenchmarkMonitorFullHistory(b *testing.B) {
	m := performanceMonitor()
	now := time.Now()
	for range 1801 {
		m.refreshAt(now, false)
		now = now.Add(2 * time.Second)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		m.refreshAt(now, false)
		now = now.Add(2 * time.Second)
	}
}

func BenchmarkProcessSampleBookkeeping(b *testing.B) {
	m := performanceMonitor()
	now := time.Now()
	m.refreshProcesses(now)
	b.ResetTimer()
	for b.Loop() {
		now = now.Add(6 * time.Second)
		m.refreshProcesses(now)
	}
}
