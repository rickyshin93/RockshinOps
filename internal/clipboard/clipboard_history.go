package clipboard

import (
	"encoding/binary"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/egoist/mygo"
	"rockshinops/internal/localization"
)

type clipboardTextEntry struct {
	preview string
	lower   string
}

type clipboardPreviewKey struct {
	path   string
	pixels int
}

const (
	clipboardTextCacheMax    = 256
	clipboardPreviewCacheMax = 8 << 20 // 8 MiB
)

var clipboardCache = struct {
	mu            sync.RWMutex
	text          map[string]clipboardTextEntry
	textOrder     []string
	preview       map[clipboardPreviewKey][]byte
	previewOrder  []clipboardPreviewKey
	previewBytes  int
	evictionEpoch atomic.Uint64
}{
	text:    map[string]clipboardTextEntry{},
	preview: map[clipboardPreviewKey][]byte{},
}

func loadClipboardText(path string, file clipboardFile, epoch uint64) (clipboardTextEntry, error) {
	clipboardCache.mu.RLock()
	entry, ok := clipboardCache.text[path]
	clipboardCache.mu.RUnlock()
	if ok {
		return entry, nil
	}
	return loadClipboardTextMiss(path, file, epoch)
}

func loadClipboardTextInDir(dir string, file clipboardFile, scratch []byte, epoch uint64) (clipboardTextEntry, error) {
	need := len(dir) + 1 + len(file.name)
	if need <= len(scratch) {
		n := copy(scratch, dir)
		scratch[n] = filepath.Separator
		n++
		n += copy(scratch[n:], file.name)
		key := unsafe.String(&scratch[0], n)
		clipboardCache.mu.RLock()
		entry, ok := clipboardCache.text[key]
		clipboardCache.mu.RUnlock()
		if ok {
			return entry, nil
		}
		return loadClipboardTextMiss(string(scratch[:n]), file, epoch)
	}
	return loadClipboardText(filepath.Join(dir, file.name), file, epoch)
}

func loadClipboardTextMiss(path string, file clipboardFile, epoch uint64) (clipboardTextEntry, error) {
	// Only the text prefix is searchable. A paired image may be many MiB.
	f, err := os.Open(path)
	if err != nil {
		return clipboardTextEntry{}, err
	}
	defer f.Close()
	size := file.bytes
	if file.format != "txt" {
		var n uint32
		if err := binary.Read(f, binary.BigEndian, &n); err != nil {
			return clipboardTextEntry{}, err
		}
		if int64(n) >= size-4 {
			return clipboardTextEntry{}, errors.New("invalid clipboard text length")
		}
		size = int64(n)
	}
	raw := make([]byte, size)
	if _, err := io.ReadFull(f, raw); err != nil {
		return clipboardTextEntry{}, err
	}
	plain, _, err := (clipboardContent{format: "txt", data: raw}).textParts()
	if err != nil {
		return clipboardTextEntry{}, err
	}
	text := string(plain)
	entry := clipboardTextEntry{preview: clipboardPreview(text), lower: strings.ToLower(text)}
	clipboardCache.mu.Lock()
	if _, exists := clipboardCache.text[path]; !exists && epoch == clipboardCache.evictionEpoch.Load() {
		for len(clipboardCache.textOrder) >= clipboardTextCacheMax {
			oldest := clipboardCache.textOrder[0]
			clipboardCache.textOrder = clipboardCache.textOrder[1:]
			delete(clipboardCache.text, oldest)
		}
		clipboardCache.text[path] = entry
		clipboardCache.textOrder = append(clipboardCache.textOrder, path)
	}
	clipboardCache.mu.Unlock()
	return entry, nil
}

func loadClipboardPreview(path string, pixels int, render func(string, int) ([]byte, error)) ([]byte, error) {
	key := clipboardPreviewKey{path: path, pixels: pixels}
	clipboardCache.mu.Lock()
	epoch := clipboardCache.evictionEpoch.Load()
	data, ok := clipboardCache.preview[key]
	clipboardCache.mu.Unlock()
	if ok {
		return data, nil
	}
	data, err := render(path, pixels)
	if err != nil {
		return nil, err
	}
	if len(data) <= clipboardPreviewCacheMax {
		clipboardCache.mu.Lock()
		if _, exists := clipboardCache.preview[key]; !exists && epoch == clipboardCache.evictionEpoch.Load() {
			for clipboardCache.previewBytes+len(data) > clipboardPreviewCacheMax && len(clipboardCache.previewOrder) > 0 {
				oldest := clipboardCache.previewOrder[0]
				clipboardCache.previewOrder = clipboardCache.previewOrder[1:]
				if old, ok := clipboardCache.preview[oldest]; ok {
					clipboardCache.previewBytes -= len(old)
					delete(clipboardCache.preview, oldest)
				}
			}
			clipboardCache.preview[key] = data
			clipboardCache.previewOrder = append(clipboardCache.previewOrder, key)
			clipboardCache.previewBytes += len(data)
		}
		clipboardCache.mu.Unlock()
	}
	return data, nil
}

func evictClipboardCache(path string) {
	clipboardCache.mu.Lock()
	clipboardCache.evictionEpoch.Add(1)
	delete(clipboardCache.text, path)
	clipboardCache.textOrder = slices.DeleteFunc(clipboardCache.textOrder, func(name string) bool { return name == path })
	clipboardCache.previewOrder = slices.DeleteFunc(clipboardCache.previewOrder, func(key clipboardPreviewKey) bool {
		if key.path != path {
			return false
		}
		clipboardCache.previewBytes -= len(clipboardCache.preview[key])
		delete(clipboardCache.preview, key)
		return true
	})
	clipboardCache.mu.Unlock()
}

var ClipboardHistoryChanged = mygo.NewEvent[bool]("clipboardHistoryChanged")

const PreviewScheme = "clipboard-preview"

type Config struct {
	PasteFocusTimeoutMilliseconds int   `json:"pasteFocusTimeoutMilliseconds"`
	PollMilliseconds              int   `json:"pollMilliseconds"`
	MaxEntries                    int   `json:"maxEntries"`
	MaxSnippets                   int   `json:"maxSnippets"`
	MaxItemBytes                  int   `json:"maxItemBytes"`
	MaxImageBytes                 int   `json:"maxImageBytes"`
	MaxHistoryBytes               int64 `json:"maxHistoryBytes"`
}

type clipboardChange struct {
	count          int64
	content        clipboardContent
	accessRequired bool
	tooLarge       bool
}

// Recording and the native pasteboard belong to the main thread. The store
// performs file IO on RPC and capture workers, independently of the UI.
type clipboardHistory struct {
	store              clipboardStore
	menuTrackingActive func() bool
	captureMu          sync.Mutex
	stop               chan struct{}
	wake               chan struct{}
	change             int64
	accessRequired     bool
	warning            string
}

func (h *clipboardHistory) setRecording(enabled bool) {
	if enabled == (h.stop != nil) {
		return
	}
	h.accessRequired, h.warning = false, ""
	if !enabled {
		close(h.stop)
		h.stop = nil
		h.wake = nil
		return
	}
	h.change = clipboardChangeCount()
	stop := make(chan struct{})
	wake := make(chan struct{}, 1)
	h.stop = stop
	h.wake = wake
	go func() {
		base := time.Duration(h.store.config.PollMilliseconds) * time.Millisecond
		idle := max(base, time.Second)
		const idleAfter = 10 * time.Second
		lastActivity := time.Now()
		timer := time.NewTimer(base)
		defer timer.Stop()
		for {
			select {
			case <-stop:
				return
			case <-wake:
				lastActivity = time.Now()
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(base)
			case <-timer.C:
				if h.capture(stop) {
					lastActivity = time.Now()
				}
				next := base
				if time.Since(lastActivity) >= idleAfter {
					next = idle
				}
				timer.Reset(next)
			}
		}
	}()
}

func (h *clipboardHistory) syncNow() {
	var stop chan struct{}
	var wake chan struct{}
	mygo.RunOnMain(func() {
		stop = h.stop
		wake = h.wake
	})
	if stop == nil {
		return
	}
	h.capture(stop)
	select {
	case wake <- struct{}{}:
	default:
	}
}

func (h *clipboardHistory) capture(stop chan struct{}) bool {
	if h.menuTrackingActive != nil && h.menuTrackingActive() {
		return false
	}
	h.captureMu.Lock()
	defer h.captureMu.Unlock()
	var changed bool
	mygo.RunOnMain(func() {
		if h.stop != stop {
			return
		}
		var accessRequired bool
		changed, accessRequired = peekClipboardChange(h.change)
		if h.accessRequired != accessRequired {
			h.accessRequired = accessRequired
			notifyClipboardHistoryChanged()
		}
	})
	if !changed {
		return false
	}
	generation, err := h.store.clearGeneration()
	var sample clipboardChange
	var sampledAt time.Time
	mygo.RunOnMain(func() {
		if h.stop != stop {
			return
		}
		sampledAt = time.Now()
		config := h.store.config
		sample = readClipboardChange(h.change, config.MaxItemBytes, config.MaxImageBytes)
		accessChanged := h.accessRequired != sample.accessRequired
		h.change, h.accessRequired = sample.count, sample.accessRequired
		if sample.tooLarge && h.warning != "too-large" {
			h.warning = "too-large"
			accessChanged = true
		}
		if accessChanged {
			notifyClipboardHistoryChanged()
		}
	})
	if len(sample.content.data) == 0 {
		return true
	}
	var recorded bool
	if err == nil {
		recorded, err = h.store.record(sample.content, sampledAt, generation)
	}
	if !recorded && err == nil {
		return true
	}
	warning := ""
	if errors.Is(err, errClipboardHistoryFull) {
		warning = "pinned-full"
	} else if err != nil {
		log.Printf("save clipboard history: %v", err)
		warning = "write"
	}
	mygo.RunOnMain(func() {
		if h.stop == stop {
			h.warning = warning
		}
		notifyClipboardHistoryChanged()
	})
	return true
}

func notifyClipboardHistoryChanged() {
	if err := ClipboardHistoryChanged.Broadcast(true); err != nil {
		log.Printf("publish clipboard history change: %v", err)
	}
}

func (s clipboardStore) search(query string, limit int, includeSnippets bool, result *History) error {
	query = strings.ToLower(strings.TrimSpace(query))
	searchFiles := func(files []clipboardFile, total int64, epoch uint64) error {
		result.ClipboardCount, result.ClipboardBytes = len(files), total
		result.ClipboardPinnedCount = clipboardPinnedCount(files)
		var pathScratch [512]byte
		for _, file := range files {
			if limit > 0 && len(result.Items) == limit {
				break
			}
			format, paired := strings.CutSuffix(file.format, "+txt")
			isImage := !clipboardTextFormat(file.format)
			var title string
			if isImage {
				title = localization.T("图片")
			}
			if !isImage || (query != "" && !strings.Contains("image screenshot 图片 截图 "+format, query)) {
				if isImage && !paired {
					continue
				}
				entry, err := loadClipboardTextInDir(s.dir, file, pathScratch[:], epoch)
				if err != nil {
					return err
				}
				if query != "" && !strings.Contains(entry.lower, query) {
					continue
				}
				title = entry.preview
			}
			subtitle := file.at.Local().Format("01-02 15:04")
			if isImage {
				subtitle = strings.ToUpper(format) + " · " + subtitle
			}
			result.Items = append(result.Items, Item{
				ID:                 "clipboard:" + file.name,
				Kind:               "clipboard",
				Title:              title,
				Subtitle:           subtitle,
				ClipboardPinned:    file.pinned,
				ClipboardImage:     isImage,
				ClipboardImageText: isImage && paired,
			})
		}
		if includeSnippets {
			return s.searchSnippets(query, result)
		}
		return nil
	}
	// A clear can finish while an optimistic search is reading an already open file.
	epoch := clipboardCache.evictionEpoch.Load()
	if files, total, ok := s.cachedFiles(); ok {
		if err := searchFiles(files, total, epoch); err == nil && epoch == clipboardCache.evictionEpoch.Load() {
			return nil
		}
		invalidateClipboardDirCache(s.dir)
		result.Items = result.Items[:0]
		result.ClipboardSnippets = nil
	}
	return s.locked(func() error {
		files, total, err := s.files()
		if err != nil {
			return err
		}
		keep, total := clipboardRetention(files, total, s.config.MaxEntries, s.config.MaxHistoryBytes)
		if err := s.remove(files[keep:]); err != nil {
			return err
		}
		kept := slices.Clone(files[:keep])
		s.storeCachedFiles(kept, total)
		return searchFiles(kept, total, clipboardCache.evictionEpoch.Load())
	})
}

func clipboardPreview(text string) string {
	text = strings.TrimSpace(text)
	// Limit what crosses the bridge. Copy still uses the full original text.
	const maxRunes = 160
	count := 0
	for i := range text {
		if count == maxRunes {
			return text[:i] + "…"
		}
		count++
	}
	return text
}

func (s clipboardStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path, format, err := s.entryPath(r.URL.Query().Get("id"))
	if err != nil || clipboardTextFormat(format) {
		http.NotFound(w, r)
		return
	}
	pixels := 112
	if r.URL.Path == "/preview" {
		pixels = 1440
	}
	data, err := loadClipboardPreview(path, pixels, clipboardImagePreview)
	if err != nil {
		http.Error(w, "clipboard image preview unavailable", http.StatusUnprocessableEntity)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(data)
}
