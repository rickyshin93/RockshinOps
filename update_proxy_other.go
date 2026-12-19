//go:build !darwin

package main

// Other platforms use MyGo's built-in feed and proxy handling.
func configureUpdateClient(*System) {}
