package main

/*
#include <stdint.h>
#include <stdlib.h>

uintptr_t roc_progress_create(uintptr_t owner, const char *cancel);
void roc_progress_set(uintptr_t window, const char *title, const char *message, double progress);
void roc_progress_show(uintptr_t window);
void roc_progress_close(uintptr_t window);
*/
import "C"

import (
	"context"
	"runtime/cgo"
	"unsafe"

	"github.com/egoist/mygo"
)

// AppKit owns the window until it closes. All access goes through MyGo's main thread.
type updateProgressWindow struct {
	window  C.uintptr_t
	cancel  context.CancelFunc
	offQuit func()
}

func newUpdateProgressWindow(title string, cancel context.CancelFunc) updateProgressUI {
	p := &updateProgressWindow{cancel: cancel}
	mygo.RunOnMain(func() {
		p.create(title)
		C.roc_progress_show(p.window)
	})
	return p
}

func (p *updateProgressWindow) create(title string) {
	label := C.CString(updateText().Cancel)
	defer C.free(unsafe.Pointer(label))
	p.window = C.roc_progress_create(C.uintptr_t(cgo.NewHandle(p)), label)
	p.offQuit = mygo.App.OnQuit(func() { C.roc_progress_close(p.window) })
	p.Set(title, "", -1)
}

func (p *updateProgressWindow) Set(title, message string, progress float64) {
	mygo.RunOnMain(func() {
		if p.window == 0 {
			return
		}
		text, detail := C.CString(title), C.CString(message)
		C.roc_progress_set(p.window, text, detail, C.double(progress))
		C.free(unsafe.Pointer(text))
		C.free(unsafe.Pointer(detail))
	})
}

func (p *updateProgressWindow) Close() {
	mygo.RunOnMain(func() {
		p.cancel = nil // Completed by the updater. A user close cancels the request instead.
		C.roc_progress_close(p.window)
	})
}

//export rockshin_progress_closed
func rockshin_progress_closed(token C.uintptr_t) {
	handle := cgo.Handle(token)
	p := handle.Value().(*updateProgressWindow)
	handle.Delete()
	p.offQuit()
	cancel := p.cancel
	*p = updateProgressWindow{}
	if cancel != nil {
		cancel()
	}
}
