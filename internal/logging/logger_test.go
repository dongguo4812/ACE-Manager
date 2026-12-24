package logging

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoggerWritesOneDateNamedFile(t *testing.T) {
	dir := t.TempDir()
	logger, err := New(dir, 30)
	if err != nil { t.Fatal(err) }
	logger.Debug("debug detail", "module", "test", "value", 42)
	logger.Info("test event", "module", "test", "value", 42)
	if err := logger.Close(); err != nil { t.Fatal(err) }
	name := filePrefix + time.Now().Format(dateLayout) + ".log"
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil { t.Fatalf("read daily log: %v", err) }
	if !strings.Contains(string(data), "debug detail") || !strings.Contains(string(data), "test event") || !strings.Contains(string(data), "module=test") {
		t.Fatalf("unexpected log contents: %s", data)
	}
	entries, err := os.ReadDir(dir)
	if err != nil { t.Fatal(err) }
	if len(entries) != 1 { t.Fatalf("expected exactly one log file, got %d", len(entries)) }
}

func TestRetentionRemovesExpiredFiles(t *testing.T) {
	dir := t.TempDir()
	expired := filepath.Join(dir, filePrefix+"2020-01-01.log")
	recent := filepath.Join(dir, filePrefix+time.Now().Format(dateLayout)+".log")
	for _, path := range []string{expired, recent} {
		if err := os.WriteFile(path, []byte("log"), 0o600); err != nil { t.Fatal(err) }
	}
	logger, err := New(dir, 30)
	if err != nil { t.Fatal(err) }
	defer logger.Close()
	if _, err := os.Stat(expired); !os.IsNotExist(err) { t.Fatalf("expected expired log removed, stat err=%v", err) }
	if _, err := os.Stat(recent); err != nil { t.Fatalf("expected recent log to remain: %v", err) }
}

func TestZeroRetentionKeepsOldFiles(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, filePrefix+"2020-01-01.log")
	if err := os.WriteFile(old, []byte("log"), 0o600); err != nil { t.Fatal(err) }
	logger, err := New(dir, 0)
	if err != nil { t.Fatal(err) }
	defer logger.Close()
	if _, err := os.Stat(old); err != nil { t.Fatalf("zero retention should preserve logs: %v", err) }
}
