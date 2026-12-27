//go:build !darwin && !linux && !windows

package localjson

import (
	"errors"
	"os"
)

func LockFile(*os.File) error {
	return errors.New("file locking is unavailable on this platform")
}
