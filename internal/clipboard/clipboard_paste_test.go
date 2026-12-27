package clipboard

import (
	"bytes"
	"encoding/binary"
	"sync/atomic"
	"testing"
	"time"
)

func TestClipboardPasteRequiresSameTargetAndLauncherInvocation(t *testing.T) {
	var panelVersion atomic.Uint64
	svc := &Service{hooks: Hooks{PanelVersion: panelVersion.Load}}
	target := &PasteTarget{Version: 7}
	current := svc.guardPaste(target.Version)
	if !current(target) || current(&PasteTarget{Version: 8}) || svc.guardPaste(0)(&PasteTarget{}) {
		t.Fatal("only the original, valid paste target should match")
	}
	panelVersion.Add(1)
	if current(target) || !svc.guardPaste(target.Version)(target) {
		t.Fatal("reopening the launcher must invalidate the earlier paste only")
	}
}

func TestClipboardRichTextRoundTrip(t *testing.T) {
	store := clipboardStore{dir: t.TempDir(), config: Config{MaxEntries: 8, MaxSnippets: 8, MaxHistoryBytes: 4096}}
	text := []byte("  Original 数据\n\t")
	for i, format := range []string{"html", "rtf"} {
		rich := []byte("style only " + format)
		data := binary.BigEndian.AppendUint32(nil, uint32(len(text)))
		data = append(append(data, text...), rich...)
		clipboardTestRecord(t, store, clipboardContent{format: format, data: data}, time.Now().Add(time.Duration(i)*time.Second))
		item := clipboardTestSearch(t, store, "original", 1).Items[0]
		if item.ClipboardImage || len(clipboardTestSearch(t, store, "style only", 1).Items) != 0 {
			t.Fatal(item)
		}
		saved, err := store.copyEntry(item.ID)
		if err != nil || !bytes.Equal(saved.data, data) || saved.format != format {
			t.Fatal(saved, err)
		}
		plain, err := saved.plainText()
		if err != nil || plain.format != "txt" || !bytes.Equal(plain.data, text) {
			t.Fatal(plain, err)
		}
		if err := store.saveSnippet(item.ID, format); err != nil {
			t.Fatal(err)
		}
	}
	snippets, err := store.readSnippets()
	if err != nil || len(snippets) != 2 || snippets[0].Text != string(text) {
		t.Fatal(snippets, err)
	}
	for _, c := range []clipboardContent{{"png", []byte("image")}, {"html", []byte{1, 2, 3}}, {"rtf", []byte{255, 255, 255, 255, 0}}} {
		if _, err := c.plainText(); err == nil {
			t.Fatalf("unexpected text %+v", c)
		}
	}
}

func TestClipboardImageWithPlainAlternative(t *testing.T) {
	store := clipboardStore{dir: t.TempDir(), config: Config{MaxEntries: 3, MaxHistoryBytes: 1024}}
	payload := binary.BigEndian.AppendUint32(nil, 3)
	payload = append(payload, []byte("abcPNGdata")...)
	entry := clipboardContent{format: "png+txt", data: payload}
	clipboardTestRecord(t, store, entry, time.Now())
	items := clipboardTestSearch(t, store, "image", 1).Items
	if len(items) != 1 || !items[0].ClipboardImage || !items[0].ClipboardImageText {
		t.Fatal(items)
	}
	for _, limit := range []int{0, 1} {
		matches := clipboardTestSearch(t, store, "ABC", limit).Items
		if len(matches) != 1 || matches[0].ID != items[0].ID || !matches[0].ClipboardImageText {
			t.Errorf("lost text search on mixed entry: %+v", matches)
		}
		if got := clipboardTestSearch(t, store, "PNGdata", limit).Items; len(got) != 0 {
			t.Fatalf("searched binary image bytes: %+v", got)
		}
	}
	item, err := store.copyEntry(items[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	plain, image, err := item.textParts()
	if err != nil || string(plain) != "abc" || string(image) != "PNGdata" {
		t.Fatal(plain, image, err)
	}
}
