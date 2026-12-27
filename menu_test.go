package main

import (
	"slices"
	"testing"

	"github.com/egoist/mygo"
)

func TestPendingNavigationKeepsCalculatorImportsAndLastPage(t *testing.T) {
	var s System
	s.queueOrBroadcastPage("energy")
	for _, expression := range []string{"3+4", "7*8"} {
		if err := s.sendCalculatorOpened(expression); err != nil {
			t.Fatal(err)
		}
	}
	if s.pendingPage != "" {
		t.Errorf("calculator left an older navigation to %q queued", s.pendingPage)
	}
	s.queueOrBroadcastPage("settings")
	if s.pendingPage != "settings" || !slices.Equal(s.pendingCalculator, []string{"3+4", "7*8"}) {
		t.Fatalf("pending page %q, imports %q", s.pendingPage, s.pendingCalculator)
	}
}

func TestViewMenuBuildMode(t *testing.T) {
	for _, dev := range []bool{false, true} {
		name := "production"
		if dev {
			name = "development"
		}
		t.Run(name, func(t *testing.T) {
			// Expand through MyGo too: a nil submenu silently restores its defaults.
			menu := mygo.NewMenu([]*mygo.MenuItem{viewMenu(dev)})
			roles := map[mygo.MenuRole]bool{}
			for _, item := range menu.Items()[0].Submenu {
				roles[item.Role] = true
				if !dev && (item.Accelerator == "CmdOrCtrl+R" || item.Accelerator == "Shift+CmdOrCtrl+R") {
					t.Errorf("production registers reload accelerator %q", item.Accelerator)
				}
			}
			for _, role := range []mygo.MenuRole{mygo.RoleReload, mygo.RoleForceReload, mygo.RoleToggleDevTools} {
				if roles[role] != dev {
					t.Errorf("role %s present = %v, want %v", role, roles[role], dev)
				}
			}
			for _, role := range []mygo.MenuRole{mygo.RoleResetZoom, mygo.RoleZoomIn, mygo.RoleZoomOut, mygo.RoleToggleFullScreen} {
				if !roles[role] {
					t.Errorf("missing normal view action %s", role)
				}
			}
		})
	}
}
