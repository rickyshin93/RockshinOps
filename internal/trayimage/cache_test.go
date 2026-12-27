package trayimage

import (
	"errors"
	"sync"
	"testing"
)

func TestSharedTrayRenderingAndInvalidation(t *testing.T) {
	var cache imageCache
	var calls int
	draw := func([]Item) ([]byte, error) { calls++; return []byte("png"), nil }
	items := []Item{{Symbol: "cpu", Text: "20%"}}
	var group sync.WaitGroup
	for i := 0; i < 20; i++ {
		group.Add(1)
		go func() { defer group.Done(); cache.get(items, draw) }()
	}
	group.Wait()
	if calls != 1 {
		t.Fatalf("unchanged readings drew %d times", calls)
	}
	items[0].Text = "21%"
	cache.get(items, draw)
	items[0].Symbol = "memorychip"
	cache.get(items, draw)
	if calls != 3 {
		t.Fatal("a changed value or symbol reused stale pixels")
	}
	failed := []Item{{Symbol: "invalid", Text: "1"}}
	if _, err := cache.get(failed, func([]Item) ([]byte, error) { return nil, errors.New("draw failed") }); err == nil {
		t.Fatal("draw failure was hidden")
	}
	cache.get(failed, draw)
	if calls != 4 {
		t.Fatal("a failed draw poisoned later rendering")
	}
}

func TestImageCacheRetainsMultipleAlternatingItems(t *testing.T) {
	var cache imageCache
	var calls int
	draw := func(items []Item) ([]byte, error) {
		calls++
		return []byte(items[0].Symbol + ":" + items[0].Text), nil
	}
	mainItems := []Item{{Symbol: "internaldrive", Text: "412 GB"}, {Symbol: "cpu", Text: "20%"}}
	batteryItems := []Item{{Symbol: "battery.0percent", Text: "86%"}}
	previewItems := []Item{{Symbol: "memorychip", Text: "64%"}}
	for range 10 {
		if got, err := cache.get(batteryItems, draw); err != nil || string(got) != "battery.0percent:86%" {
			t.Fatalf("battery = %q, %v", got, err)
		}
		if got, err := cache.get(mainItems, draw); err != nil || string(got) != "internaldrive:412 GB" {
			t.Fatalf("main = %q, %v", got, err)
		}
		if got, err := cache.get(previewItems, draw); err != nil || string(got) != "memorychip:64%" {
			t.Fatalf("preview = %q, %v", got, err)
		}
	}
	if calls != 3 {
		t.Fatalf("alternating trays drew %d times, want 3", calls)
	}
}
