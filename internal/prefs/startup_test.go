package prefs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestStartupDefaultAndSystemOptOut(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings", "login-default-applied")
	enabled, calls := false, 0
	s := &Startup{marker: path, read: func() bool { return enabled }, set: func(value bool) error { enabled = value; calls++; return nil }}
	s.Initialize(true)
	if !enabled || calls != 1 || s.Settings().Error != "" {
		t.Fatalf("default was not applied: %+v, calls=%d", s.Settings(), calls)
	}
	// Simulate disabling in OS settings and restarting the app.
	enabled = false
	s.Initialize(true)
	if enabled || calls != 1 {
		t.Fatal("overrode an OS-level opt-out")
	}
	store := NewStore(filepath.Join(t.TempDir(), "prefs.json"), Preferences{}, s, nil, Hooks{})
	ipc := store.IPC()
	if got := ipc.SetOpenAtLogin(true); !got.Enabled || got.Error != "" {
		t.Fatalf("enable: %+v", got)
	}
	if got := ipc.SetOpenAtLogin(false); got.Enabled || got.Error != "" {
		t.Fatalf("disable: %+v", got)
	}
	s.Initialize(true)
	if enabled || calls != 3 {
		t.Fatal("overrode an app-level opt-out")
	}
}

func TestStartupFailureIsVisibleAndNotRepeated(t *testing.T) {
	calls := 0
	s := &Startup{marker: filepath.Join(t.TempDir(), "marker"), read: func() bool { return false }, set: func(bool) error { calls++; return errors.New("approval required") }}
	s.Initialize(true)
	if got := s.Settings(); got.Enabled || got.Error != "approval required" {
		t.Fatalf("failure hidden: %+v", got)
	}
	s.Initialize(true)
	if calls != 1 {
		t.Fatal("automatically retried registration")
	}
	s.set = func(bool) error { return nil }
	if got := s.SetOpenAtLogin(true); got.Error == "" || got.Enabled {
		t.Fatalf("reported an unapplied setting as successful: %+v", got)
	}
}

func TestStartupDevelopmentAndMarkerFailure(t *testing.T) {
	root := t.TempDir()
	s := &Startup{dev: true, marker: filepath.Join(root, "marker"), read: func() bool { t.Fatal("read OS in dev"); return false }, set: func(bool) error { t.Fatal("changed OS in dev"); return nil }}
	s.Initialize(true)
	if got := s.SetOpenAtLogin(true); got.Available || got.Error == "" {
		t.Fatalf("dev enabled: %+v", got)
	}
	if _, err := os.Stat(s.marker); !os.IsNotExist(err) {
		t.Fatalf("dev consumed default: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "file"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	s.dev, s.marker = false, filepath.Join(root, "file", "marker")
	s.read = func() bool { return false }
	s.Initialize(true)
	if got := s.Settings(); got.Error == "" {
		t.Fatal("marker failure hidden")
	}
	if got := s.SetOpenAtLogin(false); got.Error == "" {
		t.Fatal("changed setting without retaining opt-out")
	}
}

func TestStartupConfiguredDefaultOff(t *testing.T) {
	s := &Startup{marker: filepath.Join(t.TempDir(), "marker"), read: func() bool { return false }, set: func(bool) error { t.Fatal("unneeded OS mutation"); return nil }}
	s.Initialize(false)
	if s.Settings().Error != "" {
		t.Fatal(s.Settings())
	}
}
