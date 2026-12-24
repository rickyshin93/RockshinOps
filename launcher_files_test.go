package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"rockshinops/internal/fileindex"
)

func writeDownload(t *testing.T, name string) {
	t.Helper()
	if err := os.WriteFile(name, nil, 0600); err != nil {
		t.Fatal(err)
	}
}

func waitForLauncherFile(t *testing.T, l *launcher, query, path string) {
	t.Helper()
	start := time.Now()
	for {
		got, _ := l.query(query)
		if len(got) == 1 && got[0].Path == path || path == "" && len(got) == 0 {
			if path != "" {
				path, _ = filepath.Rel(l.home, path)
			}
			t.Logf("%s → %q in %v", query, path, time.Since(start))
			return
		}
		if time.Since(start) > 4*time.Second {
			t.Fatalf("%s: got %+v, want %q", query, got, path)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestLauncherLiveDownloads(t *testing.T) {
	cfg, home := launcherPrivacyFixture(t)
	dir := filepath.Join(home, "Downloads", "Reports")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	l := &launcher{home: home, fileConfig: cfg.Launcher}
	l.startIndexing()
	t.Cleanup(l.stopIndexing)
	waitLauncherIndex(t, l)
	part := filepath.Join(dir, "quartz.pdf.crdownload")
	final := filepath.Join(dir, "quartz.pdf")
	writeDownload(t, part)
	waitForLauncherFile(t, l, "quartz", part)
	if err := os.Rename(part, final); err != nil {
		t.Fatal(err)
	}
	// MyGo can fold a concurrent home-directory change and a deep rename
	// into one hint for ".". The parent of Reports has not changed.
	writeDownload(t, filepath.Join(home, "unrelated"))
	waitForLauncherFile(t, l, "quartz", final)
	moved := filepath.Join(home, "Documents", "quartz.pdf")
	if err := os.Rename(final, moved); err != nil {
		t.Fatal(err)
	}
	waitForLauncherFile(t, l, "quartz", moved)
	if err := os.Remove(moved); err != nil {
		t.Fatal(err)
	}
	waitForLauncherFile(t, l, "quartz", "")
}

func TestLauncherLiveExtractionAndIncludedFiles(t *testing.T) {
	cfg, home := launcherPrivacyFixture(t)
	cfg.Launcher.Files[runtime.GOOS] = cfg.Launcher.Files["darwin"]
	l := &launcher{home: home, fileConfig: cfg.Launcher}
	l.startIndexing()
	t.Cleanup(l.stopIndexing)
	waitLauncherIndex(t, l)
	ix := l.index.Load()
	before := ix.Len()
	bundle := filepath.Join(home, "Downloads", "Extracted")
	for i := range 32 {
		dir := filepath.Join(bundle, fmt.Sprintf("folder-%02d", i))
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for j := range 32 {
			writeDownload(t, filepath.Join(dir, fmt.Sprintf("archive-%02d-%02d.txt", i, j)))
		}
	}
	waitForLauncherFile(t, l, "archive-31-31", filepath.Join(bundle, "folder-31", "archive-31-31.txt"))
	cloud := filepath.Join(home, "Library/Mobile Documents/com~apple~CloudDocs/cloud-finish.txt")
	writeDownload(t, cloud)
	writeDownload(t, filepath.Join(home, "Library/Containers/com.tencent.xinWeChat/Data/Documents/xwechat_files/user/msg/file/private-new.txt"))
	waitForLauncherFile(t, l, "cloud-finish", cloud)
	if got, want := ix.Len(), before+2+32+1024+1; got != want || ix != l.index.Load() {
		t.Fatalf("incremental extraction: got %d entries, want %d with the same index", got, want)
	}
	if err := os.Rename(bundle, filepath.Join(home, "Library", "Archived")); err != nil {
		t.Fatal(err)
	}
	waitForLauncherFile(t, l, "archive-31-31", "")
	if ix.Len() != before+2 {
		t.Fatalf("stale entries or private files after moving out: %d", ix.Len())
	}
}

func TestLauncherWatchRecoversMissingRoot(t *testing.T) {
	cfg, parent := launcherPrivacyFixture(t)
	home := filepath.Join(parent, "offline")
	l := &launcher{home: home, fileConfig: cfg.Launcher}
	l.startIndexing()
	t.Cleanup(l.stopIndexing)
	waitLauncherIndex(t, l)
	initial := l.index.Load()
	dir := filepath.Join(home, "deep", "changes")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	offline := filepath.Join(dir, "offline-result.pdf")
	writeDownload(t, offline)
	waitForLauncherFile(t, l, "offline-result", offline)
	if initial == l.index.Load() {
		t.Fatal("missed changes were not reconciled after reconnect")
	}
	live := filepath.Join(dir, "online-result.pdf")
	writeDownload(t, live)
	waitForLauncherFile(t, l, "online-result", live)
}

func TestLauncherWatchDisconnectAndResume(t *testing.T) {
	home := t.TempDir()
	h := &fileHints{root: home, filter: fileindex.New(home, fileindex.Rules{}), wake: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w, err := h.open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w.Close() // Next fails even though the launcher session is still active.
	updates, rebuild := make(chan []string), make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.follow(ctx, w, nil, []int{60}, updates, rebuild)
	}()
	select {
	case h.wake <- struct{}{}:
	case <-time.After(time.Second):
		t.Fatal("watcher did not enter retry")
	}
	select {
	case <-rebuild:
	case <-time.After(time.Second):
		t.Fatal("wake did not interrupt backoff")
	}
	writeDownload(t, filepath.Join(home, "after-wake.pdf"))
	select {
	case dirs := <-updates:
		if len(dirs) != 1 || dirs[0] != home {
			t.Fatalf("unexpected resumed directories: %v", dirs)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("resumed watcher lost first event")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("watcher did not stop")
	}
}

func TestLauncherWatchFailuresDoNotRebuild(t *testing.T) {
	root := filepath.Join(t.TempDir(), "offline")
	h := &fileHints{root: root, filter: fileindex.New(root, fileindex.Rules{}), wake: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w, err := h.open(ctx)
	if err == nil {
		w.Close()
		t.Fatal("offline root unexpectedly opened")
	}
	rebuild := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.follow(ctx, w, err, []int{60}, nil, rebuild)
	}()
	for range 3 {
		select {
		case h.wake <- struct{}{}:
		case <-time.After(time.Second):
			t.Fatal("watch did not return to retry after another failure")
		}
	}
	cancel()
	<-done
	if len(rebuild) != 0 {
		t.Fatal("retrying an unavailable root requested a full rebuild")
	}
}

func TestLauncherWatchLimitKeepsResumePaths(t *testing.T) {
	home := t.TempDir()
	for _, path := range []string{"Downloads/archive", "Documents", "Other/project"} {
		if err := os.MkdirAll(filepath.Join(home, path), 0700); err != nil {
			t.Fatal(err)
		}
	}
	h := &fileHints{root: home, filter: fileindex.New(home, fileindex.Rules{}), wake: make(chan struct{})}
	h.fallbackPaths = []string{"Downloads", "Documents", "Work/Inbox"}
	if h.limitWatch(os.ErrPermission) || h.limited != nil {
		t.Fatal("ordinary watch errors must keep recursive coverage")
	}
	ctx, cancel := context.WithCancel(t.Context())
	updates, rebuild := make(chan []string), make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.follow(ctx, nil, mygo.ErrWatchLimit, []int{60}, updates, rebuild)
	}()
	defer func() { cancel(); <-done }()
	select {
	case h.wake <- struct{}{}:
	case <-time.After(time.Second):
		t.Fatal("watch limit did not enter retry")
	}
	select {
	case <-rebuild:
	case <-time.After(time.Second):
		t.Fatal("watch was not restored with fewer directories")
	}
	for _, path := range []string{"Other", "Downloads2", "Downloads/archive", "Documents/cache"} {
		if !h.ignore(path, true) {
			t.Fatalf("retry enrolled %s outside its bounded coverage", path)
		}
	}
	if !h.limited["Documents"] || !h.limited["Work"] || !h.limited["Work/Inbox"] {
		t.Fatalf("missing configured paths or their ancestors: %v", h.limited)
	}
	dir := filepath.Join(home, "Downloads")
	writeDownload(t, filepath.Join(dir, "direct.pdf"))
	// FSEvents can batch earlier setup hints alongside the download.
	deadline := time.After(2 * time.Second)
	for {
		select {
		case dirs := <-updates:
			if slices.Contains(dirs, dir) {
				return
			}
		case <-deadline:
			t.Fatal("watch limit disabled new downloads")
		}
	}
}

func TestLauncherResumeDoesNotWaitForShortcutChange(t *testing.T) {
	cfg, home := launcherPrivacyFixture(t)
	l := &launcher{home: home, fileConfig: cfg.Launcher}
	l.startIndexing()
	t.Cleanup(l.stopIndexing)
	waitLauncherIndex(t, l)

	// A shortcut change holds mu while MyGo waits for the main thread.
	// The resume callback running on that thread must be able to return.
	l.mu.Lock()
	defer l.mu.Unlock()
	done := make(chan struct{})
	go func() {
		l.resumeIndexing()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("wake callback blocked behind a launcher settings change")
	}
}

func TestLauncherResumeDiscoversNewIncludedRoot(t *testing.T) {
	checkNewLauncherRoot(t, true)
}

func TestLauncherLiveDiscoversNewIncludedRoot(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS iCloud Drive integration")
	}
	checkNewLauncherRoot(t, false)
}

func TestLauncherLiveDiscoversMovedCloudParent(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS iCloud Drive integration")
	}
	cfg, home := launcherPrivacyFixture(t)
	parent := filepath.Join(home, "Library", "Mobile Documents")
	offline := filepath.Join(home, "Library", "offline")
	if err := os.Rename(parent, offline); err != nil {
		t.Fatal(err)
	}
	l := &launcher{home: home, fileConfig: cfg.Launcher}
	l.startIndexing()
	t.Cleanup(l.stopIndexing)
	waitLauncherIndex(t, l)
	// Moving the populated parent emits only a hint for Library.
	if err := os.Rename(offline, parent); err != nil {
		t.Fatal(err)
	}
	waitForLauncherFile(t, l, "cloud-report", filepath.Join(parent, "com~apple~CloudDocs", "cloud-report.txt"))
}

func TestLauncherLiveDiscoversWeChatDownloadsAfterOptIn(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS WeChat integration")
	}
	cfg, home := launcherPrivacyFixture(t)
	l := &launcher{home: home, fileConfig: cfg.Launcher, prefs: launcherPrefs{Enabled: true, Files: true}}
	if err := l.setWeChat(true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.stopIndexing)
	waitLauncherIndex(t, l)
	dir := filepath.Join(home, "Library/Containers/com.tencent.xinWeChat/Data/Documents/xwechat_files/second/msg/file")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "freshchat.pdf")
	writeDownload(t, file)
	waitForLauncherFile(t, l, "freshchat", file)
	if err := l.setWeChat(false); err != nil {
		t.Fatal(err)
	}
	waitLauncherIndex(t, l)
	waitForLauncherFile(t, l, "freshchat", "")
}

func TestLauncherWatchOnlyDiscoversMissingAccounts(t *testing.T) {
	home := t.TempDir()
	h := &fileHints{root: home, filter: fileindex.New(home, fileindex.Rules{SkipPaths: []string{"Library"}})}
	discover := make(chan struct{}, 1)
	h.trackMissing([]string{"Library/accounts/*/msg/file"}, []string{home, filepath.Join(home, "Library/accounts/known/msg/file")}, discover)
	for _, path := range []string{"Library", "Library/accounts/known/msg/file/2026", "Library/accounts/known/msg", "Library/accounts/new/cache", "Library/accounts/new/msg/video"} {
		if !h.ignore(path, true) || len(discover) != 0 {
			t.Fatalf("unnecessary discovery for %s", path)
		}
	}
	for _, path := range []string{"Library/accounts", "Library/accounts/new", "Library/accounts/new/msg", "Library/accounts/new/msg/file/2026"} {
		if !h.ignore(path, true) || len(discover) != 1 {
			t.Fatalf("missed new download directory for %s", path)
		}
		<-discover
	}
}

func checkNewLauncherRoot(t *testing.T, wake bool) {
	t.Helper()
	cfg, home := launcherPrivacyFixture(t)
	cfg.Launcher.Files[runtime.GOOS] = cfg.Launcher.Files["darwin"]
	dir := filepath.Join(home, "Library/Mobile Documents/com~apple~CloudDocs")
	if err := os.Rename(dir, filepath.Join(home, "Library", "offline")); err != nil {
		t.Fatal(err)
	}
	l := &launcher{home: home, fileConfig: cfg.Launcher}
	l.startIndexing()
	t.Cleanup(l.stopIndexing)
	waitLauncherIndex(t, l)

	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "awakened-cloud-file.pdf")
	writeDownload(t, file)
	if wake {
		l.resumeIndexing()
	}
	waitForLauncherFile(t, l, "awakened-cloud-file", file)
	ix := l.index.Load()
	next := filepath.Join(dir, "next-download.pdf")
	writeDownload(t, next)
	waitForLauncherFile(t, l, "next-download", next)
	if l.index.Load() != ix {
		t.Fatal("ordinary changes under the recovered root triggered another rebuild")
	}
	if private, _ := l.query("private-report"); len(private) != 0 {
		t.Fatalf("resume indexed private containers: %+v", private)
	}
}

func TestLauncherWatchDistinguishesAncestorChecks(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("only recursive subtree watches walk each notice up to the root")
	}
	root := t.TempDir()
	h := &fileHints{root: root, filter: fileindex.New(root, fileindex.Rules{}), pending: make(map[string]bool)}
	batch := func(path string) []string {
		return h.batch([]mygo.FileEvent{{Op: mygo.FileHint, Path: path}})
	}
	h.ignore("Downloads/reports", true)
	h.ignore("Downloads", true) // MyGo checks each ancestor of reports.
	batch("Downloads/reports")
	if dirs := batch("."); len(dirs) != 1 {
		t.Fatalf("a later home change rescanned ancestors: %v", dirs)
	}
	h.ignore("Downloads/reports", true)
	batch("Documents") // Next can run between two filter callbacks.
	h.ignore("Downloads", true)
	if dirs := batch("."); len(dirs) != 2 || dirs[1] != filepath.Join(root, "Downloads", "reports") {
		t.Fatalf("lost a concurrent deep change or replayed its ancestor: %v", dirs)
	}
	h.ignore("Downloads/reports", true)
	h.ignore("Downloads", true)
	h.ignore("Downloads", true) // independent event directly in Downloads
	batch("Downloads/reports")
	if dirs := batch("."); len(dirs) != 2 || dirs[1] != filepath.Join(root, "Downloads") {
		t.Fatalf("lost an actual parent change from the next batch: %v", dirs)
	}
}

func TestLauncherWatchCoalescedBatches(t *testing.T) {
	cfg, home := launcherPrivacyFixture(t)
	if err := os.MkdirAll(filepath.Join(home, "Downloads", "reports"), 0700); err != nil {
		t.Fatal(err)
	}
	h := &fileHints{root: home, filter: fileindex.New(home, cfg.Launcher.Files["darwin"]), pending: make(map[string]bool)}
	discover := make(chan struct{}, 1)
	h.trackMissing(cfg.Launcher.Files["darwin"].Include, nil, discover)
	for _, path := range []string{"Library/Containers/private", "Library/Mobile", "Library/Mobile Documents/com~apple~CloudDocsBackup", "Downloads/pkg/node_modules/child"} {
		if !h.ignore(path, true) {
			t.Fatalf("recorded excluded path %s", path)
		}
	}
	if len(discover) != 0 {
		t.Fatal("unrelated excluded changes triggered a cloud discovery check")
	}
	for range 1000 {
		h.ignore("Downloads/reports", true)
	}
	if runtime.GOOS == "linux" {
		h.ignore("Documents/public-report.txt", true)
		h.ignore("Downloads/renamed.part", true)
	}
	batch := func(path string) []string {
		return h.batch([]mygo.FileEvent{{Op: mygo.FileHint, Path: path}})
	}
	if dirs := batch("Documents"); len(dirs) != 1 {
		t.Fatalf("unrelated batch: %v", dirs)
	}
	if dirs := batch("."); len(dirs) != 2 || dirs[1] != filepath.Join(home, "Downloads/reports") {
		t.Fatalf("lost or duplicated deep hint: %v", dirs)
	}
	if dirs := batch("."); len(dirs) != 1 {
		t.Fatalf("replayed stale hints: %v", dirs)
	}
}
