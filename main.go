package main

import (
	"embed"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/dongguo4812/ACE-Manager/internal/elevation"
	"github.com/dongguo4812/ACE-Manager/internal/logging"
	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:frontend/dist
var assets embed.FS

const appVersion = "0.1.0-dev"

func main() {
	shouldExit, elevationErr := elevation.Prepare()
	if shouldExit {
		if elevationErr != nil {
			log.Printf("ACE Manager 未能完成管理员提权：%v", elevationErr)
		}
		return
	}

	dataDir, err := os.UserConfigDir()
	if err != nil {
		log.Fatalf("resolve user config directory: %v", err)
	}
	appDir := filepath.Join(dataDir, "ACE Manager")

	projectDir, err := resolveProjectDirectory()
	if err != nil {
		log.Fatalf("resolve project directory for logs: %v", err)
	}
	logDir := filepath.Join(projectDir, "logs")

	logger, err := logging.New(logDir, 30)
	if err != nil {
		log.Fatalf("initialize application logger: %v", err)
	}
	defer func() {
		if err := logger.Close(); err != nil {
			logger.Error("close application logger", "error", err)
		}
	}()
	logger.Info("application starting", "version", appVersion, "log_directory", logDir)

	service, err := newAppService(logger, appDir)
	if err != nil {
		logger.Error("initialize application service", "error", err)
		_ = logger.Close()
		return
	}

	app := application.New(application.Options{
		Name:        "ACE Manager",
		Description: "ACE instance discovery and process monitoring",
		Services:    []application.Service{application.NewService(service)},
		Assets:      application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
	})
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "ACE Manager", Width: 1180, Height: 760,
		BackgroundColour: application.NewRGB(15, 20, 30), URL: "/",
	})
	runErr := app.Run()
	service.Close()
	if runErr != nil {
		logger.Error("application stopped with error", "error", runErr)
		return
	}
	logger.Info("application stopped")
}

// resolveProjectDirectory 在开发环境定位仓库根目录；发布环境则使用程序所在目录。
// 这样开发日志固定写入仓库 logs 目录，不依赖用户配置目录。
func resolveProjectDirectory() (string, error) {
	candidates := make([]string, 0, 2)
	var executableDir string
	if workingDir, err := os.Getwd(); err == nil {
		candidates = append(candidates, workingDir)
	}
	if executable, err := os.Executable(); err == nil {
		executableDir = filepath.Dir(executable)
		candidates = append(candidates, executableDir)
	}

	for _, candidate := range candidates {
		current := filepath.Clean(candidate)
		for {
			if fileExists(filepath.Join(current, "go.mod")) &&
				fileExists(filepath.Join(current, "frontend", "package.json")) {
				return current, nil
			}
			parent := filepath.Dir(current)
			if parent == current {
				break
			}
			current = parent
		}
	}
	if executableDir != "" {
		return filepath.Abs(executableDir)
	}
	if len(candidates) > 0 {
		return filepath.Abs(candidates[0])
	}
	return "", fmt.Errorf("cannot determine working or executable directory")
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
