//go:build !darwin

package main

func hasLoginLaunchEvent() bool { return false }
