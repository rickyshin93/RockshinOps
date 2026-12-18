//go:build !darwin

package main

func observeMenuTracking(func()) {}
func menuTracking() bool         { return false }
func menuTrackingActive() bool   { return false }
