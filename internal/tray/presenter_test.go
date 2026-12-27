package tray

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"rockshinops/internal/metrics"
	"rockshinops/internal/trayimage"
)

type fakeMainTray struct {
	dark          bool
	setIconErr    error
	restoreErr    error
	iconCalls     int
	restoreCalls  int
	lastIcon      []byte
	title         string
	titleCalls    int
	tooltip       string
	capacityLabel string
	activityLabel string
	updatedLabel  string
	chargeVisible *bool
}

func (f *fakeMainTray) SetIcon(png []byte, _ bool) error {
	f.iconCalls++
	if f.setIconErr != nil {
		return f.setIconErr
	}
	f.lastIcon = append([]byte(nil), png...)
	return nil
}
func (f *fakeMainTray) RestoreDefaultIcon() error {
	f.restoreCalls++
	if f.restoreErr != nil {
		return f.restoreErr
	}
	f.lastIcon = nil
	return nil
}
func (f *fakeMainTray) SetTitle(title string)     { f.titleCalls++; f.title = title }
func (f *fakeMainTray) SetToolTip(tip string)     { f.tooltip = tip }
func (f *fakeMainTray) SetCapacityLabel(s string) { f.capacityLabel = s }
func (f *fakeMainTray) SetActivityLabel(s string) { f.activityLabel = s }
func (f *fakeMainTray) SetUpdatedLabel(s string)  { f.updatedLabel = s }
func (f *fakeMainTray) SetChargeVisible(v bool)   { f.chargeVisible = &v }
func (f *fakeMainTray) Dark() bool                { return f.dark }

type fakeBatteryTray struct {
	ensureErr    error
	updateErr    error
	ensureCalls  int
	updateCalls  int
	destroyCalls int
	lastTip      string
}

func (f *fakeBatteryTray) Ensure(_ []byte, _ bool, tip string) error {
	f.ensureCalls++
	if f.ensureErr != nil {
		return f.ensureErr
	}
	f.lastTip = tip
	return nil
}
func (f *fakeBatteryTray) Update(_ []byte, _ bool, tip string) error {
	f.updateCalls++
	f.lastTip = tip
	return f.updateErr
}
func (f *fakeBatteryTray) Destroy() { f.destroyCalls++ }

func testHooks(now *time.Time, queue *[]func(), tracking *bool, visible *bool, langLog *[]string) Hooks {
	return Hooks{
		DispatchMain: func(fn func()) {
			if queue != nil {
				*queue = append(*queue, fn)
				return
			}
			fn()
		},
		Now:                func() time.Time { return *now },
		MenuTrackingActive: func() bool { return tracking != nil && *tracking },
		MenuTrackingMain:   func() bool { return tracking != nil && *tracking },
		MainVisible:        func() bool { return visible != nil && *visible },
		ApplyLanguage: func(lang string) {
			if langLog != nil {
				*langLog = append(*langLog, lang)
			}
		},
		Title: func(f Frame) string {
			return fmt.Sprintf("%s:%v", f.Language, f.MenuBarItems)
		},
		ProjectBattery: func(f Frame, dark bool) BatteryPlan {
			idx := slices.Index(f.MenuBarItems, "battery")
			if idx < 0 || !f.Snapshot.Battery.Present {
				return BatteryPlan{WantItem: false, FallbackItems: f.MenuBarItems}
			}
			rest := slices.Delete(slices.Clone(f.MenuBarItems), idx, idx+1)
			return BatteryPlan{
				WantItem:    true,
				RenderImage: func() []byte { return []byte("bat-png") },
				BatteryKey: BatteryKey{
					ToolTip:    fmt.Sprintf("bat:%v:%v", f.ChargeManagement, dark),
					Symbol:     fmt.Sprint(f.Snapshot.Battery.Charging),
					Appearance: trayimage.Battery{Style: f.BatteryIcon.Style, Dark: dark},
				},
				SplitItems:    rest,
				FallbackItems: f.MenuBarItems,
			}
		},
		ProjectMain: func(f Frame, items []string, _ bool, _ string) MainView {
			img := []byte(fmt.Sprintf("main:%v", items))
			if len(items) == 0 {
				img = nil
			}
			return MainView{
				Title:           fmt.Sprintf("T:%v", items),
				Image:           img,
				ToolTip:         fmt.Sprintf("tip:%s:%v", f.Language, items),
				CapacityLabel:   fmt.Sprintf("cap:%d", f.Sequence),
				ActivityLabel:   fmt.Sprintf("act:%d", f.Sequence),
				UpdatedLabel:    fmt.Sprintf("upd:%d", f.Sequence),
				ShowChargeItem:  f.ChargeManagement,
				HasAwakeFeature: true,
			}
		},
	}
}

func TestPresenterOutOfOrderDispatchKeepsNewestFrame(t *testing.T) {
	now := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)
	var queue []func()
	visible := true
	main := &fakeMainTray{}
	p := NewPresenter("zh", main, nil, testHooks(&now, &queue, nil, &visible, nil))

	p.Publish(Frame{Sequence: 1, Language: "zh", MenuBarItems: []string{"disk"}})
	p.Publish(Frame{Sequence: 2, Language: "zh", MenuBarItems: []string{"cpu"}})
	if len(queue) != 2 {
		t.Fatalf("expected 2 queued frames, got %d", len(queue))
	}
	// Deliver newest first, then stale older frame.
	queue[1]()
	queue[0]()

	if main.capacityLabel != "cap:2" || main.tooltip != "tip:zh:[cpu]" {
		t.Fatalf("stale frame overwrote newer presentation: cap=%q tip=%q", main.capacityLabel, main.tooltip)
	}
}

func TestPresenterThrottlesUnchangedHiddenFramesButFlushesOnAnyKeyChange(t *testing.T) {
	now := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)
	visible := false
	main := &fakeMainTray{}
	p := NewPresenter("zh", main, nil, testHooks(&now, nil, nil, &visible, nil))

	base := Frame{Sequence: 1, Language: "zh", MenuBarItems: []string{"disk"}, BatteryIcon: BatteryIconConfig{Style: "macos"}}
	p.Publish(base)
	if main.capacityLabel != "cap:1" {
		t.Fatalf("first frame was not painted")
	}

	// Within 10s with identical DispatchKey -> skipped.
	now = now.Add(2 * time.Second)
	same := base
	same.Sequence = 2
	p.Publish(same)
	if main.capacityLabel != "cap:1" {
		t.Fatalf("expected hidden identical frame to be skipped, got %q", main.capacityLabel)
	}

	// Changing BatteryIcon style within 10s -> must NOT skip (regression class from manual skip fields).
	changed := base
	changed.Sequence = 3
	changed.BatteryIcon.Style = "ios"
	p.Publish(changed)
	if main.capacityLabel != "cap:3" {
		t.Fatalf("expected BatteryIcon change to bypass throttle, got %q", main.capacityLabel)
	}

	// After 10s elapsed -> periodic refresh must paint.
	now = now.Add(11 * time.Second)
	periodic := changed
	periodic.Sequence = 4
	p.Publish(periodic)
	if main.capacityLabel != "cap:4" {
		t.Fatalf("expected periodic frame after 10s to paint, got %q", main.capacityLabel)
	}
}

func TestPresenterRefreshesLowPowerColorWhileMainWindowHidden(t *testing.T) {
	now := time.Now()
	visible, lowPower := false, false
	hooks := testHooks(&now, nil, nil, &visible, nil)
	hooks.LowPowerMode = func() bool { return lowPower }
	hooks.ProjectBattery = func(Frame, bool) BatteryPlan {
		return BatteryPlan{
			WantItem: true, RenderImage: func() []byte { return []byte("battery") },
			BatteryKey: BatteryKey{Appearance: trayimage.Battery{LowPower: lowPower}},
		}
	}
	bat := &fakeBatteryTray{}
	p := NewPresenter("en", &fakeMainTray{}, bat, hooks)
	frame := Frame{Sequence: 1, MenuBarItems: []string{"battery"}, BatteryIcon: BatteryIconConfig{LowPowerColor: true}}
	frame.Snapshot.Battery = metrics.Battery{Present: true, Percent: 75}
	p.Publish(frame)
	lowPower = true
	frame.Sequence++
	p.Publish(frame)
	if bat.updateCalls != 1 {
		t.Fatal("unchanged battery percentage suppressed the Low Power Mode change")
	}
}

func TestPresenterDefersDuringMenuTrackingAndFlushesNewestOnEnd(t *testing.T) {
	now := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)
	tracking := false
	visible := true
	var langs []string
	main := &fakeMainTray{}
	p := NewPresenter("en", main, nil, testHooks(&now, nil, &tracking, &visible, &langs))

	p.Publish(Frame{Sequence: 1, Language: "en", MenuBarItems: []string{"disk"}})
	tracking = true

	// Newer preference frame while tracking, followed by a delayed older producer frame.
	p.Publish(Frame{Sequence: 3, Language: "zh", MenuBarItems: []string{"cpu"}, ChargeManagement: true})
	p.Publish(Frame{Sequence: 2, Language: "en", MenuBarItems: []string{"disk"}})
	if main.capacityLabel != "cap:1" {
		t.Fatalf("tray updated during menu tracking: %q", main.capacityLabel)
	}

	tracking = false
	p.MenuTrackingEnded()

	if main.capacityLabel != "cap:3" || main.tooltip != "tip:zh:[cpu]" {
		t.Fatalf("deferred newest frame not applied after menu tracking: cap=%q tip=%q", main.capacityLabel, main.tooltip)
	}
	if main.chargeVisible == nil || !*main.chargeVisible {
		t.Fatalf("charge menu item visibility not updated")
	}
	if !slices.Equal(langs, []string{"zh"}) {
		t.Fatalf("expected language transition to zh, got %v", langs)
	}
}

func TestPresenterDefersQueuedWorkAndKeepsLatestHiddenSample(t *testing.T) {
	now := time.Now()
	visible, tracking := false, false
	var queue []func()
	var langs []string
	main := &fakeMainTray{}
	hooks := testHooks(&now, &queue, &tracking, &visible, &langs)
	evaluations := 0
	hooks.EvaluateAwake = func(metrics.Battery) { evaluations++ }
	p := NewPresenter("en", main, nil, hooks)

	p.Publish(Frame{Sequence: 1, Language: "zh"})
	tracking = true
	p.Publish(Frame{Sequence: 2, Language: "zh"})
	queue[0]()
	if len(langs) != 0 || evaluations != 0 {
		t.Errorf("queued work ran while menu was open: langs=%v evaluations=%d", langs, evaluations)
	}
	tracking = false
	p.MenuTrackingEnded()
	if main.capacityLabel != "cap:2" || evaluations != 1 || !slices.Equal(langs, []string{"zh"}) {
		t.Fatalf("did not apply newest sample exactly once: cap=%q langs=%v evaluations=%d", main.capacityLabel, langs, evaluations)
	}
}

func TestPresenterUnifiedBatteryTrayLifecycleAndFallback(t *testing.T) {
	now := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)
	visible := true
	main := &fakeMainTray{}
	bat := &fakeBatteryTray{ensureErr: errors.New("status bar full")}
	p := NewPresenter("zh", main, bat, testHooks(&now, nil, nil, &visible, nil))

	// When companion battery item creation fails, primary tray keeps "battery" as fallback.
	p.Publish(Frame{
		Sequence: 1, Language: "zh", MenuBarItems: []string{"disk", "battery"},
		Snapshot: metrics.Snapshot{Battery: metrics.Battery{Present: true}},
	})
	if bat.ensureCalls != 1 || string(main.lastIcon) != "main:[disk battery]" {
		t.Fatalf("expected fallback to primary tray on Ensure failure: ensure=%d icon=%q", bat.ensureCalls, string(main.lastIcon))
	}

	// Next publish succeeds -> companion tray owns battery, primary tray shows only "disk".
	bat.ensureErr = nil
	p.Publish(Frame{
		Sequence: 2, Language: "zh", MenuBarItems: []string{"disk", "battery"},
		Snapshot: metrics.Snapshot{Battery: metrics.Battery{Present: true}},
	})
	if bat.ensureCalls != 2 || string(main.lastIcon) != "main:[disk]" {
		t.Fatalf("expected split trays after Ensure succeeds: ensure=%d icon=%q", bat.ensureCalls, string(main.lastIcon))
	}

	// Same battery key -> Update skipped.
	p.Publish(Frame{
		Sequence: 3, Language: "zh", MenuBarItems: []string{"disk", "battery"},
		Snapshot: metrics.Snapshot{Battery: metrics.Battery{Present: true}},
	})
	if bat.updateCalls != 0 {
		t.Fatalf("expected unchanged battery key to skip Update, got %d", bat.updateCalls)
	}

	// Removing battery from MenuBarItems destroys companion item.
	p.Publish(Frame{
		Sequence: 4, Language: "zh", MenuBarItems: []string{"disk"},
		Snapshot: metrics.Snapshot{Battery: metrics.Battery{Present: true}},
	})
	if bat.destroyCalls != 1 {
		t.Fatalf("expected companion battery tray destroy, got %d", bat.destroyCalls)
	}
}

func TestPresenterIconErrorFallsBackToTitleAndShutdownStopsQueuedWork(t *testing.T) {
	now := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)
	var queue []func()
	visible := true
	main := &fakeMainTray{setIconErr: errors.New("png rejected")}
	p := NewPresenter("zh", main, nil, testHooks(&now, &queue, nil, &visible, nil))

	p.Publish(Frame{Sequence: 1, Language: "zh", MenuBarItems: []string{"disk"}})
	queue[0]()
	if main.title != "T:[disk]" {
		t.Fatalf("expected text fallback title on SetIcon error, got %q", main.title)
	}

	p.Publish(Frame{Sequence: 2, Language: "zh", MenuBarItems: []string{"cpu"}})
	p.Shutdown()
	queue[1]()
	if main.title != "T:[disk]" {
		t.Fatalf("queued UI work ran after Shutdown: title=%q", main.title)
	}
}

func TestPresenterRetriesFailedIconTransitions(t *testing.T) {
	now, visible := time.Now(), true
	t.Run("default icon", func(t *testing.T) {
		main := &fakeMainTray{restoreErr: errors.New("restore failed")}
		p := NewPresenter("zh", main, nil, testHooks(&now, nil, nil, &visible, nil))
		p.Publish(Frame{Sequence: 1, Language: "zh", MenuBarItems: []string{"cpu"}})
		p.Publish(Frame{Sequence: 2, Language: "zh"})
		main.restoreErr = nil
		p.Repaint()
		if main.lastIcon != nil || main.restoreCalls != 2 {
			t.Fatalf("stale icon after recovery: %q, restores %d", main.lastIcon, main.restoreCalls)
		}
	})
	t.Run("battery tooltip", func(t *testing.T) {
		bat := &fakeBatteryTray{updateErr: errors.New("icon rejected")}
		p := NewPresenter("zh", &fakeMainTray{}, bat, testHooks(&now, nil, nil, &visible, nil))
		frame := Frame{Sequence: 1, Language: "zh", MenuBarItems: []string{"battery"},
			Snapshot: metrics.Snapshot{Battery: metrics.Battery{Present: true}}}
		p.Publish(frame)
		initialTip := bat.lastTip
		frame.Sequence, frame.ChargeManagement = 2, true
		p.Publish(frame)
		bat.updateErr = nil
		frame.Sequence, frame.ChargeManagement = 3, false
		p.Publish(frame)
		if bat.lastTip != initialTip {
			t.Fatalf("tooltip stuck at failed update: %q, want %q", bat.lastTip, initialTip)
		}
	})
}

func TestPresenterBatteryRenderImageIsLazy(t *testing.T) {
	now := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)
	visible := true
	main := &fakeMainTray{}
	bat := &fakeBatteryTray{}
	renders := 0

	hooks := testHooks(&now, nil, nil, &visible, nil)
	hooks.ProjectBattery = func(f Frame, dark bool) BatteryPlan {
		want := false
		for _, it := range f.MenuBarItems {
			if it == "battery" {
				want = true
			}
		}
		return BatteryPlan{
			WantItem: want && f.Snapshot.Battery.Present,
			RenderImage: func() []byte {
				renders++
				return []byte{byte(renders), byte(f.Snapshot.Battery.Percent)}
			},
			BatteryKey:    BatteryKey{ToolTip: fmt.Sprintf("bat:%s:%.0f", f.Language, f.Snapshot.Battery.Percent)},
			SplitItems:    []string{"disk"},
			FallbackItems: f.MenuBarItems,
		}
	}

	p := NewPresenter("zh", main, bat, hooks)

	// Not wanting companion item never invokes RenderImage.
	p.Publish(Frame{Sequence: 1, Language: "zh", MenuBarItems: []string{"disk"}, Snapshot: metrics.Snapshot{Battery: metrics.Battery{Present: true, Percent: 80}}})
	if renders != 0 {
		t.Fatalf("expected 0 renders when companion item not wanted, got %d", renders)
	}

	// Initial creation renders once.
	p.Publish(Frame{Sequence: 2, Language: "zh", MenuBarItems: []string{"disk", "battery"}, Snapshot: metrics.Snapshot{Battery: metrics.Battery{Present: true, Percent: 80}}})
	if renders != 1 || bat.ensureCalls != 1 {
		t.Fatalf("expected 1 render and 1 ensure, got renders=%d ensure=%d", renders, bat.ensureCalls)
	}

	// Repaint with unchanged battery key skips RenderImage.
	p.Repaint()
	if renders != 1 || bat.updateCalls != 0 {
		t.Fatalf("expected unchanged Repaint to skip RenderImage, got renders=%d updates=%d", renders, bat.updateCalls)
	}

	// Changed key invokes RenderImage and updates companion tray.
	p.Publish(Frame{Sequence: 3, Language: "zh", MenuBarItems: []string{"disk", "battery"}, Snapshot: metrics.Snapshot{Battery: metrics.Battery{Present: true, Percent: 79}}})
	if renders != 2 || bat.updateCalls != 1 {
		t.Fatalf("expected changed key to render and update once, got renders=%d updates=%d", renders, bat.updateCalls)
	}
}
