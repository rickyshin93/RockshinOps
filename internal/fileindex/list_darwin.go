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

#define LO_BULK_SCRATCH_SIZE (16 * 1024)
#define LO_BULK_OUT_SIZE     (8 * 1024)
#define LO_BULK_PATH_SIZE    4096

typedef struct {
    uint8_t  scratch[LO_BULK_SCRATCH_SIZE];
    uint8_t  inline_out[LO_BULK_OUT_SIZE];
    char     path[LO_BULK_PATH_SIZE];
    uint8_t *heap_out;
    int      out_count;
    int      dir_count;
    int      out_errno;
} lo_bulk_ctx;

// lo_list_dir_ctx reads a directory with getattrlistbulk into ctx->inline_out
// (or ctx->heap_out if larger than LO_BULK_OUT_SIZE).
// Packed record format: [uint16 nameLen][uint8 isDir][uint32 modUnix][uint64 ID + uint32 nsec for dirs][name bytes...]
// Returns:
//   >= 0: number of packed bytes written
//   -1:   open/read failed (errno saved to ctx->out_errno)
//   -2:   getattrlistbulk unsupported on this filesystem (caller should fall back)
static int lo_list_dir_ctx(lo_bulk_ctx *ctx, const char *override_path) {
    ctx->heap_out = NULL;
    ctx->out_count = 0;
    ctx->dir_count = 0;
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
    al.commonattr = ATTR_CMN_RETURNED_ATTRS | ATTR_CMN_NAME | ATTR_CMN_OBJTYPE | ATTR_CMN_MODTIME | ATTR_CMN_FILEID;

    uint8_t *out = ctx->inline_out;
    size_t out_len = 0;
    size_t out_cap = LO_BULK_OUT_SIZE;
    int on_heap = 0;
    int total = 0;
    int rc = 0;

    for (;;) {
        int count = getattrlistbulk(fd, &al, ctx->scratch, LO_BULK_SCRATCH_SIZE, 0);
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

            uint32_t mod = 0, nsec = 0;
            if (returned.commonattr & ATTR_CMN_MODTIME) {
                struct timespec ts;
                memcpy(&ts, p, sizeof(ts));
                if (ts.tv_sec > 0) {
                    mod = (uint32_t)ts.tv_sec;
                }
                nsec = (uint32_t)ts.tv_nsec;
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

            uint8_t is_dir = (obj_type == VDIR) ? 1 : 0;
            size_t header = is_dir ? 19 : 7;
            size_t need = header + name_len;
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
            memcpy(out + out_len, &nl, 2);
            out[out_len + 2] = is_dir;
            memcpy(out + out_len + 3, &mod, 4);
            if (is_dir) {
                ctx->dir_count++;
                uint64_t id = 0;
                if (returned.commonattr & ATTR_CMN_FILEID) {
                    memcpy(&id, p, sizeof(id));
                }
                memcpy(out + out_len + 7, &id, sizeof(id));
                memcpy(out + out_len + 15, &nsec, sizeof(nsec));
            }
            memcpy(out + out_len + header, name, name_len);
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
*/
import "C"

import (
	"encoding/binary"
	"syscall"
	"unsafe"
)

var bulkCtxChan = make(chan *C.lo_bulk_ctx, 32)

func acquireBulkCtx() *C.lo_bulk_ctx {
	select {
	case ctx := <-bulkCtxChan:
		return ctx
	default:
		return (*C.lo_bulk_ctx)(C.malloc(C.sizeof_lo_bulk_ctx))
	}
}

func releaseBulkCtx(ctx *C.lo_bulk_ctx) {
	select {
	case bulkCtxChan <- ctx:
	default:
		C.free(unsafe.Pointer(ctx))
	}
}

// list reads a folder's regular files and subdirectories using macOS
// getattrlistbulk to fetch names, types and mtimes in a single batched syscall.
func list(abs string) (listing, error) {
	ctx := acquireBulkCtx()
	defer releaseBulkCtx(ctx)

	var overridePath *C.char
	if len(abs) < C.LO_BULK_PATH_SIZE {
		dst := unsafe.Slice((*byte)(unsafe.Pointer(&ctx.path[0])), C.LO_BULK_PATH_SIZE)
		n := copy(dst, abs)
		dst[n] = 0
	} else {
		overridePath = C.CString(abs)
		defer C.free(unsafe.Pointer(overridePath))
	}

	n := C.lo_list_dir_ctx(ctx, overridePath)
	if n == -2 {
		return listPortable(abs)
	}
	if n < 0 {
		return listing{}, syscall.Errno(ctx.out_errno)
	}
	outCount := int(ctx.out_count)
	if outCount == 0 {
		if ctx.heap_out != nil {
			C.free(unsafe.Pointer(ctx.heap_out))
		}
		return listing{}, nil
	}
	var raw []byte
	if ctx.heap_out != nil {
		defer C.free(unsafe.Pointer(ctx.heap_out))
		raw = unsafe.Slice((*byte)(unsafe.Pointer(ctx.heap_out)), int(n))
	} else {
		raw = unsafe.Slice((*byte)(unsafe.Pointer(&ctx.inline_out[0])), int(n))
	}

	out := listing{items: make([]item, outCount), dirs: make([]dirStamp, int(ctx.dir_count))}
	// Copy all names into one shared string backing to avoid per-entry string allocations.
	nameBytes := int(n) - outCount*7 - len(out.dirs)*12
	nameBuf := make([]byte, nameBytes)
	namePos := 0
	var dirIdx uint32
	pos := 0
	for i := range out.items {
		nl := int(binary.LittleEndian.Uint16(raw[pos:]))
		isDir := raw[pos+2] != 0
		mod := binary.LittleEndian.Uint32(raw[pos+3:])
		pos += 7
		var dir uint32
		if isDir {
			copy(out.dirs[dirIdx].id[:], raw[pos:pos+8])
			out.dirs[dirIdx].nsec = binary.LittleEndian.Uint32(raw[pos+8:])
			dirIdx++
			dir = dirIdx
			pos += 12
		}
		copy(nameBuf[namePos:], raw[pos:pos+nl])
		out.items[i] = item{
			name: unsafe.String(&nameBuf[namePos], nl),
			mod:  mod,
			dir:  dir,
		}
		namePos += nl
		pos += nl
	}
	return out, nil
}
