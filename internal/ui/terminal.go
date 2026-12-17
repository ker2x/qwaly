// Package ui draws the live terminal progress line (the pacman bar) and reads
// the small amount of terminal capability information it needs.
//
// terminal.go reports whether output is a terminal, detects dumb terminals and
// provides the shared $COLUMNS width fallback.
package ui

import (
	"fmt"
	"os"
)

// IsTerminal reports whether f is attached to a terminal (a character device).
func IsTerminal(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// TermDumb reports whether TERM is unset or "dumb" (no cursor/line control).
func TermDumb() bool {
	t := os.Getenv("TERM")
	return t == "" || t == "dumb"
}

// widthFromEnv returns $COLUMNS when it is a positive integer, else 80.
func widthFromEnv() int {
	if c := os.Getenv("COLUMNS"); c != "" {
		var n int
		if _, err := fmt.Sscanf(c, "%d", &n); err == nil && n > 0 {
			return n
		}
	}
	return 80
}
