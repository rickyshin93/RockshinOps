package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"rockshinops/internal/devices"
	"rockshinops/internal/fileindex"
	"rockshinops/internal/localization"
)

// LauncherShown tells the page the panel was summoned and whether to show clipboard history.
var LauncherShown = mygo.NewEvent[bool]("launcherShown")
var LauncherHidden = mygo.NewEvent[bool]("launcherHidden")
var LauncherFilesChanged = mygo.NewEvent[bool]("launcherFilesChanged")
var LauncherAppsChanged = mygo.NewEvent[bool]("launcherAppsChanged")
var LauncherAppearanceChanged = mygo.NewEvent[LauncherAppearance]("launcherAppearanceChanged")

const (
	launcherMarginX   = 36
	launcherMaxHeight = 720
	launcherResults   = 9
	appBoost          = 100 // apps outrank files that match as well
)

type LauncherAppearance struct {
	Theme      string `json:"theme"`
	Width      string `json:"width"`
	FontSize   string `json:"fontSize"`
	Radius     string `json:"radius"`
	Separation string `json:"separation"`
}

func defaultLauncherAppearance() LauncherAppearance {
	return LauncherAppearance{Theme: "frost", Width: "medium", FontSize: "medium", Radius: "medium", Separation: "clear"}
}

func (a LauncherAppearance) withDefaults(fallback LauncherAppearance) LauncherAppearance {
	base := defaultLauncherAppearance()
	if fallback.Theme != "" {
		base.Theme = fallback.Theme
	}
	if fallback.Width != "" {
		base.Width = fallback.Width
	}
	if fallback.FontSize != "" {
		base.FontSize = fallback.FontSize
	}
	if fallback.Radius != "" {
		base.Radius = fallback.Radius
	}
	if fallback.Separation != "" {
		base.Separation = fallback.Separation
	}
	if a.Theme == "" {
		a.Theme = base.Theme
	}
	if a.Width == "" {
		a.Width = base.Width
	}
	if a.FontSize == "" {
		a.FontSize = base.FontSize
	}
	if a.Radius == "" {
		a.Radius = base.Radius
	}
	if a.Separation == "" {
		a.Separation = base.Separation
	}
	return a
}

func (a LauncherAppearance) validate() error {
	switch a.Theme {
	case "frost", "slate", "paper", "obsidian", "midnight":
	default:
		return fmt.Errorf("unknown launcher theme %q", a.Theme)
	}
	switch a.Width {
	case "compact", "medium", "wide":
	default:
		return fmt.Errorf("unknown launcher width %q", a.Width)
	}
	switch a.FontSize {
	case "small", "medium", "large":
	default:
		return fmt.Errorf("unknown launcher fontSize %q", a.FontSize)
	}
	switch a.Radius {
	case "compact", "medium", "round":
	default:
		return fmt.Errorf("unknown launcher radius %q", a.Radius)
	}
	switch a.Separation {
	case "soft", "clear", "strong":
	default:
		return fmt.Errorf("unknown launcher separation %q", a.Separation)
	}
	return nil
}

func (a LauncherAppearance) panelWidth() int {
	card := 680
	switch a.Width {
	case "compact":
		card = 600
	case "wide":
		card = 760
	}
	return card + launcherMarginX*2
}

type LauncherSettings struct {
	Enabled           bool               `json:"enabled"`
	Files             bool               `json:"files"`
	WeChat            bool               `json:"weChat"`
	Shortcut          string             `json:"shortcut"`
	Appearance        LauncherAppearance `json:"appearance"`
	SpotlightConflict bool               `json:"spotlightConflict"`
	FileCount         int                `json:"fileCount"`
	Indexing          bool               `json:"indexing"`
	Error             string             `json:"error"`
}

type LauncherPanelState struct {
	Appearance LauncherAppearance `json:"appearance"`
	Visible    bool               `json:"visible"`
	Clipboard  bool               `json:"clipboard"`
}

type LauncherResult struct {
	ID                 string `json:"id"`
	Kind               string `json:"kind"`
	Title              string `json:"title"`
	Subtitle           string `json:"subtitle"`
	Path               string `json:"path"`
	Action             string `json:"action,omitempty"`
	Confirmation       string `json:"confirmation,omitempty"`
	Approximate        bool   `json:"approximate,omitempty"`
	Grouping           string `json:"grouping,omitempty"`
	ClipboardImageText bool   `json:"clipboardImageText,omitempty"`
	ClipboardImage     bool   `json:"clipboardImage,omitempty"`
	ClipboardPinned    bool   `json:"clipboardPinned,omitempty"`
}

type LauncherSearch struct {
	Items                []LauncherResult `json:"items"`
	Message              string           `json:"message,omitempty"`
	CalculatorError      string           `json:"calculatorError,omitempty"`
	PasteTarget          *PasteTarget     `json:"pasteTarget,omitempty"`
	ClipboardStatus      string           `json:"clipboardStatus,omitempty"`
	ClipboardWarning     string           `json:"clipboardWarning,omitempty"`
	ClipboardCount       int              `json:"clipboardCount,omitempty"`
	ClipboardPinnedCount int              `json:"clipboardPinnedCount,omitempty"`
	ClipboardSnippets    []LauncherResult `json:"clipboardSnippets,omitempty"`
	ClipboardBytes       int64            `json:"clipboardBytes,omitempty"`
	ClipboardLimit       int64            `json:"clipboardLimit,omitempty"`
}

type launcherPrefs struct {
	Enabled    bool               `json:"enabled"`
	Files      bool               `json:"files"`
	Shortcut   string             `json:"shortcut"`
	Appearance LauncherAppearance `json:"appearance,omitempty"`
}

type launcher struct {
	mu         sync.Mutex
	path       string
	prefs      launcherPrefs
	active     string // the registered accelerator, "" when none
	lastError  string
	register   func(string) error
	unregister func(string)
	present    func(*mygo.Window, bool)

	panelOnce     sync.Once
	panel         atomic.Pointer[mygo.Window]
	panelVersion  atomic.Uint64
	showClipboard atomic.Bool
	panelVisible  atomic.Bool
	fileQuery     atomic.Bool
	usage         *launcherUsage
	appsMu        sync.Mutex
	apps          []mygo.InstalledApp

	home        string // "" leaves file search off, as in tests
	fileConfig  LauncherConfig
	resumeFiles atomic.Pointer[chan struct{}]
	index       atomic.Pointer[fileindex.Index]
	indexing    atomic.Bool
	stopFiles   context.CancelFunc
	filesDone   chan struct{}
	weChat      bool // session only: container access must never resume at startup
	shownMu          sync.Mutex
	actions          map[string]launcherAction
	bluetooth        atomic.Pointer[devices.BluetoothState]
	prewarmBluetooth func()
	shown            map[string]bool // files the last query returned, which open may act on
	fileScope   atomic.Uint64
}

func readLauncherPrefs(path string, defaults launcherPrefs) (launcherPrefs, error) {
	defaults.Appearance = defaults.Appearance.withDefaults(LauncherAppearance{})
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return defaults, nil
	}
	if err != nil {
		return launcherPrefs{}, fmt.Errorf("read launcher settings: %w", err)
	}
	p := defaults
	if err := json.Unmarshal(data, &p); err != nil || p.Shortcut == "" {
		return launcherPrefs{}, fmt.Errorf("invalid launcher settings: %s", path)
	}
	p.Appearance = p.Appearance.withDefaults(defaults.Appearance)
	if err := p.Appearance.validate(); err != nil {
		return launcherPrefs{}, fmt.Errorf("invalid launcher settings: %s: %w", path, err)
	}
	return p, nil
}

func writeLauncherPrefs(path string, p launcherPrefs) error {
	if p.Shortcut == "" {
		return errors.New("launcher shortcut is required")
	}
	p.Appearance = p.Appearance.withDefaults(LauncherAppearance{})
	if err := p.Appearance.validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("create launcher settings directory: %w", err)
	}
	if err := os.WriteFile(path+".tmp", append(data, '\n'), 0600); err != nil {
		return fmt.Errorf("write launcher settings: %w", err)
	}
	return os.Rename(path+".tmp", path)
}

// MyGo treats modifier order and case as insignificant. Keep the final key
// in place so a malformed accelerator still goes through MyGo validation.
func shortcutIdentity(shortcut string) string {
	parts := strings.Split(strings.ToLower(shortcut), "+")
	slices.Sort(parts[:len(parts)-1])
	return strings.Join(parts, "+")
}

// apply registers the shortcut p asks for before releasing the old one, so
// a taken shortcut leaves the working one in place, then starts or stops
// file indexing. Call with l.mu held.
func (l *launcher) apply(p launcherPrefs) error {
	want := ""
	if p.Enabled {
		want = p.Shortcut
	}
	if shortcutIdentity(want) != shortcutIdentity(l.active) {
		if want != "" {
			if err := l.register(want); err != nil {
				return fmt.Errorf("%s%s (%v)", localization.T("无法注册快捷键："), want, err)
			}
		}
		if l.active != "" {
			l.unregister(l.active)
		}
		l.active = want
	}
	switch files := p.Enabled && p.Files && l.home != ""; {
	case files && l.stopFiles == nil:
		l.startIndexing()
	case !files && l.stopFiles != nil:
		l.stopIndexing()
	}
	if !p.Enabled || !p.Files {
		l.weChat = false
	}
	return nil
}

func (l *launcher) set(p launcherPrefs) (launcherPrefs, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if p.Shortcut == "" {
		return l.prefs, errors.New("launcher shortcut is required")
	}
	p.Appearance = p.Appearance.withDefaults(l.prefs.Appearance)
	if err := p.Appearance.validate(); err != nil {
		return l.prefs, err
	}
	old := l.prefs
	oldWeChat := l.weChat
	if err := l.apply(p); err != nil {
		return old, err
	}
	if err := writeLauncherPrefs(l.path, p); err != nil {
		l.weChat = oldWeChat
		if rollback := l.apply(old); rollback != nil {
			log.Printf("restore launcher shortcut: %v", rollback)
		}
		return old, err
	}
	l.prefs, l.lastError = p, ""
	return p, nil
}

func (l *launcher) setAppearance(a LauncherAppearance) (LauncherAppearance, error) {
	l.mu.Lock()
	next := l.prefs
	next.Appearance = a.withDefaults(l.prefs.Appearance)
	if err := next.Appearance.validate(); err != nil {
		l.mu.Unlock()
		return l.prefs.Appearance, err
	}
	if err := writeLauncherPrefs(l.path, next); err != nil {
		l.mu.Unlock()
		return l.prefs.Appearance, err
	}
	oldWidth := l.prefs.Appearance.panelWidth()
	l.prefs = next
	newWidth := next.Appearance.panelWidth()
	panel := l.panel.Load()
	l.mu.Unlock()
	if panel != nil && newWidth != oldWidth {
		mygo.RunOnMain(func() {
			_, h := panel.Size()
			panel.SetSize(newWidth, h)
		})
	}
	if panel != nil {
		if err := LauncherAppearanceChanged.Emit(panel, next.Appearance); err != nil {
			log.Printf("launcher appearance changed: %v", err)
		}
	}
	return next.Appearance, nil
}

func (l *launcher) panelWidth() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.prefs.Appearance.withDefaults(LauncherAppearance{}).panelWidth()
}

func (l *launcher) settings() LauncherSettings {
	l.mu.Lock()
	s := LauncherSettings{
		Enabled: l.prefs.Enabled, Files: l.prefs.Files, WeChat: l.weChat, Shortcut: l.prefs.Shortcut,
		Appearance: l.prefs.Appearance.withDefaults(LauncherAppearance{}),
		Indexing: l.indexing.Load(), Error: l.lastError,
	}
	l.mu.Unlock()
	s.SpotlightConflict = spotlightHoldsShortcut(s.Shortcut)
	if ix := l.index.Load(); ix != nil {
		s.FileCount = ix.Len()
	}
	return s
}

// start applies the saved settings once the app is ready; a shortcut taken
// by another app is reported in Settings rather than stopping the app.
func (l *launcher) start() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.apply(l.prefs); err != nil {
		l.lastError = err.Error()
	}
}

func newLauncher(path string, defaults launcherPrefs, home string, cfg LauncherConfig) (*launcher, error) {
	p, err := readLauncherPrefs(path, defaults)
	if err != nil {
		return nil, err
	}
	l := &launcher{present: presentWindow, path: path, prefs: p, unregister: mygo.GlobalShortcut.Unregister, home: home, fileConfig: cfg}
	l.register = func(acc string) error {
		if err := mygo.GlobalShortcut.Register(acc, l.toggle); err != nil {
			return err
		}
		go l.loadApps()
		return nil
	}
	return l, nil
}

// prewarmPanel is called on the main thread after startup or enabling the shortcut.
func (l *launcher) prewarmPanel() {
	l.mu.Lock()
	enabled := l.active != ""
	l.mu.Unlock()
	if enabled {
		l.ensurePanel()
	}
}

// ensurePanel retains the hidden WebView for subsequent invocations.
func (l *launcher) ensurePanel() {
	l.panelOnce.Do(func() {
		panel := mygo.NewWindow(mygo.WindowOptions{
			URL: "/launcher.html", Width: l.panelWidth(), Height: 134,
			Panel: true, Hidden: true, Frameless: true, Transparent: true, DisableResize: true,
		})
		setLauncherPanelLevel(panel)
		panel.SetHasShadow(false) // the page draws the card's shadow; the window grows with results
		quitting := false         // both callbacks run on MyGo's main thread
		mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { quitting = true })
		mygo.App.OnQuitCanceled(func() { quitting = false })
		panel.OnClose(func(e *mygo.CloseEvent) {
			if !quitting {
				e.PreventDefault()
				panel.Hide()
			}
		})
		panel.OnBlur(panel.Hide)
		panel.OnShow(func() { l.panelVisible.Store(true) })
		panel.OnHide(func() {
			l.panelVisible.Store(false)
			if err := LauncherHidden.Emit(panel, true); err != nil {
				log.Printf("launcher hidden: %v", err)
			}
		})
		l.panel.Store(panel)
	})
}

// toggle runs on the main thread from the global shortcut.
func (l *launcher) toggle() {
	if panel := l.panel.Load(); panel != nil && panel.IsVisible() {
		panel.Hide()
		return
	}
	l.show(false)
}

func (l *launcher) show(clipboard bool) {
	l.panelVersion.Add(1)
	l.bluetooth.Store(nil)
	l.showClipboard.Store(clipboard)
	l.ensurePanel()
	panel := l.panel.Load()
	area := mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint()).WorkArea
	current := panel.Bounds()
	next := current
	next.Width = l.panelWidth()
	next.X = area.X + (area.Width-next.Width)/2
	next.Y = area.Y + area.Height/5
	if next != current {
		panel.SetBounds(next)
	}
	// MyGo Show already makes a macOS panel key without activating the app.
	l.present(panel, runtime.GOOS != "darwin")
	if err := LauncherShown.Emit(panel, clipboard); err != nil {
		log.Printf("launcher shown: %v", err)
	}
	go l.loadApps()
	if l.prewarmBluetooth != nil {
		go l.prewarmBluetooth()
	}
}

func (l *launcher) loadApps() {
	apps, err := mygo.Shell.InstalledApps()
	if err != nil {
		log.Printf("launcher apps: %v", err)
		return
	}
	l.appsMu.Lock()
	changed := !slices.Equal(l.apps, apps)
	l.apps = apps
	l.appsMu.Unlock()
	if panel := l.panel.Load(); changed && panel != nil {
		if err := LauncherAppsChanged.Emit(panel, true); err != nil {
			log.Printf("launcher apps changed: %v", err)
		}
	}
}

type scoredResult struct {
	LauncherResult
	priority int
	score    int
}

// query ranks names by match quality, application location and recent opens.
func (l *launcher) query(q string) ([]LauncherResult, uint64) {
	l.appsMu.Lock()
	apps := l.apps
	l.appsMu.Unlock()
	userApplications := ""
	if l.home != "" {
		userApplications = filepath.Join(l.home, "Applications") + string(filepath.Separator)
	}
	var found []scoredResult
	weights := l.usage.weights(time.Now())
	for _, a := range rankApps(apps, q) {
		path := a.app.Path
		priority := 0
		if runtime.GOOS == "darwin" && (strings.HasPrefix(path, "/Applications/") || userApplications != "" && strings.HasPrefix(path, userApplications)) {
			priority = 1
		}
		found = append(found, scoredResult{
			LauncherResult: LauncherResult{ID: "app:" + path, Kind: "app", Title: a.app.Name, Subtitle: path, Path: path},
			priority:       priority,
			score:          a.score + appBoost,
		})
	}
	scope := l.fileScope.Load()
	ix := l.index.Load()
	if ix != nil {
		matches := l.fileMatches(ix, q, weights)
		for _, m := range matches {
			kind := "file"
			if m.Dir {
				kind = "folder"
			}
			found = append(found, scoredResult{
				LauncherResult: LauncherResult{ID: "file:" + m.Path, Kind: kind, Title: m.Name, Subtitle: l.shortPath(filepath.Dir(m.Path)), Path: m.Path},
				score:          m.Score,
			})
		}
	}
	for i := range found {
		f := &found[i]
		if weight := weights[f.ID]; weight > 0 {
			f.score += weight
			// A strong, frequently used name match can outrank Applications.
			if f.score >= 1000 {
				f.priority = 1
			}
		}
	}
	slices.SortStableFunc(found, func(a, b scoredResult) int {
		return cmp.Or(cmp.Compare(b.priority, a.priority), cmp.Compare(b.score, a.score))
	})
	results := make([]LauncherResult, 0, min(len(found), launcherResults))
	for _, f := range found[:min(len(found), launcherResults)] {
		results = append(results, f.LauncherResult)
	}
	return results, scope
}

func launcherFileResult(item LauncherResult) bool {
	return item.Kind == "file" || item.Kind == "folder"
}

// shortPath writes the home folder as ~.
func (l *launcher) shortPath(p string) string {
	if l.home != "" {
		if rest, ok := strings.CutPrefix(p, l.home); ok && (rest == "" || rest[0] == filepath.Separator) {
			return "~" + rest
		}
	}
	return p
}

// open acts on an app or file result: open it, reveal it, or copy its path.
func (l *launcher) open(id, action string) error {
	version := l.panelVersion.Load()
	var app *mygo.InstalledApp
	path, isApp := strings.CutPrefix(id, "app:")
	if isApp {
		l.appsMu.Lock()
		if i := slices.IndexFunc(l.apps, func(a mygo.InstalledApp) bool { return a.Path == path }); i >= 0 {
			app = &l.apps[i]
		}
		l.appsMu.Unlock()
	} else if p, ok := strings.CutPrefix(id, "file:"); ok {
		l.shownMu.Lock()
		if l.shown[p] {
			path = p
		} else {
			path = ""
		}
		l.shownMu.Unlock()
	} else {
		path = ""
	}
	if path == "" || isApp && app == nil {
		return fmt.Errorf("unknown launcher item: %s", id)
	}
	switch action {
	case "reveal":
		l.hideIfCurrent(version)
		mygo.Shell.ShowItemInFolder(path)
	case "copy":
		if err := mygo.Clipboard.Write(transfer.TextData(path)); err != nil {
			return err
		}
		l.hideIfCurrent(version)
	case "open":
		if err := l.launchItem(path, app, version); err != nil {
			return err
		}
		if l.usage != nil && (isApp || !l.privateFile(path)) {
			if saveErr := l.usage.record(id, time.Now()); saveErr != nil {
				log.Printf("launcher usage: %v", saveErr)
			}
		}
	default:
		return fmt.Errorf("unknown launcher action: %s", action)
	}
	return nil
}

type scoredApp struct {
	app   mygo.InstalledApp
	score int
}

// rankApps orders the apps matching q by how well their shown name, or the
// name of their bundle file (English for a localized system app), matches.
func rankApps(apps []mygo.InstalledApp, q string) []scoredApp {
	lq := []byte(strings.ToLower(strings.TrimSpace(q)))
	if len(lq) == 0 {
		return nil
	}
	var found []scoredApp
	for _, a := range apps {
		file := strings.TrimSuffix(filepath.Base(a.Path), filepath.Ext(a.Path))
		s := max(fileindex.ScoreText(lq, a.Name), fileindex.ScoreText(lq, file))
		if s > 0 {
			found = append(found, scoredApp{a, s})
		}
	}
	slices.SortStableFunc(found, func(a, b scoredApp) int {
		return cmp.Or(cmp.Compare(b.score, a.score), strings.Compare(strings.ToLower(a.app.Name), strings.ToLower(b.app.Name)))
	})
	return found
}

func (s *System) LauncherSettings() LauncherSettings { return s.launcher.settings() }

func (s *System) LauncherPanelState() LauncherPanelState {
	l := s.launcher
	l.mu.Lock()
	appearance := l.prefs.Appearance.withDefaults(LauncherAppearance{})
	l.mu.Unlock()
	panel := l.panel.Load()
	return LauncherPanelState{Appearance: appearance, Visible: panel != nil && panel.IsVisible(), Clipboard: l.showClipboard.Load()}
}

func (s *System) SetLauncherWeChat(enabled bool) (LauncherSettings, error) {
	if err := s.launcher.setWeChat(enabled); err != nil {
		return s.launcher.settings(), err
	}
	return s.launcher.settings(), nil
}

func (s *System) SetLauncher(enabled, files bool, shortcut string) (LauncherSettings, error) {
	if _, err := s.launcher.set(launcherPrefs{Enabled: enabled, Files: files, Shortcut: shortcut}); err != nil {
		return s.launcher.settings(), err
	}
	if enabled {
		mygo.RunOnMain(s.launcher.prewarmPanel)
	}
	return s.launcher.settings(), nil
}

func (s *System) SetLauncherAppearance(appearance LauncherAppearance) (LauncherSettings, error) {
	if _, err := s.launcher.setAppearance(appearance); err != nil {
		return s.launcher.settings(), err
	}
	return s.launcher.settings(), nil
}

func (s *System) LauncherQuery(query string) (search LauncherSearch) {
	scope := s.launcher.fileScope.Load()
	actions, exclusive, message := s.quickActions(query)
	s.launcher.fileQuery.Store(!exclusive && strings.TrimSpace(query) != "")
	search.Message = message
	search.Items = make([]LauncherResult, 0, launcherResults)
	for _, item := range actions[:min(len(actions), launcherResults)] {
		search.Items = append(search.Items, item.result)
	}
	if !exclusive {
		var items []LauncherResult
		items, scope = s.launcher.query(query)
		// A short or partial device name shouldn't displace a matching app or file.
		if len(actions) > 0 && actions[0].result.Kind == "bluetooth" && deviceNameRank(query, actions[0].result.Title) == 0 {
			search.Items = append(items, search.Items...)
			actions = actions[:min(len(actions), launcherResults-len(items))]
			search.Items = search.Items[:len(items)+len(actions)]
		} else {
			search.Items = append(search.Items, items[:min(len(items), launcherResults-len(search.Items))]...)
		}
	}
	defer func() {
		s.launcher.shownMu.Lock()
		defer s.launcher.shownMu.Unlock()
		s.launcher.actions = make(map[string]launcherAction, len(actions))
		for _, item := range actions[:min(len(actions), launcherResults)] {
			s.launcher.actions[item.result.ID] = item
		}
		if scope != s.launcher.fileScope.Load() {
			search.Items = slices.DeleteFunc(search.Items, launcherFileResult)
			return
		}
		shown := make(map[string]bool)
		for _, item := range search.Items {
			if launcherFileResult(item) {
				shown[item.Path] = true
			}
		}
		s.launcher.shown = shown
	}()
	if exclusive || len(actions) > 0 {
		return search
	}
	expression := strings.TrimSpace(query)
	exact, err := parseCalculation(expression, true, nil)
	if err != nil {
		return search
	}
	s.calculatorMu.Lock()
	format, err := s.readCalculatorFormat()
	s.calculatorMu.Unlock()
	if err != nil {
		search.CalculatorError = err.Error()
		return search
	}
	value := displayCalculationAt(exact, format.DecimalPlaces)
	result := LauncherResult{ID: "calc:" + expression, Kind: "calculation", Title: value.Value, Subtitle: expression, Approximate: value.Approximate, Grouping: format.Grouping}
	search.Items = append([]LauncherResult{result}, search.Items[:min(len(search.Items), launcherResults-1)]...)
	return search
}

// LauncherOpen opens, reveals or copies a result, or opens the calculator.
func (s *System) LauncherOpen(id, action string) error {
	version := s.launcher.panelVersion.Load()
	if strings.HasPrefix(id, "quick:") {
		return s.launcher.runQuickAction(id, action)
	}
	if strings.HasPrefix(id, "clipboard:") {
		if action != "copy" {
			return fmt.Errorf("unknown clipboard action: %s", action)
		}
		if err := s.CopyClipboardHistory(id); err != nil {
			return err
		}
		s.launcher.hideIfCurrent(version)
		return nil
	}
	expression, calculation := strings.CutPrefix(id, "calc:")
	if !calculation {
		return s.launcher.open(id, action)
	}
	switch action {
	case "copy":
		entry, err := s.CalculatorCommit(expression)
		if err != nil {
			return err
		}
		notifyCalculatorHistory()
		if err := copyCalculation(entry.Result.Value); err != nil {
			return err
		}
		s.launcher.hideIfCurrent(version)
		return nil
	case "calculator":
		if _, err := evaluateCalculation(expression, true); err != nil {
			return err
		}
		var err error
		mygo.RunOnMain(func() {
			s.LauncherHide()
			s.openMainWindow()
			err = s.sendCalculatorOpened(expression)
		})
		return err
	default:
		return fmt.Errorf("unknown calculation action: %s", action)
	}
}

// LauncherResize fits the panel to the page's card, growing downwards.
func (s *System) LauncherResize(height int) {
	if p := s.launcher.panel.Load(); p != nil {
		p.SetSize(s.launcher.panelWidth(), min(max(height, 60), launcherMaxHeight))
	}
}

func (s *System) LauncherHide() {
	s.launcher.hide()
}

func (l *launcher) hide() {
	if p := l.panel.Load(); p != nil {
		p.Hide()
	}
}

func (l *launcher) hideIfCurrent(version uint64) {
	if panel := l.panel.Load(); panel != nil {
		mygo.RunOnMain(func() {
			if l.panelVersion.Load() == version {
				panel.Hide()
			}
		})
	}
}
