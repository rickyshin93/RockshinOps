//go:build !darwin

package screenshot

import "errors"

func ShiftPressed() bool           { return false }
func platform(*Engine) adapter     { return nil }
func publish(string, string) error { return errors.ErrUnsupported }
