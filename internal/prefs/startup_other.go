//go:build !darwin

package prefs

func HasLoginLaunchEvent() bool { return false }
