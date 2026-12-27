//go:build !darwin

package launcher

import (
	"errors"

	"github.com/egoist/mygo"
)

func setLauncherPanelLevel(*mygo.Window) {}

func (l *Service) launchItem(path string, app *mygo.InstalledApp, version uint64) error {
	var err error
	if app != nil {
		err = mygo.Shell.LaunchApp(*app)
	} else {
		err = mygo.Shell.OpenPath(path)
	}
	if err == nil {
		l.hideIfCurrent(version)
	}
	return err
}

func spotlightHoldsShortcut(string) bool { return false }

// OpenShortcutSettings opens the Keyboard settings, where Spotlight's shortcut is turned off.
func (l *Service) OpenShortcutSettings() error {
	return errors.New("shortcut settings are available on macOS only")
}

func toggleSystemAppearance() error { return errors.ErrUnsupported }
func lockScreen() error             { return errors.ErrUnsupported }
