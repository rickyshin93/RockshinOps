package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestLauncherClipboardEndsFileQuery(t *testing.T) {
	l := &launcher{}
	s := &System{launcher: l}
	s.LauncherQuery("report.pdf")
	l.shown = map[string]bool{"report.pdf": true}
	l.actions = map[string]launcherAction{"quick:fixture": {}}
	if !l.fileQuery.Load() {
		t.Fatal("expected an active file search")
	}
	// The main window's history must not interrupt Launcher. A mode switch
	// ends its search even when clipboard access is unavailable.
	if _, err := s.ClipboardHistory("note"); !errors.Is(err, errors.ErrUnsupported) || !l.fileQuery.Load() {
		t.Fatalf("main window history changed Launcher state: %v", err)
	}
	if _, err := s.LauncherClipboardQuery("note"); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatal(err)
	}
	if l.fileQuery.Load() || len(l.shown) != 0 || len(l.actions) != 0 {
		t.Errorf("clipboard kept file updates=%v, files=%d, actions=%d", l.fileQuery.Load(), len(l.shown), len(l.actions))
	}
	s.LauncherQuery("report.pdf")
	if !l.fileQuery.Load() {
		t.Error("file updates did not resume")
	}
}

func TestClipboardFailedCaptureKeepsHistory(t *testing.T) {
	store := clipboardStore{dir: t.TempDir(), config: clipboardHistoryConfig{MaxEntries: 1, MaxHistoryBytes: 64}}
	at := time.Now().Add(-time.Second)
	clipboardTestRecord(t, store, clipboardContent{format: "txt", data: []byte("old")}, at)
	content := clipboardContent{format: "txt", data: []byte("new")}
	blocked := filepath.Join(store.dir, fmt.Sprintf("%x.txt", sha256.Sum256(content.data)))
	if err := os.Mkdir(blocked, 0700); err != nil {
		t.Fatal(err)
	}
	if recorded, err := store.record(content, at.Add(time.Second), ""); recorded || err == nil {
		t.Fatalf("want failed capture, got recorded=%t, error=%v", recorded, err)
	}
	if got := clipboardTestSearch(t, store, "", 1).Items; len(got) != 1 || got[0].Title != "old" {
		t.Fatalf("failed capture evicted history: %+v", got)
	}
}

func TestClipboardCaptureAfterClearAcceptsEarlierWallTime(t *testing.T) {
	store := clipboardStore{dir: t.TempDir(), config: clipboardHistoryConfig{MaxEntries: 3, MaxHistoryBytes: 64}}
	if err := store.clear(); err != nil {
		t.Fatal(err)
	}
	clipboardTestRecord(t, store, clipboardContent{format: "txt", data: []byte("fresh")}, time.Now().Add(-time.Hour))
}

func TestClipboardRecopyAfterRollbackKeepsItsWallTimeAndOrder(t *testing.T) {
	store := clipboardStore{dir: t.TempDir(), config: clipboardHistoryConfig{MaxEntries: 2, MaxHistoryBytes: 64}}
	at := time.Now().Round(time.Minute)
	first := clipboardContent{format: "txt", data: []byte("first")}
	clipboardTestRecord(t, store, first, at)
	clipboardTestRecord(t, store, clipboardContent{format: "txt", data: []byte("second")}, at.Add(-time.Minute))
	if items := clipboardTestSearch(t, store, "", 1).Items; items[0].Title != "second" {
		t.Fatalf("new copy was sorted by its earlier wall time: %+v", items)
	}
	reopened := clipboardStore{dir: store.dir, config: store.config}
	rolled := at.Add(-2 * time.Minute)
	clipboardTestRecord(t, reopened, first, rolled)
	if items := clipboardTestSearch(t, store, "", 1).Items; items[0].Title != "first" || items[0].Subtitle != rolled.Local().Format("01-02 15:04") {
		t.Fatalf("recopy lost its order or wall time: %+v", items)
	}
	clipboardTestRecord(t, reopened, clipboardContent{format: "txt", data: []byte("third")}, rolled.Add(-time.Minute))
	if items := clipboardTestSearch(t, store, "", 2).Items; items[0].Title != "third" || items[1].Title != "first" {
		t.Fatalf("retention did not follow copy order: %+v", items)
	}
}

func TestClipboardReportsCapacityBlockedByPins(t *testing.T) {
	for _, config := range []clipboardHistoryConfig{
		{MaxEntries: 1, MaxHistoryBytes: 64},
		{MaxEntries: 5, MaxHistoryBytes: 7},
	} {
		store := clipboardStore{dir: t.TempDir(), config: config}
		at := time.Now().Add(-time.Second)
		clipboardTestRecord(t, store, clipboardContent{format: "txt", data: []byte("pin!")}, at)
		pin := clipboardTestSearch(t, store, "", 1).Items[0]
		if err := store.setPinned(pin.ID, true); err != nil {
			t.Fatal(err)
		}
		content := clipboardContent{format: "txt", data: []byte("next")}
		if recorded, err := store.record(content, at.Add(time.Second), ""); recorded || !errors.Is(err, errClipboardHistoryFull) {
			t.Fatalf("want explicit capacity failure, got recorded=%t, error=%v", recorded, err)
		}
		if err := store.setPinned(pin.ID, false); err != nil {
			t.Fatal(err)
		}
		clipboardTestRecord(t, store, content, at.Add(2*time.Second))
	}
}

func clipboardTestRecord(t *testing.T, store clipboardStore, content clipboardContent, at time.Time) {
	t.Helper()
	generation, err := store.clearGeneration()
	if err != nil {
		t.Fatal(err)
	}
	if written, err := store.record(content, at, generation); !written || err != nil {
		t.Fatalf("record clipboard item: written=%t, error=%v", written, err)
	}
}

func clipboardTestSearch(t *testing.T, store clipboardStore, query string, limit int) LauncherSearch {
	t.Helper()
	var result LauncherSearch
	if err := store.search(query, limit, false, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestClipboardHistoryPersistsAndKeepsOriginalRepresentations(t *testing.T) {
	store := clipboardStore{dir: t.TempDir(), config: clipboardHistoryConfig{MaxEntries: 8, MaxHistoryBytes: 4096}}
	text := "  " + strings.Repeat("中", 170) + "\nMiXeD case\t"
	at := time.Now().Add(-time.Minute)
	clipboardTestRecord(t, store, clipboardContent{format: "txt", data: []byte(text)}, at)
	original := clipboardTestSearch(t, store, "", 1).Items[0].ID
	image := []byte{0x89, 0x50, 0x4e, 0x47, 0x00, 0x00, 0xff}
	clipboardTestRecord(t, store, clipboardContent{format: "png", data: image}, at.Add(time.Second))
	clipboardTestRecord(t, store, clipboardContent{format: "txt", data: []byte(text)}, at.Add(2*time.Second))
	if saved, err := store.record(clipboardContent{format: "txt", data: []byte(" \n  ")}, at, ""); saved || err != nil {
		t.Fatalf("whitespace must remain uncaptured: %t %v", saved, err)
	}

	reopened := clipboardStore{dir: store.dir, config: store.config}
	results := clipboardTestSearch(t, reopened, "", 1)
	if len(results.Items) != 1 || results.Items[0].ID != original || results.ClipboardCount != 2 || results.ClipboardBytes != int64(len(image)+len(text)) {
		t.Fatalf("reopened store did not preserve recency, deduplication and usage: %+v", results)
	}
	matching := clipboardTestSearch(t, reopened, " mixed CASE ", 8).Items
	if len(matching) != 1 || matching[0].ID != original || !utf8.ValidString(matching[0].Title) || !strings.HasSuffix(matching[0].Title, "…") {
		t.Fatalf("search must find text beyond the preview: %+v", matching)
	}
	got, err := reopened.entry(original)
	if err != nil || got.format != "txt" || string(got.data) != text {
		t.Fatal("copy must preserve the original Unicode text and whitespace")
	}
	matching = clipboardTestSearch(t, reopened, "截图", 8).Items
	if len(matching) != 1 || !matching[0].ClipboardImage {
		t.Fatalf("expected searchable image history: %+v", matching)
	}
	got, err = reopened.entry(matching[0].ID)
	if err != nil || got.format != "png" || !bytes.Equal(got.data, image) {
		t.Fatal("copy must preserve the original image bytes and format")
	}
}

func TestClipboardPinsSurviveCaptureAndClear(t *testing.T) {
	store := clipboardStore{dir: t.TempDir(), config: clipboardHistoryConfig{MaxEntries: 2, MaxHistoryBytes: 16}}
	at := time.Now().Add(-time.Minute)
	clipboardTestRecord(t, store, clipboardContent{format: "txt", data: []byte("keep")}, at)
	pinned := clipboardTestSearch(t, store, "", 2).Items[0]
	clipboardTestRecord(t, store, clipboardContent{format: "txt", data: []byte("middle")}, at.Add(time.Second))
	if err := store.setPinned(pinned.ID, true); err != nil {
		t.Fatal(err)
	}
	clipboardTestRecord(t, store, clipboardContent{format: "txt", data: []byte("new")}, at.Add(2*time.Second))
	reopened := clipboardStore{dir: store.dir, config: store.config}
	results := clipboardTestSearch(t, reopened, "", 2)
	if len(results.Items) != 2 || results.ClipboardPinnedCount != 1 || !results.Items[0].ClipboardPinned || results.Items[0].ID != pinned.ID || results.Items[0].Subtitle != pinned.Subtitle || results.Items[1].Title != "new" {
		t.Fatalf("pin or eviction was not preserved after reopening: %+v", results)
	}
	if err := reopened.clear(); err != nil {
		t.Fatal(err)
	}
	results = clipboardTestSearch(t, reopened, "keep", 2)
	if results.ClipboardCount != 1 || len(results.Items) != 1 || results.Items[0].ID != pinned.ID {
		t.Fatalf("clear removed a pinned item or kept ordinary history: %+v", results)
	}
	if err := reopened.setPinned(pinned.ID, false); err != nil {
		t.Fatal(err)
	}
	results = clipboardTestSearch(t, reopened, "", 2)
	if results.ClipboardPinnedCount != 0 || results.Items[0].ClipboardPinned {
		t.Fatalf("unpin did not restore ordinary history: %+v", results)
	}
}

func TestClipboardSnippetRetainsFullTextAfterHistoryClear(t *testing.T) {
	store := clipboardStore{dir: t.TempDir(), config: clipboardHistoryConfig{MaxEntries: 3, MaxSnippets: 1, MaxHistoryBytes: 4096}}
	text := "  " + strings.Repeat("中", 170) + "\nLong tail\t"
	at := time.Now().Add(-time.Minute)
	clipboardTestRecord(t, store, clipboardContent{format: "txt", data: []byte(text)}, at)
	item := clipboardTestSearch(t, store, "", 1).Items[0]
	if err := store.saveSnippet(item.ID, "  Sample Name "); err != nil {
		t.Fatal(err)
	}
	if err := store.saveSnippet(item.ID, "Sample Name"); err != nil {
		t.Fatalf("retry should not create another snippet: %v", err)
	}
	if err := store.saveSnippet(item.ID, "Second name"); err == nil {
		t.Fatal("snippet limit was ignored")
	}
	if err := store.clear(); err != nil {
		t.Fatal(err)
	}
	reopened := clipboardStore{dir: store.dir, config: store.config}
	for _, query := range []string{"SAMPLE name", "LONG TAIL"} {
		var results LauncherSearch
		if err := reopened.search(query, 3, true, &results); err != nil {
			t.Fatal(err)
		}
		if len(results.Items) != 0 || len(results.ClipboardSnippets) != 1 || results.ClipboardSnippets[0].Title != "Sample Name" {
			t.Fatalf("expected independently saved snippet for %q: %+v", query, results)
		}
		got, err := reopened.copyEntry(results.ClipboardSnippets[0].ID)
		if err != nil || got.format != "txt" || string(got.data) != text {
			t.Fatal("snippet copy changed its original text or whitespace")
		}
	}
}

func TestClipboardHistoryLimitsAndClearSuppressPendingCaptures(t *testing.T) {
	store := clipboardStore{dir: t.TempDir(), config: clipboardHistoryConfig{MaxEntries: 3, MaxHistoryBytes: 8}}
	at := time.Now().Add(-time.Minute)
	for index, text := range []string{"first", "b", "c", "d", "large"} {
		clipboardTestRecord(t, store, clipboardContent{format: "txt", data: []byte(text)}, at.Add(time.Duration(index)*time.Second))
	}
	history := clipboardTestSearch(t, store, "", 3)
	if len(history.Items) != 3 || history.Items[0].Title != "large" || history.Items[2].Title != "c" || history.ClipboardBytes != 7 {
		t.Fatalf("limits did not keep the newest records: %+v", history)
	}
	// A newer image takes up the entire byte budget, independently of the count cap.
	clipboardTestRecord(t, store, clipboardContent{format: "png", data: []byte("12345678")}, at.Add(5*time.Second))
	if history := clipboardTestSearch(t, store, "", 3); history.ClipboardCount != 1 || history.ClipboardBytes != 8 {
		t.Fatalf("byte cap did not prune oldest entries: %+v", history)
	}
	if _, err := store.entry(history.Items[0].ID); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("evicted item was still available: %v", err)
	}
	unrelated := filepath.Join(store.dir, "unrelated.txt")
	if err := os.WriteFile(unrelated, []byte("leave it alone"), 0600); err != nil {
		t.Fatal(err)
	}
	peer := clipboardStore{dir: store.dir, config: store.config}
	if err := store.clear(); err != nil {
		t.Fatal(err)
	}
	if saved, err := peer.record(clipboardContent{format: "txt", data: []byte("queued")}, at, ""); saved || err != nil {
		t.Fatalf("capture from before clear was replayed: %t %v", saved, err)
	}
	if history := clipboardTestSearch(t, peer, "", 3); history.ClipboardCount != 0 || history.ClipboardBytes != 0 {
		t.Fatalf("clear left active records: %+v", history)
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatalf("clear affected a file outside its own history: %v", err)
	}
	generation, err := peer.clearGeneration()
	if err != nil {
		t.Fatal(err)
	}
	freshAt := time.Now()
	clipboardTestRecord(t, peer, clipboardContent{format: "txt", data: []byte("fresh")}, freshAt)
	if err := store.clear(); err != nil {
		t.Fatal(err)
	}
	if saved, err := peer.record(clipboardContent{format: "txt", data: []byte("queued2")}, freshAt, generation); saved || err != nil {
		t.Fatalf("second clear allowed an old capture: %t %v", saved, err)
	}
}

func TestClipboardCachesPreviewAndEvictsOnClear(t *testing.T) {
	store := clipboardStore{dir: t.TempDir(), config: clipboardHistoryConfig{MaxEntries: 10, MaxHistoryBytes: 1 << 20}}
	content := clipboardContent{format: "png", data: []byte("fake-png-bytes")}
	clipboardTestRecord(t, store, content, time.Now())
	id := clipboardTestSearch(t, store, "", 1).Items[0].ID
	path, _, err := store.entryPath(id)
	if err != nil {
		t.Fatal(err)
	}
	renders := 0
	render := func(string, int) ([]byte, error) {
		renders++
		return []byte("thumb"), nil
	}
	first, err := loadClipboardPreview(path, 112, render)
	if err != nil || string(first) != "thumb" || renders != 1 {
		t.Fatalf("first render: %q %v renders=%d", first, err, renders)
	}
	second, err := loadClipboardPreview(path, 112, render)
	if err != nil || string(second) != "thumb" || renders != 1 {
		t.Fatalf("cached render missed: %q %v renders=%d", second, err, renders)
	}
	if err := store.clear(); err != nil {
		t.Fatal(err)
	}
	if _, err := loadClipboardPreview(path, 112, render); err != nil || renders != 2 {
		t.Fatalf("clear did not evict cached preview: err=%v renders=%d", err, renders)
	}
	evictClipboardCache(path)
}

func BenchmarkClipboardTextSearch(b *testing.B) {
	store := clipboardStore{dir: b.TempDir(), config: clipboardHistoryConfig{MaxEntries: 100, MaxHistoryBytes: 16 << 20}}
	base := time.Now().Add(-time.Hour)
	for i := range 100 {
		payload := fmt.Sprintf("clipboard entry %03d %s", i, strings.Repeat("payload ", 200))
		if _, err := store.record(clipboardContent{format: "txt", data: []byte(payload)}, base.Add(time.Duration(i)*time.Second), ""); err != nil {
			b.Fatal(err)
		}
	}
	var warm LauncherSearch
	if err := store.search("entry 050", 9, false, &warm); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		var result LauncherSearch
		if err := store.search("entry 050", 9, false, &result); err != nil {
			b.Fatal(err)
		}
	}
}

func TestClipboardClearRetiresEvictionQueuesAndPendingPreviews(t *testing.T) {
	store := clipboardStore{dir: t.TempDir(), config: clipboardHistoryConfig{MaxEntries: 10, MaxHistoryBytes: 1 << 20}}
	for _, format := range []string{"png", "txt"} {
		clipboardTestRecord(t, store, clipboardContent{format: format, data: []byte("fixture")}, time.Now())
	}
	for _, item := range clipboardTestSearch(t, store, "", 0).Items {
		if !item.ClipboardImage {
			continue
		}
		path, _, err := store.entryPath(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := loadClipboardPreview(path, 112, func(string, int) ([]byte, error) { return []byte("thumb"), nil }); err != nil {
			t.Fatal(err)
		}
		// The user clears history while a full-size preview is still rendering.
		_, err = loadClipboardPreview(path, 1440, func(string, int) ([]byte, error) {
			return []byte("preview"), store.clear()
		})
		if err != nil {
			t.Fatal(err)
		}
		clipboardCache.mu.Lock()
		defer clipboardCache.mu.Unlock()
		if _, ok := clipboardCache.preview[clipboardPreviewKey{path, 1440}]; ok {
			t.Error("late image restored a cleared preview")
		}
		for _, key := range clipboardCache.previewOrder {
			if key.path == path {
				t.Errorf("preview queue retained a cleared item at %dpx", key.pixels)
			}
		}
		for _, path := range clipboardCache.textOrder {
			if filepath.Dir(path) == store.dir {
				t.Error("text queue retained a cleared item")
			}
		}
		return
	}
	t.Fatal("missing image fixture")
}
