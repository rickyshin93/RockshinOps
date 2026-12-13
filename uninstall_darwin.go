package main

/*
#cgo LDFLAGS: -framework CoreFoundation
#include <CoreFoundation/CoreFoundation.h>
#include <stdlib.h>

static char *rockshin_normalize_nfc(const char *src, CFIndex len, CFIndex *outLen) {
	CFStringRef s = CFStringCreateWithBytes(kCFAllocatorDefault, (const UInt8 *)src, len, kCFStringEncodingUTF8, false);
	if (s == NULL) {
		return NULL;
	}
	CFMutableStringRef m = CFStringCreateMutableCopy(kCFAllocatorDefault, 0, s);
	CFRelease(s);
	if (m == NULL) {
		return NULL;
	}
	CFStringNormalize(m, kCFStringNormalizationFormC);
	CFIndex used = 0;
	CFRange range = CFRangeMake(0, CFStringGetLength(m));
	CFStringGetBytes(m, range, kCFStringEncodingUTF8, 0, false, NULL, 0, &used);
	char *buf = (char *)malloc((size_t)(used > 0 ? used : 1));
	if (buf != NULL && used > 0) {
		CFStringGetBytes(m, range, kCFStringEncodingUTF8, 0, false, (UInt8 *)buf, used, &used);
	}
	CFRelease(m);
	*outLen = used;
	return buf;
}

static char *rockshin_cfstring_copy_utf8(CFStringRef s) {
	if (s == NULL || CFGetTypeID(s) != CFStringGetTypeID()) {
		return NULL;
	}
	CFIndex used = 0;
	CFRange range = CFRangeMake(0, CFStringGetLength(s));
	CFStringGetBytes(s, range, kCFStringEncodingUTF8, 0, false, NULL, 0, &used);
	char *buf = (char *)malloc((size_t)(used + 1));
	if (buf == NULL) {
		return NULL;
	}
	if (used > 0) {
		CFStringGetBytes(s, range, kCFStringEncodingUTF8, 0, false, (UInt8 *)buf, used, &used);
	}
	buf[used] = '\0';
	return buf;
}

static int rockshin_read_plist_metadata(const void *bytes, CFIndex len, char **bundleID, char **bundleName) {
	*bundleID = NULL;
	*bundleName = NULL;
	CFDataRef data = CFDataCreateWithBytesNoCopy(kCFAllocatorDefault, (const UInt8 *)bytes, len, kCFAllocatorNull);
	if (data == NULL) {
		return -1;
	}
	CFPropertyListRef plist = CFPropertyListCreateWithData(kCFAllocatorDefault, data, kCFPropertyListImmutable, NULL, NULL);
	CFRelease(data);
	if (plist == NULL) {
		return -2;
	}
	if (CFGetTypeID(plist) != CFDictionaryGetTypeID()) {
		CFRelease(plist);
		return -3;
	}
	CFDictionaryRef dict = (CFDictionaryRef)plist;
	CFTypeRef idVal = CFDictionaryGetValue(dict, CFSTR("CFBundleIdentifier"));
	if (idVal != NULL) {
		*bundleID = rockshin_cfstring_copy_utf8((CFStringRef)idVal);
	}
	CFTypeRef nameVal = CFDictionaryGetValue(dict, CFSTR("CFBundleName"));
	if (nameVal != NULL) {
		*bundleName = rockshin_cfstring_copy_utf8((CFStringRef)nameVal);
	}
	CFRelease(plist);
	return 0;
}
*/
import "C"

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unsafe"

	"github.com/egoist/mygo"
	"rockshinops/internal/metrics"
)

func readAppInfoPlist(path string) (bundleID, bundleName string, err error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	if len(raw) == 0 {
		return "", "", errors.New("empty Info.plist")
	}
	var cID, cName *C.char
	rc := C.rockshin_read_plist_metadata(unsafe.Pointer(&raw[0]), C.CFIndex(len(raw)), &cID, &cName)
	if cID != nil {
		bundleID = C.GoString(cID)
		C.free(unsafe.Pointer(cID))
	}
	if cName != nil {
		bundleName = C.GoString(cName)
		C.free(unsafe.Pointer(cName))
	}
	if rc != 0 {
		return "", "", fmt.Errorf("invalid Info.plist (%d)", int(rc))
	}
	return bundleID, bundleName, nil
}

func nfcString(s string) string {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return s
	}
	src := C.CBytes([]byte(s))
	defer C.free(src)
	var outLen C.CFIndex
	buf := C.rockshin_normalize_nfc((*C.char)(src), C.CFIndex(len(s)), &outLen)
	if buf == nil {
		return s
	}
	defer C.free(unsafe.Pointer(buf))
	return C.GoStringN(buf, C.int(outLen))
}

func hasAppSuffix(name string) bool {
	return len(name) >= 4 && strings.EqualFold(name[len(name)-4:], ".app")
}

func compareLower(a, b string) int {
	n := min(len(a), len(b))
	for i := 0; i < n; i++ {
		ca, cb := a[i], b[i]
		if ca >= 0x80 || cb >= 0x80 {
			return strings.Compare(strings.ToLower(a), strings.ToLower(b))
		}
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			if ca < cb {
				return -1
			}
			return 1
		}
	}
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return 0
}

func (s *System) InstalledApps() ([]InstalledApp, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	apps := make([]InstalledApp, 0, 64)
	for _, root := range []string{"/Applications", filepath.Join(home, "Applications")} {
		if _, err := os.Stat(root); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return nil, err
		}
		err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() {
				if name := entry.Name(); hasAppSuffix(name) {
					apps = append(apps, InstalledApp{Name: name[:len(name)-4], Path: path})
					return filepath.SkipDir
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	slices.SortFunc(apps, func(a, b InstalledApp) int { return compareLower(a.Name, b.Name) })
	return apps, nil
}

func (s *System) ReviewApp(ctx context.Context, path string, id uint64) (AppReview, error) {
	s.files.appMu.Lock()
	if s.files.app.id != id || s.files.app.app != path || s.files.app.cancelled {
		s.files.appMu.Unlock()
		return AppReview{}, fmt.Errorf("app review was cancelled or replaced")
	}
	ctx, cancel := context.WithCancel(ctx)
	s.files.app.cancel = cancel
	s.files.appMu.Unlock()
	defer cancel()
	review, err := s.reviewApp(ctx, path, false)
	if err != nil {
		return AppReview{}, err
	}
	s.files.appMu.Lock()
	defer s.files.appMu.Unlock()
	if ctx.Err() != nil || s.files.app.id != id || s.files.app.cancelled {
		return AppReview{}, fmt.Errorf("app review was cancelled or replaced")
	}
	review.ReviewID = id
	s.rememberAppFiles(review)
	s.files.app.cancel = nil
	return review, nil
}

func (s *System) ReviewAppQuick(ctx context.Context, path string) (AppReview, error) {
	s.files.appMu.Lock()
	if s.files.app.cancel != nil {
		s.files.app.cancel()
	}
	id := s.files.reviews.Add(1)
	s.files.app = appRemoval{app: path, id: id}
	s.files.appMu.Unlock()

	review, err := s.reviewApp(ctx, path, true)
	if err != nil {
		return AppReview{}, err
	}
	s.files.appMu.Lock()
	defer s.files.appMu.Unlock()
	if ctx.Err() != nil || s.files.app.id != id || s.files.app.cancelled {
		return AppReview{}, fmt.Errorf("app review was cancelled or replaced")
	}
	review.ReviewID = id
	s.rememberAppFiles(review)
	return review, nil
}

func (s *System) rememberAppFiles(review AppReview) {
	s.files.app.files = make(map[string]os.FileInfo, len(review.Files))
	for _, file := range review.Files {
		if info, err := os.Lstat(file.Path); err == nil {
			s.files.app.files[file.Path] = info
		}
	}
}

func (s *System) CancelAppReview(id uint64) error {
	s.files.appMu.Lock()
	defer s.files.appMu.Unlock()
	if s.files.app.id != id {
		return fmt.Errorf("app review was replaced")
	}
	s.files.app.cancelled = true
	if s.files.app.cancel != nil {
		s.files.app.cancel()
	}
	return nil
}

type appNamePattern struct {
	exact, dotPrefix, underPrefix, dotSuffix, dotMid       string
	exactB, dotPrefixB, underPrefixB, dotSuffixB, dotMidB  []byte
}

type appMatcher struct {
	id       string
	idB      []byte
	patterns []appNamePattern
}

func newAppMatcher(id string, appNames []string) appMatcher {
	m := appMatcher{id: id}
	if id != "" {
		m.idB = []byte(id)
	}
	if len(appNames) > 0 {
		m.patterns = make([]appNamePattern, len(appNames))
		for i, name := range appNames {
			dotPrefix := name + "."
			underPrefix := name + "_"
			dotSuffix := "." + name
			dotMid := "." + name + "."
			m.patterns[i] = appNamePattern{
				exact:        name,
				dotPrefix:    dotPrefix,
				underPrefix:  underPrefix,
				dotSuffix:    dotSuffix,
				dotMid:       dotMid,
				exactB:       []byte(name),
				dotPrefixB:   []byte(dotPrefix),
				underPrefixB: []byte(underPrefix),
				dotSuffixB:   []byte(dotSuffix),
				dotMidB:      []byte(dotMid),
			}
		}
	}
	return m
}

func (m *appMatcher) reason(name string) string {
	if len(name) <= 256 {
		var buf [256]byte
		ascii := true
		for i := 0; i < len(name); i++ {
			c := name[i]
			if c >= 0x80 {
				ascii = false
				break
			}
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			buf[i] = c
		}
		if ascii {
			b := buf[:len(name)]
			if len(m.idB) > 0 && bytes.Contains(b, m.idB) {
				return "包含标识符，可能共享"
			}
			for i := range m.patterns {
				p := &m.patterns[i]
				if bytes.Equal(b, p.exactB) || bytes.HasPrefix(b, p.dotPrefixB) || bytes.HasPrefix(b, p.underPrefixB) || bytes.HasSuffix(b, p.dotSuffixB) || bytes.Contains(b, p.dotMidB) {
					return "名称匹配，可能共享"
				}
			}
			return ""
		}
	}
	norm := nfcString(strings.ToLower(name))
	if m.id != "" && strings.Contains(norm, m.id) {
		return "包含标识符，可能共享"
	}
	for i := range m.patterns {
		p := &m.patterns[i]
		if norm == p.exact || strings.HasPrefix(norm, p.dotPrefix) || strings.HasPrefix(norm, p.underPrefix) || strings.HasSuffix(norm, p.dotSuffix) || strings.Contains(norm, p.dotMid) {
			return "名称匹配，可能共享"
		}
	}
	return ""
}

func appFileReason(name, id string, appNames []string) string {
	m := newAppMatcher(id, appNames)
	return m.reason(name)
}

func isAppBundle(path string, entry os.DirEntry) bool {
	if !entry.IsDir() || !hasAppSuffix(entry.Name()) {
		return false
	}
	info, err := os.Lstat(filepath.Join(path, "Contents"))
	return err == nil && info.IsDir()
}

func appSearchNames(names ...string) []string {
	var result []string
	for _, name := range names {
		name = nfcString(strings.ToLower(strings.TrimSpace(name)))
		for _, variant := range []string{name, strings.ReplaceAll(name, " ", "")} {
			if variant != "" && !slices.Contains(result, variant) {
				result = append(result, variant)
			}
		}
	}
	return result
}

func (s *System) reviewApp(ctx context.Context, path string, quick bool) (AppReview, error) {
	apps, err := s.InstalledApps()
	if err != nil {
		return AppReview{}, err
	}
	index := slices.IndexFunc(apps, func(app InstalledApp) bool { return app.Path == path })
	if index < 0 {
		return AppReview{}, fmt.Errorf("app is not in the installed apps list")
	}
	app := apps[index]
	bundleID, bundleName, err := readAppInfoPlist(filepath.Join(path, "Contents", "Info.plist"))
	if err != nil {
		return AppReview{}, fmt.Errorf("cannot read app metadata: %w", err)
	}
	id := strings.TrimSpace(bundleID)
	if strings.ContainsAny(id, "/\\") || id == "." || id == ".." {
		return AppReview{}, fmt.Errorf("invalid app bundle identifier")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return AppReview{}, err
	}
	review := AppReview{App: app, BundleID: id, Files: []AppFile{{Path: path, Reason: "应用包"}}, ScanIssues: []AppScanIssue{}}
	if strings.EqualFold(strings.TrimSpace(bundleName), "Library") {
		bundleName = ""
	}
	matchID, matchNames := strings.ToLower(id), appSearchNames(app.Name, bundleName)
	matcher := newAppMatcher(matchID, matchNames)
	lib := filepath.Join(home, "Library")
	quickRoots := []string{}
	for _, dir := range []string{"Application Support", "Caches", "Preferences", "Containers", "Group Containers", "Logs", "WebKit", "Saved Application State", "HTTPStorages"} {
		quickRoots = append(quickRoots, filepath.Join(lib, dir))
	}
	if temp, err := filepath.EvalSymlinks(os.TempDir()); err == nil && filepath.Base(temp) == "T" {
		quickRoots = append(quickRoots, temp, filepath.Join(filepath.Dir(temp), "C"))
	}
	for _, root := range quickRoots {
		children, err := os.ReadDir(root)
		if err != nil {
			continue // The complete search reports inaccessible locations.
		}
		for _, child := range children {
			if child.Type()&os.ModeSymlink != 0 {
				continue
			}
			name := child.Name()
			if child.IsDir() && hasAppSuffix(name) && isAppBundle(filepath.Join(root, name), child) {
				continue
			}
			if reason := matcher.reason(name); reason != "" {
				review.Files = append(review.Files, AppFile{Path: filepath.Join(root, name), Reason: reason})
			}
		}
	}
	if quick {
		return review, nil
	}
	roots := []string{lib, "/Library", "/Applications", "/private/var", home}
	if temp, err := filepath.EvalSymlinks(os.TempDir()); err == nil && temp != "/private/var" && !strings.HasPrefix(temp, "/private/var/") && temp != home && !strings.HasPrefix(temp, home+string(filepath.Separator)) {
		roots = append(roots, temp)
	}
	return scanAppRoots(ctx, roots, home, path, id, matchNames, review)
}

func scanAppRoots(ctx context.Context, roots []string, home, path, id string, appNames []string, review AppReview) (AppReview, error) {
	matcher := newAppMatcher(strings.ToLower(id), appNames)
	pathBase := ""
	if path != "" {
		pathBase = filepath.Base(path)
	}
	seen := make(map[string]bool, len(review.Files))
	for _, file := range review.Files {
		seen[file.Path] = true
	}
	type searchResult struct {
		files  []AppFile
		issues []AppScanIssue
	}
	results := make(chan searchResult, len(roots))
	for _, root := range roots {
		go func(root string) {
			result := searchResult{}
			info, err := os.Lstat(root)
			if err != nil {
				// Optional search roots may not exist on this Mac.
				if !os.IsNotExist(err) {
					result.issues = append(result.issues, appScanIssue(root, err))
				}
				results <- result
				return
			}
			if !info.IsDir() {
				results <- result
				return
			}
			const workers = 4
			// A full queue falls back to local traversal, so it does not limit the search.
			jobs := make(chan string, 64)
			var pending sync.WaitGroup
			pending.Add(1)
			jobs <- root
			go func() { pending.Wait(); close(jobs) }()
			parts := make(chan searchResult, workers)
			for range workers {
				go func() {
					part := searchResult{}
					for first := range jobs {
						dirs := []string{first}
						for len(dirs) > 0 {
							dir := dirs[len(dirs)-1]
							dirs = dirs[:len(dirs)-1]
							if ctx.Err() != nil {
								pending.Done()
								continue
							}
							file, err := os.Open(dir)
							if err != nil {
								part.issues = append(part.issues, appScanIssue(dir, err))
								pending.Done()
								continue
							}
							skipHomeChildren := root == home && dir == home
							for ctx.Err() == nil {
								entries, err := file.ReadDir(256)
								for _, entry := range entries {
									if ctx.Err() != nil {
										break
									}
									if entry.Type()&os.ModeSymlink != 0 {
										continue
									}
									name := entry.Name()
									if skipHomeChildren && (name == "Library" || name == ".Trash") {
										continue
									}
									isDir := entry.IsDir()
									var candidate string
									if pathBase != "" && name == pathBase {
										candidate = filepath.Join(dir, name)
										if candidate == path {
											continue
										}
									}
									if isDir && hasAppSuffix(name) {
										if candidate == "" {
											candidate = filepath.Join(dir, name)
										}
										if isAppBundle(candidate, entry) {
											continue
										}
									}
									if reason := matcher.reason(name); reason != "" {
										if candidate == "" {
											candidate = filepath.Join(dir, name)
										}
										part.files = append(part.files, AppFile{Path: candidate, Reason: reason})
										if isDir {
											continue
										}
									}
									if isDir {
										if candidate == "" {
											candidate = filepath.Join(dir, name)
										}
										pending.Add(1)
										select {
										case jobs <- candidate:
										default:
											dirs = append(dirs, candidate)
										}
									}
								}
								if err != nil {
									if !errors.Is(err, io.EOF) {
										part.issues = append(part.issues, appScanIssue(dir, err))
									}
									break
								}
							}
							file.Close()
							pending.Done()
						}
					}
					parts <- part
				}()
			}
			for range workers {
				part := <-parts
				result.files = append(result.files, part.files...)
				result.issues = append(result.issues, part.issues...)
			}

			results <- result
		}(root)
	}
	for range roots {
		result := <-results
		review.ScanIssues = append(review.ScanIssues, result.issues...)
		for _, file := range result.files {
			if !seen[file.Path] {
				seen[file.Path] = true
				review.Files = append(review.Files, file)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return AppReview{}, err
	}
	slices.SortFunc(review.Files[1:], func(a, b AppFile) int { return strings.Compare(a.Path, b.Path) })
	slices.SortFunc(review.ScanIssues, func(a, b AppScanIssue) int { return strings.Compare(a.Path, b.Path) })
	return review, nil
}

func appScanIssue(path string, err error) AppScanIssue {
	kind := "read"
	if os.IsPermission(err) {
		kind = "permission"
	} else if os.IsNotExist(err) {
		kind = "changed"
	}
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		err = pathErr.Err
	}
	return AppScanIssue{Path: path, Kind: kind, Error: err.Error()}
}

func (s *System) RemoveAppFiles(ctx context.Context, id uint64, paths []string) (FileOutcome, error) {
	s.files.writes.Lock()
	defer s.files.writes.Unlock()
	s.files.appMu.Lock()
	defer s.files.appMu.Unlock()
	review := &s.files.app
	if id == 0 || review.id != id {
		return FileOutcome{}, fmt.Errorf("app review was replaced; review the files again")
	}
	if err := checkSelection(review.files, paths); err != nil {
		return FileOutcome{}, err
	}
	processes, err := metrics.ProcessIdentities()
	if err != nil {
		return FileOutcome{}, fmt.Errorf("cannot verify running processes: %w", err)
	}
	for _, process := range processes {
		if process.App == review.app {
			return FileOutcome{}, fmt.Errorf("quit the app before removing its files")
		}
	}
	outcome := applyReviewed(ctx, paths, func(path string) error {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !os.SameFile(review.files[path], info) {
			return fmt.Errorf("item changed since review")
		}
		return nil
	}, mygo.Shell.TrashItem)
	for _, path := range outcome.Succeeded {
		delete(review.files, path)
	}
	for _, failure := range outcome.Failed {
		if failure.Changed {
			delete(review.files, failure.Path)
		}
	}
	if len(outcome.Succeeded) > 0 {
		s.files.invalidateSpace()
	}
	return outcome, nil
}
