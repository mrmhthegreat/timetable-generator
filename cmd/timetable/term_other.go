//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && !windows

package main

// readHidden is not available on this system: the caller reads the line normally.
func readHidden() (line string, ok bool) { return "", false }
