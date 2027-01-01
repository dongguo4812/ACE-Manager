package app

import (
	"fmt"
	"strconv"
	"strings"

)

// UpdateInfo is the latest release metadata shown by the settings page.
type UpdateInfo struct {
	CurrentVersion string `json:"currentVersion"`
	HasRelease bool `json:"hasRelease"`
	LatestVersion string `json:"latestVersion"`
	ReleaseName string `json:"releaseName"`
	ReleaseNotes string `json:"releaseNotes"`
	ReleaseURL string `json:"releaseUrl"`
	PublishedAt string `json:"publishedAt"`
	UpdateAvailable bool `json:"updateAvailable"`
	CurrentNewer bool `json:"currentNewer"`
	PackageType string `json:"packageType"`
	AssetName string `json:"assetName"`
	AssetSize int64 `json:"assetSize"`
}

type UpdateProgress struct {
	Stage string `json:"stage"`
	Percentage float64 `json:"percentage"`
	Downloaded int64 `json:"downloaded"`
	Total int64 `json:"total"`
	Speed int64 `json:"speed"`
}

func (s *Service) GetAppVersion() string { return s.version }

func (s *Service) CheckForUpdates() (UpdateInfo, error) {
	if s.updateService == nil { return UpdateInfo{}, fmt.Errorf("应用内更新服务未初始化") }
	result, err := s.updateService.CheckForUpdates()
	return UpdateInfo{CurrentVersion:result.CurrentVersion, HasRelease:result.HasRelease, LatestVersion:result.LatestVersion, ReleaseName:result.ReleaseName, ReleaseNotes:result.ReleaseNotes, ReleaseURL:result.ReleaseURL, PublishedAt:result.PublishedAt, UpdateAvailable:result.UpdateAvailable, CurrentNewer:result.CurrentNewer, PackageType:result.PackageType, AssetName:result.AssetName, AssetSize:result.AssetSize}, err
}

func (s *Service) GetUpdateProgress() UpdateProgress {
	if s.updateService == nil { return UpdateProgress{Stage:"idle"} }
	result := s.updateService.GetUpdateProgress()
	return UpdateProgress{Stage:result.Stage, Percentage:result.Percentage, Downloaded:result.Downloaded, Total:result.Total, Speed:result.Speed}
}

func (s *Service) CancelUpdate() error {\n\tif s.updateService == nil { return fmt.Errorf("应用内更新服务未初始化") }\n\treturn s.updateService.CancelUpdate()\n}\n\nfunc (s *Service) InstallUpdate() error {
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
