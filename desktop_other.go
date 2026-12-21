//go:build !windows

package main

func detectDesktop() (*desktop, error) { return nil, nil }
func lockBusy(error) bool              { return false }
