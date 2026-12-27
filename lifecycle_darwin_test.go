package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
	"rockshinops/internal/launcher"
)

// A subprocess runs the real AppKit loop on its main thread. A unit test of
// a close predicate would miss MyGo asking hidden windows to close on Quit.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "--verify-update-progress":
			runUpdateProgressVerification()
			return
		case "--verify-native":
			runNativeVerification()
			return
		case "--quit-canceled-after-close":
			runLateQuitCancellation()
			return
		case "--launcher-startup", "--launcher-quit":
			runLauncherLifecycle(os.Args[1] == "--launcher-startup")
			return
		}
	}
	os.Exit(m.Run())
}

func runLauncherLifecycle(lazyStartup bool) {
	mygo.App.SetName("RockshinOps Lifecycle Test")
	mygo.App.Dock.Hide()
	mygo.App.WhenReady(func() {
		l := &launcher.Service{}
		l.SetPresenter(showInactive)
		if lazyStartup {
			var err error
			l, err = launcher.New(filepath.Join(os.Getenv("HOME"), "launcher.json"), launcher.Prefs{Enabled: true, Shortcut: "Ctrl+Alt+Shift+F18"}, "", launcher.Config{}, launcher.Deps{Present: showInactive})
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(2)
			}
			l.PrewarmPanel()
			if l.Panel() != nil {
				fmt.Fprintln(os.Stderr, "inactive Launcher allocated a WebView")
				os.Exit(2)
			}
			l.Start()
			if l.LastError() != "" {
				fmt.Fprintln(os.Stderr, l.LastError())
				os.Exit(2)
			}
			started := time.Now()
			l.PrewarmPanel()
			fmt.Printf("native: launcher prewarm %s\n", time.Since(started))
			if l.Panel() == nil || l.Panel().IsVisible() || len(mygo.Windows()) != 1 {
				fmt.Fprintln(os.Stderr, "enabled Launcher did not prepare a hidden WebView")
				os.Exit(2)
			}
			started = time.Now()
			l.Toggle()
			fmt.Printf("native: launcher first toggle %s\n", time.Since(started))
			started = time.Now()
			l.Toggle()
			fmt.Printf("native: launcher shortcut hide %s\n", time.Since(started))
			if l.Panel().IsVisible() {
				fmt.Fprintln(os.Stderr, "shortcut did not hide Launcher")
				os.Exit(2)
			}
			started = time.Now()
			l.Toggle()
			fmt.Printf("native: launcher warm toggle %s\n", time.Since(started))
			started = time.Now()
			l.Hide()
			fmt.Printf("native: launcher direct hide %s\n", time.Since(started))
			if l.Panel().IsVisible() {
				fmt.Fprintln(os.Stderr, "direct hide did not hide Launcher")
				os.Exit(2)
			}
			l.Toggle()
		} else {
			l.EnsurePanel()
		}
		panel := l.Panel()
		if panel == nil {
			fmt.Fprintln(os.Stderr, "first invocation did not create the panel")
			os.Exit(2)
		}
		if animation := objc.Send[int](objc.ID(panel.NativeHandle()), objc.RegisterName("animationBehavior")); animation != 2 {
			fmt.Fprintf(os.Stderr, "launcher window animation behavior %d, want none\n", animation)
			os.Exit(2)
		}
		if !lazyStartup {
			showInactive(panel, true)
		}
		if level := objc.Send[int](objc.ID(panel.NativeHandle()), objc.RegisterName("level")); level <= 29 {
			fmt.Fprintf(os.Stderr, "launcher window level %d is covered by Launchpad and its Dock (levels 27 and 29)\n", level)
			os.Exit(2)
		}
		closeAndQuit := func() {
			panel.Close()
			if panel.IsVisible() || len(mygo.Windows()) != 1 {
				fmt.Fprintln(os.Stderr, "ordinary close must hide and retain the launcher")
				os.Exit(2)
			}
			mygo.App.Quit()
		}
		if lazyStartup {
			// Simulate reopening the launcher before a slow device operation returns.
			priorVersion := l.PanelVersion()
			panel.Hide()
			l.Show(false)
			l.HideIfCurrent(priorVersion)
			if !panel.IsVisible() {
				fmt.Fprintln(os.Stderr, "previous action dismissed a newer launcher invocation")
				os.Exit(2)
			}
			closeAndQuit()
			return
		}
		// A failed Keep Awake release may cancel the first quit attempt.
		off := mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) { e.PreventDefault() })
		mygo.App.OnQuitCanceled(func() {
			off()
			closeAndQuit()
		})
		mygo.App.Quit()
	})
	err := mygo.App.Run()
	requireNative(err == nil, "launcher lifecycle: %v", err)
	fmt.Println("native: explicit quit complete")
}

func checkAppKitChild(t *testing.T, scenario string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], scenario)
	home, err := os.MkdirTemp(os.Getenv("GOTMPDIR"), "rockshinops-appkit-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// WebKit can finish creating its WebsiteData database after AppKit exits.
		deadline := time.Now().Add(time.Second)
		for {
			err := os.RemoveAll(home)
			if err == nil {
				return
			}
			if !errors.Is(err, syscall.ENOTEMPTY) || time.Now().After(deadline) {
				t.Errorf("remove AppKit test home: %v", err)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	cmd.Env = append(os.Environ(), "HOME="+home, "CFFIXED_USER_HOME="+home, "XDG_CONFIG_HOME="+home)
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil || !bytes.Contains(out, []byte("native: explicit quit complete")) {
		t.Fatalf("%s failed: %v (context: %v)", scenario, err, ctx.Err())
	}
}

func TestLauncherPrewarmsHiddenWindow(t *testing.T) {
	checkAppKitChild(t, "--launcher-startup")
}

func TestQuitWithHiddenLauncher(t *testing.T) {
	checkAppKitChild(t, "--launcher-quit")
}

func TestNativeDesktop(t *testing.T) {
	checkAppKitChild(t, "--verify-native")
}

func TestNativeWindowsAfterLateQuitCancellation(t *testing.T) {
	checkAppKitChild(t, "--quit-canceled-after-close")
}

func runLateQuitCancellation() {
	mygo.App.SetName("RockshinOps Quit Cancellation Test")
	mygo.App.Dock.Hide()
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.WhenReady(func() {
		d := &desktop{service: &System{}, dock: func(bool) {}, present: showInactive}
		d.show(false)
		d.service.mainInitialized = true
		l := &launcher.Service{}
		l.EnsurePanel()
		firstMain, firstPanel := d.mainWin, l.Panel()
		showInactive(firstPanel, false)
		mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { d.markQuitting() })
		off := mygo.App.OnWillQuit(func(e *mygo.QuitEvent) { e.PreventDefault() })
		mygo.App.OnQuitCanceled(func() {
			off()
			d.cancelQuit()
			requireNative(firstMain.IsDestroyed() && firstPanel.IsDestroyed(), "quit did not reach window destruction")
			requireNative(d.mainWin == nil && !d.service.mainInitialized && !d.service.mainVisible.Load(), "destroyed main window still active")
			requireNative(l.Panel() == nil && !l.PanelVisible(), "destroyed launcher still active")
			d.show(false)
			d.service.queueOrBroadcastPage("settings")
			d.service.flushPendingOpen(firstMain)
			requireNative(!d.service.mainInitialized && d.service.pendingPage == "settings", "late initialization from destroyed window consumed pending navigation")
			d.service.flushPendingOpen(d.mainWin)
			requireNative(d.service.mainInitialized && d.service.pendingPage == "", "new window did not flush pending navigation")
			l.EnsurePanel()
			panel := l.Panel()
			requireNative(d.mainWin.IsVisible() && panel != nil && !panel.IsDestroyed(), "windows not recreated after cancellation")
			showInactive(panel, false)
			panel.Close()
			d.mainWin.Close()
			requireNative(!panel.IsVisible() && !d.mainWin.IsVisible() && len(mygo.Windows()) == 2, "ordinary close must still hide both windows")
			mygo.App.Quit()
		})
		mygo.App.Quit()
	})
	err := mygo.App.Run()
	requireNative(err == nil, "late quit cancellation: %v", err)
	fmt.Println("native: explicit quit complete")
}
