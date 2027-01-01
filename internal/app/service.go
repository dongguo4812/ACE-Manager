package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/dongguo4812/ACE-Manager/internal/logging"
	"github.com/dongguo4812/ACE-Manager/internal/processwatch"
	"github.com/dongguo4812/ACE-Manager/internal/processguard"
	"github.com/dongguo4812/ACE-Manager/internal/updater"
	"github.com/dongguo4812/ACE-Manager/internal/ace"
)


type LogSettings struct {
	RetentionDays int `json:"retentionDays"`
	LogDirectory string `json:"logDirectory"`
	AutoStartMonitor bool `json:"autoStartMonitor"`
	LaunchAtLogin bool `json:"launchAtLogin"`
	MinimizeToTray bool `json:"minimizeToTray"`
}

type appSettings struct {
	LogRetentionDays int `json:"logRetentionDays"`
	AutoStartMonitor bool `json:"autoStartMonitor"`
	LaunchAtLogin bool `json:"launchAtLogin"`
	MinimizeToTray bool `json:"minimizeToTray"`
}

type ACEScanStatus struct {
	ID string `json:"id"`
	State string `json:"state"`
	CurrentPath string `json:"currentPath"`
	ScannedDirectories int `json:"scannedDirectories"`
	FoundCandidates int `json:"foundCandidates"`
	Instances []ace.Instance `json:"instances"`
	Issues []ace.ScanIssue `json:"issues"`
	Error string `json:"error"`
}

type scanTask struct {
	status ACEScanStatus
	cancel context.CancelFunc
}

type priorityRestoreRecord struct {
	PID uint32 `json:"pid"`
	ProcessName string `json:"processName"`
	ExecutablePath string `json:"executablePath"`
	CreationTime100ns uint64 `json:"creationTime100ns"`
	OriginalPriority uint32 `json:"originalPriority"`
	AppliedPriority uint32 `json:"appliedPriority"`
	AppliedAt string `json:"appliedAt"`
}

type priorityPolicyRecord struct {
	ExecutablePath string `json:"executablePath"`
	PriorityClass uint32 `json:"priorityClass"`
	UpdatedAt string `json:"updatedAt"`
}

type ProcessMonitorStatus struct {
	State string `json:"state"`
	StartedAt string `json:"startedAt"`
	Sequence uint64 `json:"sequence"`
	Events []processwatch.Event `json:"events"`
	ActiveProcesses []processwatch.Event `json:"activeProcesses"`
	Error string `json:"error"`
}

type ProcessMonitorUpdate struct {
	Sequence uint64 `json:"sequence"`
	Event *processwatch.Event `json:"event,omitempty"`
	State string `json:"state,omitempty"`
	Error string `json:"error,omitempty"`
}

type Service struct {
	version string
	updateService *updater.UpdateService
	mu sync.RWMutex
	instanceMu sync.Mutex
	monitorMu sync.RWMutex
	priorityMu sync.Mutex
	logger *logging.Logger
	settings appSettings
	settingsPath string
	instanceStorePath string
	priorityRestorePath string
	priorityPolicyPath string
	priorityRestore map[uint32]priorityRestoreRecord
	priorityPolicies map[string]priorityPolicyRecord
	scans map[string]*scanTask
	processMonitor func() `json:"-"`
	monitorEventEmitter func(any) `json:"-"`
	minimizeToTrayChanged func(bool) `json:"-"`
	monitorStatus ProcessMonitorStatus
	guardMu sync.Mutex
	guard *processguard.Guard
	guardStatus processguard.Status
	guardEventEmitter func(processguard.Status)
	guardRulesPath string
}

func New(logger *logging.Logger, appDir, version string) (*Service, error) {
	if err := os.MkdirAll(appDir, 0700); err != nil {
		return nil, fmt.Errorf("create application data directory: %w", err)
	}
	// Migrate data from the previous per-user location without overwriting files
	// already present beside the executable. This preserves manual ACE verification.
	if userConfigDir, configErr := os.UserConfigDir(); configErr == nil {
		legacyDir := filepath.Join(userConfigDir, "ACE Manager")
		if err := migrateLegacyApplicationData(legacyDir, appDir); err != nil {
			logger.Warn("迁移旧版应用数据失败", "source", legacyDir, "destination", appDir, "error", err)
		}
	}
	settingsPath := filepath.Join(appDir, "settings.json")
	settings := appSettings{LogRetentionDays: 30}
	data, err := os.ReadFile(settingsPath)
	switch {
	case err == nil:
		if decodeErr := json.Unmarshal(data, &settings); decodeErr != nil {
			logger.Warn("settings file is invalid; defaults will be used", "path", settingsPath, "error", decodeErr)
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
	if err := logger.SetRetentionDays(settings.LogRetentionDays); err != nil {
		return nil, fmt.Errorf("apply log retention setting: %w", err)
	}
	var updateService *updater.UpdateService
	if executablePath, executableErr := os.Executable(); executableErr == nil {
		updateService = updater.NewUpdateService(version, executablePath, nil)
		updater.ConfigureUpdateServiceLogger(updateService, logger)
	} else {
		logger.Warn("无法获取程序路径，应用内更新不可用", "error", executableErr)
	}
	service := &Service{
		updateService: updateService,
		logger: logger,
		version: version,
		settings: settings,
		settingsPath: settingsPath,
		instanceStorePath: filepath.Join(appDir, "ace-instances.json"),
		priorityRestorePath: filepath.Join(appDir, "priority-restore.json"),
		priorityPolicyPath: filepath.Join(appDir, "priority-policies.json"),
		guardRulesPath: filepath.Join(appDir, "process-guard.json"),
		guard: &processguard.Guard{},
		guardStatus: processguard.Status{Rules: []processguard.Rule{}, History: []processguard.Record{}},
		priorityRestore: map[uint32]priorityRestoreRecord{},
		priorityPolicies: map[string]priorityPolicyRecord{},
		scans: map[string]*scanTask{},
		monitorStatus: ProcessMonitorStatus{State: "stopped", Events: []processwatch.Event{}, ActiveProcesses: []processwatch.Event{}},
	}
	if restoreErr := service.restorePersistedPriorities(); restoreErr != nil {
		logger.Warn("读取上次进程优先级记录失败", "error", restoreErr)
	}
	if policyErr := service.restorePersistedPriorityPolicies(); policyErr != nil {
		logger.Warn("读取持久化进程优先级设置失败", "error", policyErr)
	}
	if guardErr := service.loadProcessGuard(); guardErr != nil {
		logger.Warn("读取进程启动限制配置失败", "error", guardErr)
	}
	return service, nil
}

//wails:ignore
// SetMinimizeToTrayChanged registers the desktop window behavior callback.
func (s *Service) SetMinimizeToTrayChanged(callback func(bool)) {
	s.mu.Lock()
	s.minimizeToTrayChanged = callback
	s.mu.Unlock()
}

//wails:ignore
// SetMonitorEventEmitter registers the Wails event bridge for incremental monitor updates.
func (s *Service) SetMonitorEventEmitter(callback func(any)) {
	s.monitorMu.Lock()
	s.monitorEventEmitter = callback
	s.monitorMu.Unlock()
}

//wails:ignore
// SetProcessGuardEventEmitter registers the event bridge for process guard status changes.
func (s *Service) SetProcessGuardEventEmitter(callback func(processguard.Status)) {
	s.guardMu.Lock()
	s.guardEventEmitter = callback
	s.guardMu.Unlock()
}

// migrateLegacyApplicationData copies known persistent files from the former
// per-user directory only when the executable-side destination does not exist.
func migrateLegacyApplicationData(legacyDir, appDir string) error {
	if filepath.Clean(legacyDir) == filepath.Clean(appDir) {
		return nil
	}
	for _, name := range []string{"settings.json", "ace-instances.json", "priority-restore.json", "priority-policies.json"} {
		source := filepath.Join(legacyDir, name)
		destination := filepath.Join(appDir, name)
		if _, err := os.Stat(destination); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("检查目标文件 %s 失败: %w", destination, err)
		}
		data, err := os.ReadFile(source)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("读取旧文件 %s 失败: %w", source, err)
		}
		temporary := destination + ".migration.tmp"
		if err = os.WriteFile(temporary, data, 0600); err != nil {
			return fmt.Errorf("写入迁移文件 %s 失败: %w", temporary, err)
		}
		if err = os.Rename(temporary, destination); err != nil {
			_ = os.Remove(temporary)
			return fmt.Errorf("保存迁移文件 %s 失败: %w", destination, err)
		}
	}
	return nil
}
