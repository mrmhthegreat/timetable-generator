//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package main

import (
	"bufio"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

func ioctl(fd, req uintptr, t *syscall.Termios) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(unsafe.Pointer(t))); e != 0 {
		return e
	}
	return nil
}

// readHidden reads a line from the terminal without showing it. ok is false when
// standard input is not a terminal (a pipe, a script), so the caller reads normally.
func readHidden() (line string, ok bool) {
	fd := os.Stdin.Fd()
	var old syscall.Termios
	if err := ioctl(fd, ioctlGetTermios, &old); err != nil {
		return "", false
	}
	quiet := old
	quiet.Lflag &^= syscall.ECHO
	if err := ioctl(fd, ioctlSetTermios, &quiet); err != nil {
		return "", false
	}
	defer func() { _ = ioctl(fd, ioctlSetTermios, &old) }()
	s, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	os.Stderr.WriteString("\n")
	return strings.TrimRight(s, "\r\n"), true
}
