package displays

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework ApplicationServices -framework CoreAudio -framework IOKit
#include <stdlib.h>
#include <stdint.h>
char *display_list(void);
int display_transfer(uint32_t number, uint64_t port, const char *id, uint8_t *packet, int length, uint8_t *reply, uint32_t replyLength);
int display_access(void);
int display_listen(int on);
void display_feedback(int brightness, int value);
*/
import "C"
import (
	"encoding/json"
	"sync"
	"sync/atomic"
	"unsafe"
)

type native struct{}

func (native) list() ([]target, error) {
	data := C.display_list()
	if data == nil {
		return nil, errUnavailable
	}
	defer C.free(unsafe.Pointer(data))
	var result []target
	if err := json.Unmarshal([]byte(C.GoString(data)), &result); err != nil {
		return nil, errUnavailable
	}
	return result, nil
}

func (native) transfer(t target, packet, reply []byte) error {
	id := C.CString(t.ID)
	defer C.free(unsafe.Pointer(id))
	status := C.display_transfer(C.uint32_t(t.Number), C.uint64_t(t.Port), id,
		(*C.uint8_t)(unsafe.Pointer(&packet[0])), C.int(len(packet)),
		(*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(reply))), C.uint32_t(len(reply)))
	if status == 0 {
		return nil
	}
	if status == -1 {
		return errChanged
	}
	if reply == nil {
		return errWrite
	}
	return errUnavailable
}

var listener atomic.Pointer[Controller]
var tapMu sync.Mutex

func listen(c *Controller, enabled bool) {
	tapMu.Lock()
	defer tapMu.Unlock()
	if enabled {
		listener.Store(c)
	} else if listener.CompareAndSwap(c, nil) {
		C.display_listen(0)
	}
}

func keyStatus(c *Controller) (bool, bool) {
	tapMu.Lock()
	defer tapMu.Unlock()
	access := C.display_access() != 0
	if listener.Load() != c {
		return access, false
	}
	if !access {
		C.display_listen(0)
		return false, false
	}
	return true, C.display_listen(1) != 0
}

//export rockshinDisplayKey
func rockshinDisplayKey(number C.uint32_t, code, direction C.int) C.int {
	if c := listener.Load(); c != nil && c.key(uint32(number), byte(code), int(direction)) {
		return 1
	}
	return 0
}

//export rockshinDisplayChanged
func rockshinDisplayChanged() {
	if c := listener.Load(); c != nil {
		c.Invalidate()
	}
}

func (native) showLevel(code byte, value int) {
	light := 0
	if code == brightness {
		light = 1
	}
	C.display_feedback(C.int(light), C.int(value))
}
