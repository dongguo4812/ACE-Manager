//go:build !production

package logging

import (
	"io"
	"log/slog"
	"os"
)

const defaultLevel = slog.LevelDebug

func newOutputWriter(file io.Writer) io.Writer {
	return io.MultiWriter(os.Stdout, file)
}
