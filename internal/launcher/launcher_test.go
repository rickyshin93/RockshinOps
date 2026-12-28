package launcher

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo"
	"rockshinops/internal/calculator"
	"rockshinops/internal/clipboard"
	"rockshinops/internal/devices"
	"rockshinops/internal/fileindex"
	"rockshinops/internal/localization"
)

func TestLauncherClipboardEndsFileQuery(t *testing.T) {
	clip := &clipboard.Service{}
	l := &Service{deps: Deps{Clipboard: clip}}
	l.LauncherQuery("report.pdf")
	l.shown = map[string]bool{"report.pdf": true}
	l.actions = map[string]launcherAction{"quick:fixture": {}}
	if !l.fileQuery.Load() {
		t.Fatal("expected an active file search")
	}
	// The main window's history must not interrupt Launcher. A mode switch
	// ends its search even when clipboard access is unavailable.
	if _, err := clip.ClipboardHistory("note"); !errors.Is(err, errors.ErrUnsupported) || !l.fileQuery.Load() {
		t.Fatalf("main window history changed Launcher state: %v", err)
	}
	if _, err := l.LauncherClipboardQuery("note"); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatal(err)
	}
	if l.fileQuery.Load() || len(l.shown) != 0 || len(l.actions) != 0 {
		t.Errorf("clipboard kept file updates=%v, files=%d, actions=%d", l.fileQuery.Load(), len(l.shown), len(l.actions))
	}
	l.LauncherQuery("report.pdf")
	if !l.fileQuery.Load() {
		t.Error("file updates did not resume")
	}
}

func TestLauncherBluetoothPrewarmFollowsResummon(t *testing.T) {
	s := &Service{}
	firstStarted, releaseFirst := make(chan struct{}), make(chan struct{})
	var reads atomic.Int32
	s.readBluetooth = func() (devices.BluetoothState, error) {
		if reads.Add(1) == 1 {
			close(firstStarted)
			<-releaseFirst
		}
		return devices.BluetoothState{}, nil
	}
	s.advancePanelVersion()
	done := make(chan struct{})
	go func() {
		s.prewarmBluetooth()
		close(done)
	}()
	<-firstStarted
	// Re-summon while the first read is in flight; its own prewarm is skipped.
	s.advancePanelVersion()
	s.prewarmBluetooth()
	close(releaseFirst)
	<-done
	if s.bluetooth.Load() == nil || reads.Load() != 2 {
		t.Fatalf("re-summoned panel has no Bluetooth state: reads=%d", reads.Load())
	}
}

func TestLauncherSummonRetiresPanelState(t *testing.T) {
	var opened string
	s := &Service{deps: Deps{OpenCalculator: func(expression string) error {
		opened = expression
		return nil
	}}}
	previous := s.advancePanelVersion()
	s.shown = map[string]bool{"report.pdf": true}
	s.actions = map[string]launcherAction{"quick:fixture": {}}
	s.fileQuery.Store(true)
	s.storeBluetooth(previous, &devices.BluetoothState{})

	current := s.advancePanelVersion()
	s.storeBluetooth(previous, &devices.BluetoothState{})
	if len(s.shown) != 0 || len(s.actions) != 0 || s.fileQuery.Load() || s.bluetooth.Load() != nil {
		t.Fatal("new invocation retained old results")
	}
	if err := s.openCalculator("1+2", previous); err == nil || opened != "" {
		t.Fatalf("old invocation opened Calculator: %q, %v", opened, err)
	}
	if err := s.openCalculator("2+3", current); err != nil || opened != "2+3" {
		t.Fatalf("current invocation did not open Calculator: %q, %v", opened, err)
	}
}

func TestLauncherRetiredSearchCannotReplaceNextSummon(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Keep Awake is macOS only")
	}
	for _, mode := range []string{"clipboard", "conversion"} {
		t.Run(mode, func(t *testing.T) {
			s := &Service{}
			var current []LauncherResult
			s.deps.AwakeRunning = func() (bool, bool) {
				// A new panel invocation finishes its search before the previous one.
				s.advancePanelVersion()
				if mode == "clipboard" {
					_, _ = s.LauncherClipboardQuery("note")
				} else {
					current = s.LauncherQuery("now").Items
				}
				return true, false
			}
			s.deps.AwakeToggle = func(bool) error {
				t.Fatal("retired action executed")
				return nil
			}
			if old := s.LauncherQuery("awake"); len(old.Items) != 0 {
				t.Errorf("retired query returned %v", old.Items)
			}
			if err := s.LauncherOpen("quick:awake:start", "open"); err == nil {
				t.Error("retired action was accepted")
			}
			if len(s.actions) != len(current) {
				t.Fatalf("wanted %d current actions, got %d", len(current), len(s.actions))
			}
			for _, item := range current {
				if _, ok := s.actions[item.ID]; !ok {
					t.Fatalf("missing current action %s", item.ID)
				}
			}
		})
	}
}

func TestLauncherAppRanking(t *testing.T) {
	apps := []mygo.InstalledApp{
		{Name: "Visual Studio Code", Path: "/Applications/Visual Studio Code.app"},
		{Name: "Safari", Path: "/Applications/Safari.app"},
		{Name: "System Settings", Path: "/System/Applications/System Settings.app"},
		{Name: "计算器", Path: "/System/Applications/Calculator.app"},
		{Name: "Calendar", Path: "/System/Applications/Calendar.app"},
		{Name: "Activity Monitor", Path: "/System/Applications/Utilities/Activity Monitor.app"},
		{Name: "TextEdit", Path: "/System/Applications/TextEdit.app"},
	}
	for _, c := range []struct{ query, top string }{
		{"safari", "Safari"},
		{"saf", "Safari"},
		{"vsc", "Visual Studio Code"},
		{"code", "Visual Studio Code"},
		{"set", "System Settings"},
		{"calc", "计算器"}, // localized name, matched by the bundle's file name
		{"计算", "计算器"},
		{"jsq", "计算器"},
		{"jisuan", "计算器"},
		{"cal", "Calendar"},  // shorter prefix match first
		{"edit", "TextEdit"}, // camel-case word start
		{"actmon", "Activity Monitor"},
	} {
		got := rankApps(apps, c.query)
		if len(got) == 0 || got[0].app.Name != c.top {
			t.Errorf("%q: want %q first, got %v", c.query, c.top, names(got))
		}
	}
	if got := rankApps(apps, "zzz"); len(got) != 0 {
		t.Errorf("unrelated query matched %v", names(got))
	}
	if got := rankApps(apps, "  "); len(got) != 0 {
		t.Errorf("blank query matched %v", names(got))
	}
}

func TestLauncherAppTiesKeepUnicodeNameAndInputOrder(t *testing.T) {
	l := &Service{apps: []mygo.InstalledApp{
		{Name: "编辑器", Path: "/Tools/a/Editor.app"},
		{Name: "ä", Path: "/Tools/b/Editor.app"},
		{Name: "Z", Path: "/Tools/c/Editor.app"},
		{Name: "Ä", Path: "/Tools/d/Editor.app"},
	}}
	results, _ := l.query("editor")
	var got []string
	for _, result := range results {
		got = append(got, result.Title)
	}
	if want := []string{"Z", "ä", "Ä", "编辑器"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tied apps = %q, want %q", got, want)
	}
}

func TestLauncherCalculation(t *testing.T) {
	for _, tc := range []struct{ query, want string }{
		{"11851-64", "11787"},
		{"2 + 3 * 4", "14"},
		{"−(2 + 3) × .4 ÷ 2", "-1"},
		{"24 / 3 / 2", "4"},
		{"10 - 3 - 2", "5"},
		{"0.1 + 0.2", "0.3"},
		{"9007199254740992 + 1", "9007199254740993"},
		{"1 / 3", "0.3333"},
		{"-42", ""},
		{"1 +", ""},
		{"1 + (2", ""},
		{"1 / (2 - 2)", ""},
		{"1+2.pdf", ""},
		{"2026-11-09 report", ""},
	} {
		t.Run(tc.query, func(t *testing.T) {
			got, err := calculator.Evaluate(tc.query, true)
			if got.Value != tc.want || (err == nil) != (tc.want != "") {
				t.Fatalf("calculator.Evaluate(%q) = %+v, %v; want %q", tc.query, got, err, tc.want)
			}
		})
	}
}

func TestLauncherQueryPutsCalculationBeforeSearchMatches(t *testing.T) {
	cfg := loadTestAppConfig(t)
	s := &Service{
		deps: Deps{Calculator: calculator.NewEngine(t.TempDir(), cfg.CalculatorFormat)},
		apps: []mygo.InstalledApp{
			{Name: "11851-64", Path: "/Applications/11851-64.app"},
			{Name: "1+2.pdf", Path: "/Applications/1+2.pdf.app"},
		},
	}
	got := s.LauncherQuery("11851-64").Items
	if len(got) != 2 || got[0].Kind != "calculation" || got[0].Title != "11787" || got[1].Kind != "app" {
		t.Fatalf("expected calculation followed by the matching app, got %+v", got)
	}
	if got := s.LauncherQuery("1+2.pdf").Items; len(got) != 1 || got[0].Kind != "app" {
		t.Fatalf("expected ordinary search for a filename, got %+v", got)
	}
}

func TestLauncherSearchKeepsAppMatchesOnCalculatorFormatError(t *testing.T) {
	cfg := loadTestAppConfig(t)
	dir := t.TempDir()
	s := &Service{
		deps: Deps{Calculator: calculator.NewEngine(dir, cfg.CalculatorFormat)},
		apps: []mygo.InstalledApp{{Name: "1+2", Path: "/Applications/1+2.app"}},
	}
	if err := os.WriteFile(filepath.Join(dir, "calculator-format.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	search := s.LauncherQuery("1+2")
	if search.CalculatorError == "" || len(search.Items) != 1 || search.Items[0].Kind != "app" {
		t.Fatalf("calculator settings failure must preserve the app match: %+v", search)
	}
}

func TestCalculatorOperatorGlyphsUseTheSameLengthLimit(t *testing.T) {
	ascii := strings.Repeat("1-", 64) + "1"
	for _, expression := range []string{ascii, strings.ReplaceAll(ascii, "-", "−")} {
		value, err := calculator.Evaluate(expression, true)
		if err != nil || value.Value != "-63" {
			t.Fatalf("operator length depends on glyph: %+v, %v", value, err)
		}
	}
}

func names(apps []scoredApp) []string {
	out := make([]string, len(apps))
	for i, a := range apps {
		out[i] = a.app.Name
	}
	return out
}

func TestLauncherPrefsPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "RockshinOps", "launcher.json")
	defaults := Prefs{Enabled: false, Shortcut: "Cmd+Space", Appearance: defaultLauncherAppearance()}
	got, err := readLauncherPrefs(path, defaults)
	if err != nil || got != defaults {
		t.Fatalf("first run: %+v %v", got, err)
	}
	want := Prefs{
		Enabled: true, Files: true, Shortcut: "Alt+Shift+Space",
		Appearance: LauncherAppearance{Theme: "obsidian", Width: "wide", FontSize: "large", Radius: "round", Separation: "strong"},
	}
	if err := writeLauncherPrefs(path, want); err != nil {
		t.Fatal(err)
	}
	if got, err = readLauncherPrefs(path, defaults); err != nil || got != want {
		t.Fatalf("reload: %+v %v", got, err)
	}
	// Legacy launcher.json without appearance falls back to defaults.
	if err := os.WriteFile(path, []byte(`{"enabled":true,"files":false,"shortcut":"Alt+Space"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err = readLauncherPrefs(path, defaults); err != nil || got.Appearance != defaults.Appearance {
		t.Fatalf("legacy upgrade: %+v %v", got, err)
	}
	if err := writeLauncherPrefs(path, Prefs{Enabled: true}); err == nil {
		t.Fatal("saved an empty shortcut")
	}
	bad := want
	bad.Appearance.Theme = "neon"
	if err := writeLauncherPrefs(path, bad); err == nil {
		t.Fatal("saved an unknown launcher theme")
	}
}

type fakeShortcuts struct {
	registered []string
	taken      string
}

func (f *fakeShortcuts) register(acc string) error {
	if acc == f.taken {
		return errors.New("taken")
	}
	f.registered = append(f.registered, acc)
	return nil
}

func (f *fakeShortcuts) unregister(acc string) {
	for i, r := range f.registered {
		if r == acc {
			f.registered = append(f.registered[:i], f.registered[i+1:]...)
			return
		}
	}
}

func TestLauncherShortcutReorderedModifiersKeepRegistration(t *testing.T) {
	f := &fakeShortcuts{}
	l := &Service{path: filepath.Join(t.TempDir(), "launcher.json"), register: f.register, unregister: f.unregister}
	for _, key := range []string{"Shift+Ctrl+Alt+K", "Ctrl+Alt+Shift+k"} {
		if _, err := l.set(Prefs{Enabled: true, Shortcut: key}); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(f.registered, []string{"Shift+Ctrl+Alt+K"}) {
		t.Fatalf("replaced equivalent shortcut: %v", f.registered)
	}
	if _, err := l.set(Prefs{Shortcut: "Ctrl+Alt+Shift+k"}); err != nil || len(f.registered) != 0 {
		t.Fatalf("did not unregister original shortcut: %v %v", f.registered, err)
	}
}

func TestLauncherShortcutSwitchKeepsOldOnFailure(t *testing.T) {
	f := &fakeShortcuts{taken: "Cmd+Space"}
	l := &Service{path: filepath.Join(t.TempDir(), "launcher.json"), register: f.register, unregister: f.unregister}
	if _, err := l.set(Prefs{Enabled: true, Shortcut: "Alt+Space"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.set(Prefs{Enabled: true, Shortcut: "Cmd+Space"}); err == nil {
		t.Fatal("accepted a taken shortcut")
	}
	if !reflect.DeepEqual(f.registered, []string{"Alt+Space"}) || l.prefs.Shortcut != "Alt+Space" {
		t.Fatalf("lost the working shortcut: %v %+v", f.registered, l.prefs)
	}
	if saved, _ := readLauncherPrefs(l.path, Prefs{}); saved.Shortcut != "Alt+Space" {
		t.Fatalf("saved the failed shortcut: %+v", saved)
	}
	if _, err := l.set(Prefs{Enabled: false, Shortcut: "Alt+Space"}); err != nil || len(f.registered) != 0 {
		t.Fatalf("disable kept %v: %v", f.registered, err)
	}
	if _, err := l.set(Prefs{Enabled: false, Shortcut: "Cmd+Space"}); err != nil {
		t.Fatalf("changing a disabled shortcut must not register it: %v", err)
	}
}

func TestSpotlightConflict(t *testing.T) {
	missing := errors.New("no value")
	for _, c := range []struct {
		shortcut string
		data     string
		err      error
		want     bool
	}{
		{"Cmd+Space", `{"enabled":true,"value":{"parameters":[65535,49,1048576]}}`, nil, true},
		{"Cmd+Space", `{"enabled":false,"value":{"parameters":[65535,49,1048576]}}`, nil, false},
		{"Cmd+Space", `{"enabled":true,"value":{"parameters":[65535,49,1572864]}}`, nil, false}, // rebound to Cmd+Option+Space
		{"Cmd+Space", ``, missing, true}, // never changed: the system default holds Cmd+Space
		{"Alt+Space", `{"enabled":true,"value":{"parameters":[65535,49,1048576]}}`, nil, false},
	} {
		if got := spotlightConflict(c.shortcut, []byte(c.data), c.err); got != c.want {
			t.Errorf("%s %s %v: got %v", c.shortcut, c.data, c.err, got)
		}
	}
}

func TestLauncherMergesAppsAndFiles(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"Safari 书签导出.html", "notes/safari-bugs.md", "a.txt"} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ix := fileindex.New(root, fileindex.Rules{})
	if err := ix.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	l := &Service{home: root, apps: []mygo.InstalledApp{{Name: "Safari", Path: "/Applications/Safari.app"}}}
	l.index.Store(ix)

	got, _ := l.query("safari")
	if len(got) != 3 || got[0].Kind != "app" || got[1].Title != "safari-bugs.md" || got[1].Subtitle != filepath.Join("~", "notes") || got[2].Subtitle != "~" {
		t.Fatalf("merged results: %+v", got)
	}
	if got, _ := l.query("a"); len(got) != 1 || got[0].Kind != "app" {
		t.Fatalf("one letter searches apps only: %+v", got)
	}
	// Only results the launcher returned can be opened.
	for _, id := range []string{"file:/etc/passwd", "file:" + filepath.Join(root, "a.txt"), "app:/Applications/Evil.app", "other"} {
		if err := l.open(id, "open"); err == nil {
			t.Errorf("opened %s", id)
		}
	}
}

func TestLauncherPrioritizesApplicationsFolders(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS application folders")
	}
	home := t.TempDir()
	file := filepath.Join(home, "editor")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	ix := fileindex.New(home, fileindex.Rules{})
	if err := ix.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	userApp := filepath.Join(home, "Applications", "Tools", "Editor Plus.app")
	systemApp := "/System/Applications/Editor.app"
	installedApp := "/Applications/My Editor.app"
	otherApp := "/Applications Backup/Editor.app"
	l := &Service{home: home, apps: []mygo.InstalledApp{
		{Name: "Editor", Path: systemApp},
		{Name: "Editor", Path: otherApp},
		{Name: "My Editor", Path: installedApp},
		{Name: "Editor Plus", Path: userApp},
	}}
	l.index.Store(ix)

	results, _ := l.query("editor")
	var got []string
	for _, result := range results {
		got = append(got, result.Path)
	}
	want := []string{userApp, installedApp, systemApp, otherApp, file}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("result paths = %q, want %q", got, want)
	}

	for i := range launcherResults {
		l.apps = append(l.apps, mygo.InstalledApp{Name: "Editor", Path: filepath.Join("/System/Applications", strconv.Itoa(i), "Editor.app")})
	}
	results, _ = l.query("editor")
	if len(results) != launcherResults || results[0].Path != userApp || results[1].Path != installedApp {
		t.Fatalf("preferred apps must be ranked before applying the result limit: %+v", results)
	}
}

func TestLauncherOnlyAllowsReturnedFilesInCurrentScope(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "1+2.txt")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	ix := fileindex.New(root, fileindex.Rules{})
	if err := ix.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	cfg := loadTestAppConfig(t)
	s := &Service{
		home: root,
		deps: Deps{Calculator: calculator.NewEngine(root, cfg.CalculatorFormat)},
	}
	s.index.Store(ix)
	for i := range launcherResults - 1 {
		s.apps = append(s.apps, mygo.InstalledApp{Name: "1+2", Path: filepath.Join(root, strconv.Itoa(i)+".app")})
	}
	fileID := "file:" + path
	s.LauncherQuery("1+2")
	if err := s.LauncherOpen(fileID, "fixture"); err == nil || !strings.Contains(err.Error(), "unknown launcher item") {
		t.Fatalf("trimmed result was actionable: %v", err)
	}
	s.LauncherQuery("1+2.txt")
	if err := s.LauncherOpen(fileID, "fixture"); err == nil || !strings.Contains(err.Error(), "unknown launcher action") {
		t.Fatalf("visible file failed result validation: %v", err)
	}
	s.stopIndexing()
	if err := s.LauncherOpen(fileID, "fixture"); err == nil || !strings.Contains(err.Error(), "unknown launcher item") {
		t.Fatalf("expired file result was actionable: %v", err)
	}
}

func TestLauncherShortcutRegistrationDoesNotHoldStateLock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "launcher.json")
	var l *Service
	var err error
	l, err = New(path, Prefs{Enabled: true, Shortcut: "Alt+Space"}, "", Config{}, Deps{})
	if err != nil {
		t.Fatal(err)
	}
	l.register = func(string) error {
		// Simulates a synchronous main-thread hop that inspects panelWidth() while registering.
		if w := l.panelWidth(); w <= 0 {
			t.Fatalf("unexpected panel width %d", w)
		}
		return nil
	}
	l.unregister = func(string) {
		_ = l.panelWidth()
	}
	l.start()
	if _, err := l.set(Prefs{Enabled: true, Shortcut: "Ctrl+Space"}); err != nil {
		t.Fatalf("set failed: %v", err)
	}
}

func TestLauncherSetWeChatSerializesWithClosingFileSearch(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS WeChat integration")
	}
	cfg, home := launcherPrivacyFixture(t)
	path := filepath.Join(t.TempDir(), "launcher.json")
	l, err := New(path, Prefs{Enabled: true, Files: true, Shortcut: "Alt+Space"}, home, cfg.Launcher, Deps{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.mu.Lock(); defer l.mu.Unlock(); l.stopIndexing() })
	l.register = func(string) error { return nil }
	l.unregister = func(string) {}
	l.start()

	// Prove the fixture has a valid accessible WeChat container: setWeChat(true) succeeds when Files=true.
	// Without writeMu serialization, a concurrent setWeChat(true) during set(Files=false) would succeed here.
	if err := l.setWeChat(true); err != nil {
		t.Fatalf("fixture precondition failed: setWeChat(true) with Files=true failed: %v", err)
	}
	if err := l.setWeChat(false); err != nil {
		t.Fatalf("reset setWeChat(false) failed: %v", err)
	}

	inUnregister := make(chan struct{})
	releaseUnregister := make(chan struct{})
	l.unregister = func(string) {
		close(inUnregister)
		<-releaseUnregister
	}

	// Closing file search changes shortcut too so unregister blocks while writeMu is held,
	// BEFORE l.prefs.Files=false is committed under l.mu.
	setDone := make(chan error, 1)
	go func() {
		_, err := l.set(Prefs{Enabled: true, Files: false, Shortcut: "Ctrl+Space"})
		setDone <- err
	}()
	<-inUnregister

	weChatStarted := make(chan struct{})
	weChatDone := make(chan error, 1)
	go func() {
		close(weChatStarted)
		weChatDone <- l.setWeChat(true)
	}()
	<-weChatStarted
	// Give the goroutine a scheduler turn to attempt entering setWeChat; it MUST block on writeMu
	// and MUST NOT finish before releaseUnregister is closed.
	for range 16 {
		runtime.Gosched()
	}
	select {
	case err := <-weChatDone:
		close(releaseUnregister)
		t.Fatalf("R4-P2-06: setWeChat ran concurrently with in-flight set() while writeMu was held: err=%v", err)
	default:
	}

	close(releaseUnregister)
	if err := <-setDone; err != nil {
		t.Fatalf("set failed: %v", err)
	}
	err = <-weChatDone
	wantErr := localization.T("请先启用启动器和文件搜索。")
	if err == nil || err.Error() != wantErr {
		t.Fatalf("R4-P2-06: expected setWeChat rejection %q after file search disabled, got %v", wantErr, err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.weChat || l.stopFiles != nil {
		t.Fatalf("setWeChat restarted indexing after file search disabled: weChat=%v indexing=%v", l.weChat, l.stopFiles != nil)
	}
}
