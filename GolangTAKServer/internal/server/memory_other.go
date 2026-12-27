//go:build !linux

package server

// memoryLimit is zero because only Linux sets a limit for a service that the server can read.
func memoryLimit() uint64 { return 0 }
