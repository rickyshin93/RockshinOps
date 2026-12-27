//go:build !darwin && !linux

package diskops

import "io/fs"

func fileChangeTime(fs.FileInfo) int64 { return 0 }
