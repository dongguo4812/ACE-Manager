package main

import (
	"embed"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/dongguo4812/ACE-Manager/internal/app"
	"github.com/dongguo4812/ACE-Manager/internal/elevation"
	"github.com/dongguo4812/ACE-Manager/internal/logging"
	"github.com/dongguo4812/ACE-Manager/internal/processguard"
	"github.com/dongguo4812/ACE-Manager/internal/singleinstance"
	"github.com/dongguo4812/ACE-Manager/internal/updater"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/appicon.png
var trayIcon []byte

// appVersion 在正式构建时由 Git Tag 通过 -ldflags 注入。
var appVersion = "0.1.0"

func main() {
	if len(os.Args) == 3 && os.Args[1] == "--apply-update" {
		if err := updater.RunUpdateHelper(os.Args[2]); err != nil { log.Printf("应用更新失败: %v", err); os.Exit(1) }
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "--write-version" {
		if err := os.WriteFile(os.Args[2], []byte(appVersion), 0o600); err != nil { os.Exit(2) }
		return
	}
	if elevation.IsHelperMode() {
		if err := elevation.RunHelperMode(); err != nil {
			log.Printf("管理员辅助进程退出: %v", err)
		}
		return
	}

	// GUI 主程序单实例限制；管理员 Helper 是独立工作进程，不参与此锁。
	acquired, releaseInstance, instanceErr := singleinstance.Acquire()
	if instanceErr != nil {
		log.Fatalf("initialize single-instance guard: %v", instanceErr)
	}
	if !acquired {
		log.Printf("ACE Manager 已经在运行，本次启动请求已忽略")
		return
	}
	defer releaseInstance()

	projectDir, err := resolveProjectDirectory()
	if err != nil {
		log.Fatalf("resolve application directory: %v", err)
	}
	// All persistent application data stays beside the executable/repository.
	// Do not silently fall back to the Windows user profile or another drive.
	appDir := filepath.Join(projectDir, "config")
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

	service, err := app.New(logger, appDir, appVersion)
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
	service.SetUpdateQuitCallback(func() { app.Quit() })
	service.SetMonitorEventEmitter(func(update any) {
		app.Event.Emit("process-monitor:update", update)
	})
	service.SetProcessGuardEventEmitter(func(status processguard.Status) {
		app.Event.Emit("process-guard:update", status)
	})
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "ACE Manager", Width: 1180, Height: 760,
		BackgroundColour: application.NewRGB(15, 20, 30),
	})

	var tray *application.SystemTray
	quitting := false
	setTrayEnabled := func(enabled bool) {
		if enabled {
			if tray != nil {
				return
			}
			tray = app.SystemTray.New()
			tray.SetIcon(trayIcon).SetTooltip("ACE Manager")
			menu := app.NewMenu()
			menu.Add("显示主窗口").OnClick(func(_ *application.Context) {
				window.Show().Focus()
			})
			menu.AddSeparator()
			menu.Add("退出 ACE Manager").OnClick(func(_ *application.Context) {
				quitting = true
				app.Quit()
			})
			tray.SetMenu(menu)
			tray.OnClick(func() {
				if window.IsVisible() {
					window.Hide()
				} else {
					window.Show().Focus()
				}
			})
			return
		}
		if tray != nil {
			tray.Destroy()
			tray = nil
		}
	}
	service.SetMinimizeToTrayChanged(setTrayEnabled)
	window.RegisterHook(events.Common.WindowMinimise, func(event *application.WindowEvent) {
		if service.GetLogSettings().MinimizeToTray {
			event.Cancel()
			window.Hide()
		}
	})
	// 开启托盘模式时，点击窗口关闭按钮只隐藏窗口；从托盘菜单明确退出才结束进程。
	window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		if !quitting && service.GetLogSettings().MinimizeToTray {
			window.Hide()
			event.Cancel()
		}
	})
	if service.GetLogSettings().MinimizeToTray {
		setTrayEnabled(true)
	}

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
