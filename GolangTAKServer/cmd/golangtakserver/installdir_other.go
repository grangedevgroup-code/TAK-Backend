//go:build !linux

package main

func unixInstallDir() string { return "/usr/local/bin" }

func addAtomicPath(string) {}

func removeAtomicPath() {}
