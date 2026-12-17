//go:build !unix

// terminal_other.go provides the terminal-width fallback for non-Unix systems.
package ui

import "os"

// TermWidth returns the terminal width in columns, falling back to $COLUMNS then 80.
func TermWidth(_ *os.File) int {
	return widthFromEnv()
}
