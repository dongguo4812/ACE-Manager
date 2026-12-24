package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/dongguo4812/ACE-Manager/internal/logging"
)

type LogSettings struct {
	RetentionDays int    `json:"retentionDays"`
	LogDirectory  string `json:"logDirectory"`
}
type appSettings struct { LogRetentionDays int `json:"logRetentionDays"` }
type AppService struct {
	mu sync.RWMutex
	logger *logging.Logger
	settings appSettings
	settingsPath string
}

func newAppService(logger *logging.Logger, appDir string) (*AppService, error) {
	if err := os.MkdirAll(appDir, 0o700); err != nil { return nil, fmt.Errorf("create application data directory: %w", err) }
	settingsPath := filepath.Join(appDir, "settings.json")
	settings := appSettings{LogRetentionDays: 30}
	data, err := os.ReadFile(settingsPath)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &settings); err != nil {
			logger.Warn("settings file is invalid; defaults will be used", "path", settingsPath, "error", err)
			settings = appSettings{LogRetentionDays: 30}
		}
	case errors.Is(err, os.ErrNotExist):
		logger.Info("settings file not found; using defaults", "path", settingsPath)
	default:
		return nil, fmt.Errorf("read application settings: %w", err)
	}
	if settings.LogRetentionDays < 0 || settings.LogRetentionDays > 3650 {
		logger.Warn("configured log retention is out of range; resetting to default", "value", settings.LogRetentionDays)
		settings.LogRetentionDays = 30
	}
	if err := logger.SetRetentionDays(settings.LogRetentionDays); err != nil { return nil, fmt.Errorf("apply log retention setting: %w", err) }
	return &AppService{logger: logger, settings: settings, settingsPath: settingsPath}, nil
}

func (s *AppService) GetLogSettings() LogSettings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return LogSettings{RetentionDays: s.settings.LogRetentionDays, LogDirectory: s.logger.LogDir()}
}

func (s *AppService) SetLogRetentionDays(days int) error {
	if days < 0 || days > 3650 { return fmt.Errorf("log retention must be between 0 and 3650 days") }
	s.mu.Lock()
	defer s.mu.Unlock()
	next := appSettings{LogRetentionDays: days}
	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil { return fmt.Errorf("encode application settings: %w", err) }
	tmpPath := s.settingsPath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o600); err != nil { return fmt.Errorf("write temporary settings file: %w", err) }
	if err := os.Rename(tmpPath, s.settingsPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("replace application settings: %w", err)
	}
	if err := s.logger.SetRetentionDays(days); err != nil {
		s.logger.Error("apply new log retention setting", "days", days, "error", err)
		return fmt.Errorf("apply log retention: %w", err)
	}
	s.settings = next
	s.logger.Info("log retention setting updated", "retention_days", days)
	return nil
}
