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

#define LO_SPACE_SCRATCH_SIZE (16 * 1024)
#define LO_SPACE_OUT_SIZE     (8 * 1024)
#define LO_SPACE_PATH_SIZE    4096

typedef struct {
    uint8_t  scratch[LO_SPACE_SCRATCH_SIZE];
    uint8_t  inline_out[LO_SPACE_OUT_SIZE];
    char     path[LO_SPACE_PATH_SIZE];
    uint8_t *heap_out;
    int      out_count;
    int64_t  small_bytes;
    int64_t  small_count;
    int      out_errno;
} lo_space_ctx;

// Packed record format for entries that need Go-side handling (dirs, large files, hard links):
//   [uint16 nameLen][uint8 isDir][uint8 multiLink][uint64 dev][uint64 ino][int64 allocBytes][name...]
// Fixed header = 28 bytes.
// Regular single-link files smaller than detail_bytes on the matching device are
// aggregated directly into ctx->small_bytes and ctx->small_count without copying names.
static int lo_space_list_ctx(
    lo_space_ctx *ctx,
    const char *override_path,
    uint64_t expected_dev,
    int restrict_dev,
    int64_t detail_bytes
) {
    ctx->heap_out = NULL;
    ctx->out_count = 0;
    ctx->small_bytes = 0;
    ctx->small_count = 0;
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
    al.commonattr = ATTR_CMN_RETURNED_ATTRS | ATTR_CMN_NAME | ATTR_CMN_DEVID | ATTR_CMN_OBJTYPE | ATTR_CMN_FILEID;
    al.fileattr = ATTR_FILE_LINKCOUNT | ATTR_FILE_ALLOCSIZE;

    uint8_t *out = ctx->inline_out;
    size_t out_len = 0;
    size_t out_cap = LO_SPACE_OUT_SIZE;
    int on_heap = 0;
    int total = 0;
    int64_t sbytes = 0;
    int64_t scount = 0;
    int rc = 0;

    for (;;) {
        int count = getattrlistbulk(fd, &al, ctx->scratch, LO_SPACE_SCRATCH_SIZE, 0);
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
        if (on_heap) {
            free(out);
        }
        return rc;
    }
    if (on_heap) {
        ctx->heap_out = out;
    }
    ctx->out_count = total;
    ctx->small_bytes = sbytes;
    ctx->small_count = scount;
    return (int)out_len;
}
*/
import "C"

import (
	"encoding/binary"
	"path/filepath"
	"unsafe"
)

var spaceCtxChan = make(chan *C.lo_space_ctx, 32)

func acquireSpaceCtx() *C.lo_space_ctx {
	select {
	case ctx := <-spaceCtxChan:
		return ctx
	default:
		return (*C.lo_space_ctx)(C.malloc(C.sizeof_lo_space_ctx))
	}
}

func releaseSpaceCtx(ctx *C.lo_space_ctx) {
	select {
	case spaceCtxChan <- ctx:
	default:
		C.free(unsafe.Pointer(ctx))
	}
}

// visitDir reads path with macOS getattrlistbulk, aggregating small single-link
// files in C and falling back to the portable path on unsupported filesystems.
func (w *spaceWalker) visitDir(node *spaceNode, path string) ([]*spaceNode, bool) {
	ctx := acquireSpaceCtx()
	defer releaseSpaceCtx(ctx)

	var overridePath *C.char
	if len(path) < C.LO_SPACE_PATH_SIZE {
		dst := unsafe.Slice((*byte)(unsafe.Pointer(&ctx.path[0])), C.LO_SPACE_PATH_SIZE)
		n := copy(dst, path)
		dst[n] = 0
	} else {
		overridePath = C.CString(path)
		defer C.free(unsafe.Pointer(overridePath))
	}

	restrictDev := C.int(0)
	if w.restrictDevice {
		restrictDev = 1
	}

	n := C.lo_space_list_ctx(
		ctx,
		overridePath,
		C.uint64_t(w.device),
		restrictDev,
		C.int64_t(spaceDetailBytes),
	)
	if n == -2 {
		return nil, false
	}
	if n < 0 {
		node.partial = true
		w.progress.Skipped.Add(1)
		return nil, true
	}

	if ctx.small_count > 0 {
		sb := int64(ctx.small_bytes)
		sc := int64(ctx.small_count)
		w.progress.Files.Add(sc)
		w.progress.Bytes.Add(sb)
		node.files += sc
		node.otherBytes += sb
		node.otherCount += sc
	}

	outCount := int(ctx.out_count)
	if outCount == 0 {
		if ctx.heap_out != nil {
			C.free(unsafe.Pointer(ctx.heap_out))
		}
		return nil, true
	}
	var raw []byte
	if ctx.heap_out != nil {
		defer C.free(unsafe.Pointer(ctx.heap_out))
		raw = unsafe.Slice((*byte)(unsafe.Pointer(ctx.heap_out)), int(n))
	} else {
		raw = unsafe.Slice((*byte)(unsafe.Pointer(&ctx.inline_out[0])), int(n))
	}

	nameBytes := int(n) - outCount*28
	var nameBuf []byte
	if nameBytes > 0 {
		nameBuf = make([]byte, nameBytes)
	}
	namePos := 0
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
		copy(nameBuf[namePos:], raw[pos+28:pos+28+nl])
		name := unsafe.String(&nameBuf[namePos], nl)
		namePos += nl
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
