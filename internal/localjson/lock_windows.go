package localjson

import (
	"os"

	"golang.org/x/sys/windows"
)

// LockFile acquires an exclusive OS file lock on file until file is closed.
func LockFile(file *os.File) error {
	var offset windows.Overlapped
	return windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &offset)
}
