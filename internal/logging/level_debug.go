//go:build !production

package logging

import "log/slog"

const defaultLevel = slog.LevelDebug
