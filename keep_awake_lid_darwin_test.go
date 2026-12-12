package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

// Use the real shell and local socket, replacing only pmset with a shell
// function. These tests must never execute the authorization prompt.
func fakeLidPower(t *testing.T, state, fail string) string {
	t.Helper()
	script := strings.ReplaceAll(lidPowerScript, "/usr/bin/pmset", "fake_pmset")
	if strings.Contains(strings.ReplaceAll(script, "fake_pmset", ""), "pmset") {
		t.Fatal("unexpected pmset command in test")
	}
	return fmt.Sprintf(`
flag='%s'
fail='%s'
fake_pmset() {
    if [ "$1" = -g ]; then
        printf ' SleepDisabled    %%s\n' "$flag"
    else
        [ "$1" = -a ] && [ "$2" = disablesleep ] || exit 98
        printf 'set %%s\n' "$3"
        [ "$fail" != "$3" ] || return 1
        flag=$3
    fi
}
`, state, fail) + script
}

func TestLidAuthorizationCompilesWithoutExecution(t *testing.T) {
	output := filepath.Join(t.TempDir(), "lid.scpt")
	if out, err := exec.Command("/usr/bin/osacompile", "-o", output, "-e", lidAuthorization()).CombinedOutput(); err != nil {
		t.Fatalf("compile AppleScript: %v: %s", err, out)
	}
}

func TestLidPowerScript(t *testing.T) {
	for _, tc := range []struct {
		name, state, fail string
		ready             bool
		code              int
		trace             string
	}{
		{"normal", "0", "", true, 0, "set 1\nset 0\n"},
		{"already disabled", "1", "", false, 41, ""},
		{"unknown", "?", "", false, 42, ""},
		{"enable failed", "0", "1", false, 43, "set 1\n"},
		{"restore failed", "0", "0", true, 44, "set 1\nset 0\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := fakeLidPower(t, tc.state, tc.fail)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var ready bool
			var trace []byte
			err := runLidSession(ctx, func() { ready = true; cancel() }, os.Getuid(), func(path string) error {
				var err error
				trace, err = exec.Command("/bin/sh", "-c", script, "test", path).CombinedOutput()
				return err
			})
			var exit *exec.ExitError
			code := 0
			if errors.As(err, &exit) {
				code = exit.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			if ready != tc.ready || code != tc.code || string(trace) != tc.trace {
				t.Fatalf("ready=%v exit=%d trace=%q", ready, code, trace)
			}
		})
	}
}

func TestLidPowerRestoresOnOwnerDisconnect(t *testing.T) {
	path := filepath.Join(os.TempDir(), fmt.Sprintf("rockshin-test-%d", os.Getpid()))
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	requireAwakeOK(t, err)
	defer listener.Close()
	requireAwakeOK(t, listener.SetDeadline(time.Now().Add(4*time.Second)))
	cmd := exec.Command("/bin/sh", "-c", fakeLidPower(t, "0", ""), "test", path)
	var trace strings.Builder
	cmd.Stdout = &trace
	requireAwakeOK(t, cmd.Start())
	conn, err := listener.AcceptUnix()
	requireAwakeOK(t, err)
	// Closing the owner socket sends EOF without an explicit stop message.
	requireAwakeOK(t, conn.Close())
	requireAwakeOK(t, cmd.Wait())
	if trace.String() != "set 1\nset 0\n" {
		t.Fatalf("unexpected trace %q", trace.String())
	}
}

func TestLidManualScopeAndExpiry(t *testing.T) {
	a := newKeepAwake([]int{30}, 15)
	t.Cleanup(func() { requireAwakeOK(t, a.stop()) })
	a.hasLid = true
	queue := make(chan func(), 4)
	dispatchNext := func() {
		t.Helper()
		select {
		case fn := <-queue:
			fn()
		case <-time.After(3 * time.Second):
			t.Fatal("no lid status callback")
		}
	}
	a.localize()
	if a.lidItem.IsVisible() {
		t.Fatal("no lid override without a session")
	}
	a.applyMatch(matchPower)
	if !a.lidItem.IsVisible() || a.lid != nil || a.lidItem.IsChecked() {
		t.Fatal("automation may not enable or request a lid override")
	}
	requireAwakeOK(t, a.start(time.Minute))
	a.dispatch = func(fn func()) { queue <- fn }
	a.requestLid(func(ctx context.Context, ready func()) error {
		ready()
		<-ctx.Done()
		return nil
	})
	if a.lidItem.IsChecked() || a.lidItem.IsEnabled() {
		t.Fatal("pending authorization must not appear active")
	}
	dispatchNext()
	if !a.lidItem.IsChecked() {
		t.Fatal("verified override should be checked")
	}
	requireAwakeOK(t, a.toggleDisplay())
	requireAwakeOK(t, a.extend())
	if !a.lidItem.IsChecked() {
		t.Fatal("display and timer adjustments dropped the override")
	}
	a.refreshAt(time.Now(), a.deadline)
	dispatchNext()
	if a.lid != nil || a.lidItem.IsChecked() || a.assertion != 0 || a.lidItem.IsVisible() {
		t.Fatal("timer expiry left a lid override")
	}
	a.applyMatch(matchPower)
	if a.lid != nil || a.lidItem.IsChecked() {
		t.Fatal("a later automatic session inherited a manual override")
	}
}

func TestLidLateApprovalCannotRestartEndedSession(t *testing.T) {
	a := newKeepAwake([]int{30}, 15)
	t.Cleanup(func() { requireAwakeOK(t, a.stop()) })
	requireAwakeOK(t, a.start(0))
	queue := make(chan func(), 2)
	a.dispatch = func(fn func()) { queue <- fn }
	a.requestLid(func(ctx context.Context, ready func()) error {
		<-ctx.Done()
		ready()
		return nil
	})
	requireAwakeOK(t, a.endSession())
	requireAwakeOK(t, a.start(0))
	for range 2 {
		select {
		case fn := <-queue:
			fn()
		case <-time.After(3 * time.Second):
			t.Fatal("cancellation not delivered")
		}
	}
	if a.lid != nil || a.lidItem.IsChecked() || a.assertion == 0 {
		t.Fatal("late authorization changed a new session")
	}
}

func TestLidAuthorizationTransportWithoutPrivileges(t *testing.T) {
	// Compile and run the same quoting and result handling using only an
	// in-memory power flag. Fail before execution if either substitution drifts.
	script := strings.Replace(lidAuthorization(), strconv.Quote(lidPowerScript), strconv.Quote(fakeLidPower(t, "0", "")), 1)
	script = strings.Replace(script, " with administrator privileges", "", 1)
	if strings.Contains(script, "privileges") || strings.Contains(script, "/usr/bin/pmset") || !strings.Contains(script, "fake_pmset") {
		t.Fatal("unsafe test substitution")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ready := false
	err := runLidSession(ctx, func() { ready = true; cancel() }, os.Getuid(), func(path string) error {
		out, err := exec.Command("/usr/bin/osascript", "-e", script, path).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%w: %s", err, out)
		}
		return lidPowerResult(strings.TrimSpace(string(out)))
	})
	requireAwakeOK(t, err)
	if !ready {
		t.Fatal("AppleScript did not open the session")
	}
}

func TestLidCancelledBeforeAuthorization(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan string)
	done := make(chan error, 1)
	continueAuth := make(chan struct{})
	script := fakeLidPower(t, "0", "")
	go func() {
		done <- runLidSession(ctx, func() { t.Error("late activation") }, os.Getuid(), func(path string) error {
			started <- path
			<-continueAuth
			out, err := exec.Command("/bin/sh", "-c", script, "test", path).CombinedOutput()
			if err != nil || len(out) != 0 {
				return fmt.Errorf("late authorization: %v %q", err, out)
			}
			return nil
		})
	}()
	path := <-started
	cancel()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	close(continueAuth)
	requireAwakeOK(t, <-done)
}

func TestLidCancelAndManualStop(t *testing.T) {
	a := newKeepAwake([]int{30}, 15)
	t.Logf("IOKit lid detected: %t", a.hasLid)
	t.Cleanup(func() { requireAwakeOK(t, a.stop()) })
	a.hasLid = false
	requireAwakeOK(t, a.start(0))
	if a.lidItem.IsVisible() {
		t.Fatal("lid control visible on a desktop Mac")
	}
	a.hasLid = true
	queue := make(chan func(), 2)
	a.dispatch = func(fn func()) { queue <- fn }
	a.requestLid(func(context.Context, func()) error { return lidPowerResult("cancel") })
	(<-queue)()
	if a.lid != nil || a.lidItem.IsChecked() || !a.lidItem.IsEnabled() || a.assertion == 0 {
		t.Fatal("cancelling authorization should preserve the ordinary session")
	}
	for _, action := range []*mygo.MenuItem{a.lidItem, a.endItem, a.stopItem} {
		requireAwakeOK(t, a.start(0))
		a.requestLid(func(ctx context.Context, ready func()) error {
			ready()
			<-ctx.Done()
			return nil
		})
		(<-queue)()
		if !a.lidItem.IsChecked() {
			t.Fatal("missing lid state before release")
		}
		action.Click(action, nil)
		(<-queue)()
		if a.lid != nil || a.lidItem.IsChecked() || (a.assertion != 0) != (action == a.lidItem) {
			t.Fatalf("unexpected session state after %q", action.Label)
		}
	}
}
