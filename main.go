package main

import (
	"embed"
	"log"
	"os"
	"path/filepath"

	"github.com/dongguo4812/ACE-Manager/internal/logging"
	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:frontend/dist
var assets embed.FS

const appVersion = "0.1.0-dev"

func main() {
	dataDir, err := os.UserConfigDir()
	if err != nil { log.Fatalf("resolve user config directory: %v", err) }
	appDir := filepath.Join(dataDir, "ACE Manager")
	logDir := filepath.Join(appDir, "logs")

	logger, err := logging.New(logDir, 30)
	if err != nil { log.Fatalf("initialize application logger: %v", err) }
	defer func() {
		if err := logger.Close(); err != nil { logger.Error("close application logger", "error", err) }
	}()
	logger.Info("application starting", "version", appVersion, "log_directory", logDir)

	service, err := newAppService(logger, appDir)
	if err != nil {
		logger.Error("initialize application service", "error", err)
		_ = logger.Close()
		return
	}

	app := application.New(application.Options{
		Name: "ACE Manager",
		Description: "ACE instance discovery and process monitoring",
		Services: []application.Service{application.NewService(service)},
		Assets: application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
	})
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "ACE Manager", Width: 1180, Height: 760,
		BackgroundColour: application.NewRGB(15, 20, 30), URL: "/",
	})
	runErr := app.Run()
	service.Close()
	if runErr != nil { logger.Error("application stopped with error", "error", runErr); return }
	logger.Info("application stopped")
}
