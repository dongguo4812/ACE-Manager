package app

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/dongguo4812/ACE-Manager/internal/updater"
)

// UpdateInfo is the latest release metadata shown by the settings page.
type UpdateInfo = updater.UpdateInfo
type UpdateProgress = updater.UpdateProgress

func (s *Service) GetAppVersion() string { return s.version }

func (s *Service) CheckForUpdates() (UpdateInfo, error) {
	if s.updateService == nil { return UpdateInfo{}, fmt.Errorf("应用内更新服务未初始化") }
	return s.updateService.CheckForUpdates()
}

func (s *Service) GetUpdateProgress() UpdateProgress {
	if s.updateService == nil { return UpdateProgress{Stage:"idle"} }
	return s.updateService.GetUpdateProgress()
}

func (s *Service) InstallUpdate() error {
	if s.updateService == nil { return fmt.Errorf("应用内更新服务未初始化") }
	return s.updateService.InstallUpdate()
}

//wails:ignore
func (s *Service) SetUpdateQuitCallback(callback func()) {
	if s.updateService != nil { s.updateService.SetQuitCallback(callback) }
}

func compareAppVersions(left, right string) int {
	parse := func(value string) ([]int, string, bool) {
		value = strings.TrimSpace(strings.TrimPrefix(value, "v"))
		value = strings.SplitN(value, "+", 2)[0]
		core, pre, hasPre := strings.Cut(value, "-")
		parts := strings.Split(core, ".")
		if len(parts) == 0 || len(parts) > 3 { return nil, "", false }
		nums := make([]int, 3)
		for i, part := range parts {
			n, err := strconv.Atoi(part)
			if err != nil || n < 0 { return nil, "", false }
			nums[i] = n
		}
		if !hasPre { pre = "" }
		return nums, pre, true
	}
	a, ap, aok := parse(left)
	b, bp, bok := parse(right)
	if !aok || !bok {
		if left > right { return 1 }; if left < right { return -1 }; return 0
	}
	for i := range a { if a[i] > b[i] { return 1 }; if a[i] < b[i] { return -1 } }
	if ap == "" && bp != "" { return 1 }
	if ap != "" && bp == "" { return -1 }
	if ap > bp { return 1 }; if ap < bp { return -1 }
	return 0
}
