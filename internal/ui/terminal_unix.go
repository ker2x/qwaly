//go:build unix

// terminal_unix.go reads the terminal width with the TIOCGWINSZ ioctl on
// Unix-like systems.
package ui

import (
	"os"
	"syscall"
	"unsafe"
)

type winsize struct {
	rows, cols, xpixel, ypixel uint16
}

// TermWidth returns the terminal width in columns, falling back to $COLUMNS then 80.
func TermWidth(f *os.File) int {
	var ws winsize
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), uintptr(syscall.TIOCGWINSZ), uintptr(unsafe.Pointer(&ws)))
	if errno == 0 && ws.cols > 0 {
		return int(ws.cols)
	}
	return widthFromEnv()
}
