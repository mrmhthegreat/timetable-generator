//go:build windows

package main

import (
	"bufio"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

var (
	kernel32       = syscall.NewLazyDLL("kernel32.dll")
	getConsoleMode = kernel32.NewProc("GetConsoleMode")
	setConsoleMode = kernel32.NewProc("SetConsoleMode")
)

const enableEchoInput = 0x0004

// readHidden reads a line from the console without showing it. ok is false when
// standard input is not a console (a pipe, a script), so the caller reads normally.
func readHidden() (line string, ok bool) {
	h := os.Stdin.Fd()
	var mode uint32
	if r, _, _ := getConsoleMode.Call(h, uintptr(unsafe.Pointer(&mode))); r == 0 {
		return "", false
	}
	if r, _, _ := setConsoleMode.Call(h, uintptr(mode&^enableEchoInput)); r == 0 {
		return "", false
	}
	defer func() { _, _, _ = setConsoleMode.Call(h, uintptr(mode)) }()
	s, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	os.Stderr.WriteString("\r\n")
	return strings.TrimRight(s, "\r\n"), true
}
