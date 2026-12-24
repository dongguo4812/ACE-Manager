//go:build production

package logging

import (
	"io"
	"log/slog"
)

const defaultLevel = slog.LevelInfo

func newOutputWriter(file io.Writer) io.Writer {
	return file
}
