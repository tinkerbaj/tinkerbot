package main

import "golang.org/x/sys/windows"

func init() {
	// Set both input and output console code pages to UTF-8 (65001) so that
	// Unicode characters (emojis, box-drawing, arrows) render correctly in the
	// Windows terminal instead of appearing as garbled UTF-8 byte sequences.
	_ = windows.SetConsoleOutputCP(65001)
	_ = windows.SetConsoleCP(65001)
}
