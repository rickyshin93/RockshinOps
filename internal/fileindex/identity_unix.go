//go:build unix

package fileindex

import (
	"encoding/binary"
	"os"
	"syscall"
)

func directoryID(info os.FileInfo) (id [8]byte) {
	binary.LittleEndian.PutUint64(id[:], uint64(info.Sys().(*syscall.Stat_t).Ino))
	return id
}

// Lstat each component, including symlinks, without allocating a FileInfo
// for every ancestor in a burst of nested watch hints.
func realDirectory(path string) bool {
	var st syscall.Stat_t
	return syscall.Lstat(path, &st) == nil && st.Mode&syscall.S_IFMT == syscall.S_IFDIR
}
