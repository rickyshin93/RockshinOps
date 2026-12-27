package launcher

/*
#cgo LDFLAGS: -framework AppKit
#include <stdint.h>
#include <stdlib.h>

int rockshin_lock_screen(void);
void rockshin_launcher_open_item(const char *path, int application, uintptr_t token);
*/
import "C"

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/cgo"
	"unsafe"

	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
	"rockshinops/internal/localization"
)

func setLauncherPanelLevel(panel *mygo.Window) {
	// On Sequoia, Launchpad is at level 27 and its Dock is at 29.
	const aboveLaunchpad = 30
	objc.ID(panel.NativeHandle()).Send(objc.RegisterName("setLevel:"), aboveLaunchpad)
	const noWindowAnimation = 2 // NSWindowAnimationBehaviorNone
	objc.ID(panel.NativeHandle()).Send(objc.RegisterName("setAnimationBehavior:"), noWindowAnimation)
}

func (l *Service) launchItem(itemPath string, app *mygo.InstalledApp, version uint64) error {
	panel := l.panel.Load()
	var started, wasVisible bool
	result := make(chan error, 1)
	handle := cgo.NewHandle(result)
	path := C.CString(itemPath)
	defer C.free(unsafe.Pointer(path))
	var application C.int
	if app != nil {
		application = 1
	}
	mygo.RunOnMain(func() {
		if l.panelVersion.Load() != version {
			return
		}
		started = true
		wasVisible = panel != nil && panel.IsVisible()
		if wasVisible {
			panel.Hide()
		}
		C.rockshin_launcher_open_item(path, application, C.uintptr_t(handle))
	})
	if !started {
		handle.Delete()
		if l.panelVersion.Load() != version {
			return errors.New(localization.T("操作已变化，请重新搜索。"))
		}
		return errors.New("launcher is shutting down")
	}
	err := <-result
	if err != nil && wasVisible {
		mygo.RunOnMain(func() {
			// Leave a later invocation in charge if the user reopened the launcher.
			if l.panelVersion.Load() == version {
				l.present(panel, false)
			}
		})
	}
	return err
}

//export rockshin_launcher_open_completed
func rockshin_launcher_open_completed(token C.uintptr_t, message *C.char) {
	handle := cgo.Handle(token)
	result := handle.Value().(chan error)
	handle.Delete()
	var err error
	if message != nil {
		err = errors.New(C.GoString(message))
	}
	result <- err
}

func spotlightHoldsShortcut(shortcut string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	plist := filepath.Join(home, "Library", "Preferences", "com.apple.symbolichotkeys.plist")
	data, err := exec.Command("/usr/bin/plutil", "-extract", "AppleSymbolicHotKeys.64", "json", "-o", "-", plist).Output()
	return spotlightConflict(shortcut, data, err)
}

// OpenShortcutSettings opens the Keyboard settings, where Spotlight's shortcut is turned off.
func (l *Service) OpenShortcutSettings() error {
	return mygo.Shell.OpenExternal("x-apple.systempreferences:com.apple.preference.keyboard?Shortcuts")
}

func toggleSystemAppearance() error {
	const script = `tell application "System Events" to tell appearance preferences to set dark mode to not dark mode`
	if err := exec.Command("/usr/bin/osascript", "-e", script).Run(); err != nil {
		return errors.New(localization.T("无法切换外观，请检查系统的自动化权限。"))
	}
	return nil
}

func lockScreen() error {
	if C.rockshin_lock_screen() == 0 {
		return errors.New(localization.T("无法锁屏，请检查辅助功能权限。"))
	}
	return nil
}
