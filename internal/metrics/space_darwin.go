//go:build darwin

package metrics

/*
#include <errno.h>
#include <fcntl.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <sys/attr.h>
#include <sys/vnode.h>
#include <unistd.h>

// Packed record format for entries that need Go-side handling (dirs, large files, hard links):
//   [uint16 nameLen][uint8 isDir][uint8 multiLink][uint64 dev][uint64 ino][int64 allocBytes][name...]
// Fixed header = 28 bytes.
// Regular single-link files smaller than detail_bytes on the matching device are
// aggregated directly into *small_bytes and *small_count without copying names.
static int lo_space_list(
    const char *path,
    void *scratch,
    size_t scratch_size,
    uint64_t expected_dev,
    int restrict_dev,
    int64_t detail_bytes,
    uint8_t **out_buf,
    int *out_count,
    int64_t *small_bytes,
    int64_t *small_count,
    int *out_errno
) {
    *out_buf = NULL;
    *out_count = 0;
    *small_bytes = 0;
    *small_count = 0;
    *out_errno = 0;

    int fd = open(path, O_RDONLY | O_DIRECTORY | O_CLOEXEC);
    if (fd < 0) {
        *out_errno = errno;
        return -1;
    }

    struct attrlist al;
    memset(&al, 0, sizeof(al));
    al.bitmapcount = ATTR_BIT_MAP_COUNT;
    al.commonattr = ATTR_CMN_RETURNED_ATTRS | ATTR_CMN_NAME | ATTR_CMN_DEVID | ATTR_CMN_OBJTYPE | ATTR_CMN_FILEID;
    al.fileattr = ATTR_FILE_LINKCOUNT | ATTR_FILE_ALLOCSIZE;

    uint8_t *out = NULL;
    size_t out_len = 0;
    size_t out_cap = 0;
    int total = 0;
    int64_t sbytes = 0;
    int64_t scount = 0;
    int rc = 0;

    for (;;) {
        int count = getattrlistbulk(fd, &al, scratch, scratch_size, 0);
        if (count == 0) {
            break;
        }
        if (count < 0) {
            int err = errno;
            if (err == ENOTSUP || err == ENOSYS || err == EINVAL) {
                rc = -2;
            } else {
                *out_errno = err;
                rc = -1;
            }
            break;
        }

        const uint8_t *cursor = (const uint8_t *)scratch;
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

            uint64_t dev = 0;
            int has_dev = 0;
            if (returned.commonattr & ATTR_CMN_DEVID) {
                dev_t d = 0;
                memcpy(&d, p, sizeof(d));
                dev = (uint64_t)(uint32_t)d;
                has_dev = 1;
                p += sizeof(d);
            }

            fsobj_type_t obj_type = VNON;
            if (returned.commonattr & ATTR_CMN_OBJTYPE) {
                memcpy(&obj_type, p, sizeof(obj_type));
                p += sizeof(obj_type);
            }

            uint64_t ino = 0;
            if (returned.commonattr & ATTR_CMN_FILEID) {
                memcpy(&ino, p, sizeof(ino));
                p += sizeof(ino);
            }

            uint32_t nlink = 1;
            if (returned.fileattr & ATTR_FILE_LINKCOUNT) {
                memcpy(&nlink, p, sizeof(nlink));
                p += sizeof(nlink);
            }

            int64_t alloc_size = 0;
            int has_alloc = 0;
            if (returned.fileattr & ATTR_FILE_ALLOCSIZE) {
                off_t sz = 0;
                memcpy(&sz, p, sizeof(sz));
                alloc_size = (int64_t)sz;
                has_alloc = 1;
                p += sizeof(sz);
            }

            cursor += rec_len;

            if (!name || name_len == 0 || name_len > 0xffff) {
                continue;
            }
            if ((name_len == 1 && name[0] == '.') || (name_len == 2 && name[0] == '.' && name[1] == '.')) {
                continue;
            }
            if (obj_type != VREG && obj_type != VDIR) {
                continue;
            }
            if (restrict_dev && has_dev && dev != expected_dev) {
                continue;
            }
            if (obj_type == VREG && !has_alloc) {
                // Missing alloc size on this filesystem: fall back to Lstat path.
                rc = -2;
                break;
            }
            if (obj_type == VREG && nlink <= 1 && alloc_size < detail_bytes) {
                sbytes += alloc_size;
                scount++;
                continue;
            }

            size_t need = 28 + name_len;
            if (out_len + need > out_cap) {
                size_t next_cap = out_cap ? out_cap * 2 : 1024;
                while (next_cap < out_len + need) {
                    next_cap *= 2;
                }
                uint8_t *grown = realloc(out, next_cap);
                if (!grown) {
                    *out_errno = ENOMEM;
                    rc = -1;
                    break;
                }
                out = grown;
                out_cap = next_cap;
            }
            uint16_t nl = (uint16_t)name_len;
            uint8_t is_dir = (obj_type == VDIR) ? 1 : 0;
            uint8_t multi_link = (nlink > 1) ? 1 : 0;
            memcpy(out + out_len, &nl, 2);
            out[out_len + 2] = is_dir;
            out[out_len + 3] = multi_link;
            memcpy(out + out_len + 4, &dev, 8);
            memcpy(out + out_len + 12, &ino, 8);
            memcpy(out + out_len + 20, &alloc_size, 8);
            memcpy(out + out_len + 28, name, name_len);
            out_len += need;
            total++;
        }
        if (rc < 0) {
            break;
        }
    }

    close(fd);
    if (rc < 0) {
        free(out);
        return rc;
    }
    *out_buf = out;
    *out_count = total;
    *small_bytes = sbytes;
    *small_count = scount;
    return (int)out_len;
}
*/
import "C"

import (
	"encoding/binary"
	"path/filepath"
	"sync"
	"unsafe"
)

const spaceBulkScratchSize = 32 * 1024

var spaceBulkScratchPool = sync.Pool{
	New: func() any {
		buf := make([]byte, spaceBulkScratchSize)
		return &buf
	},
}

// visitDir reads path with macOS getattrlistbulk, aggregating small single-link
// files in C and falling back to the portable path on unsupported filesystems.
func (w *spaceWalker) visitDir(node *spaceNode, path string) ([]*spaceNode, bool) {
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))

	scratchPtr := spaceBulkScratchPool.Get().(*[]byte)
	defer spaceBulkScratchPool.Put(scratchPtr)
	scratch := *scratchPtr

	restrictDev := C.int(0)
	if w.restrictDevice {
		restrictDev = 1
	}

	var outBuf *C.uint8_t
	var outCount C.int
	var smallBytes, smallCount C.int64_t
	var outErrno C.int
	n := C.lo_space_list(
		cpath,
		unsafe.Pointer(&scratch[0]),
		C.size_t(len(scratch)),
		C.uint64_t(w.device),
		restrictDev,
		C.int64_t(spaceDetailBytes),
		&outBuf,
		&outCount,
		&smallBytes,
		&smallCount,
		&outErrno,
	)
	if n == -2 {
		return nil, false
	}
	if n < 0 {
		node.partial = true
		w.progress.Skipped.Add(1)
		return nil, true
	}
	if outBuf != nil {
		defer C.free(unsafe.Pointer(outBuf))
	}

	if smallCount > 0 {
		sb := int64(smallBytes)
		sc := int64(smallCount)
		w.progress.Files.Add(sc)
		w.progress.Bytes.Add(sb)
		node.files += sc
		node.otherBytes += sb
		node.otherCount += sc
	}

	if outBuf == nil || outCount == 0 {
		return nil, true
	}

	raw := unsafe.Slice((*byte)(unsafe.Pointer(outBuf)), int(n))
	var folders []*spaceNode
	for pos := 0; pos < len(raw); {
		if w.ctx.Err() != nil {
			return nil, true
		}
		nl := int(binary.LittleEndian.Uint16(raw[pos:]))
		isDir := raw[pos+2] != 0
		multiLink := raw[pos+3] != 0
		dev := binary.LittleEndian.Uint64(raw[pos+4:])
		ino := binary.LittleEndian.Uint64(raw[pos+12:])
		size := int64(binary.LittleEndian.Uint64(raw[pos+20:]))
		name := string(raw[pos+28 : pos+28+nl])
		pos += 28 + nl

		id := FileID{Device: dev, Inode: ino}
		if isDir {
			child := filepath.Join(path, name)
			if w.skip[child] {
				continue
			}
			folder := &spaceNode{name: name, parent: node, dir: true, id: id, keep: w.keep[child]}
			node.children = append(node.children, folder)
			folders = append(folders, folder)
			continue
		}
		if multiLink && w.seen(id) {
			continue
		}
		w.progress.Files.Add(1)
		w.progress.Bytes.Add(size)
		node.files++
		if size >= spaceDetailBytes {
			node.children = append(node.children, &spaceNode{name: name, parent: node, bytes: size, files: 1, id: id})
		} else {
			node.otherBytes += size
			node.otherCount++
		}
	}
	return folders, true
}
