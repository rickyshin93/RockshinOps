//go:build !darwin

package main

import (
	"context"
	"errors"
	"time"
)

func takeIdleSleepAssertion(time.Duration, bool) (uint32, error) { return 0, errors.ErrUnsupported }
func releaseIdleSleepAssertion(uint32) error                     { return errors.ErrUnsupported }

var awakeClockOrigin = time.Now()

func awakeClock() time.Duration { return time.Since(awakeClockOrigin) }

func awakeAssertionActive(uint32) bool { return false }
func awakeAppRunning(string) bool      { return false }
func editAwakeRules(awakeRules, bool) (awakeRules, bool, error) {
	return awakeRules{}, false, errors.ErrUnsupported
}
func pickAwakeDuration(int) (time.Duration, error) { return 0, errors.ErrUnsupported }

func macHasLid() bool                                    { return false }
func holdLid(context.Context, func() bool, func()) error { return errors.ErrUnsupported }
