//go:build darwin || linux

package localjson

import (
	"os"

	"golang.org/x/sys/unix"
)

// LockFile acquires an exclusive OS advisory lock on file until file is closed.
func LockFile(file *os.File) error {
	return unix.Flock(int(file.Fd()), unix.LOCK_EX)
}
