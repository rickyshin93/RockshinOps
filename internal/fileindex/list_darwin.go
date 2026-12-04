//go:build darwin

package fileindex

/*
#include <errno.h>
#include <fcntl.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <sys/attr.h>
#include <sys/vnode.h>
#include <unistd.h>

// lo_list_dir reads a directory with getattrlistbulk into a packed output buffer:
//   [uint16 nameLen][uint8 isDir][uint32 modUnix][name bytes...]
// Returns:
//   >= 0: number of packed bytes written to *out_buf (caller frees *out_buf if non-NULL)
//   -1:   open/read failed (errno saved to *out_errno)
//   -2:   getattrlistbulk unsupported on this filesystem (caller should fall back)
static int lo_list_dir(const char *path, void *scratch, size_t scratch_size, uint8_t **out_buf, int *out_count, int *out_errno) {
    *out_buf = NULL;
    *out_count = 0;
    *out_errno = 0;

    int fd = open(path, O_RDONLY | O_DIRECTORY | O_CLOEXEC);
    if (fd < 0) {
        *out_errno = errno;
        return -1;
    }

    struct attrlist al;
    memset(&al, 0, sizeof(al));
    al.bitmapcount = ATTR_BIT_MAP_COUNT;
    al.commonattr = ATTR_CMN_RETURNED_ATTRS | ATTR_CMN_NAME | ATTR_CMN_OBJTYPE | ATTR_CMN_MODTIME;

    uint8_t *out = NULL;
    size_t out_len = 0;
    size_t out_cap = 0;
    int total = 0;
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

            fsobj_type_t obj_type = VNON;
            if (returned.commonattr & ATTR_CMN_OBJTYPE) {
                memcpy(&obj_type, p, sizeof(obj_type));
                p += sizeof(obj_type);
            }

            uint32_t mod = 0;
            if (returned.commonattr & ATTR_CMN_MODTIME) {
                struct timespec ts;
                memcpy(&ts, p, sizeof(ts));
                if (ts.tv_sec > 0) {
                    mod = (uint32_t)ts.tv_sec;
                }
                p += sizeof(ts);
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

            size_t need = 7 + name_len;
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
            memcpy(out + out_len, &nl, 2);
            out[out_len + 2] = is_dir;
            memcpy(out + out_len + 3, &mod, 4);
            memcpy(out + out_len + 7, name, name_len);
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
    return (int)out_len;
}
*/
import "C"

import (
	"encoding/binary"
	"sync"
	"syscall"
	"unsafe"
)

const bulkScratchSize = 32 * 1024

var bulkScratchPool = sync.Pool{
	New: func() any {
		buf := make([]byte, bulkScratchSize)
		return &buf
	},
}

// list reads a folder's regular files and subdirectories using macOS
// getattrlistbulk to fetch names, types and mtimes in a single batched syscall.
func list(abs string) ([]item, error) {
	cpath := C.CString(abs)
	defer C.free(unsafe.Pointer(cpath))

	scratchPtr := bulkScratchPool.Get().(*[]byte)
	defer bulkScratchPool.Put(scratchPtr)
	scratch := *scratchPtr

	var outBuf *C.uint8_t
	var outCount C.int
	var outErrno C.int
	n := C.lo_list_dir(cpath, unsafe.Pointer(&scratch[0]), C.size_t(len(scratch)), &outBuf, &outCount, &outErrno)
	if n == -2 {
		return listPortable(abs)
	}
	if n < 0 {
		return nil, syscall.Errno(outErrno)
	}
	if outBuf == nil || outCount == 0 {
		if outBuf != nil {
			C.free(unsafe.Pointer(outBuf))
		}
		return nil, nil
	}
	defer C.free(unsafe.Pointer(outBuf))

	raw := unsafe.Slice((*byte)(unsafe.Pointer(outBuf)), int(n))
	items := make([]item, 0, int(outCount))
	// Copy all names into one shared string backing to avoid per-entry string allocations.
	nameBytes := int(n) - int(outCount)*7
	nameBuf := make([]byte, 0, nameBytes)
	for pos := 0; pos < len(raw); {
		nl := int(binary.LittleEndian.Uint16(raw[pos:]))
		isDir := raw[pos+2] != 0
		mod := binary.LittleEndian.Uint32(raw[pos+3:])
		start := len(nameBuf)
		nameBuf = append(nameBuf, raw[pos+7:pos+7+nl]...)
		items = append(items, item{
			name: unsafe.String(unsafe.SliceData(nameBuf[start:]), nl),
			mod:  mod,
			dir:  isDir,
		})
		pos += 7 + nl
	}
	return items, nil
}
