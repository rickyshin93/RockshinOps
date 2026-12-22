package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
	"rockshinops/internal/fileindex"
)

// A subprocess runs the real AppKit loop on its main thread. A unit test of
// a close predicate would miss MyGo asking hidden windows to close on Quit.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "--verify-native":
			runNativeVerification()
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
		l := &launcher{present: showInactive}
		if lazyStartup {
			var err error
			l, err = newLauncher(filepath.Join(os.Getenv("HOME"), "launcher.json"), launcherPrefs{Enabled: true, Shortcut: "Ctrl+Alt+Shift+F18"}, "", fileindex.Rules{}, nil, time.Hour)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(2)
			}
			l.present = showInactive
			l.prewarmPanel()
			if l.panel.Load() != nil {
				fmt.Fprintln(os.Stderr, "inactive Launcher allocated a WebView")
				os.Exit(2)
			}
			l.start()
			if l.lastError != "" {
				fmt.Fprintln(os.Stderr, l.lastError)
				os.Exit(2)
			}
			started := time.Now()
			l.prewarmPanel()
			fmt.Printf("native: launcher prewarm %s\n", time.Since(started))
			if l.panel.Load() == nil || l.panel.Load().IsVisible() || len(mygo.Windows()) != 1 {
				fmt.Fprintln(os.Stderr, "enabled Launcher did not prepare a hidden WebView")
				os.Exit(2)
			}
			started = time.Now()
			l.toggle()
			fmt.Printf("native: launcher first toggle %s\n", time.Since(started))
			started = time.Now()
			l.toggle()
			fmt.Printf("native: launcher shortcut hide %s\n", time.Since(started))
			if l.panel.Load().IsVisible() {
				fmt.Fprintln(os.Stderr, "shortcut did not hide Launcher")
				os.Exit(2)
			}
			started = time.Now()
			l.toggle()
			fmt.Printf("native: launcher warm toggle %s\n", time.Since(started))
			started = time.Now()
			l.hide()
			fmt.Printf("native: launcher direct hide %s\n", time.Since(started))
			if l.panel.Load().IsVisible() {
				fmt.Fprintln(os.Stderr, "direct hide did not hide Launcher")
				os.Exit(2)
			}
			l.toggle()
		} else {
			l.ensurePanel()
		}
		panel := l.panel.Load()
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
			l.actions = map[string]launcherAction{"quick:test": {run: func() error {
				panel.Hide()
				l.show(false)
				return nil
			}}}
			if err := l.runQuickAction("quick:test", "open"); err != nil || !panel.IsVisible() {
				fmt.Fprintln(os.Stderr, "previous action dismissed a newer launcher invocation", err)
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
	home := t.TempDir()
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
