package clipboard

/*
#cgo LDFLAGS: -framework AppKit -framework ImageIO -framework CoreGraphics
#include <stdbool.h>
#include <stdint.h>
#include <stdlib.h>

int64_t rockshin_clipboard_change_count(void);
bool rockshin_clipboard_peek(int64_t previous, bool *accessRequired);
char *rockshin_clipboard_read(int64_t *change, int maxText, int maxImage, int *length,
                             char **format, bool *accessRequired, bool *tooLarge);
bool rockshin_clipboard_write(const char *format, const void *bytes, int length, const void *rich, int richLength);
char *rockshin_clipboard_preview(const char *path, int pixels, int *length);
*/
import "C"

import (
	"errors"
	"strings"
	"unsafe"
)

func clipboardChangeCount() int64 { return int64(C.rockshin_clipboard_change_count()) }

func peekClipboardChange(previous int64) (bool, bool) {
	var accessRequired C.bool
	changed := C.rockshin_clipboard_peek(C.int64_t(previous), &accessRequired)
	return bool(changed), bool(accessRequired)
}

func readClipboardChange(previous int64, maxText, maxImage int) clipboardChange {
	change := C.int64_t(previous)
	var length C.int
	var format *C.char
	var accessRequired, tooLarge C.bool
	data := C.rockshin_clipboard_read(&change, C.int(maxText), C.int(maxImage), &length, &format, &accessRequired, &tooLarge)
	result := clipboardChange{count: int64(change), accessRequired: bool(accessRequired), tooLarge: bool(tooLarge)}
	if data == nil {
		return result
	}
	defer C.free(unsafe.Pointer(data))
	result.content = clipboardContent{format: C.GoString(format), data: C.GoBytes(unsafe.Pointer(data), length)}
	return result
}

func writeClipboardContent(content clipboardContent) error {
	if len(content.data) == 0 {
		return errors.New("clipboard item is empty")
	}
	format := C.CString(content.format)
	defer C.free(unsafe.Pointer(format))
	data := content.data
	var rich []byte
	if clipboardTextFormat(content.format) || strings.HasSuffix(content.format, "+txt") {
		var err error
		data, rich, err = content.textParts()
		if err != nil {
			return err
		}
	}
	if !C.rockshin_clipboard_write(format, unsafe.Pointer(unsafe.SliceData(data)), C.int(len(data)), unsafe.Pointer(unsafe.SliceData(rich)), C.int(len(rich))) {
		return errors.New("macOS did not write the clipboard item")
	}
	return nil
}

func clipboardImagePreview(path string, pixels int) ([]byte, error) {
	name := C.CString(path)
	defer C.free(unsafe.Pointer(name))
	var length C.int
	data := C.rockshin_clipboard_preview(name, C.int(pixels), &length)
	if data == nil {
		return nil, errors.New("could not generate a clipboard image preview")
	}
	defer C.free(unsafe.Pointer(data))
	return C.GoBytes(unsafe.Pointer(data), length), nil
}
