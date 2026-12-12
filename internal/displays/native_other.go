//go:build !darwin

package displays

type native struct{}

func (native) list() ([]target, error)               { return nil, errUnsupported }
func (native) transfer(target, []byte, []byte) error { return errUnsupported }
func listen(*Controller, bool)                       {}
func keyStatus(*Controller) (bool, bool)             { return false, false }
func (native) showLevel(byte, int)                   {}
