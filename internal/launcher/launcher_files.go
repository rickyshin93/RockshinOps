package launcher

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"rockshinops/internal/fileindex"
	"rockshinops/internal/localization"
)

// Called with l.mu held. Wait for the previous publisher before replacing its
// index so a cancelled private scan cannot put results back after disabling it.
func (l *Service) stopIndexing() {
	if l.stopFiles != nil {
		l.stopFiles()
		<-l.filesDone
		l.stopFiles = nil
		l.resumeFiles.Store(nil)
	}
	l.shownMu.Lock()
	l.index.Store(nil)
	l.fileScope.Add(1)
	l.shown = nil
	l.shownMu.Unlock()
	l.filesChanged(false)
}

func (l *Service) startIndexing() {
	rules := l.fileConfig.Files[runtime.GOOS]
	if l.weChat {
		rules.Include = append(append([]string{}, rules.Include...), l.fileConfig.WeChatPaths...)
	}
	ctx, cancel := context.WithCancel(context.Background())
	l.stopFiles = cancel
	l.filesDone = make(chan struct{})
	resume := make(chan struct{}, 1)
	l.resumeFiles.Store(&resume)
	l.indexing.Store(true)
	go func() {
		defer close(l.filesDone)
		defer l.indexing.Store(false)
		l.indexFiles(ctx, rules, resume)
	}()
}

func (l *Service) setWeChat(enabled bool) error {
	l.writeMu.Lock()
	defer l.writeMu.Unlock()
	l.mu.Lock()
	defer l.mu.Unlock()
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("%s", localization.T("微信文件搜索仅支持 macOS。"))
	}
	if !l.prefs.Enabled || !l.prefs.Files {
		return fmt.Errorf("%s", localization.T("请先启用启动器和文件搜索。"))
	}
	if enabled == l.weChat {
		return nil
	}
	if enabled {
		found := false
		for _, pattern := range l.fileConfig.WeChatPaths {
			// Glob suppresses filesystem errors. Read the parent explicitly so a
			// denied container or missing installation is reported to the user.
			prefix, _, _ := strings.Cut(pattern, "*")
			if _, err := os.ReadDir(filepath.Join(l.home, filepath.FromSlash(prefix))); err != nil {
				return fmt.Errorf("%s%w", localization.T("无法访问微信文件："), err)
			}
			matches, err := fileindex.IncludedFolders(l.home, pattern)
			if err != nil {
				return err
			}
			found = found || len(matches) > 0
		}
		if !found {
			return fmt.Errorf("%s", localization.T("未找到可访问的微信文件目录，请确认微信已接收文件并允许访问后重试。"))
		}
	}
	l.stopIndexing()
	l.weChat = enabled
	l.startIndexing()
	return nil
}

// Shortcut registration can wait for the desktop thread while holding l.mu.
// The desktop wake callback must not take that lock.
func (l *Service) resumeIndexing() {
	if resume := l.resumeFiles.Load(); resume != nil {
		select {
		case *resume <- struct{}{}:
		default:
		}
	}
}

// An included location that was unavailable at startup has no watch yet.
// Only check patterns authorized for this session, including any opt-in.
func (l *Service) newFileRoots(patterns, roots []string) bool {
	for _, pattern := range patterns {
		folders, err := fileindex.IncludedFolders(l.home, pattern)
		if err != nil {
			log.Printf("file index: check included folder: %v", err)
			continue
		}
		for _, folder := range folders {
			if !slices.Contains(roots, filepath.Join(l.home, filepath.FromSlash(folder))) {
				return true
			}
		}
	}
	return false
}

// A revoked index must also clear file rows cached in a hidden panel.
func (l *Service) filesChanged(indexReady bool) {
	if panel := l.panel.Load(); panel != nil && (!indexReady || l.panelVisible.Load() && l.fileQuery.Load()) {
		if err := LauncherFilesChanged.Emit(panel, indexReady); err != nil {
			log.Printf("launcher files changed: %v", err)
		}
	}
}

// The index has one writer across all roots. Watchers start before the first
// listing and stay subscribed across rebuilds. MyGo queues the next batch
// while the writer is scanning, so no partial tree is refreshed.
func (l *Service) indexFiles(ctx context.Context, rules fileindex.Rules, resume <-chan struct{}) {
	home := filepath.Clean(l.home)
	updates := make(chan []string)
	rebuild := make(chan struct{}, 1)
	discover := make(chan struct{}, 1)
	watches := make(map[string]*fileHints)
	var workers sync.WaitGroup
	defer workers.Wait()
	watch := func(root string) {
		if watches[root] != nil || ctx.Err() != nil {
			return
		}
		watching, cancel := context.WithCancel(ctx)
		filter := rules
		if root != home {
			// Included roots are inside an excluded path such as Library.
			filter.SkipPaths = nil
		}
		h := &fileHints{root: root, filter: fileindex.New(root, filter), cancel: cancel, wake: make(chan struct{})}
		if root == home && runtime.GOOS == "darwin" {
			h.trackMissing(rules.Include, nil, discover)
		}
		if root == home && runtime.GOOS == "linux" {
			// Inotify needs one enrollment per directory.
			h.fallbackPaths = l.fileConfig.FileResumePaths
		}
		watches[root] = h
		w, err := h.open(watching)
		if h.limitWatch(err) {
			// Establish the smaller watch before scanning even on large homes.
			w, err = h.open(watching)
		}
		workers.Go(func() {
			h.follow(watching, w, err, l.fileConfig.FileWatchRetrySeconds, updates, rebuild)
		})
	}
	for ctx.Err() == nil {
		ix := fileindex.New(l.home, rules)
		l.indexing.Store(true)
		if l.index.Load() == nil {
			l.index.Store(ix)
		}
		start := time.Now()
		err := ix.BuildWatching(ctx, watch)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.Printf("file index: %v", err)
		}
		roots := ix.Roots()
		if runtime.GOOS == "darwin" {
			watches[home].trackMissing(rules.Include, roots, discover)
		}
		for root, h := range watches {
			if !slices.Contains(roots, root) {
				h.cancel()
				delete(watches, root)
			}
		}
		log.Printf("file index: %d entries in %v", ix.Len(), time.Since(start).Round(time.Millisecond))
		l.index.Store(ix)
		l.indexing.Store(false)
		l.filesChanged(true)
		debug.FreeOSMemory()
		expiry := time.NewTimer(time.Duration(l.fileConfig.FileRebuildMinutes) * time.Minute)
	listen:
		for {
			var dirs []string
			select {
			case <-ctx.Done():
				expiry.Stop()
				return
			case <-expiry.C:
				break listen
			case <-rebuild:
				expiry.Stop()
				break listen
			case <-discover:
				if !l.newFileRoots(rules.Include, roots) {
					continue
				}
				expiry.Stop()
				break listen
			case <-resume:
				for _, h := range watches {
					select {
					case h.wake <- struct{}{}: // retry a disconnected watch now
					default:
					}
				}
				if l.newFileRoots(rules.Include, roots) {
					expiry.Stop()
					break listen
				}
				dirs = append(dirs, roots...)
				for _, dir := range l.fileConfig.FileResumePaths {
					dirs = append(dirs, filepath.Join(l.home, dir))
				}
			case dirs = <-updates:
			}
			if ix.RefreshBatch(ctx, dirs) && ctx.Err() == nil {
				l.filesChanged(true)
			}
		}
	}
}

// MyGo folds simultaneous hints into their shallowest ancestor. The filter
// sees individual directory paths before that fold. Retain them only for the
// batch: a rename deep below a hint need not change its ancestor's mtime.
type fileHints struct {
	root          string
	cancel        context.CancelFunc
	wake          chan struct{}
	filter        *fileindex.Index
	mu            sync.Mutex
	pending       map[string]bool
	ancestor      string
	unmatched     map[string]bool
	missing       atomic.Pointer[missingRoots]
	fallbackPaths []string
	limited       map[string]bool
}

// FSEvents covers excluded ancestors. Keep them excluded and only discover
// paths from this session's rules, including account folders after opt-in.
type missingRoots struct {
	paths    []string
	accounts []accountFolders
	check    chan<- struct{}
}

type accountFolders struct {
	base, suffix string
	watched      map[string]bool
}

func (h *fileHints) trackMissing(patterns, roots []string, check chan<- struct{}) {
	missing := &missingRoots{check: check}
	for _, p := range patterns {
		if base, suffix, ok := strings.Cut(p, "/*/"); ok {
			g := accountFolders{base, suffix, make(map[string]bool)}
			prefix := filepath.ToSlash(filepath.Join(h.root, base)) + "/"
			for _, root := range roots {
				if rel, ok := strings.CutPrefix(filepath.ToSlash(root), prefix); ok {
					if account, rest, _ := strings.Cut(rel, "/"); rest == suffix {
						g.watched[account] = true
					}
				}
			}
			missing.accounts = append(missing.accounts, g)
		} else if !strings.ContainsAny(p, "*?[") && !slices.Contains(roots, filepath.Join(h.root, p)) {
			missing.paths = append(missing.paths, p)
		}
	}
	if len(missing.paths)+len(missing.accounts) == 0 {
		missing = nil
	}
	h.missing.Store(missing)
}

// A populated ancestor moved into place only hints its parent. Match either
// direction at directory boundaries without allocating prefixes per notice.
func sameWatchBranch(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	tail, ok := strings.CutPrefix(b, a)
	return ok && (tail == "" || tail[0] == '/')
}

func (m *missingRoots) matches(p string) bool {
	for _, root := range m.paths {
		if sameWatchBranch(p, root) {
			return true
		}
	}
	for _, g := range m.accounts {
		if p == g.base {
			return true
		}
		if len(p) > len(g.base) && sameWatchBranch(p, g.base) {
			account, rest, _ := strings.Cut(p[len(g.base)+1:], "/")
			if !g.watched[account] && (rest == "" || sameWatchBranch(rest, g.suffix)) {
				return true
			}
		}
	}
	return false
}

func (h *fileHints) open(ctx context.Context) (*mygo.FileWatcher, error) {
	h.pending = nil
	w, err := mygo.WatchFiles(ctx, h.root, mygo.FileWatchOptions{
		Recursive: true, HintsOnly: true, Ignore: h.ignore,
	})
	// Linux enumerates all watched folders during enrollment. They aren't
	// changes, and the upcoming scan already covers them.
	h.mu.Lock()
	h.pending = make(map[string]bool)
	h.ancestor = ""
	h.unmatched = nil
	h.mu.Unlock()
	return w, err
}

// Called only after enrollment failed or the previous watcher has stopped.
// Keep retries bounded for the rest of this indexing session.
func (h *fileHints) limitWatch(err error) bool {
	if !errors.Is(err, mygo.ErrWatchLimit) || len(h.fallbackPaths) == 0 || h.limited != nil {
		return false
	}
	h.limited = make(map[string]bool)
	for _, dir := range h.fallbackPaths {
		for p := filepath.ToSlash(filepath.Clean(dir)); p != "."; p = path.Dir(p) {
			h.limited[p] = true
		}
	}
	log.Printf("file index: %v, limiting live updates to direct entries of %s and %v (including ancestors) until indexing restarts", err, h.root, h.fallbackPaths)
	return true
}

func (h *fileHints) ignore(p string, isDir bool) bool {
	if !isDir || p == "." {
		return false
	}
	if h.limited != nil && !h.limited[p] {
		return true
	}
	if h.filter.Skipped(p) {
		if missing := h.missing.Load(); missing != nil && missing.matches(p) {
			select {
			case missing.check <- struct{}{}:
			default:
			}
		}
		return true
	}
	h.mu.Lock()
	if h.pending != nil {
		// MyGo's subtree watches check each notice from its directory up
		// to the root on one goroutine. Only the first is a change. Keep
		// the chain across Next calls, which can split these callbacks.
		if p != h.ancestor {
			h.pending[p] = true
		}
		if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
			h.ancestor = path.Dir(p)
		}
	}
	h.mu.Unlock()
	return false
}

func (h *fileHints) batch(events []mygo.FileEvent) []string {
	h.mu.Lock()
	pending := h.pending
	h.pending = make(map[string]bool)
	h.mu.Unlock()
	dirs := make([]string, 0, len(events))
	hints := make(map[string]bool, len(events))
	for _, e := range events {
		if e.Op == mygo.FileHint || e.Op == mygo.FileRemove {
			hints[e.Path] = true
			dirs = append(dirs, filepath.Join(h.root, filepath.FromSlash(e.Path)))
		}
	}
	// While Next is waiting for the writer, MyGo can already be filtering
	// the following batch. Give unmatched paths that one more batch to match.
	add := func(p string) bool {
		for parent := p; ; parent = path.Dir(parent) {
			if hints[parent] {
				if p != parent {
					dir := filepath.Join(h.root, filepath.FromSlash(p))
					// On Linux MyGo calls Ignore before checking whether a
					// new watch candidate is a directory. Its parent hint
					// already covers ordinary files and removed entries.
					if runtime.GOOS == "linux" {
						if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
							return true
						}
					}
					dirs = append(dirs, dir)
				}
				return true
			}
			if parent == "." {
				return false
			}
		}
	}
	for p := range h.unmatched {
		if !pending[p] {
			add(p)
		}
	}
	h.unmatched = nil
	for p := range pending {
		if !add(p) {
			if h.unmatched == nil {
				h.unmatched = make(map[string]bool)
			}
			h.unmatched[p] = true
		}
	}
	return dirs
}

func (h *fileHints) follow(ctx context.Context, w *mygo.FileWatcher, err error, retry []int, updates chan<- []string, rebuild chan<- struct{}) {
	attempt := 0
	for {
		if err == nil {
			for ctx.Err() == nil {
				var events []mygo.FileEvent
				events, err = w.Next(ctx)
				if err != nil {
					break
				}
				attempt = 0
				select {
				case updates <- h.batch(events):
				case <-ctx.Done():
				}
			}
			w.Close()
			<-w.Done()
		}
		if ctx.Err() != nil {
			return
		}
		h.limitWatch(err)
		delay := time.Duration(retry[attempt]) * time.Second
		log.Printf("file index: watch %s: %v; retry in %s", h.root, err, delay)
		attempt = min(attempt+1, len(retry)-1)
		select {
		case <-ctx.Done():
			return
		case <-h.wake:
		case <-time.After(delay):
		}
		w, err = h.open(ctx)
		if err == nil {
			// The gap can contain arbitrary nested changes. Reconcile only
			// after re-enrollment; a failed retry never scans the home tree.
			select {
			case rebuild <- struct{}{}:
			default:
			}
		}
	}
}
