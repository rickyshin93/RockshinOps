package menubar

import (
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestInputSourcePreviewFollowsSelectionAndTheme(t *testing.T) {
	agent := &fakeAgent{
		snap: AgentSnapshot{InputSourceID: "pinyin", InputSourceName: "微信输入法"},
		fallbackFn: func(req FallbackIconRequest) string {
			if req.Dark {
				return "white-" + req.Name
			}
			return "black-" + req.Name
		},
	}
	drv := &fakeDriver{agent: agent, caps: Capabilities{Supported: true, AgentLayout: true, ControlActive: true, Accessibility: true}}
	store := &fakeLayoutStore{data: LayoutData{Sections: map[string]string{"sys:4": "hidden"}}}
	eng := NewEngine(testDefaultSettings(), filepath.Join(t.TempDir(), "mb.json"), drv, store, newFakeHotkeys())
	check := func(name, image string) {
		t.Helper()
		items := eng.scanItems()
		if len(items) != 1 || items[0].ID != HashID("sys:4") || items[0].Section != "hidden" || items[0].Name != name || items[0].Image != image {
			t.Fatalf("expected %s and %s on hidden input source, got %+v", name, image, items)
		}
	}
	check("微信输入法", "black-微信输入法")
	agent.snap.InputSourceID, agent.snap.InputSourceName = "us", "ABC"
	drv.panelVisible = true
	eng.HandleUIEvent(UIEvent{Kind: "input-source-changed"})
	if len(drv.reconcileCalls) != 1 || len(drv.reconcileCalls[0].items) != 1 || drv.reconcileCalls[0].items[0].Image != "black-ABC" {
		t.Fatal("open panel did not refresh after input source changed")
	}
	check("ABC", "black-ABC")
	ident := ItemIdentity{ID: HashID("sys:4")}
	eng.images[ident], eng.liveCaptured[ident] = "old-black-capture", true
	agent.snap.BarDark = true
	check("ABC", "white-ABC")
}

func TestInputSourceRejectsLateCapture(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	agent := &fakeAgent{
		snap: AgentSnapshot{
			InputSourceID: "us", InputSourceName: "ABC",
			Slots: []RawAgentSlot{{PID: 17, Bundle: "com.apple.TextInputMenuAgent", Rect: Rect{X: 200, Width: 22, Height: 22}}},
		},
		barWindows: []AgentBarWindow{{WID: 10}},
		fallbackFn: func(req FallbackIconRequest) string { return req.Name },
		captureFn: func(AgentCaptureSpec) (string, error) {
			close(started)
			<-release
			return "old ABC capture", nil
		},
	}
	drv := &fakeDriver{agent: agent, caps: Capabilities{Supported: true, AgentLayout: true, ScreenRecording: true, Accessibility: true}}
	eng := NewEngine(testDefaultSettings(), filepath.Join(t.TempDir(), "mb.json"), drv, &fakeLayoutStore{}, newFakeHotkeys())
	eng.startCapture(eng.scanItems(), false)
	select {
	case <-started:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("capture did not start")
	}
	agent.snap.InputSourceID, agent.snap.InputSourceName = "pinyin", "微信输入法"
	eng.scanItems()
	close(release)
	eng.captureWG.Wait()
	if items := eng.scanItems(); len(items) != 1 || items[0].Image != "微信输入法" {
		t.Fatalf("old capture survived switch: %+v", items)
	}
}

func TestConcealedSiblingInventory(t *testing.T) {
	const group = "app:example"
	first, second := group+"::first", group+"::second"
	snap := AgentSnapshot{
		RunningApps: []RunningApp{{PID: 10, BundleID: "example"}, {PID: 11, BundleID: "example"}},
		Slots: []RawAgentSlot{
			{PID: 10, Bundle: "example", Identifier: "first", Rect: Rect{X: 300, Width: 20, Height: 20}},
			{PID: 11, Bundle: "example", Identifier: "second", Rect: Rect{X: 330, Width: 20, Height: 20}},
		},
	}
	cache := map[string]*AgentEntry{}
	layout := LayoutData{Sections: map[string]string{}}
	scan := func() []Item {
		items, _, dropped := ReconcileAgentCache(cache, snap, layout, false, map[ItemIdentity]string{}, "", nil)
		layout.Order = slices.DeleteFunc(layout.Order, func(key string) bool { return slices.Contains(dropped, key) })
		return items
	}
	items := scan()
	lookup := func(it Item) *AgentEntry {
		for _, entry := range cache {
			if entry.ID == it.ID {
				return entry
			}
		}
		return nil
	}
	want := []string{first, second}
	if order := BuildConcealedOrder(items, lookup, cache[second], "", layout); !slices.Equal(order, want) {
		t.Errorf("hiding one button must save the whole group, got %v", order)
	}
	layout.Sections[group], layout.Order = "hidden", want
	layout.Sections["app:quit"] = "hidden"
	layout.Order = []string{"app:quit::one", "app:quit::two", first, second}
	if got := BuildConcealedOrder(scan(), lookup, cache[second], first, layout); !slices.Equal(got, []string{"app:quit::one", "app:quit::two", second, first}) {
		t.Errorf("moving a sibling must preserve other apps' saved keys: %v", got)
	}
	snap.Slots = snap.Slots[:1]
	if len(scan()) != 2 || cache[second] == nil || cache[second].PID != 11 || cache[second].Live {
		t.Errorf("partial scan lost sibling or changed its running process: %+v", cache[second])
	}
	saved := slices.Clone(layout.Order)
	scan()
	if got := scan(); len(got) != 1 || cache[second] != nil || slices.Contains(layout.Order, second) {
		t.Errorf("a sibling missing from repeated live scans must be removed: items=%+v order=%v", got, layout.Order)
	}
	if got := scan(); len(got) != 1 {
		t.Errorf("a removed sibling was reconstructed from the saved order: %+v", got)
	}
	layout.Order = saved
	snap.Slots = nil
	clear(cache)
	if got := scan(); len(got) != 2 || got[0].ID != HashID(first) || got[1].ID != HashID(second) {
		t.Errorf("restart should restore both ordered buttons: %+v", got)
	}
	original := cache[second].clone()
	scan()
	snap.Slots = []RawAgentSlot{{PID: 10, Bundle: "example", Identifier: "first", Rect: Rect{X: 300, Width: 20, Height: 20}}}
	scan()
	if LiveAgentEntry(cache, original) != nil {
		t.Fatal("placeholder resolved to the wrong sibling")
	}
	snap.Slots = append(snap.Slots, RawAgentSlot{PID: 10, Bundle: "example", Identifier: "second", Rect: Rect{X: 330, Width: 20, Height: 20}})
	scan()
	if LiveAgentEntry(cache, original) != cache[second] {
		t.Fatal("named placeholder should resolve after the second button returns")
	}
	snap.Slots = nil
	snap.RunningApps = nil
	if got := scan(); len(got) != 0 {
		t.Errorf("quit app left phantom buttons: %+v", got)
	}
}
