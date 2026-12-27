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
	"sync/atomic"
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
			err := runLidSession(ctx, nil, func() { ready = true; cancel() }, os.Getuid(), func(path string) error {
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
	// Phase 1 pre-pmset handshake.
	conn1, err := listener.AcceptUnix()
	requireAwakeOK(t, err)
	_, err = conn1.Write([]byte("go\n"))
	requireAwakeOK(t, err)
	requireAwakeOK(t, conn1.Close())
	// Phase 2 hold connection: closing the owner socket sends EOF without an explicit stop message.
	conn2, err := listener.AcceptUnix()
	requireAwakeOK(t, err)
	requireAwakeOK(t, conn2.Close())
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
	a.requestLid(func(ctx context.Context, engage func() bool, ready func()) error {
		if !engage() {
			return nil
		}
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
	a.requestLid(func(ctx context.Context, engage func() bool, ready func()) error {
		<-ctx.Done()
		if engage() {
			t.Error("late engage succeeded after endSession")
		}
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
	err := runLidSession(ctx, nil, func() { ready = true; cancel() }, os.Getuid(), func(path string) error {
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
		done <- runLidSession(ctx, nil, func() { t.Error("late activation") }, os.Getuid(), func(path string) error {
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
	a.requestLid(func(context.Context, func() bool, func()) error { return lidPowerResult("cancel") })
	(<-queue)()
	if a.lid != nil || a.lidItem.IsChecked() || !a.lidItem.IsEnabled() || a.assertion == 0 {
		t.Fatal("cancelling authorization should preserve the ordinary session")
	}
	for _, action := range []*mygo.MenuItem{a.lidItem, a.endItem, a.stopItem} {
		requireAwakeOK(t, a.start(0))
		a.requestLid(func(ctx context.Context, engage func() bool, ready func()) error {
			if !engage() {
				return nil
			}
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

// TestLidR18PreReadyWindowAndSyncDispatch verifies Codex Round 18/19 regressions:
//  1. R18-P1-2: Quit arriving AFTER `pmset -a disablesleep 1` succeeds and BEFORE Phase 2 / ready()
//     still waits for sleep restoration, captures exit 44, and blocks Quit.
//  2. R18-P1-2 / R19-P2-2: releaseLid arriving before Phase 1 handshake returns immediately without
//     waiting and denies "go", so the helper exits 0 with zero `pmset -a disablesleep` writes.
//  3. R19-P2-1: An unexpected Phase 1 `nc` failure while the socket still exists exits 45 instead
//     of silently succeeding with exit 0.
//  4. R18-P1-1: Synchronous RunOnMain dispatch inside ready() (both Quit racing ready() and
//     a.refresh() expiring the timed session inside ready()) NEVER deadlocks against <-lid.done.
func TestLidR18PreReadyWindowAndSyncDispatch(t *testing.T) {
	t.Run("quit between pmset disablesleep 1 and ready catches restore failure", func(t *testing.T) {
		a := newKeepAwake([]int{30}, 15)
		a.hasLid = true
		requireAwakeOK(t, a.start(0))
		t.Cleanup(func() { _ = a.stop() })

		syncQueue := make(chan func(), 4)
		a.dispatch = func(fn func()) {
			done := make(chan struct{})
			syncQueue <- func() {
				defer close(done)
				fn()
			}
			<-done // true synchronous mygo.RunOnMain semantics
		}

		dir := t.TempDir()
		afterEnable := filepath.Join(dir, "after-enable")
		releaseGate := filepath.Join(dir, "release-gate")
		// Inject barrier right AFTER fake_pmset -a disablesleep 1 succeeds and BEFORE Phase 2 nc.
		base := fakeLidPower(t, "0", "0")
		marker := `[ "$(state)" = 1 ] || exit 43`
		barrier := marker + fmt.Sprintf(`
: > %q
while [ ! -f %q ]; do sleep 0.01; done`, afterEnable, releaseGate)
		script := strings.Replace(base, marker, barrier, 1)
		if script == base {
			t.Fatal("failed to inject post-pmset barrier")
		}

		var trace string
		var readyCalled atomic.Bool
		a.requestLid(func(ctx context.Context, engage func() bool, ready func()) error {
			return runLidSession(ctx, engage, func() {
				readyCalled.Store(true)
				ready()
			}, os.Getuid(), func(path string) error {
				out, err := exec.Command("/bin/sh", "-c", script, "test", path).CombinedOutput()
				trace = string(out)
				var exit *exec.ExitError
				if errors.As(err, &exit) {
					return lidPowerResult(strconv.Itoa(exit.ExitCode()))
				}
				return err
			})
		})

		// Wait until fake_pmset -a disablesleep 1 has ALREADY succeeded while Phase 2 / ready() has NOT run!
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(afterEnable); err == nil {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if _, err := os.Stat(afterEnable); err != nil {
			t.Fatal("helper did not reach post-pmset barrier")
		}
		if readyCalled.Load() {
			t.Fatal("expected ready() not yet called at post-pmset barrier")
		}

		// Trigger Quit (releaseLidForQuit) in this exact window, then release the helper barrier.
		quitDone := make(chan error, 1)
		go func() {
			// Run releaseLidForQuit while barrier releases shortly after so releaseLid blocks on <-lid.done.
			quitDone <- a.releaseLidForQuit()
		}()
		time.Sleep(20 * time.Millisecond)
		requireAwakeOK(t, os.WriteFile(releaseGate, []byte("go"), 0o600))

		select {
		case err := <-quitDone:
			if err == nil || !strings.Contains(err.Error(), "pmset -a disablesleep 0") {
				t.Fatalf("R18-P1-2: expected restore failure (exit 44) during pre-ready Quit, got err=%v trace=%q", err, trace)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("R18-P1-2: releaseLidForQuit deadlocked or timed out")
		}
		if trace != "set 1\nset 0\n" {
			t.Fatalf("expected pmset enable+restore attempt, got trace=%q", trace)
		}
		// Drain final cleanup callback from synchronous queue cleanly.
		select {
		case fn := <-syncQueue:
			fn()
		case <-time.After(3 * time.Second):
			t.Fatal("missing final cleanup dispatch")
		}
	})

	t.Run("releaseLid before Phase 1 handshake aborts with zero pmset writes", func(t *testing.T) {
		a := newKeepAwake([]int{30}, 15)
		a.hasLid = true
		requireAwakeOK(t, a.start(0))
		t.Cleanup(func() { _ = a.stop() })
		queue := make(chan func(), 4)
		a.dispatch = func(fn func()) { queue <- fn }

		dir := t.TempDir()
		beforePhase1 := filepath.Join(dir, "before-p1")
		releaseGate := filepath.Join(dir, "release-p1")
		base := fakeLidPower(t, "0", "")
		p1 := `cmd=$(/usr/bin/nc -d -U "$1") || { [ ! -S "$1" ] && exit 0; exit 45; }`
		script := strings.Replace(base, p1, fmt.Sprintf(`: > %q
while [ ! -f %q ]; do sleep 0.01; done
`, beforePhase1, releaseGate)+p1, 1)
		if script == base {
			t.Fatal("failed to inject pre-phase1 barrier")
		}

		var trace string
		a.requestLid(func(ctx context.Context, engage func() bool, ready func()) error {
			return runLidSession(ctx, engage, ready, os.Getuid(), func(path string) error {
				out, err := exec.Command("/bin/sh", "-c", script, "test", path).CombinedOutput()
				trace = string(out)
				return err
			})
		})

		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(beforePhase1); err == nil {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if _, err := os.Stat(beforePhase1); err != nil {
			t.Fatal("helper did not reach pre-phase1 barrier")
		}

		// releaseLid MUST return immediately without waiting for the blocked helper.
		requireAwakeOK(t, a.releaseLid())
		// Now let the helper proceed: it must exit 0 with zero `pmset -a disablesleep` writes.
		requireAwakeOK(t, os.WriteFile(releaseGate, []byte("go"), 0o600))
		select {
		case fn := <-queue:
			fn()
		case <-time.After(4 * time.Second):
			t.Fatal("helper did not exit after pre-phase1 cancellation")
		}
		if trace != "" {
			t.Fatalf("canceled pre-phase1 helper must not write pmset disablesleep, got trace=%q", trace)
		}
	})

	t.Run("Phase 1 nc failure while socket exists surfaces exit 45 instead of silent ok", func(t *testing.T) {
		sockPath := filepath.Join(os.TempDir(), fmt.Sprintf("rockshin-p1fail-%d.sock", os.Getpid()))
		_ = os.Remove(sockPath)
		listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: sockPath, Net: "unix"})
		requireAwakeOK(t, err)
		defer listener.Close()

		// Replace only the Phase 1 nc invocation with a failing stub while the socket remains open.
		base := fakeLidPower(t, "0", "")
		script := strings.Replace(base, `cmd=$(/usr/bin/nc -d -U "$1")`, `cmd=$(false)`, 1)
		if script == base {
			t.Fatal("failed to stub Phase 1 nc")
		}
		out, err := exec.Command("/bin/sh", "-c", script, "test", sockPath).CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 45 {
			t.Fatalf("R19-P2-1: expected exit 45 on Phase 1 nc failure while socket exists, got err=%v out=%q", err, out)
		}
		if string(out) != "" {
			t.Fatalf("expected zero pmset writes on Phase 1 nc failure, got %q", out)
		}
		if resErr := lidPowerResult(strconv.Itoa(exit.ExitCode())); resErr == nil {
			t.Fatal("expected non-nil user error for exit 45")
		}
	})

	t.Run("timer expiry inside ready callback with synchronous RunOnMain does not deadlock", func(t *testing.T) {
		a := newKeepAwake([]int{30}, 15)
		a.hasLid = true
		requireAwakeOK(t, a.start(time.Minute))
		t.Cleanup(func() { _ = a.stop() })

		syncQueue := make(chan func(), 4)
		a.dispatch = func(fn func()) {
			done := make(chan struct{})
			syncQueue <- func() {
				defer close(done)
				fn()
			}
			<-done // true synchronous mygo.RunOnMain semantics
		}

		a.requestLid(func(ctx context.Context, engage func() bool, ready func()) error {
			if !engage() {
				return nil
			}
			ready()
			<-ctx.Done()
			return nil
		})

		// Force the timed session to be already expired when ready()'s main-thread callback runs a.refresh()!
		a.deadline = awakeClock() - time.Second

		// Execute ready()'s callback on the "main thread": a.refresh() -> a.stop() -> a.releaseLid() -> <-lid.done.
		// Previously this deadlocked because ready() synchronously awaited RunOnMain!
		cbDone := make(chan struct{})
		go func() {
			defer close(cbDone)
			fn := <-syncQueue
			fn()
		}()
		select {
		case <-cbDone:
		case <-time.After(4 * time.Second):
			t.Fatal("R18-P1-1: deadlocked when a.refresh() expired timed session inside ready() under synchronous RunOnMain")
		}
		// Drain the final post-done dispatch callback.
		select {
		case fn := <-syncQueue:
			fn()
		case <-time.After(3 * time.Second):
			t.Fatal("missing post-done dispatch callback")
		}
		if a.lid != nil || a.assertion != 0 {
			t.Fatalf("expected clean teardown after expiry in ready(), got lid=%v assertion=%d", a.lid, a.assertion)
		}
	})
}
