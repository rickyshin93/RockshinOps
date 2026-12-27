package prefs

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"rockshinops/internal/localization"
	"rockshinops/internal/metrics"
)

var testBatteryIcon = BatteryIconPreferences{Style: "macos", ShowPercent: true, LowPowerColor: true}

func writeTestPreferences(path string, p Preferences) error {
	store := NewStore(path, p, nil, nil, Hooks{})
	_, err := store.Save(p)
	return err
}

func TestPreferencesPersistAndKeepExplicitEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "RockshinOps", "preferences.json")
	defaults := Preferences{BatteryIcon: testBatteryIcon, Language: "system", MenuBarItems: []string{"disk"}}
	got, err := Read(path, defaults)
	if err != nil || !reflect.DeepEqual(got.MenuBarItems, defaults.MenuBarItems) {
		t.Fatalf("first run: %+v %v", got, err)
	}
	for _, items := range [][]string{{"cpu", "memory"}, {}} {
		p := Preferences{BatteryIcon: testBatteryIcon, Language: "system", MenuBarItems: items, UpdateUseSystemProxy: true}
		if err := writeTestPreferences(path, p); err != nil {
			t.Fatal(err)
		}
		got, err = Read(path, defaults)
		if err != nil || !reflect.DeepEqual(got, p) {
			t.Fatalf("reload: %+v %v", got, err)
		}
	}
	if err := os.WriteFile(path, []byte(`{"menuBarItems":["bogus"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(path, defaults); err == nil {
		t.Fatal("invalid persisted value silently accepted")
	}
}

func TestConfigDirectoryMigration(t *testing.T) {
	root := t.TempDir()
	legacy := filepath.Join(root, "LocalOps")
	if err := os.MkdirAll(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"preferences.json", "menu-bar.json"} {
		if err := os.WriteFile(filepath.Join(legacy, name), []byte(`{"saved":true}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	directory, err := MigrateConfigDirectory(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"preferences.json", "menu-bar.json"} {
		data, err := os.ReadFile(filepath.Join(directory, name))
		if err != nil || string(data) != `{"saved":true}` {
			t.Fatalf("migration %s: %s, %v", name, data, err)
		}
		if _, err := os.Stat(filepath.Join(legacy, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(directory, "preferences.json"), []byte(`{"newer":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := MigrateConfigDirectory(root); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(directory, "preferences.json"))
	if err != nil || string(data) != `{"newer":true}` {
		t.Fatalf("existing settings overwritten: %s, %v", data, err)
	}
}

func TestConfigDirectoryMigrationAbsentOrInvalidLegacy(t *testing.T) {
	root := t.TempDir()
	if got, err := MigrateConfigDirectory(root); err != nil || got != filepath.Join(root, "RockshinOps") {
		t.Fatalf("fresh installation: %q, %v", got, err)
	}
	legacy := filepath.Join(root, "LocalOps")
	if err := os.MkdirAll(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "preferences.json"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := MigrateConfigDirectory(root); err == nil || !strings.Contains(err.Error(), "invalid JSON") {
		t.Fatalf("invalid legacy settings: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "RockshinOps", "preferences.json")); !os.IsNotExist(err) {
		t.Fatalf("invalid settings copied: %v", err)
	}
}

func TestInvalidPreferencesDoNotOverwriteSavedValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	valid := Preferences{BatteryIcon: testBatteryIcon, Language: "system", MenuBarItems: []string{"disk"}}
	if err := writeTestPreferences(path, valid); err != nil {
		t.Fatal(err)
	}
	for _, items := range [][]string{nil, {"unknown"}, {"cpu", "cpu"}} {
		if err := writeTestPreferences(path, Preferences{BatteryIcon: testBatteryIcon, Language: "system", MenuBarItems: items}); err == nil {
			t.Fatalf("accepted %v", items)
		}
	}
	got, err := Read(path, Preferences{BatteryIcon: testBatteryIcon, Language: "system"})
	if err != nil || !reflect.DeepEqual(got, valid) {
		t.Fatalf("saved state changed: %+v %v", got, err)
	}
	if err := writeTestPreferences(filepath.Join(path, "child"), valid); err == nil {
		t.Fatal("filesystem failure hidden")
	}
}

func TestMenuBarSelectedMetricsAndUnavailableValues(t *testing.T) {
	localization.SetLanguage("zh")
	t.Cleanup(func() { localization.SetLanguage("en") })
	s := metrics.Snapshot{}
	s.CPU.Ready, s.CPU.Usage = true, 42
	s.Memory.Total, s.Memory.Used = 100, 75
	s.Disk.Volume.Total, s.Disk.Volume.Available = 200e9, 80e9
	if got := MenuBarReadings([]string{"disk"}, s).Title(); got != "80.0 GB" {
		t.Fatal(got)
	}
	if got := MenuBarReadings([]string{"cpu", "memory", "gpu"}, s).Title(); got != "CPU 42% · 内存 75% · GPU —" {
		t.Fatal(got)
	}
	if got := MenuBarReadings([]string{}, s).Title(); got != "" {
		t.Fatal(got)
	}
	s.CPU.Error = "failed"
	if got := MenuBarReadings([]string{"cpu"}, s).Title(); strings.Contains(got, "42") {
		t.Fatal("stale CPU value", got)
	}
}

func TestLanguageDefaultMigrationAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	defaults := Preferences{BatteryIcon: testBatteryIcon, Language: "system", MenuBarItems: []string{"disk"}}
	got, err := Read(path, defaults)
	if err != nil || got.Language != "system" {
		t.Fatalf("first-run language: %+v %v", got, err)
	}
	if err := os.WriteFile(path, []byte(`{"menuBarItems":["cpu"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	got, err = Read(path, defaults)
	if err != nil || got.Language != "system" || !reflect.DeepEqual(got.MenuBarItems, []string{"cpu"}) {
		t.Fatalf("legacy preferences: %+v %v", got, err)
	}
	for _, language := range []string{"en", "zh", "system"} {
		want := Preferences{BatteryIcon: testBatteryIcon, Language: language, MenuBarItems: []string{"memory"}}
		if err := writeTestPreferences(path, want); err != nil {
			t.Fatal(err)
		}
		got, err = Read(path, defaults)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("language reload: %+v %v", got, err)
		}
	}
	for _, language := range []string{"", "fr", "zh-Hans", "SYSTEM"} {
		if err := writeTestPreferences(path, Preferences{BatteryIcon: testBatteryIcon, Language: language, MenuBarItems: []string{"disk"}}); err == nil {
			t.Fatalf("accepted invalid language %q", language)
		}
	}
	got, err = Read(path, defaults)
	if err != nil || got.Language != "system" || !reflect.DeepEqual(got.MenuBarItems, []string{"memory"}) {
		t.Fatalf("failed save altered preferences: %+v %v", got, err)
	}
}

func TestMenuBarLanguageChangesWithoutChangingReadings(t *testing.T) {
	t.Cleanup(func() { localization.SetLanguage("en") })
	snapshot := metrics.Snapshot{}
	snapshot.Memory.Total, snapshot.Memory.Used = 100, 75
	items := []string{"memory"}
	localization.SetLanguage("en")
	if got := MenuBarReadings(items, snapshot).Title(); got != "Memory 75%" {
		t.Fatal(got)
	}
	localization.SetLanguage("zh")
	if got := MenuBarReadings(items, snapshot).Title(); got != "内存 75%" {
		t.Fatal(got)
	}
}

func TestMenuBarReadingsPairSymbolsWithBareValues(t *testing.T) {
	s := metrics.Snapshot{}
	s.CPU.Ready, s.CPU.Usage = true, 42
	s.Memory.Total, s.Memory.Used = 100, 75
	s.Disk.Volume.Total, s.Disk.Volume.Available = 200e9, 80e9
	s.Battery.Present, s.Battery.Percent = true, 60
	got := MenuBarReadings([]string{"disk", "cpu", "memory", "gpu", "battery"}, s)
	want := [][2]string{{"internaldrive", "80.0 GB"}, {"cpu", "42%"}, {"memorychip", "75%"}, {"cube", "—"}, {"battery.0percent", "60%"}}
	for i, w := range want {
		if got[i].Symbol != w[0] || got[i].Value != w[1] {
			t.Fatalf("reading %d = %+v, want %v", i, got[i], w)
		}
	}
	s.Battery.Charging = true
	if got := MenuBarReadings([]string{"battery"}, s)[0].Symbol; got != "battery.100percent.bolt" {
		t.Fatal(got)
	}
	s.Battery.Charging, s.Battery.Percent = false, 90
	if got := MenuBarReadings([]string{"battery"}, s)[0].Symbol; got != "battery.0percent" {
		t.Fatal(got)
	}
}

func TestLegacyHideDockFieldIsIgnoredOnRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	if err := os.WriteFile(path, []byte(`{"language":"zh","menuBarItems":["disk"],"hideDockOnClose":false}`), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := Read(path, Preferences{BatteryIcon: testBatteryIcon, Language: "system", MenuBarItems: []string{"disk"}})
	if err != nil || got.Language != "zh" || len(got.MenuBarItems) != 1 || got.MenuBarItems[0] != "disk" {
		t.Fatalf("legacy preferences with hideDockOnClose must still load: %+v %v", got, err)
	}
}

func TestBatteryIconsDistinguishExternalPower(t *testing.T) {
	p := BatteryIconPreferences{Style: "macos"}
	for _, tc := range []struct {
		external, charging, plug bool
		problem                  string
	}{
		{false, false, false, ""}, {true, false, true, ""}, {true, true, false, ""}, {true, false, false, "unavailable"},
	} {
		b := metrics.Battery{Present: true, Percent: 80, ExternalPower: tc.external, Charging: tc.charging, Error: tc.problem}
		icon := BatteryAppearance(p, b)
		if icon.Plugged != tc.plug || icon.LowPower || !icon.HidePercent || !icon.Template() {
			t.Fatalf("%+v produced %+v", tc, icon)
		}
	}
}

type fakeChargeRestorer struct {
	enabled       bool
	onRestore     func()
	err           error
	rollbackErr   error
	calls         int
	rollbackCalls int
}

func (f *fakeChargeRestorer) Enabled() bool { return f.enabled }
func (f *fakeChargeRestorer) BeginDisableAndRestore() (bool, func() error, error) {
	f.calls++
	if f.onRestore != nil {
		f.onRestore()
	}
	if f.err != nil {
		return false, nil, f.err
	}
	f.enabled = false
	return true, func() error {
		f.rollbackCalls++
		f.enabled = true
		return f.rollbackErr
	}, nil
}
func (f *fakeChargeRestorer) SetEnabled(v bool) bool {
	changed := f.enabled != v
	f.enabled = v
	return changed
}

func TestStorePreservesItsOwnSaveAcrossConcurrentChargeRestore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	initial := Preferences{ChargeManagement: true, BatteryIcon: testBatteryIcon, Language: "en", MenuBarItems: []string{"disk"}}
	charge := &fakeChargeRestorer{enabled: true, onRestore: func() {
		// A second instance saves while the first is still restoring the device.
		if err := writeTestPreferences(path, initial); err != nil {
			t.Fatal(err)
		}
	}}
	store := NewStore(path, initial, nil, charge, Hooks{})
	next := initial
	next.ChargeManagement, next.Language = false, "zh"
	if _, err := store.Save(next); err != nil {
		t.Fatal(err)
	}
	got, err := Read(path, initial)
	if err != nil || !reflect.DeepEqual(got, next) || charge.Enabled() || charge.rollbackCalls != 0 {
		t.Fatalf("committed settings disagree with restored device: %+v, %v", got, err)
	}
}

func TestStoreAbortsDiskWriteWhenChargeRestoreFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	initial := Preferences{ChargeManagement: true, BatteryIcon: testBatteryIcon, Language: "en", MenuBarItems: []string{"disk"}}
	charge := &fakeChargeRestorer{enabled: true, err: errors.New("hardware busy")}
	var policyNotified int
	store := NewStore(path, initial, nil, charge, Hooks{
		OnChargePolicyChanged: func() { policyNotified++ },
	})
	if _, err := store.Save(initial); err != nil {
		t.Fatal(err)
	}
	next := initial
	next.ChargeManagement = false
	if _, err := store.Save(next); err == nil {
		t.Fatal("expected restore failure to abort preference write")
	}
	if !store.Current().ChargeManagement || policyNotified != 0 {
		t.Fatalf("failed restore mutated store or notified policy: %+v notified=%d", store.Current(), policyNotified)
	}
	if entries, err := os.ReadDir(filepath.Dir(path)); err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(path) {
		t.Fatalf("unexpected files after abort: %v, %v", entries, err)
	}
	charge.err = nil
	if _, err := store.Save(next); err != nil {
		t.Fatal(err)
	}
	if store.Current().ChargeManagement || policyNotified != 1 {
		t.Fatalf("successful disable did not update store or notify policy: %+v notified=%d", store.Current(), policyNotified)
	}
}

func TestStoreReEnablesChargeControllerWhenRenameFails(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "preferences.json")
	// Staging succeeds, but a file cannot replace a non-empty directory.
	if err := os.MkdirAll(filepath.Join(path, "blocker"), 0700); err != nil {
		t.Fatal(err)
	}
	initial := Preferences{ChargeManagement: true, BatteryIcon: testBatteryIcon, Language: "en", MenuBarItems: []string{"disk"}}
	charge := &fakeChargeRestorer{enabled: true}
	store := NewStore(path, initial, nil, charge, Hooks{})
	next := initial
	next.ChargeManagement = false
	if _, err := store.Save(next); err == nil {
		t.Fatal("expected rename failure when target path is a non-empty directory")
	}
	if !charge.Enabled() || charge.rollbackCalls != 1 {
		t.Fatalf("expected charge controller rolled back when preference commit rename failed: enabled=%v rollbacks=%d", charge.Enabled(), charge.rollbackCalls)
	}
	if !store.Current().ChargeManagement {
		t.Fatal("expected in-memory preference to remain ChargeManagement=true after rename failure")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || !entries[0].IsDir() {
		t.Fatalf("unexpected files after failed commit: %v, %v", entries, err)
	}
}

func TestConcurrentPreferenceSavesExecuteSideEffectsInCommitOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	initial := Preferences{BatteryIcon: testBatteryIcon, Language: "en", MenuBarItems: []string{"disk"}}
	var active atomic.Int32
	var overlaps atomic.Int32
	var brokenChain atomic.Int32
	var callNum atomic.Int32
	var mu sync.Mutex
	lastApplied := initial.Language

	firstInHook := make(chan struct{})
	releaseFirst := make(chan struct{})
	secondEntered := make(chan struct{}, 1)

	store := NewStore(path, initial, nil, nil, Hooks{
		OnChanged: func(prev, next Preferences) {
			n := callNum.Add(1)
			if active.Add(1) != 1 {
				overlaps.Add(1)
			}
			if n == 1 {
				close(firstInHook)
				<-releaseFirst
			} else if n == 2 {
				select {
				case secondEntered <- struct{}{}:
				default:
				}
			}
			mu.Lock()
			if prev.Language != lastApplied {
				brokenChain.Add(1)
			}
			lastApplied = next.Language
			mu.Unlock()
			active.Add(-1)
		},
	})

	// Deterministic overlap test (R3-P2-16): block save #1 inside OnChanged and launch save #2.
	// Save #2 MUST block on writeMu until save #1 finishes OnChanged.
	save1Done := make(chan error, 1)
	go func() {
		next := initial
		next.Language = "zh"
		_, err := store.Save(next)
		save1Done <- err
	}()
	<-firstInHook

	save2Started := make(chan struct{})
	save2Done := make(chan error, 1)
	go func() {
		close(save2Started)
		next := initial
		next.Language = "en"
		_, err := store.Save(next)
		save2Done <- err
	}()
	<-save2Started
	for range 16 {
		runtime.Gosched()
	}
	select {
	case <-secondEntered:
		close(releaseFirst)
		t.Fatal("R3-P2-16: concurrent Save entered OnChanged while first Save was still inside OnChanged")
	default:
	}

	close(releaseFirst)
	if err := <-save1Done; err != nil {
		t.Fatal(err)
	}
	if err := <-save2Done; err != nil {
		t.Fatal(err)
	}
	<-secondEntered

	// Follow up with burst concurrency verifying commit-order chain across 16 workers.
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := range workers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			next := initial
			if i%2 == 0 {
				next.Language = "zh"
			} else {
				next.Language = "en"
			}
			if _, err := store.Save(next); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if overlaps.Load() > 0 {
		t.Fatalf("OnChanged overlapped across concurrent saves (%d times)", overlaps.Load())
	}
	if brokenChain.Load() > 0 {
		t.Fatalf("OnChanged executed out of commit order (%d chain breaks)", brokenChain.Load())
	}
	mu.Lock()
	finalApplied := lastApplied
	mu.Unlock()
	if cur := store.Current().Language; cur != finalApplied {
		t.Fatalf("final OnChanged language %q disagrees with committed store language %q", finalApplied, cur)
	}
}
