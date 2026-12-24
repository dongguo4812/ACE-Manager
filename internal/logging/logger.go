package logging

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const filePrefix = "ACE-Manager-"
const dateLayout = "2006-01-02"

type Logger struct {
	writer *dailyWriter
	level *slog.LevelVar
	log *slog.Logger
}

func New(directory string, retentionDays int) (*Logger, error) {
	if retentionDays < 0 || retentionDays > 3650 { return nil, fmt.Errorf("retention days must be between 0 and 3650") }
	if err := os.MkdirAll(directory, 0o700); err != nil { return nil, fmt.Errorf("create log directory: %w", err) }
	writer := &dailyWriter{directory: directory, retentionDays: retentionDays}
	if err := writer.prune(); err != nil { return nil, fmt.Errorf("prune expired logs: %w", err) }
	if err := writer.rotate(time.Now()); err != nil { return nil, fmt.Errorf("open daily log: %w", err) }
	level := new(slog.LevelVar)
	level.Set(slog.LevelInfo)
	handler := slog.NewTextHandler(io.MultiWriter(os.Stdout, writer), &slog.HandlerOptions{Level: level})
	return &Logger{writer: writer, level: level, log: slog.New(handler)}, nil
}

func (l *Logger) Info(message string, args ...any) { l.log.Info(message, args...) }
func (l *Logger) Warn(message string, args ...any) { l.log.Warn(message, args...) }
func (l *Logger) Error(message string, args ...any) { l.log.Error(message, args...) }
func (l *Logger) Debug(message string, args ...any) { l.log.Debug(message, args...) }

func (l *Logger) SetLevel(value string) error {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "DEBUG": l.level.Set(slog.LevelDebug)
	case "INFO": l.level.Set(slog.LevelInfo)
	case "WARN", "WARNING": l.level.Set(slog.LevelWarn)
	case "ERROR": l.level.Set(slog.LevelError)
	default: return fmt.Errorf("unsupported log level %q", value)
	}
	return nil
}
func (l *Logger) SetRetentionDays(days int) error {
	if err := l.writer.setRetentionDays(days); err != nil { return err }
	l.Info("log retention policy applied", "retention_days", days)
	return nil
}
func (l *Logger) LogDir() string { return l.writer.directory }
func (l *Logger) CurrentFile() string { return l.writer.currentPath() }
func (l *Logger) Close() error { return l.writer.Close() }

type dailyWriter struct {
	mu sync.Mutex
	directory string
	retentionDays int
	currentDate string
	file *os.File
}
func (w *dailyWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := time.Now()
	if err := w.rotateLocked(now); err != nil { return 0, err }
	return w.file.Write(p)
}
func (w *dailyWriter) rotate(now time.Time) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.rotateLocked(now)
}
func (w *dailyWriter) rotateLocked(now time.Time) error {
	date := now.Format(dateLayout)
	if w.file != nil && w.currentDate == date { return nil }
	if w.file != nil {
		if err := w.file.Close(); err != nil { return err }
		w.file = nil
	}
	path := filepath.Join(w.directory, filePrefix+date+".log")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil { return err }
	w.file, w.currentDate = file, date
	return w.pruneLocked(now)
}
func (w *dailyWriter) setRetentionDays(days int) error {
	if days < 0 || days > 3650 { return fmt.Errorf("retention days must be between 0 and 3650") }
	w.mu.Lock()
	defer w.mu.Unlock()
	w.retentionDays = days
	return w.pruneLocked(time.Now())
}
func (w *dailyWriter) prune() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.pruneLocked(time.Now())
}
func (w *dailyWriter) pruneLocked(now time.Time) error {
	if w.retentionDays == 0 { return nil }
	cutoff := now.AddDate(0, 0, -w.retentionDays)
	entries, err := os.ReadDir(w.directory)
	if err != nil { return err }
	for _, entry := range entries {
		if entry.IsDir() { continue }
		name := entry.Name()
		if !strings.HasPrefix(name, filePrefix) || !strings.HasSuffix(name, ".log") { continue }
		dateText := strings.TrimSuffix(strings.TrimPrefix(name, filePrefix), ".log")
		if _, err := strconv.Atoi(strings.ReplaceAll(dateText, "-", "")); err != nil { continue }
		fileDate, err := time.ParseInLocation(dateLayout, dateText, now.Location())
		if err != nil || !fileDate.Before(cutoff) || w.currentDate == dateText { continue }
		if err := os.Remove(filepath.Join(w.directory, name)); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove expired log %s: %w", name, err)
		}
	}
	return nil
}
func (w *dailyWriter) currentPath() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.currentDate == "" { return "" }
	return filepath.Join(w.directory, filePrefix+w.currentDate+".log")
}
func (w *dailyWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil { return nil }
	err := w.file.Close()
	w.file = nil
	return err
}
