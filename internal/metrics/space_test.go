package metrics

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func writeSize(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestSpaceScanMeasuresEachFileOnceWithoutFollowingLinks(t *testing.T) {
	root := t.TempDir()
	writeSize(t, filepath.Join(root, "big", "video"), 3_000_000)
	writeSize(t, filepath.Join(root, "big", "small"), 10)
	writeSize(t, filepath.Join(root, "skipped", "data"), 2_000_000)
	outside := t.TempDir()
	writeSize(t, filepath.Join(outside, "elsewhere"), 4_000_000)
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		writeSize(t, filepath.Join(root, "pair", "a"), 1_200_000)
		if err := os.Link(filepath.Join(root, "pair", "a"), filepath.Join(root, "pair", "b")); err != nil {
			t.Fatal(err)
		}
		// Sparse files only occupy the blocks that were written.
		sparse, err := os.Create(filepath.Join(root, "sparse"))
		if err != nil {
			t.Fatal(err)
		}
		if err := sparse.Truncate(500_000_000); err != nil {
			t.Fatal(err)
		}
		sparse.Close()
	}
	var progress SpaceProgress
	tree, err := ScanSpaceTree(context.Background(), root, []string{filepath.Join(root, "skipped")}, &progress)
	if err != nil {
		t.Fatal(err)
	}
	want := int64(3_000_000)
	if runtime.GOOS != "windows" {
		want += 1_200_000
	}
	if tree.Bytes() < want || tree.Bytes() > want+200_000 {
		t.Fatalf("total %d counted links, sparse or skipped data", tree.Bytes())
	}
	listing, err := tree.Listing(root, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(listing.Children) == 0 || listing.Children[0].Name != "big" || !listing.Children[0].Directory {
		t.Fatalf("largest child should be big: %+v", listing.Children)
	}
	for _, child := range listing.Children {
		if child.Name == "link" || child.Name == "skipped" {
			t.Fatalf("unexpected child %+v", child)
		}
	}
	inner, err := tree.Listing(filepath.Join(root, "big"), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(inner.Children) != 2 || inner.Children[0].Name != "video" || !inner.Children[1].Other || inner.Children[1].Files != 1 {
		t.Fatalf("small files should be grouped after large ones: %+v", inner.Children)
	}
	if len(inner.Ancestors) != 1 || inner.Ancestors[0].Path != root {
		t.Fatalf("unexpected breadcrumb: %+v", inner.Ancestors)
	}
	wantFiles := int64(2)
	if runtime.GOOS != "windows" {
		wantFiles++
	}
	if progress.Files.Load() < wantFiles || progress.Bytes.Load() < 3_000_000 {
		t.Fatalf("progress not reported: %d files %d bytes", progress.Files.Load(), progress.Bytes.Load())
	}
	if largest := tree.Largest(5, ""); len(largest) == 0 || largest[0].Name != "video" {
		t.Fatalf("largest files: %+v", largest)
	}
}

func TestSpaceScanRejectsNonDirectoryRoot(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	writeSize(t, file, 12)
	if tree, err := ScanSpaceTree(context.Background(), file, nil, &SpaceProgress{}); err == nil || tree != nil {
		t.Fatalf("a regular file cannot be a volume root: %+v, %v", tree, err)
	}
}

func TestSpaceTreeMoveAndClearKeepTotals(t *testing.T) {
	root := t.TempDir()
	writeSize(t, filepath.Join(root, "work", "cache", "blob"), 2_000_000)
	writeSize(t, filepath.Join(root, "trash", "old"), 1_500_000)
	tree, err := ScanSpaceTree(context.Background(), root, nil, &SpaceProgress{})
	if err != nil {
		t.Fatal(err)
	}
	before := tree.Bytes()
	cache, trash := filepath.Join(root, "work", "cache"), filepath.Join(root, "trash")
	if !tree.Move(cache, filepath.Join(trash, "cache")) {
		t.Fatal("move failed")
	}
	if tree.Bytes() != before {
		t.Fatalf("moving into trash changed the total: %d → %d", before, tree.Bytes())
	}
	if work, _ := tree.Find(filepath.Join(root, "work")); work.Bytes != 0 {
		t.Fatalf("source folder still counts moved item: %+v", work)
	}
	if moved, ok := tree.Find(filepath.Join(trash, "cache")); !ok || moved.Bytes < 2_000_000 {
		t.Fatalf("moved item missing from trash: %+v", moved)
	}
	if largest := tree.Largest(5, trash); len(largest) != 0 {
		t.Fatalf("trash contents listed as large files: %+v", largest)
	}
	tree.Clear(trash)
	if entry, _ := tree.Find(trash); entry.Bytes != 0 || tree.Bytes() >= before-3_000_000 {
		t.Fatalf("clearing trash kept bytes: %+v total %d", entry, tree.Bytes())
	}
}

func TestSpaceMoveIntoSmallConfiguredTrashKeepsTotalsAndSorting(t *testing.T) {
	root := t.TempDir()
	work, trash := filepath.Join(root, "work"), filepath.Join(root, "home", "me", ".Trash")
	file := filepath.Join(work, "report")
	writeSize(t, file, 4_000_000)
	writeSize(t, filepath.Join(trash, "report"), 10)
	writeSize(t, filepath.Join(root, "spare", "blob"), 2_000_000)
	tree, err := ScanSpaceTree(context.Background(), root, nil, &SpaceProgress{}, trash)
	if err != nil {
		t.Fatal(err)
	}
	if entry, ok := tree.Find(trash); !ok || entry.Files != 1 {
		t.Fatalf("small configured Trash must be retained: %+v", entry)
	}
	before := tree.Bytes()
	actual := filepath.Join(trash, "report 2")
	if !tree.Move(file, actual) || tree.Bytes() != before {
		t.Fatalf("move changed the volume total: before %d, after %d", before, tree.Bytes())
	}
	if _, ok := tree.Find(actual); !ok {
		t.Fatal("moved item missing under actual destination name")
	}
	if listing, err := tree.Listing(root, 1); err != nil || len(listing.Children) == 0 || listing.Children[0].Name != "home" {
		t.Fatalf("largest folder must reflect the move: %+v, %v", listing, err)
	}
	tree.Clear(trash)
	if listing, err := tree.Listing(root, 1); err != nil || len(listing.Children) == 0 || listing.Children[0].Name != "spare" {
		t.Fatalf("largest folder must reflect emptying Trash: %+v, %v", listing, err)
	}
}

func TestSpaceScanStopsWhenCancelled(t *testing.T) {
	root := t.TempDir()
	writeSize(t, filepath.Join(root, "a", "b"), 10)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ScanSpaceTree(ctx, root, nil, &SpaceProgress{}); err == nil {
		t.Fatal("cancelled scan returned a tree")
	}
}

func BenchmarkScanSpaceTree(b *testing.B) {
	root := b.TempDir()
	payload := make([]byte, 128)
	for i := range 100 {
		dir := filepath.Join(root, fmt.Sprintf("folder-%03d", i))
		if err := os.Mkdir(dir, 0o700); err != nil {
			b.Fatal(err)
		}
		for j := range 50 {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("file-%03d.dat", j)), payload, 0o600); err != nil {
				b.Fatal(err)
			}
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		var progress SpaceProgress
		tree, err := ScanSpaceTree(context.Background(), root, nil, &progress)
		if err != nil || tree.Files() != 5000 {
			b.Fatalf("scan: %v files=%d", err, tree.Files())
		}
	}
}
