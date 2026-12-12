//go:build !darwin

package main

import (
	"errors"

	"github.com/egoist/mygo"
)

func setLauncherPanelLevel(*mygo.Window) {}

func (l *launcher) launchApp(app mygo.InstalledApp) error {
	version := l.panelVersion.Load()
	if err := mygo.Shell.LaunchApp(app); err != nil {
		return err
	}
	l.hideIfCurrent(version)
	return nil
}

func spotlightHoldsShortcut(string) bool { return false }

// OpenShortcutSettings opens the Keyboard settings, where Spotlight's shortcut is turned off.
func (s *System) OpenShortcutSettings() error {
	return errors.New("shortcut settings are available on macOS only")
}

func toggleSystemAppearance() error { return errors.ErrUnsupported }
func lockScreen() error             { return errors.ErrUnsupported }
