//go:build !linux

package main

// inMemory is not known here.
func inMemory(string) bool { return false }
