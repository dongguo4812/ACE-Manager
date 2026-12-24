//go:build !production

package logging

import (
	"io"
	"log/slog"
)

const defaultLevel = slog.LevelDebug

// Windows GUI builds do not have a reliable stdout handle. Writing to stdout
// first through io.MultiWriter can fail before the file writer is reached.
// Keep application logs in the daily log file; Wails owns terminal diagnostics.
func newOutputWriter(file io.Writer) io.Writer {
	return file
}
