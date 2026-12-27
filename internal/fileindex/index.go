// Package fileindex keeps the names of the files under a folder in memory
// and searches them as the user types: names, not contents, ranked by how
// well they match, how recently they changed and how deep they are.
package fileindex

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

// Rules say what is not indexed: folders with these names anywhere, folders
// at these paths relative to the root, except the places Include matches
// (globs relative to the root), which are indexed although they lie in a
// skipped folder, as received chat files and iCloud Drive lie in Library.
type Rules struct {
	SkipNames []string `json:"skipNames"`
	SkipPaths []string `json:"skipPaths"`
	Include   []string `json:"include"`
}

type Match struct {
	Path     string    `json:"path"`
	Name     string    `json:"name"`
	Dir      bool      `json:"dir"`
	Modified time.Time `json:"modified"`
	Score    int       `json:"-"` // on the scale of Score, with recency and depth applied
}

const (
	flagDir uint8 = 1 << iota
	flagDeleted
	flagHidden     // a folder leading to an included place: kept for paths, never a result
	flagFolded     // the lower-case name follows the original name in Index.names
	flagSpelled    // the name has Chinese characters, spelled out in Index.spelled
	flagSharedName // the name shares its arena offset with an earlier entry
	flagUpper      // name has ASCII A-Z and no separate folded copy
)

// entry is one file or folder; names live in shared byte arenas so a
// million entries take tens of megabytes.
type entry struct {
	parent  int32
	name    uint32
	mod     uint32 // Unix seconds for files, dirSpans index for folders
	nameLen uint16
	flags   uint8
}

type spelledSpan struct {
	off   uint32
	size  uint16
	count uint16
}

// Directory metadata stays out of the per-file entry. Direct indexing also
// keeps child lookups valid while a parallel scan appends new spans.
type dirSpan struct {
	start int32
	count int32
	mod   uint32
	dirStamp
}

// A parent hint can be the only notice for two renames in the same second.
type dirStamp struct {
	id   [8]byte
	nsec uint32
}

func (ix *Index) modified(e *entry) uint32 {
	if e.flags&flagDir != 0 {
		return ix.dirSpans[e.mod].mod
	}
	return e.mod
}

type Index struct {
	root             string
	skipNames        map[string]bool
	skipPaths        []string
	skipPathPrefixes []string
	include          []string

	mu               sync.RWMutex
	entries          []entry
	names            []byte
	dirSpans         []dirSpan
	extraChildren    map[int32][]int32
	spelledData      []byte
	spelledAt        map[int32]spelledSpan
	visible          int
	included         []string // root-relative included places found by Build
	includedPrefixes []string
}

func New(root string, rules Rules) *Index {
	ix := &Index{root: filepath.Clean(root), skipNames: map[string]bool{}, skipPaths: rules.SkipPaths, include: rules.Include}
	for _, n := range rules.SkipNames {
		ix.skipNames[n] = true
	}
	if len(rules.SkipPaths) > 0 {
		ix.skipPathPrefixes = make([]string, len(rules.SkipPaths))
		for i, p := range rules.SkipPaths {
			ix.skipPathPrefixes[i] = p + "/"
		}
	}
	return ix
}

// Len is the number of files and folders indexed.
func (ix *Index) Len() int {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return ix.visible
}

// Roots are the folders to watch: the root, and the included places, which
// a watch of the root does not enter.
func (ix *Index) Roots() []string {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	roots := []string{ix.root}
	for _, rel := range ix.included {
		roots = append(roots, filepath.Join(ix.root, filepath.FromSlash(rel)))
	}
	return roots
}

// Skipped reports whether a watch of the root should leave out the folder
// at rel (root-relative, slash-separated).
func (ix *Index) Skipped(rel string) bool {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	if ix.skip(rel, pathBase(rel)) {
		return true
	}
	for name := range strings.SplitSeq(rel, "/") {
		if ix.skipNames[name] {
			return true
		}
	}
	return false
}

func (ix *Index) skip(rel, name string) bool {
	if ix.skipNames[name] {
		return true
	}
	for i, inc := range ix.included {
		if rel == inc || strings.HasPrefix(rel, ix.includedPrefixes[i]) {
			return false
		}
	}
	for i, p := range ix.skipPaths {
		if rel == p || strings.HasPrefix(rel, ix.skipPathPrefixes[i]) {
			return true
		}
	}
	return false
}

// directoryPrefix stops before the first missing, non-directory or symlink
// component. A hint may refer to a subtree whose ancestor was replaced.
func directoryPrefix(root, rel string) string {
	current := root
	prefix := ""
	for part := range strings.SplitSeq(rel, "/") {
		current = filepath.Join(current, part)
		if !realDirectory(current) {
			break
		}
		prefix = join(prefix, part)
	}
	return prefix
}

// IncludedFolders expands the relative pattern only, even if the home directory
// name contains glob characters. Like the normal walk, skip symlinked folders.
func IncludedFolders(root, pattern string) ([]string, error) {
	found, err := fs.Glob(os.DirFS(root), pattern)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(found, func(rel string) bool {
		return rel == "." || directoryPrefix(root, rel) != rel
	}), nil
}

// Build indexes the root from scratch, then the included places.
func (ix *Index) Build(ctx context.Context) error {
	return ix.BuildWatching(ctx, nil)
}

// BuildWatching registers each root before listing it. The caller queues
// changes until BuildWatching returns so a scan and a refresh never race.
func (ix *Index) BuildWatching(ctx context.Context, watch func(string)) error {
	ix.mu.Lock()
	ix.entries, ix.names, ix.dirSpans, ix.extraChildren, ix.spelledData, ix.spelledAt, ix.visible, ix.included, ix.includedPrefixes = nil, nil, nil, nil, nil, map[int32]spelledSpan{}, 0, nil, nil
	ix.addRaw(-1, "", 0, flagDir|flagHidden)
	ix.mu.Unlock()
	if watch != nil {
		watch(ix.root)
	}
	ix.scan(ctx, []folder{{abs: ix.root}})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	dirs := map[string]string{}
	for _, pattern := range ix.include {
		found, err := IncludedFolders(ix.root, pattern)
		if err != nil {
			return err
		}
		for _, rel := range found {
			dirs[rel] = filepath.Join(ix.root, filepath.FromSlash(rel))
		}
	}
	// An ancestor already scanned will have indexed its traversable descendants.
	// Prefer it even if the configuration lists a descendant first.
	paths := make([]string, 0, len(dirs))
	for rel := range dirs {
		paths = append(paths, rel)
	}
	slices.Sort(paths)
	for _, rel := range paths {
		ix.mu.Lock()
		ix.included = append(ix.included, rel)
		ix.includedPrefixes = append(ix.includedPrefixes, rel+"/")
		idx := ix.ensure(rel)
		unscanned := ix.entries[idx].flags&flagHidden != 0
		ix.mu.Unlock()
		if unscanned {
			abs := dirs[rel]
			if watch != nil {
				watch(abs)
			}
			ix.scan(ctx, []folder{{idx: idx, abs: abs, rel: rel}})
		}
	}
	if ctx.Err() == nil {
		ix.compactNames()
	}
	return ctx.Err()
}

func hashNameBytes(b []byte) uint64 {
	h := uint64(len(b)) * 0x9e3779b185ebca87
	for len(b) >= 8 {
		h ^= binary.LittleEndian.Uint64(b)
		h *= 0xbf58476d1ce4e5b9
		h ^= h >> 31
		b = b[8:]
	}
	if len(b) >= 4 {
		h ^= uint64(binary.LittleEndian.Uint32(b))
		h *= 0xbf58476d1ce4e5b9
		h ^= h >> 31
		b = b[4:]
	}
	for _, c := range b {
		h = (h ^ uint64(c)) * 0x94d049bb133111eb
	}
	// MurmurHash3 fmix64 finalizer guarantees full bit avalanche for table masking.
	h ^= h >> 33
	h *= 0xff51afd7ed558ccd
	h ^= h >> 33
	h *= 0xc4ceb9fe1a85ec53
	return h ^ (h >> 33)
}

// compactNames shares identical names after a full scan. Entry order matches
// arena order, so packing in place cannot overwrite a name still to be read.
func (ix *Index) compactNames() {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	entries := ix.entries
	names := ix.names
	tableSize := 16
	target := len(entries) * 2
	for tableSize < target {
		tableSize <<= 1
	}
	// Store idx+1 so Go's zeroed allocation marks empty slots with no init loop.
	slots := make([]uint32, tableSize)
	mask := uint64(tableSize - 1)
	var size uint32
	for i := range entries {
		e := &entries[i]
		nLen := uint32(e.nameLen)
		name := names[e.name : e.name+nLen]
		pos := hashNameBytes(name) & mask
		matched := int32(-1)
		for {
			slot := slots[pos]
			if slot == 0 {
				break
			}
			idx := int32(slot - 1)
			first := &entries[idx]
			if first.nameLen == e.nameLen && bytes.Equal(names[first.name:first.name+nLen], name) {
				matched = idx
				break
			}
			pos = (pos + 1) & mask
		}
		if matched >= 0 {
			first := &entries[matched]
			first.flags |= flagSharedName
			e.name = first.name
			e.flags |= flagSharedName
			continue
		}
		end := e.name + nLen
		if e.flags&flagFolded != 0 {
			end += 2 + uint32(binary.LittleEndian.Uint16(names[end:]))
		}
		span := end - e.name
		if e.name != size {
			copy(names[size:], names[e.name:end])
		}
		e.name = size
		slots[pos] = uint32(i + 1)
		size += span
	}
	ix.names = bytes.Clone(names[:size])
	if cap(ix.entries) > len(ix.entries)+len(ix.entries)/16 {
		ix.entries = slices.Clone(ix.entries)
	}
	if cap(ix.dirSpans) > len(ix.dirSpans)+len(ix.dirSpans)/16 {
		ix.dirSpans = slices.Clone(ix.dirSpans)
	}
	if cap(ix.spelledData) > len(ix.spelledData)+len(ix.spelledData)/16 {
		ix.spelledData = bytes.Clone(ix.spelledData)
	}
}

// forEachChild visits every non-deleted direct child of parent. Call with ix.mu held.
func (ix *Index) forEachChild(parent int32, fn func(c int32) bool) {
	if len(ix.entries) == 0 || ix.entries[parent].flags&flagDir == 0 {
		return
	}
	sp := ix.dirSpans[ix.entries[parent].mod]
	end := sp.start + sp.count
	for c := sp.start; c < end; c++ {
		if ix.entries[c].flags&flagDeleted == 0 && !fn(c) {
			return
		}
	}
	for _, c := range ix.extraChildren[parent] {
		if ix.entries[c].flags&flagDeleted != 0 {
			continue
		}
		if !fn(c) {
			return
		}
	}
}

// ensure adds the hidden folders leading to rel and returns rel's entry.
// Call with ix.mu held.
func (ix *Index) ensure(rel string) int32 {
	idx := int32(0)
	for _, part := range strings.Split(rel, "/") {
		if c, ok := ix.child(idx, part); ok {
			idx = c
			continue
		}
		idx = ix.add(idx, part, 0, flagDir|flagHidden)
	}
	return idx
}

func (ix *Index) child(parent int32, name string) (int32, bool) {
	found := int32(0)
	ok := false
	ix.forEachChild(parent, func(c int32) bool {
		if string(ix.nameOf(c)) == name {
			found, ok = c, true
			return false
		}
		return true
	})
	return found, ok
}

func (ix *Index) nameOf(i int32) []byte {
	e := &ix.entries[i]
	return ix.names[e.name : e.name+uint32(e.nameLen)]
}

func (ix *Index) lowerOf(i int32) []byte {
	e := &ix.entries[i]
	if e.flags&flagFolded == 0 {
		return ix.names[e.name : e.name+uint32(e.nameLen)]
	}
	start := e.name + uint32(e.nameLen)
	length := uint32(binary.LittleEndian.Uint16(ix.names[start:]))
	return ix.names[start+2 : start+2+length]
}

// inspectCase reports whether name has ASCII upper-case bytes and whether any
// non-ASCII rune changes under Unicode lowercasing.
func inspectCase(name string) (hasUpperASCII, unicodeFold bool) {
	for i := 0; i < len(name); i++ {
		c := name[i]
		if 'A' <= c && c <= 'Z' {
			hasUpperASCII = true
		} else if c >= utf8.RuneSelf {
			for _, r := range name[i:] {
				if r < utf8.RuneSelf {
					if 'A' <= r && r <= 'Z' {
						hasUpperASCII = true
					}
				} else if unicode.ToLower(r) != r {
					unicodeFold = true
					return hasUpperASCII, true
				}
			}
			return hasUpperASCII, false
		}
	}
	return hasUpperASCII, false
}

// addRaw appends an entry without registering it in extraChildren (used by scan
// which appends a directory's children contiguously and records one dirSpan).
// Call with ix.mu held.
func (ix *Index) addRaw(parent int32, name string, mod uint32, flags uint8) int32 {
	name = name[:min(len(name), 0xffff)]
	e := entry{parent: parent, name: uint32(len(ix.names)), nameLen: uint16(len(name)), mod: mod, flags: flags}
	if flags&flagDir != 0 {
		e.mod = uint32(len(ix.dirSpans))
		ix.dirSpans = append(ix.dirSpans, dirSpan{mod: mod})
	}
	ix.names = append(ix.names, name...)
	hasUpper, unicodeFold := inspectCase(name)
	if unicodeFold {
		if lower := strings.ToLower(name); lower != name {
			lower = lower[:min(len(lower), 0xffff)]
			e.flags |= flagFolded
			// Only folded names need a second length; Unicode lowercasing can
			// change the UTF-8 byte length. Keep it beside the folded bytes.
			ix.names = binary.LittleEndian.AppendUint16(ix.names, uint16(len(lower)))
			ix.names = append(ix.names, lower...)
		}
	} else if hasUpper {
		e.flags |= flagUpper
	}
	idx := int32(len(ix.entries))
	start := len(ix.spelledData)
	if data, count, ok := appendSpelled(ix.spelledData, name); ok {
		// a few percent of names; their encoded syllables live in a pointer-free arena
		size := len(data) - start
		if size <= 0xffff {
			ix.spelledData = data
			e.flags |= flagSpelled
			ix.spelledAt[idx] = spelledSpan{off: uint32(start), size: uint16(size), count: count}
		}
	}
	ix.entries = append(ix.entries, e)
	if flags&flagHidden == 0 {
		ix.visible++
	}
	return idx
}

// add appends an incremental entry (used by ensure, Refresh and tests). Call with ix.mu held.
func (ix *Index) add(parent int32, name string, mod uint32, flags uint8) int32 {
	idx := ix.addRaw(parent, name, mod, flags)
	if parent >= 0 {
		if ix.extraChildren == nil {
			ix.extraChildren = map[int32][]int32{}
		}
		ix.extraChildren[parent] = append(ix.extraChildren[parent], idx)
	}
	return idx
}

func (ix *Index) removeSubtree(i int32) {
	e := &ix.entries[i]
	if e.flags&flagDeleted != 0 {
		return
	}
	e.flags |= flagDeleted
	if e.flags&flagHidden == 0 {
		ix.visible--
	}
	ix.forEachChild(i, func(c int32) bool {
		ix.removeSubtree(c)
		return true
	})
	delete(ix.extraChildren, i)
	delete(ix.spelledAt, i)
}

// Only folders need an identity. Keep the listing and the index compact for
// directories containing thousands of ordinary files.
type item struct {
	name string
	mod  uint32 // Unix seconds.
	dir  uint32 // One-based index in dirs, zero for files.
}

type listing struct {
	items []item
	dirs  []dirStamp
}

// listPortable reads a folder's files and folders, leaving out symlinks and
// special files; a folder that can't be read lists nothing.
func listPortable(abs string) (listing, error) {
	entries, err := os.ReadDir(abs)
	out := listing{items: make([]item, 0, len(entries))}
	for _, d := range entries {
		kind := d.Type()
		if kind&fs.ModeSymlink != 0 || !kind.IsDir() && !kind.IsRegular() {
			continue
		}
		info, err := d.Info()
		if err != nil {
			continue
		}
		it := item{name: d.Name(), mod: uint32(max(info.ModTime().Unix(), 0))}
		if kind.IsDir() {
			out.dirs = append(out.dirs, dirStamp{id: directoryID(info), nsec: uint32(info.ModTime().Nanosecond())})
			it.dir = uint32(len(out.dirs))
		}
		out.items = append(out.items, it)
	}
	return out, err
}

type folder struct {
	idx      int32
	abs, rel string
	listing
}

// scan indexes everything in a folder the index has no children for yet,
// reading folders in parallel and adding them on this goroutine.
func (ix *Index) scan(ctx context.Context, queue []folder) {
	// Single-folder downloads and nested chains have no parallel work.
	for len(queue) == 1 && ctx.Err() == nil {
		f := queue[0]
		f.listing, _ = list(f.abs)
		queue = ix.addListing(f, queue[:0])
	}
	if len(queue) == 0 || ctx.Err() != nil {
		return
	}
	jobs, done := make(chan folder), make(chan folder)
	var workers sync.WaitGroup
	for range 2 * runtime.GOMAXPROCS(0) {
		workers.Go(func() {
			for f := range jobs {
				f.listing, _ = list(f.abs)
				done <- f
			}
		})
	}
	pending := 0
	for (len(queue) > 0 || pending > 0) && ctx.Err() == nil {
		var send chan folder
		var next folder
		if len(queue) > 0 {
			send, next = jobs, queue[len(queue)-1]
		}
		select {
		case send <- next:
			queue = queue[:len(queue)-1]
			pending++
		case f := <-done:
			pending--
			queue = ix.addListing(f, queue)
		}
	}
	close(jobs)
	for range pending { // drain outstanding reads after cancellation
		<-done
	}
	workers.Wait()
}

func (ix *Index) addListing(f folder, queue []folder) []folder {
	ix.mu.Lock()
	start := int32(len(ix.entries))
	for _, it := range f.items {
		if it.dir != 0 {
			childRel := join(f.rel, it.name)
			if ix.skip(childRel, it.name) {
				continue
			}
			c := ix.addRaw(f.idx, it.name, it.mod, flagDir)
			ix.dirSpans[ix.entries[c].mod].dirStamp = f.dirs[it.dir-1]
			queue = append(queue, folder{idx: c, abs: filepath.Join(f.abs, it.name), rel: childRel})
		} else {
			ix.addRaw(f.idx, it.name, it.mod, 0)
		}
	}
	sp := &ix.dirSpans[ix.entries[f.idx].mod]
	sp.start, sp.count = start, int32(len(ix.entries))-start
	ix.mu.Unlock()
	return queue
}

func join(rel, name string) string {
	if rel == "" {
		return name
	}
	return rel + "/" + name
}

func pathBase(rel string) string { return rel[strings.LastIndexByte(rel, '/')+1:] }

// Refresh rereads a folder a watch said changed: it adds and removes what
// changed in it, and rereads the folders in it whose modification time
// changed, as a folder's does when entries are added, removed or renamed.
// A folder the index doesn't know refreshes the nearest one it does.
func (ix *Index) Refresh(abs string) {
	ix.RefreshBatch(context.Background(), []string{abs})
}

// RefreshBatch applies one burst serially. A new directory is scanned with
// its siblings once, even when the burst also names every extracted file.
// Only additions and removals invalidate a filename search.
func (ix *Index) RefreshBatch(ctx context.Context, dirs []string) bool {
	ix.mu.RLock()
	start, visible := len(ix.entries), ix.visible
	ix.mu.RUnlock()
	seen := make(map[int32]bool)
	slices.Sort(dirs)
	dirs = slices.Compact(dirs)
	// A burst from an unpacked archive can name hundreds of paths below
	// the same folder. Resolve their shared ancestors only once per batch.
	var parents map[string]int32
	if len(dirs) > 1 {
		parents = make(map[string]int32)
	}
	for _, abs := range dirs {
		if ctx.Err() != nil {
			break
		}
		ix.refreshHint(ctx, abs, start, seen, parents)
	}
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return len(ix.entries) != start || ix.visible != visible
}

func (ix *Index) refreshHint(ctx context.Context, abs string, start int, seen map[int32]bool, parents map[string]int32) {
	rel, err := filepath.Rel(ix.root, filepath.Clean(abs))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return
	}
	ix.mu.RLock()
	idx, known := int32(0), ""
	if rel != "." {
		for part := range strings.SplitSeq(filepath.ToSlash(rel), "/") {
			prefix := join(known, part)
			c, ok := parents[prefix]
			if !ok || ix.entries[c].flags&flagDeleted != 0 {
				c, ok = ix.child(idx, part)
				if !ok || ix.entries[c].flags&flagDir == 0 {
					break
				}
				if parents != nil && len(prefix) < len(rel) {
					parents[prefix] = c
				}
			}
			if int(c) >= start {
				ix.mu.RUnlock()
				return
			}
			idx, known = c, prefix
		}
	}
	ix.mu.RUnlock()
	if seen[idx] {
		return
	}
	if known != "" {
		if prefix := directoryPrefix(ix.root, known); prefix != known {
			ix.mu.RLock()
			for known != prefix {
				idx = ix.entries[idx].parent
				known = known[:max(strings.LastIndexByte(known, '/'), 0)]
			}
			ix.mu.RUnlock()
		}
	}
	ix.refresh(ctx, idx, filepath.Join(ix.root, filepath.FromSlash(known)), known, seen)
}

func (ix *Index) refresh(ctx context.Context, idx int32, abs, rel string, seen map[int32]bool) {
	if seen[idx] || ctx.Err() != nil {
		return
	}
	seen[idx] = true
	out, err := list(abs)
	items := out.items
	if idx != 0 && (os.IsNotExist(err) || errors.Is(err, syscall.ENOTDIR)) {
		ix.mu.RLock()
		parent := ix.entries[idx].parent
		ix.mu.RUnlock()
		ix.refresh(ctx, parent, filepath.Dir(abs), rel[:max(strings.LastIndexByte(rel, '/'), 0)], seen)
		return
	}
	// New downloads can appear anywhere in the listing, but incremental
	// children come last in the index. Match the original run in order,
	// then look up only the names skipped along the way.
	var listed map[string]int
	next, skipped := 0, 0
	var fresh, changed []folder
	var removed []int32
	ix.mu.Lock()
	// A hidden ancestor can be browsed to reach an included folder, but its
	// own files are still outside the index's configured scope.
	excludedAncestor := idx != 0 && ix.entries[idx].flags&flagHidden != 0 && !slices.Contains(ix.included, rel)
	ix.forEachChild(idx, func(c int32) bool {
		name := ix.nameOf(c)
		for next < len(items) && items[next].name != string(name) {
			next++
			skipped++
		}
		i := next
		if i < len(items) {
			next++
		} else {
			if listed == nil && skipped != 0 {
				listed = make(map[string]int, skipped)
				for j, it := range items {
					if it.name != "" {
						listed[it.name] = j
					}
				}
			}
			var ok bool
			i, ok = listed[string(name)]
			if !ok {
				if err == nil {
					removed = append(removed, c)
				}
				return true
			}
		}
		it := items[i]
		e := &ix.entries[c]
		if (e.flags&flagDir != 0) != (it.dir != 0) {
			removed = append(removed, c)
			return true
		}
		if it.dir != 0 {
			sp := &ix.dirSpans[e.mod]
			stamp := out.dirs[it.dir-1]
			if e.flags&flagHidden == 0 && stamp.id != sp.id {
				// A moved-in tree can preserve every name and timestamp.
				removed = append(removed, c)
				return true
			}
			if it.mod != sp.mod || stamp != sp.dirStamp {
				changed = append(changed, folder{idx: c, abs: filepath.Join(abs, it.name), rel: join(rel, it.name)})
				sp.mod, sp.dirStamp = it.mod, stamp
			}
		} else {
			e.mod = it.mod
		}
		items[i].name = ""
		return true
	})
	if len(removed) != 0 {
		for _, c := range removed {
			ix.removeSubtree(c)
		}
		// Compact once per parent, including bulk moves of incremental entries.
		kept := slices.DeleteFunc(ix.extraChildren[idx], func(c int32) bool {
			return ix.entries[c].flags&flagDeleted != 0
		})
		if len(kept) == 0 {
			delete(ix.extraChildren, idx)
		} else {
			ix.extraChildren[idx] = kept
		}
	}
	for _, it := range items {
		if it.name == "" {
			continue
		}
		if it.dir == 0 {
			if !excludedAncestor {
				ix.add(idx, it.name, it.mod, 0)
			}
			continue
		}
		childRel := join(rel, it.name)
		flags := uint8(flagDir)
		if excludedAncestor || ix.skip(childRel, it.name) {
			// Rebuild only the hidden route to an included directory that reappeared.
			if !slices.ContainsFunc(ix.included, func(inc string) bool {
				return childRel == inc || strings.HasPrefix(inc, childRel+"/")
			}) {
				continue
			}
			flags |= flagHidden
		}
		c := ix.add(idx, it.name, it.mod, flags)
		ix.dirSpans[ix.entries[c].mod].dirStamp = out.dirs[it.dir-1]
		child := folder{idx: c, abs: filepath.Join(abs, it.name), rel: childRel}
		if flags&flagHidden != 0 {
			changed = append(changed, child)
		} else {
			fresh = append(fresh, child)
		}
	}
	ix.mu.Unlock()
	if len(fresh) != 0 {
		ix.scan(ctx, fresh)
	}
	for _, f := range changed {
		ix.refresh(ctx, f.idx, f.abs, f.rel, seen)
	}
}

type candidate struct {
	idx   int32
	score int
}

type searchScoreCache struct {
	gen   uint16
	slots [512]struct {
		offset uint32
		gen    uint16
		score  uint16 // one above the actual score
	}
}

var searchScoreCachePool = sync.Pool{
	New: func() any { return new(searchScoreCache) },
}

// Search returns the best matches for query, best first. The last word of
// the query matches names; any earlier words must each appear in the name
// of a folder above.
func (ix *Index) Search(query string, limit int) []Match {
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 || limit <= 0 {
		return nil
	}
	q := []byte(words[len(words)-1])
	folders := make([][]byte, len(words)-1)
	for i, w := range words[:len(words)-1] {
		folders[i] = []byte(w)
	}
	now := time.Now().Unix()

	ix.mu.RLock()
	defer ix.mu.RUnlock()
	n := len(ix.entries)
	parts := min(runtime.GOMAXPROCS(0), max(1, n/32768))
	best := make([][]candidate, parts)
	var globalFloor atomic.Int32
	var wg sync.WaitGroup
	qLen := len(q)
	scanPart := func(p int) {
		top := make([]candidate, 0, min(limit, 32))
		// Compacted entries can share a name. Its score depends only on
		// that name and the query. Path and recency still rank each entry.
		cache := searchScoreCachePool.Get().(*searchScoreCache)
		cache.gen++
		if cache.gen == 0 {
			clear(cache.slots[:])
			cache.gen = 1
		}
		gen := cache.gen
		defer searchScoreCachePool.Put(cache)

		q0 := q[0]
		entries := ix.entries
		names := ix.names
		start := int32(p * n / parts)
		end := int32((p + 1) * n / parts)
		localFloor := 0
		for i := start; i < end; i++ {
			e := &entries[i]
			if e.flags&(flagDeleted|flagHidden) != 0 {
				continue
			}
			if int(e.nameLen) < qLen && e.flags&(flagFolded|flagSpelled) == 0 {
				continue
			}
			floor := localFloor
			if (i & 63) == 0 {
				if gf := int(globalFloor.Load()); gf > floor {
					floor = gf
					localFloor = gf
				}
			}
			minRaw := 0
			if floor > 30 {
				minRaw = floor - 30
			}
			if minRaw >= 700 && e.flags&flagSpelled == 0 {
				var lower []byte
				if e.flags&flagFolded == 0 {
					lower = names[e.name : e.name+uint32(e.nameLen)]
				} else {
					lower = ix.lowerOf(i)
				}
				if len(lower) < qLen {
					continue
				}
				if e.flags&flagUpper == 0 {
					if lower[0] != q0 {
						continue
					}
				} else if asciiLower(lower[0]) != q0 {
					continue
				}
			}
			var s int
			if e.flags&flagSharedName == 0 || minRaw >= 700 {
				if e.flags&(flagFolded|flagSpelled|flagUpper) == 0 {
					name := names[e.name : e.name+uint32(e.nameLen)]
					s = scoreLower(q, name, name, minRaw, true)
				} else {
					s = ix.scoreMin(i, q, minRaw)
				}
			} else {
				cached := &cache.slots[e.name&uint32(len(cache.slots)-1)]
				if cached.gen != gen || cached.offset != e.name {
					var sc int
					if e.flags&(flagFolded|flagSpelled|flagUpper) == 0 {
						name := names[e.name : e.name+uint32(e.nameLen)]
						sc = scoreLower(q, name, name, 0, true)
					} else {
						sc = ix.scoreMin(i, q, 0)
					}
					cached.offset, cached.gen, cached.score = e.name, gen, uint16(sc+1)
				}
				s = int(cached.score) - 1
			}
			if s == 0 {
				continue
			}
			// Maximum possible final score is s + 30 (recency <= 30, depth penalty <= 0, hidden <= 0).
			// Strict inequality preserves tie-breaking by entry index.
			if floor > 0 && s+30 < floor {
				continue
			}
			depth, hidden, ok := ix.above(i, folders)
			if !ok {
				continue
			}
			s += recency(now-int64(ix.modified(e))) - min(depth, 10)
			if hidden {
				s -= hiddenPenalty
			}
			if floor > 0 && s < floor {
				continue
			}
			top = insert(top, candidate{i, s}, limit)
			if len(top) == limit && top[limit-1].score > localFloor {
				localFloor = top[limit-1].score
				for {
					cur := globalFloor.Load()
					if int32(localFloor) <= cur {
						break
					}
					if globalFloor.CompareAndSwap(cur, int32(localFloor)) {
						break
					}
				}
			}
		}
		best[p] = top
	}
	if parts == 1 {
		scanPart(0)
	} else {
		for p := 1; p < parts; p++ {
			part := p
			wg.Go(func() { scanPart(part) })
		}
		scanPart(0)
		wg.Wait()
	}
	var all []candidate
	for _, top := range best {
		for _, c := range top {
			all = insert(all, c, limit)
		}
	}
	matches := make([]Match, len(all))
	for k, c := range all {
		e := &ix.entries[c.idx]
		matches[k] = Match{Path: ix.path(c.idx), Name: string(ix.nameOf(c.idx)), Dir: e.flags&flagDir != 0, Modified: time.Unix(int64(ix.modified(e)), 0), Score: c.score}
	}
	return matches
}

// hiddenPenalty ranks what lies in hidden folders, mostly tool caches and
// copies of projects, below the user's own files without hiding it.
const hiddenPenalty = 150

// above reports how deep entry i is, whether a folder above it is hidden
// (its name starts with a dot), and whether each of words appears in the
// name of a folder above it.
func (ix *Index) above(i int32, words [][]byte) (depth int, hidden, ok bool) {
	found := 0
	var seen uint64
	for p := ix.entries[i].parent; p > 0; p = ix.entries[p].parent {
		depth++
		if name := ix.nameOf(p); len(name) > 0 && name[0] == '.' {
			hidden = true
		}
		for k, w := range words {
			if k < 64 && seen&(1<<k) == 0 && ix.contains(p, w) {
				seen |= 1 << k
				found++
			}
		}
	}
	return depth, hidden, found == len(words)
}

func (ix *Index) scoreMin(i int32, q []byte, minRaw int) int {
	e := &ix.entries[i]
	fold := e.flags&flagUpper != 0
	name := ix.names[e.name : e.name+uint32(e.nameLen)]
	lower := name
	if e.flags&flagFolded != 0 {
		start := e.name + uint32(e.nameLen)
		length := uint32(binary.LittleEndian.Uint16(ix.names[start:]))
		lower = ix.names[start+2 : start+2+length]
	}
	if e.flags&flagSpelled == 0 {
		return scoreASCII(q, lower, name, minRaw, fold, true)
	}
	best := scoreASCII(q, lower, name, minRaw, fold, true)
	if minRaw <= 1000-pinyinPenalty {
		sp := ix.spelledAt[i]
		if py := scorePinyinEncoded(q, ix.spelledData[sp.off:sp.off+uint32(sp.size)], int(sp.count)); py > best {
			best = py
		}
	}
	return best
}

// contains reports whether entry i's name contains w, or w spells part of it in pinyin.
func (ix *Index) contains(i int32, w []byte) bool {
	if ix.entries[i].flags&flagUpper == 0 {
		if bytes.Contains(ix.lowerOf(i), w) {
			return true
		}
	} else if bytesContainsFold(ix.lowerOf(i), w) {
		return true
	}
	if ix.entries[i].flags&flagSpelled == 0 {
		return false
	}
	sp := ix.spelledAt[i]
	return scorePinyinEncoded(w, ix.spelledData[sp.off:sp.off+uint32(sp.size)], int(sp.count)) > 0
}

func recency(age int64) int {
	switch {
	case age < 24*3600:
		return 30
	case age < 7*24*3600:
		return 20
	case age < 30*24*3600:
		return 10
	}
	return 0
}

// insert keeps the limit best candidates, best first; equal scores keep the
// earlier entry first.
func insert(top []candidate, c candidate, limit int) []candidate {
	k := len(top)
	for k > 0 && (top[k-1].score < c.score || top[k-1].score == c.score && top[k-1].idx > c.idx) {
		k--
	}
	if k >= limit {
		return top
	}
	top = slices.Insert(top, k, c)
	return top[:min(len(top), limit)]
}

func (ix *Index) path(i int32) string {
	var parts []string
	for ; i > 0; i = ix.entries[i].parent {
		parts = append(parts, string(ix.nameOf(i)))
	}
	slices.Reverse(parts)
	return filepath.Join(append([]string{ix.root}, parts...)...)
}

// Indexed reports whether path is a visible entry in this specific index.
// Remembered paths must not bypass disabled roots, deletions or private scopes.
func (ix *Index) Indexed(path string) (dir, ok bool) {
	rel, err := filepath.Rel(ix.root, path)
	if err != nil || !filepath.IsLocal(rel) || rel == "." {
		return false, false
	}
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	var i int32
	for part := range strings.SplitSeq(filepath.ToSlash(rel), "/") {
		i, ok = ix.child(i, part)
		if !ok {
			return false, false
		}
	}
	flags := ix.entries[i].flags
	return flags&flagDir != 0, flags&flagHidden == 0
}
