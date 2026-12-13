//go:build !darwin

package main

func observeAppHide(func())      {}
func unhideAppWithoutActivation() {}
func setDockVisible(bool)        {}
