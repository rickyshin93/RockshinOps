package fileindex

import (
	"encoding/binary"
	"os"
	"syscall"
)

// Creation time is available in the directory listing without opening a
// handle for every folder on Windows.
func directoryID(info os.FileInfo) (id [8]byte) {
	t := info.Sys().(*syscall.Win32FileAttributeData).CreationTime
	binary.LittleEndian.PutUint32(id[:4], t.LowDateTime)
	binary.LittleEndian.PutUint32(id[4:], t.HighDateTime)
	return id
}

func realDirectory(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir()
}
