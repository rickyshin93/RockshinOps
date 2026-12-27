package fileindex

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const wechat = "Library/Containers/com.tencent.xinWeChat/Data/Documents/xwechat_files/u1/msg/file"

func TestListPreservesTimestampPrecision(t *testing.T) {
	root := t.TempDir()
	modified := time.Now().Add(-time.Hour)
	write(t, filepath.Join(root, "report.txt"), modified)
	out, err := list(root)
	items := out.items
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].mod != uint32(modified.Unix()) {
		t.Fatalf("expected timestamp %d, got %+v", modified.Unix(), items)
	}
}

var testRules = Rules{
	SkipNames: []string{"node_modules", ".git"},
	SkipPaths: []string{"Library"},
	Include:   []string{"Library/Containers/com.tencent.xinWeChat/Data/Documents/xwechat_files/*/msg/file"},
}

func fixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	now := time.Now()
	for path, age := range map[string]time.Duration{
		"Documents/作业/outputs/x/第一题复核成绩.xlsx":                time.Minute,
		"Documents/作业/outputs/x/第一题复核成绩.xlsx.inspect.ndjson": 2 * time.Minute,
		wechat + "/2026-11/第一题复核成绩.xlsx":                     3 * time.Minute,
		"Library/Caches/junk/第一题复核成绩.xlsx":                   time.Minute,
		"project/node_modules/pkg/第一题复核成绩.js":                time.Minute,
		"project/STATUS.md":            time.Hour,
		"old/STATUS.md":                2 * 365 * 24 * time.Hour,
		".codex/worktrees/r/STATUS.md": time.Minute,
		".zshrc":                       24 * time.Hour,
	} {
		write(t, filepath.Join(root, path), now.Add(-age))
	}
	return root
}

func write(t *testing.T, path string, mod time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func built(t *testing.T, root string) *Index {
	t.Helper()
	ix := New(root, testRules)
	if err := ix.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	return ix
}

func paths(root string, matches []Match) []string {
	out := make([]string, len(matches))
	for i, m := range matches {
		out[i], _ = filepath.Rel(root, m.Path)
		out[i] = filepath.ToSlash(out[i])
	}
	return out
}

func TestSearchRanksAndScopes(t *testing.T) {
	root := fixture(t)
	ix := built(t, root)

	got := paths(root, ix.Search("复核成绩", 10))
	want := []string{
		"Documents/作业/outputs/x/第一题复核成绩.xlsx",
		wechat + "/2026-11/第一题复核成绩.xlsx",
		"Documents/作业/outputs/x/第一题复核成绩.xlsx.inspect.ndjson",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("复核成绩:\n got %q\nwant %q", got, want)
	}
	if got := paths(root, ix.Search("第一题", 1)); !slices.Equal(got, want[:1]) {
		t.Errorf("第一题: %q", got)
	}
	// Recent first, but copies inside hidden folders (tool caches, worktrees) come last.
	if got := paths(root, ix.Search("status", 10)); !slices.Equal(got, []string{"project/STATUS.md", "old/STATUS.md", ".codex/worktrees/r/STATUS.md"}) {
		t.Errorf("status: %q", got)
	}
	if got := paths(root, ix.Search("zshrc", 10)); !slices.Equal(got, []string{".zshrc"}) {
		t.Errorf("hidden files themselves are found: %q", got)
	}
	// Earlier words narrow by the folders above the name, including the app folders of included places.
	if got := paths(root, ix.Search("作业 复核", 10)); !slices.Equal(got, []string{want[0], want[2]}) {
		t.Errorf("作业 复核: %q", got)
	}
	if got := paths(root, ix.Search("fhcj", 10)); !slices.Equal(got, want) {
		t.Errorf("pinyin initials: %q", got)
	}
	if got := paths(root, ix.Search("zuoye diyi", 10)); !slices.Equal(got, []string{want[0], want[2]}) {
		t.Errorf("pinyin folder words: %q", got)
	}
	if got := paths(root, ix.Search("wechat 复核", 10)); !slices.Equal(got, want[1:2]) {
		t.Errorf("wechat 复核: %q", got)
	}
	// The folders leading to an included place are not results themselves.
	for _, q := range []string{"library", "containers", "caches", "node_modules", "pkg"} {
		if got := ix.Search(q, 10); len(got) != 0 {
			t.Errorf("%s: %q", q, paths(root, got))
		}
	}
	if got := ix.Search("  ", 10); len(got) != 0 {
		t.Errorf("blank query: %q", paths(root, got))
	}
}

func TestRefreshFollowsChanges(t *testing.T) {
	root := fixture(t)
	ix := built(t, root)
	before := ix.Len()

	write(t, filepath.Join(root, "project", "新建报告.docx"), time.Now())
	ix.Refresh(filepath.Join(root, "project"))
	if got := paths(root, ix.Search("新建报告", 10)); !slices.Equal(got, []string{"project/新建报告.docx"}) {
		t.Errorf("new file: %q", got)
	}

	// A hint below folders the index has not seen yet refreshes the nearest known one.
	write(t, filepath.Join(root, "project", "a", "b", "deep.txt"), time.Now())
	ix.Refresh(filepath.Join(root, "project", "a", "b"))
	if got := paths(root, ix.Search("deep", 10)); !slices.Equal(got, []string{"project/a/b/deep.txt"}) {
		t.Errorf("new folders: %q", got)
	}

	if err := os.RemoveAll(filepath.Join(root, "old")); err != nil {
		t.Fatal(err)
	}
	ix.Refresh(root)
	if got := paths(root, ix.Search("status", 10)); !slices.Equal(got, []string{"project/STATUS.md", ".codex/worktrees/r/STATUS.md"}) {
		t.Errorf("removed folder: %q", got)
	}
	// Refreshing the root keeps the included place and still skips the rest of Library.
	if got := paths(root, ix.Search("wechat 复核", 10)); len(got) != 1 {
		t.Errorf("included place lost: %q", got)
	}
	if got := ix.Search("caches", 10); len(got) != 0 {
		t.Errorf("skipped folder indexed: %q", paths(root, got))
	}

	write(t, filepath.Join(root, wechat, "2026-11", "合同.pdf"), time.Now())
	ix.Refresh(filepath.Join(root, wechat, "2026-11"))
	if got := paths(root, ix.Search("合同", 10)); len(got) != 1 || !strings.HasPrefix(got[0], wechat) {
		t.Errorf("included place refresh: %q", got)
	}
	// new file + a + b + deep.txt + 合同.pdf - (old + old/STATUS.md)
	if got := ix.Len(); got != before+3 {
		t.Errorf("entries %d, want %d", got, before+3)
	}
}

func TestRefreshKeepsExcludedFilesOutsideIncludedFolders(t *testing.T) {
	root := t.TempDir()
	cloud := filepath.Join(root, "Library", "Cloud")
	write(t, filepath.Join(root, "Library", "excluded-report.txt"), time.Now())
	write(t, filepath.Join(cloud, "allowed-report.txt"), time.Now())
	ix := New(root, Rules{SkipPaths: []string{"Library"}, Include: []string{"Library/Cloud"}})
	if err := ix.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := ix.Search("excluded-report", 10); len(got) != 0 {
		t.Fatalf("build included an excluded item: %v", got)
	}
	ix.Refresh(root)
	write(t, filepath.Join(cloud, "new-allowed-report.txt"), time.Now())
	ix.Refresh(cloud)
	if got := ix.Search("excluded-report", 10); len(got) != 0 {
		t.Fatalf("refresh included an excluded item: %v", got)
	}
	if got := ix.Search("new-allowed-report", 10); len(got) != 1 {
		t.Fatalf("refresh should still index files in the included folder: %v", got)
	}
}

func TestRefreshRecreatedIncludedRoot(t *testing.T) {
	for _, level := range []string{wechat, filepath.Dir(wechat), "Library"} {
		t.Run(filepath.Base(level), func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, wechat)
			write(t, filepath.Join(dir, "first.txt"), time.Now())
			ix := built(t, root)
			if err := os.Rename(filepath.Join(root, level), filepath.Join(root, ".git")); err != nil {
				t.Fatal(err)
			}
			ix.Refresh(dir)
			if got := ix.Len(); got != 0 {
				t.Fatalf("removed entries remain: %d", got)
			}
			write(t, filepath.Join(dir, "second.txt"), time.Now())
			write(t, filepath.Join(filepath.Dir(dir), "outside.txt"), time.Now())
			ix.Refresh(dir)
			if got := ix.Search("second", 5); len(got) != 1 {
				t.Fatalf("missing files in recreated include: %+v", got)
			}
			if got := ix.Len(); got != 1 {
				t.Fatalf("hidden ancestors or excluded files were exposed: %d", got)
			}
		})
	}
}

func TestRefreshReplacedHiddenAncestorWithPreservedTime(t *testing.T) {
	root := t.TempDir()
	current := filepath.Join(root, "Library")
	next := filepath.Join(root, ".git", "incoming")
	mod := time.Now().Add(-time.Hour).Truncate(time.Second)
	for dir, name := range map[string]string{current: "former.txt", next: "replacement.txt"} {
		write(t, filepath.Join(dir, "Mobile Documents", "Cloud", name), mod)
		write(t, filepath.Join(dir, "Mobile Documents", "excluded.txt"), mod)
		for _, path := range []string{dir, filepath.Join(dir, "Mobile Documents"), filepath.Join(dir, "Mobile Documents", "Cloud")} {
			if err := os.Chtimes(path, mod, mod); err != nil {
				t.Fatal(err)
			}
		}
	}
	ix := New(root, Rules{SkipNames: []string{".git"}, SkipPaths: []string{"Library"}, Include: []string{"Library/Mobile Documents/Cloud"}})
	if err := ix.Build(t.Context()); err != nil {
		t.Fatal(err)
	}
	ix.Refresh(root)
	if err := os.Rename(current, filepath.Join(root, ".git", "outgoing")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, current); err != nil {
		t.Fatal(err)
	}
	ix.Refresh(root)
	if got := ix.Search("replacement", 3); len(got) != 1 || ix.Len() != 1 {
		t.Fatalf("stale or out of scope results after hidden ancestor replacement: %+v", ix.Search("txt", 3))
	}
}

func TestOverlappingIncludesIndexOnlyOneCopy(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "Library", "Cloud", "Nested", "report.txt")
	write(t, path, time.Now())
	for _, skip := range [][]string{nil, {"Library"}} {
		ix := New(root, Rules{SkipPaths: skip, Include: []string{"Library/Cloud/Nested", "Library/*", "Library/Cloud/Nested"}})
		if err := ix.Build(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := ix.Search("report.txt", 9); len(got) != 1 || got[0].Path != path {
			t.Fatalf("expected one included path: %+v", got)
		}
	}
}

func TestRefreshReplacesIndexedFolderWithFile(t *testing.T) {
	root := t.TempDir()
	folder := filepath.Join(root, "Project")
	child := filepath.Join(folder, "Nested", "draft.txt")
	write(t, child, time.Now())
	ix := New(root, Rules{})
	if err := ix.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	write(t, folder, time.Now())
	ix.Refresh(filepath.Dir(child))
	if got := ix.Search("draft.txt", 9); len(got) != 0 {
		t.Fatalf("deleted child survived: %+v", got)
	}
	if got := ix.Search("Project", 9); len(got) != 1 || got[0].Dir {
		t.Fatalf("replacement file was not recognized: %+v", got)
	}
}

func TestSearchPreservesNamesWithDifferentCaseFoldLengths(t *testing.T) {
	ix := built(t, t.TempDir())
	// Construct names directly: some filesystems normalize Unicode spellings.
	parent := ix.add(0, "ÜBER", uint32(time.Now().Unix()), flagDir)
	names := []string{"İstanbul.TXT", "Kelvin.MD", "ȺBC.txt", "复核Report.PDF", "plain.txt"}
	for _, name := range names {
		ix.add(parent, name, uint32(time.Now().Unix()), 0)
		ix.add(0, name, uint32(time.Now().Unix()), 0)
	}
	ix.compactNames()
	// Later additions grow the arenas without invalidating earlier names.
	for range 1000 {
		ix.add(0, "ExtraLongMixedCaseName.TXT", uint32(time.Now().Unix()), 0)
	}
	for _, name := range names {
		query := "über " + strings.ToLower(name)
		got := ix.Search(query, 1)
		if len(got) != 1 || got[0].Name != name || got[0].Path != filepath.Join(ix.root, "ÜBER", name) {
			t.Errorf("query %q: %#v", query, got)
		}
	}
}

func TestCountIncludesOnlySearchableEntries(t *testing.T) {
	root := t.TempDir()
	ix := built(t, root)
	if got := ix.Len(); got != 0 {
		t.Errorf("empty index reports %d entries", got)
	}
	write(t, filepath.Join(root, wechat, "report.txt"), time.Now())
	ix = built(t, root)
	if got := ix.Len(); got != 1 {
		t.Errorf("hidden ancestors counted as results: %d", got)
	}
	if err := os.Rename(filepath.Join(root, "Library"), filepath.Join(root, ".git")); err != nil {
		t.Fatal(err)
	}
	ix.Refresh(root)
	if got := ix.Len(); got != 0 {
		t.Errorf("removed tree still counted: %d", got)
	}
}

func TestIncludePatternsTreatHomeAsLiteral(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "user[1]")
	write(t, filepath.Join(root, wechat, "mine.txt"), time.Now())
	write(t, filepath.Join(base, "user1", wechat, "another-home.txt"), time.Now())
	ix := built(t, root)
	if got := ix.Search("another-home", 9); len(got) != 0 {
		t.Errorf("included a sibling home: %+v", got)
	}
	if got := ix.Search("mine.txt", 9); len(got) != 1 {
		t.Errorf("missing included file under literal home: %+v", got)
	}
}

func TestIndexSkipsRedirectedAncestors(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	write(t, filepath.Join(outside, "Nested", "outside.txt"), time.Now())
	redirect := func(path string) {
		t.Helper()
		if err := os.Symlink(outside, path); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	redirect(filepath.Join(root, "Library"))
	ix := New(root, Rules{SkipPaths: []string{"Library"}, Include: []string{"Library/Nested"}})
	if err := ix.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := ix.Search("outside", 9); len(got) != 0 || len(ix.Roots()) != 1 {
		t.Errorf("initial scan followed redirected include: %+v", got)
	}
	folder := filepath.Join(root, "Documents")
	write(t, filepath.Join(folder, "Nested", "before.txt"), time.Now())
	ix = built(t, root)
	if err := os.Rename(folder, filepath.Join(root, ".git")); err != nil {
		t.Fatal(err)
	}
	redirect(folder)
	ix.Refresh(filepath.Join(folder, "Nested"))
	if got := ix.Search("outside", 9); len(got) != 0 {
		t.Errorf("refresh followed replacement symlink: %+v", got)
	}
	if got := ix.Search("before.txt", 9); len(got) != 0 {
		t.Errorf("refresh retained removed files: %+v", got)
	}
}

func TestRefreshBatchInvalidatesNamesOnce(t *testing.T) {
	root := t.TempDir()
	ix := built(t, root)
	dir := filepath.Join(root, "Downloads")
	file := filepath.Join(dir, "invoice.pdf")
	write(t, file, time.Now())
	dirs := []string{dir, root, dir}
	if !ix.RefreshBatch(t.Context(), dirs) || ix.Len() != 2 {
		t.Fatalf("overlapping hints yielded %d entries", ix.Len())
	}
	write(t, file, time.Now().Add(time.Minute))
	if ix.RefreshBatch(t.Context(), dirs) {
		t.Fatal("content writes should not invalidate filename results")
	}
	if err := os.Rename(file, filepath.Join(dir, "final.pdf")); err != nil {
		t.Fatal(err)
	}
	if !ix.RefreshBatch(t.Context(), dirs) || ix.Len() != 2 || len(ix.Search("final", 2)) != 1 {
		t.Fatal("rename with an unchanged count was missed")
	}
	if ix.RefreshBatch(t.Context(), dirs) {
		t.Fatal("unchanged hints invalidated the results again")
	}
}

func TestRefreshBatchNestedRenameWithinSecond(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "Downloads")
	dir := filepath.Join(parent, "Archive")
	before, after := filepath.Join(dir, "invoice.pdf.crdownload"), filepath.Join(dir, "invoice.pdf")
	mod := time.Now().Add(-time.Hour).Truncate(time.Second)
	write(t, before, mod)
	setTime := func(at time.Time) time.Time {
		t.Helper()
		if err := os.Chtimes(dir, at, at); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		return info.ModTime()
	}
	initial := setTime(mod)
	ix := built(t, root)
	if err := os.Rename(before, after); err != nil {
		t.Fatal(err)
	}
	if current := setTime(mod.Add(300 * time.Millisecond)); current.Equal(initial) || current.Unix() != initial.Unix() {
		t.Skip("filesystem lacks sub-second directory timestamps")
	}
	if !ix.RefreshBatch(t.Context(), []string{parent}) {
		t.Fatal("parent hint missed a nested rename in the same second")
	}
	if _, ok := ix.Indexed(after); !ok || len(ix.Search("crdownload", 1)) != 0 {
		t.Fatal("nested download did not replace the temporary name")
	}
}

func TestRefreshReplacedDirectoryWithPreservedTime(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "Downloads")
	old := filepath.Join(parent, "Report")
	next := filepath.Join(root, ".git", "incoming")
	mod := time.Now().Add(-time.Hour).Truncate(time.Second)
	for dir, name := range map[string]string{old: "former.txt", next: "replacement.txt"} {
		write(t, filepath.Join(dir, "nested", name), mod)
		for _, path := range []string{dir, filepath.Join(dir, "nested")} {
			if err := os.Chtimes(path, mod, mod); err != nil {
				t.Fatal(err)
			}
		}
	}
	ix := built(t, root)
	if err := os.Rename(old, filepath.Join(root, ".git", "outgoing")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, old); err != nil {
		t.Fatal(err)
	}
	ix.Refresh(parent)
	if _, ok := ix.Indexed(filepath.Join(old, "nested", "replacement.txt")); !ok || len(ix.Search("former", 2)) != 0 {
		t.Fatal("same-name directory replacement left stale descendants")
	}
	if got := ix.Search("Report", 2); len(got) != 1 || !got[0].Dir || !got[0].Modified.Equal(mod) {
		t.Fatalf("directory timestamp lost: %+v", got)
	}
}
