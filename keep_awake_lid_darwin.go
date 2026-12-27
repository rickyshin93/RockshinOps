package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
	"rockshinops/internal/localization"
)

// One authorization covers both changes. The privileged shell holds no
// credentials and reads no commands from the app. EOF on the local socket
// also restores sleep if RockshinOps exits without running its quit handler.
const lidPowerScript = `
state() {
    /usr/bin/pmset -g | /usr/bin/awk '$1 == "SleepDisabled" { print $2 }'
}
[ -S "$1" ] || exit 0
case "$(state)" in
    1) exit 41 ;;
    0) ;;
    *) exit 42 ;;
esac
cmd=$(/usr/bin/nc -d -U "$1") || { [ ! -S "$1" ] && exit 0; exit 45; }
case "$cmd" in
    go) ;;
    no) exit 0 ;;
    *) exit 45 ;;
esac
restore() {
    result=$?
    trap - EXIT HUP INT TERM
    if [ "$(state)" != 0 ]; then
        /usr/bin/pmset -a disablesleep 0 || exit 44
    fi
    [ "$(state)" = 0 ] || exit 44
    exit "$result"
}
trap restore EXIT
trap 'exit 45' HUP INT TERM
/usr/bin/pmset -a disablesleep 1 || exit 43
[ "$(state)" = 1 ] || exit 43
/usr/bin/nc -d -U "$1" >/dev/null || [ ! -S "$1" ] || exit 45
`

func lidAuthorization() string {
	return `on run argv
	set cmd to "/bin/sh -c " & quoted form of ` + strconv.Quote(lidPowerScript) + ` & " rockshinops " & quoted form of (item 1 of argv)
	try
		do shell script cmd with administrator privileges
		return "ok"
	on error reason number code
		if code is -128 then return "cancel"
		if code ≥ 41 and code ≤ 45 then return code as text
		error reason number code
	end try
end run`
}

func holdLid(ctx context.Context, engage func() bool, ready func()) error {
	return runLidSession(ctx, engage, ready, 0, func(path string) error {
		out, err := exec.Command("/usr/bin/osascript", "-e", lidAuthorization(), path).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%s %w: %s", localization.T("无法确认睡眠设置，请用 pmset -g 检查 SleepDisabled。"), err, strings.TrimSpace(string(out)))
		}
		return lidPowerResult(strings.TrimSpace(string(out)))
	})
}

func lidPowerResult(result string) error {
	t := localization.T
	switch result {
	case "ok", "cancel":
		return nil
	case "41":
		return errors.New(t("系统睡眠已被禁用，RockshinOps 未更改原设置。"))
	case "42":
		return errors.New(t("无法读取 Mac 的睡眠设置，未开启合盖唤醒。"))
	case "43":
		return errors.New(t("无法禁用系统睡眠，合盖唤醒未开启。"))
	case "44":
		return errors.New(t("未能恢复系统睡眠。请保持通风，在终端中运行 sudo pmset -a disablesleep 0 恢复。"))
	default:
		return fmt.Errorf("%s (%s)", t("合盖唤醒进程意外结束"), result)
	}
}

func acceptLidPeer(listener *net.UnixListener, uid int) (*net.UnixConn, error) {
	conn, err := listener.AcceptUnix()
	if err != nil {
		return nil, err
	}
	// Only the authorized helper can handshake or acknowledge a power change.
	raw, err := conn.SyscallConn()
	if err != nil {
		conn.Close()
		return nil, err
	}
	var cred *unix.Xucred
	var peerErr error
	if err := raw.Control(func(fd uintptr) {
		cred, peerErr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	}); err != nil {
		conn.Close()
		return nil, err
	}
	if peerErr != nil {
		conn.Close()
		return nil, peerErr
	}
	if int(cred.Uid) != uid {
		conn.Close()
		return nil, errors.New(localization.T("无法验证合盖唤醒进程的权限。"))
	}
	return conn, nil
}

func runLidSession(ctx context.Context, engage func() bool, ready func(), uid int, run func(string) error) error {
	path := filepath.Join(os.TempDir(), "rockshin-lid-"+rand.Text())
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return err
	}
	defer listener.Close()
	// Withdrawing a pending request removes the socket before authorization.
	cancelAccept := context.AfterFunc(ctx, func() { listener.Close() })
	defer cancelAccept()
	done := make(chan error, 1)
	go func() {
		done <- run(path)
		listener.Close()
	}()

	// Phase 1: Privileged helper connects BEFORE calling pmset -a disablesleep 1.
	// Commit to engagement under lidSession.mu before writing "go\n" so releaseLid
	// either cancels cleanly before pmset runs or deterministically awaits <-lid.done.
	conn1, err := acceptLidPeer(listener, uid)
	if err != nil {
		if errors.Is(err, net.ErrClosed) {
			return <-done
		}
		listener.Close()
		return err
	}
	if ctx.Err() != nil || (engage != nil && !engage()) {
		_, _ = conn1.Write([]byte("no\n"))
		conn1.Close()
		listener.Close()
		return <-done
	}
	if _, err := conn1.Write([]byte("go\n")); err != nil {
		conn1.Close()
		listener.Close()
		if helperErr := <-done; helperErr != nil {
			return helperErr
		}
		return err
	}
	conn1.Close()

	// Phase 2: Helper has been authorized to run pmset -a disablesleep 1 and now
	// reconnects to hold the session open until EOF. Always await <-done from here
	// onward so lid.done never closes before sleep restoration completes.
	conn2, err := acceptLidPeer(listener, uid)
	if err != nil {
		listener.Close()
		helperErr := <-done
		if errors.Is(err, net.ErrClosed) {
			return helperErr
		}
		return errors.Join(err, helperErr)
	}
	listener.Close()
	defer conn2.Close()
	if ready != nil {
		ready()
	}
	select {
	case <-ctx.Done():
		conn2.Close()
		return <-done
	case err := <-done:
		return err
	}
}
