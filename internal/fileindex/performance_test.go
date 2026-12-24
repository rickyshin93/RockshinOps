package fileindex

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func BenchmarkBuild(b *testing.B) {
	root := b.TempDir()
	for i := range 100 {
		dir := filepath.Join(root, fmt.Sprintf("folder-%03d", i))
		if err := os.Mkdir(dir, 0o700); err != nil {
			b.Fatal(err)
		}
		for j := range 50 {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("report-%03d.txt", j)), nil, 0o600); err != nil {
				b.Fatal(err)
			}
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		ix := New(root, Rules{})
		if err := ix.Build(context.Background()); err != nil {
			b.Fatal(err)
		}
	}
}

func benchmarkDownloads(b *testing.B) (*Index, string) {
	b.Helper()
	root := b.TempDir()
	dir := filepath.Join(root, "Downloads")
	if err := os.Mkdir(dir, 0700); err != nil {
		b.Fatal(err)
	}
	for i := range 5000 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("report-%04d.pdf", i)), nil, 0600); err != nil {
			b.Fatal(err)
		}
	}
	ix := New(root, Rules{})
	if err := ix.Build(b.Context()); err != nil {
		b.Fatal(err)
	}
	return ix, dir
}

func BenchmarkRefreshDownloads(b *testing.B) {
	ix, dir := benchmarkDownloads(b)
	b.ReportAllocs()
	for b.Loop() {
		ix.Refresh(dir)
	}
}

func BenchmarkRefreshRenameDownloads(b *testing.B) {
	ix, dir := benchmarkDownloads(b)
	from, to := filepath.Join(dir, "invoice.pdf.crdownload"), filepath.Join(dir, "invoice.pdf")
	if err := os.WriteFile(from, nil, 0600); err != nil {
		b.Fatal(err)
	}
	ix.Refresh(dir)
	b.ReportAllocs()
	for b.Loop() {
		if err := os.Rename(from, to); err != nil {
			b.Fatal(err)
		}
		ix.Refresh(dir)
		from, to = to, from
	}
}

func BenchmarkNameCompaction(b *testing.B) {
	source := &Index{spelledAt: map[int32]spelledSpan{}}
	source.add(-1, "", 0, flagDir|flagHidden)
	for i := range 200000 {
		name := fmt.Sprintf("report-%05d.txt", i%80000)
		if i%8 == 0 {
			name = strings.ToUpper(name)
		}
		source.add(0, name, 0, 0)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		ix := &Index{entries: slices.Clone(source.entries), names: bytes.Clone(source.names)}
		b.StartTimer()
		ix.compactNames()
	}
}

func BenchmarkSearch(b *testing.B) {
	ix := &Index{root: "/root", spelledAt: map[int32]spelledSpan{}}
	ix.add(-1, "", 0, flagDir|flagHidden)
	for i := range 200000 {
		name := fmt.Sprintf("report-%05d.txt", i%80000)
		if i%8 == 0 {
			name = strings.ToUpper(name)
		}
		ix.add(0, name, 1700000000+uint32(i%86400), 0)
	}
	ix.compactNames()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if len(ix.Search("report-00123", 20)) == 0 {
			b.Fatal("expected matches")
		}
	}
}

func BenchmarkRefreshNestedDownloads(b *testing.B) {
	root := b.TempDir()
	dir := filepath.Join(root, "Downloads")
	if err := os.Mkdir(dir, 0700); err != nil {
		b.Fatal(err)
	}
	for i := range 5000 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("report-%04d.pdf", i)), nil, 0600); err != nil {
			b.Fatal(err)
		}
	}
	dirs := make([]string, 128)
	for i := range dirs {
		dirs[i] = filepath.Join(dir, "unpacked", fmt.Sprintf("folder-%03d", i))
		if err := os.MkdirAll(dirs[i], 0700); err != nil {
			b.Fatal(err)
		}
	}
	ix := New(root, Rules{})
	if err := ix.Build(b.Context()); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if ix.RefreshBatch(b.Context(), dirs) {
			b.Fatal("unexpected change")
		}
	}
}
