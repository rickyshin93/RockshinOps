package diskops

/*
#cgo LDFLAGS: -framework CoreFoundation
#include <CoreFoundation/CoreFoundation.h>
#include <errno.h>
#include <fcntl.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <sys/attr.h>
#include <sys/vnode.h>
#include <unistd.h>

#define LO_UNINSTALL_SCRATCH_SIZE (16 * 1024)
#define LO_UNINSTALL_OUT_SIZE     (8 * 1024)
#define LO_UNINSTALL_PATH_SIZE    4096

typedef struct {
	uint8_t  scratch[LO_UNINSTALL_SCRATCH_SIZE];
	uint8_t  inline_out[LO_UNINSTALL_OUT_SIZE];
	char     path[LO_UNINSTALL_PATH_SIZE];
	uint8_t *heap_out;
	int      out_count;
	int      out_errno;
} lo_uninstall_ctx;

// Packed record format: [uint16 nameLen][uint8 isDir][name bytes...]
// Skips '.', '..' and symlinks (VLNK), matching WalkDir/ReadDir traversal semantics.
// Returns >= 0 packed byte length, -1 on open/read error (errno in ctx->out_errno),
// or -2 when getattrlistbulk is unsupported on this filesystem.
static int lo_uninstall_list_ctx(lo_uninstall_ctx *ctx, const char *override_path) {
	ctx->heap_out = NULL;
	ctx->out_count = 0;
	ctx->out_errno = 0;

	const char *path = override_path ? override_path : ctx->path;
	int fd = open(path, O_RDONLY | O_DIRECTORY | O_CLOEXEC);
	if (fd < 0) {
		ctx->out_errno = errno;
		return -1;
	}

	struct attrlist al;
	memset(&al, 0, sizeof(al));
	al.bitmapcount = ATTR_BIT_MAP_COUNT;
	al.commonattr = ATTR_CMN_RETURNED_ATTRS | ATTR_CMN_NAME | ATTR_CMN_OBJTYPE;

	uint8_t *out = ctx->inline_out;
	size_t out_len = 0;
	size_t out_cap = LO_UNINSTALL_OUT_SIZE;
	int on_heap = 0;
	int total = 0;
	int rc = 0;

	for (;;) {
		int count = getattrlistbulk(fd, &al, ctx->scratch, LO_UNINSTALL_SCRATCH_SIZE, 0);
		if (count == 0) {
			break;
		}
		if (count < 0) {
			int err = errno;
			if (err == ENOTSUP || err == ENOSYS || err == EINVAL) {
				rc = -2;
			} else {
				ctx->out_errno = err;
				rc = -1;
			}
			break;
		}

		const uint8_t *cursor = ctx->scratch;
		for (int i = 0; i < count; i++) {
			uint32_t rec_len = 0;
			memcpy(&rec_len, cursor, sizeof(rec_len));
			if (rec_len < sizeof(rec_len) + sizeof(attribute_set_t)) {
				break;
			}
			const uint8_t *p = cursor + sizeof(rec_len);
			attribute_set_t returned;
			memcpy(&returned, p, sizeof(returned));
			p += sizeof(returned);

			const char *name = NULL;
			size_t name_len = 0;
			if (returned.commonattr & ATTR_CMN_NAME) {
				attrreference_t ref;
				memcpy(&ref, p, sizeof(ref));
				if (ref.attr_length > 0 && ref.attr_dataoffset >= 0) {
					name = (const char *)(p + ref.attr_dataoffset);
					name_len = strnlen(name, (size_t)ref.attr_length);
				}
				p += sizeof(ref);
			}

			fsobj_type_t obj_type = VNON;
			if (returned.commonattr & ATTR_CMN_OBJTYPE) {
				memcpy(&obj_type, p, sizeof(obj_type));
				p += sizeof(obj_type);
			}

			cursor += rec_len;

			if (!name || name_len == 0 || name_len > 0xffff) {
				continue;
			}
			if ((name_len == 1 && name[0] == '.') || (name_len == 2 && name[0] == '.' && name[1] == '.')) {
				continue;
			}
			if (obj_type == VLNK) {
				continue;
			}

			size_t need = 3 + name_len;
			if (out_len + need > out_cap) {
				size_t next_cap = out_cap ? out_cap * 2 : 1024;
				while (next_cap < out_len + need) {
					next_cap *= 2;
				}
				uint8_t *grown = NULL;
				if (on_heap) {
					grown = realloc(out, next_cap);
				} else {
					grown = malloc(next_cap);
					if (grown && out_len > 0) {
						memcpy(grown, out, out_len);
					}
				}
				if (!grown) {
					ctx->out_errno = ENOMEM;
					rc = -1;
					break;
				}
				out = grown;
				out_cap = next_cap;
				on_heap = 1;
			}
			uint16_t nl = (uint16_t)name_len;
			uint8_t is_dir = (obj_type == VDIR) ? 1 : 0;
			memcpy(out + out_len, &nl, 2);
			out[out_len + 2] = is_dir;
			memcpy(out + out_len + 3, name, name_len);
			out_len += need;
			total++;
		}
		if (rc < 0) {
			break;
		}
	}

	close(fd);
	if (rc < 0) {
		if (on_heap) {
			free(out);
		}
		return rc;
	}
	if (on_heap) {
		ctx->heap_out = out;
	}
	ctx->out_count = total;
	return (int)out_len;
}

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
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/egoist/mygo"
	"rockshinops/internal/metrics"
)

var uninstallCtxChan = make(chan *C.lo_uninstall_ctx, 32)

func acquireUninstallCtx() *C.lo_uninstall_ctx {
	select {
	case ctx := <-uninstallCtxChan:
		return ctx
	default:
		return (*C.lo_uninstall_ctx)(C.malloc(C.sizeof_lo_uninstall_ctx))
	}
}

func releaseUninstallCtx(ctx *C.lo_uninstall_ctx) {
	select {
	case uninstallCtxChan <- ctx:
	default:
		C.free(unsafe.Pointer(ctx))
	}
}

func uninstallListDirBulk(ctx *C.lo_uninstall_ctx, dir string) (raw []byte, heapOut *C.uint8_t, fallback bool, err error) {
	var overridePath *C.char
	if len(dir) < C.LO_UNINSTALL_PATH_SIZE {
		dst := unsafe.Slice((*byte)(unsafe.Pointer(&ctx.path[0])), C.LO_UNINSTALL_PATH_SIZE)
		n := copy(dst, dir)
		dst[n] = 0
	} else {
		overridePath = C.CString(dir)
		defer C.free(unsafe.Pointer(overridePath))
	}
	n := C.lo_uninstall_list_ctx(ctx, overridePath)
	if n == -2 {
		return nil, nil, true, nil
	}
	if n < 0 {
		return nil, nil, false, &os.PathError{Op: "open", Path: dir, Err: syscall.Errno(ctx.out_errno)}
	}
	if ctx.out_count == 0 {
		if ctx.heap_out != nil {
			C.free(unsafe.Pointer(ctx.heap_out))
		}
		return nil, nil, false, nil
	}
	if ctx.heap_out != nil {
		return unsafe.Slice((*byte)(unsafe.Pointer(ctx.heap_out)), int(n)), ctx.heap_out, false, nil
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(&ctx.inline_out[0])), int(n)), nil, false, nil
}

func joinDirChild(dir, name string) string {
	if len(dir) == 0 {
		return name
	}
	if dir[len(dir)-1] == '/' {
		return dir + name
	}
	return dir + "/" + name
}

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

func (s *Service) InstalledApps() ([]InstalledApp, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	apps := make([]InstalledApp, 0, 64)
	ctx := acquireUninstallCtx()
	defer releaseUninstallCtx(ctx)

	for _, root := range []string{"/Applications", filepath.Join(home, "Applications")} {
		info, err := os.Stat(root)
		if os.IsNotExist(err) {
			continue
		} else if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			continue
		}
		stack := []string{root}
		for len(stack) > 0 {
			dir := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			raw, heapOut, fallback, err := uninstallListDirBulk(ctx, dir)
			if err != nil {
				return nil, err
			}
			if fallback {
				walkErr := filepath.WalkDir(dir, func(path string, entry os.DirEntry, walkErr error) error {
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
				if walkErr != nil {
					return nil, walkErr
				}
				continue
			}
			for pos := 0; pos < len(raw); {
				nl := int(binary.LittleEndian.Uint16(raw[pos:]))
				isDir := raw[pos+2] != 0
				if isDir {
					name := unsafe.String(&raw[pos+3], nl)
					if hasAppSuffix(name) {
						full := joinDirChild(dir, name)
						appName := full[len(full)-nl : len(full)-4]
						apps = append(apps, InstalledApp{Name: appName, Path: full})
					} else {
						stack = append(stack, joinDirChild(dir, name))
					}
				}
				pos += 3 + nl
			}
			if heapOut != nil {
				C.free(unsafe.Pointer(heapOut))
			}
		}
	}
	slices.SortFunc(apps, func(a, b InstalledApp) int { return compareLower(a.Name, b.Name) })
	return apps, nil
}

func (s *Service) ReviewApp(ctx context.Context, path string, id uint64) (AppReview, error) {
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

func (s *Service) ReviewAppQuick(ctx context.Context, path string) (AppReview, error) {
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

func (s *Service) rememberAppFiles(review AppReview) {
	files := make(map[string]os.FileInfo, len(review.Files))
	for _, file := range review.Files {
		// The user may have already selected a quick match while the full search ran.
		if original, seen := s.files.app.files[file.Path]; seen {
			files[file.Path] = original
			continue
		}
		info, err := os.Lstat(file.Path)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			files[file.Path] = nil
			continue
		}
		files[file.Path] = info
	}
	s.files.app.files = files
}

func (s *Service) CancelAppReview(id uint64) error {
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

func isAppBundlePath(path string) bool {
	info, err := os.Lstat(path + "/Contents")
	return err == nil && info.IsDir()
}

func isAppBundle(path string, entry os.DirEntry) bool {
	if !entry.IsDir() || !hasAppSuffix(entry.Name()) {
		return false
	}
	return isAppBundlePath(path)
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

func (s *Service) reviewApp(ctx context.Context, path string, quick bool) (AppReview, error) {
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
					bulkCtx := acquireUninstallCtx()
					defer releaseUninstallCtx(bulkCtx)
					for first := range jobs {
						dirs := []string{first}
						for len(dirs) > 0 {
							dir := dirs[len(dirs)-1]
							dirs = dirs[:len(dirs)-1]
							if ctx.Err() != nil {
								pending.Done()
								continue
							}
							skipHomeChildren := root == home && dir == home
							raw, heapOut, fallback, err := uninstallListDirBulk(bulkCtx, dir)
							if err != nil {
								part.issues = append(part.issues, appScanIssue(dir, err))
								pending.Done()
								continue
							}
							if !fallback {
								for pos := 0; pos < len(raw); {
									if ctx.Err() != nil {
										break
									}
									nl := int(binary.LittleEndian.Uint16(raw[pos:]))
									isDir := raw[pos+2] != 0
									name := unsafe.String(&raw[pos+3], nl)
									pos += 3 + nl

									if skipHomeChildren && (name == "Library" || name == ".Trash") {
										continue
									}
									var candidate string
									if pathBase != "" && name == pathBase {
										candidate = joinDirChild(dir, name)
										if candidate == path {
											continue
										}
									}
									if isDir && hasAppSuffix(name) {
										if candidate == "" {
											candidate = joinDirChild(dir, name)
										}
										if isAppBundlePath(candidate) {
											continue
										}
									}
									if reason := matcher.reason(name); reason != "" {
										if candidate == "" {
											candidate = joinDirChild(dir, name)
										}
										part.files = append(part.files, AppFile{Path: candidate, Reason: reason})
										if isDir {
											continue
										}
									}
									if isDir {
										if candidate == "" {
											candidate = joinDirChild(dir, name)
										}
										pending.Add(1)
										select {
										case jobs <- candidate:
										default:
											dirs = append(dirs, candidate)
										}
									}
								}
								if heapOut != nil {
									C.free(unsafe.Pointer(heapOut))
								}
								pending.Done()
								continue
							}
							file, err := os.Open(dir)
							if err != nil {
								part.issues = append(part.issues, appScanIssue(dir, err))
								pending.Done()
								continue
							}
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

func (s *Service) RemoveAppFiles(ctx context.Context, id uint64, paths []string) (FileOutcome, error) {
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
		if review.files[path] == nil || !os.SameFile(review.files[path], info) {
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
