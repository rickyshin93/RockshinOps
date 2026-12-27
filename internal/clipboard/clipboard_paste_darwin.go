package clipboard

/*
#cgo LDFLAGS: -framework ApplicationServices
#include <stdlib.h>
void rockshin_observe_paste_targets(void);
int rockshin_paste_target(char **name, int *accessible);
int rockshin_activate_target(int version);
int rockshin_target_active(int version);
int rockshin_send_paste(int version);
*/
import "C"
import "unsafe"

func observePasteTargets() { C.rockshin_observe_paste_targets() }
func currentPasteTarget() *PasteTarget {
	var name *C.char
	var accessible C.int
	version := C.rockshin_paste_target(&name, &accessible)
	defer C.free(unsafe.Pointer(name))
	return &PasteTarget{Version: int(version), Name: C.GoString(name), Accessible: accessible != 0}
}
func activatePasteTarget(v int) bool { return C.rockshin_activate_target(C.int(v)) != 0 }
func pasteTargetActive(v int) bool   { return C.rockshin_target_active(C.int(v)) != 0 }
func sendPaste(v int) bool           { return C.rockshin_send_paste(C.int(v)) != 0 }
