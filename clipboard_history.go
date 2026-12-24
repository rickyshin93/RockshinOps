package main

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
	mu           sync.RWMutex
	text         map[string]clipboardTextEntry
	textOrder    []string
	preview      map[clipboardPreviewKey][]byte
	previewOrder []clipboardPreviewKey
	previewBytes int
	previewEpoch uint64
}{
	text:    map[string]clipboardTextEntry{},
	preview: map[clipboardPreviewKey][]byte{},
}

func loadClipboardText(path string, file clipboardFile) (clipboardTextEntry, error) {
	clipboardCache.mu.RLock()
	entry, ok := clipboardCache.text[path]
	clipboardCache.mu.RUnlock()
	if ok {
		return entry, nil
	}
	return loadClipboardTextMiss(path, file)
}

func loadClipboardTextInDir(dir string, file clipboardFile, scratch []byte) (clipboardTextEntry, error) {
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
		return loadClipboardTextMiss(string(scratch[:n]), file)
	}
	return loadClipboardText(filepath.Join(dir, file.name), file)
}

func loadClipboardTextMiss(path string, file clipboardFile) (clipboardTextEntry, error) {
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
	if _, exists := clipboardCache.text[path]; !exists {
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
	epoch := clipboardCache.previewEpoch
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
		if _, exists := clipboardCache.preview[key]; !exists && epoch == clipboardCache.previewEpoch {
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
	clipboardCache.previewEpoch++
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

const clipboardPreviewScheme = "clipboard-preview"

type clipboardHistoryConfig struct {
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
	store          clipboardStore
	captureMu      sync.Mutex
	stop           chan struct{}
	wake           chan struct{}
	change         int64
	accessRequired bool
	warning        string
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
	if menuTrackingActive() {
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

func (s clipboardStore) search(query string, limit int, includeSnippets bool, result *LauncherSearch) error {
	query = strings.ToLower(strings.TrimSpace(query))
	searchFiles := func(files []clipboardFile, total int64) error {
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
				entry, err := loadClipboardTextInDir(s.dir, file, pathScratch[:])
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
			result.Items = append(result.Items, LauncherResult{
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
	if files, total, ok := s.cachedFiles(); ok {
		if err := searchFiles(files, total); err == nil {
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
		return searchFiles(kept, total)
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

func (s *System) LauncherClipboardQuery(query string) (LauncherSearch, error) {
	l := s.launcher
	l.fileQuery.Store(false)
	l.shownMu.Lock()
	l.shown, l.actions = nil, nil
	l.shownMu.Unlock()
	return s.clipboardQuery(query, launcherResults, false)
}

func (s *System) ClipboardHistory(query string) (LauncherSearch, error) {
	return s.clipboardQuery(query, 0, true)
}

func (s *System) clipboardQuery(query string, limit int, includeSnippets bool) (LauncherSearch, error) {
	result := LauncherSearch{Items: []LauncherResult{}, ClipboardStatus: "on"}
	if s.clipboard == nil {
		return result, errors.ErrUnsupported
	}
	if strings.TrimSpace(query) == "" {
		s.clipboard.syncNow()
	}
	mygo.RunOnMain(func() {
		if s.clipboard.accessRequired {
			result.ClipboardStatus = "permission"
		}
		result.ClipboardWarning = s.clipboard.warning
		result.PasteTarget = currentPasteTarget()
	})
	result.ClipboardLimit = s.clipboard.store.config.MaxHistoryBytes
	err := s.clipboard.store.search(query, limit, includeSnippets, &result)
	return result, err
}

func (s *System) ClearClipboardHistory() error {
	if s.clipboard == nil {
		return errors.ErrUnsupported
	}
	mygo.RunOnMain(func() {
		if s.clipboard.stop != nil {
			s.clipboard.change = clipboardChangeCount()
		}
		s.clipboard.warning = ""
	})
	err := s.clipboard.store.clear()
	notifyClipboardHistoryChanged()
	return err
}

func (s *System) CopyClipboardHistory(id string) error {
	if s.clipboard == nil {
		return errors.ErrUnsupported
	}
	entry, err := s.clipboard.store.copyEntry(id)
	if err != nil {
		return err
	}
	mygo.RunOnMain(func() { err = writeClipboardContent(entry) })
	return err
}

func (s *System) SetClipboardPinned(id string, pinned bool) error {
	if s.clipboard == nil {
		return errors.ErrUnsupported
	}
	if err := s.clipboard.store.setPinned(id, pinned); err != nil {
		return err
	}
	notifyClipboardHistoryChanged()
	return nil
}

func (s *System) SaveClipboardSnippet(id, name string) error {
	if s.clipboard == nil {
		return errors.ErrUnsupported
	}
	if err := s.clipboard.store.saveSnippet(id, name); err != nil {
		return err
	}
	notifyClipboardHistoryChanged()
	return nil
}
