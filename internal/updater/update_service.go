package updater

import (
	"archive/zip"
	"crypto/sha256"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dongguo4812/ACE-Manager/internal/logging"
)

const updateRepository = "dongguo4812/ACE-Manager"

var defaultUpdateMirrors = []string{
	"https://gh-proxy.com/",
	"https://ghproxy.io/",
}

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

type githubRelease struct {
	TagName string `json:"tag_name"`
	Name string `json:"name"`
	HTMLURL string `json:"html_url"`
	Body string `json:"body"`
	PublishedAt string `json:"published_at"`
	Draft bool `json:"draft"`
	Prerelease bool `json:"prerelease"`
	Assets  []struct {
		Name               string `json:"name"`
		Size               int64  `json:"size"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

type UpdateProgress struct {
	Stage      string  `json:"stage"`
	Percentage float64 `json:"percentage"`
	Downloaded int64   `json:"downloaded"`
	Total      int64   `json:"total"`
	Speed      int64   `json:"speed"`
}

type UpdateService struct {
	currentVersion string
	executablePath string
	applicationDir string
	tempRoot string
	packageType    string
	httpClient     *http.Client
	latest         *githubRelease
	asset          *struct {
		Name               string `json:"name"`
		Size               int64  `json:"size"`
		BrowserDownloadURL string `json:"browser_download_url"`
	}
	quit func()
	logger *logging.Logger
	progressDownloaded atomic.Int64
	progressTotal      atomic.Int64
	progressStartedAt  atomic.Int64
	progressStage      atomic.Value
	updateMu           sync.Mutex
	updateCancel       context.CancelFunc
}

func NewUpdateService(version, executablePath string, quit func()) *UpdateService {
	return NewUpdateServiceWithTempRoot(version, executablePath, "", quit)
}

// NewUpdateServiceWithTempRoot allows development builds to keep update staging
// files under the workspace temp directory without changing production behavior.
func NewUpdateServiceWithTempRoot(version, executablePath, tempRoot string, quit func()) *UpdateService {
	absolute, _ := filepath.Abs(executablePath)
	root := filepath.Dir(absolute)
	service := &UpdateService{
		currentVersion: strings.TrimPrefix(strings.TrimSpace(version), "v"),
		executablePath: absolute,
		applicationDir: root,
		tempRoot: strings.TrimSpace(tempRoot),
		packageType:    detectUpdatePackageType(root),
		quit:           quit,
		httpClient:     &http.Client{Timeout: 30 * time.Second},
	}
	service.progressStage.Store("idle")
	return service
}

// GetUpdateProgress returns the current download/verification progress for the UI.
func (s *UpdateService) setLogger(logger *logging.Logger) {
	if s == nil || logger == nil { return }
	s.logger = logger
}

func ConfigureUpdateServiceLogger(s *UpdateService, logger *logging.Logger) {
	if s != nil { s.setLogger(logger) }
}

func (s *UpdateService) log() *logging.Logger {
	if s == nil { return nil }
	return s.logger
}

func (s *UpdateService) SetQuitCallback(quit func()) { if s != nil { s.quit = quit } }

func (s *UpdateService) GetUpdateProgress() UpdateProgress {
	if s == nil {
		return UpdateProgress{Stage: "idle"}
	}
	stage, _ := s.progressStage.Load().(string)
	downloaded := s.progressDownloaded.Load()
	total := s.progressTotal.Load()
	percentage := float64(0)
	if total > 0 {
		percentage = float64(downloaded) * 100 / float64(total)
		if percentage > 100 {
			percentage = 100
		}
	}
	speed := int64(0)
	if started := s.progressStartedAt.Load(); started > 0 {
		elapsed := time.Since(time.Unix(0, started)).Seconds()
		if elapsed > 0 { speed = int64(float64(downloaded) / elapsed) }
	}
	return UpdateProgress{Stage: stage, Percentage: percentage, Downloaded: downloaded, Total: total, Speed: speed}
}

type updateProgressWriter struct {
	service *UpdateService
}

func (w updateProgressWriter) Write(data []byte) (int, error) {
	if w.service != nil {
		w.service.progressDownloaded.Add(int64(len(data)))
	}
	return len(data), nil
}

func detectUpdatePackageType(root string) string {
	if _, err := os.Stat(filepath.Join(root, "ACE-Manager.portable")); err == nil {
		return "portable"
	}
	if _, err := os.Stat(filepath.Join(root, ".ace-manager-installed")); err == nil {
		return "installer"
	}
	matches, _ := filepath.Glob(filepath.Join(root, "unins*.dat"))
	if len(matches) > 0 {
		return "installer"
	}
	return "portable"
}

func (s *UpdateService) CheckForUpdates() (info UpdateInfo, resultErr error) {
	if logger := s.log(); logger != nil {
		currentVersion := ""
		if s != nil { currentVersion = s.currentVersion }
		logger.Info("update check started", "current_version", currentVersion)
		defer func() { if resultErr != nil { logger.Error("update check failed", "error", resultErr) } }()
	}
	if s == nil || runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
		return UpdateInfo{}, errors.New("当前更新器仅支持 Windows x64")
	}
	request, err := http.NewRequest(http.MethodGet, "https://api.github.com/repos/"+updateRepository+"/releases/latest", nil)
	if err != nil {
		return UpdateInfo{}, err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	response, err := s.httpClient.Do(request)
	if err != nil {
		return UpdateInfo{}, fmt.Errorf("获取 GitHub 最新版本失败：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound { return UpdateInfo{CurrentVersion:s.currentVersion}, nil }; if response.StatusCode != http.StatusOK { return UpdateInfo{}, fmt.Errorf("获取 GitHub 最新版本失败：HTTP %d", response.StatusCode) }
	var release githubRelease
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&release); err != nil {
		return UpdateInfo{}, fmt.Errorf("解析 GitHub Release 信息失败：%w", err)
	}
	versionTag := strings.TrimSpace(release.TagName)
	if versionTag == "" || release.Draft || release.Prerelease { return UpdateInfo{CurrentVersion:s.currentVersion}, nil }
	assetName := "ACE-Manager-windows-x64.zip"
	if s.packageType == "installer" {
		assetName = "ACE-Manager-windows-x64-Setup.exe"
	}
	var selected *struct {
		Name               string `json:"name"`
		Size               int64  `json:"size"`
		BrowserDownloadURL string `json:"browser_download_url"`
	}
	for i := range release.Assets {
		if release.Assets[i].Name == assetName {
			selected = &release.Assets[i]
			break
		}
	}
	if selected == nil {
		return UpdateInfo{}, fmt.Errorf("最新版本缺少更新文件 %s", assetName)
	}
	s.latest = &release
	s.asset = selected
	latestVersion := strings.TrimPrefix(release.TagName, "v")
	versionOrder := compareVersions(latestVersion, s.currentVersion)
	available := versionOrder > 0
	if logger := s.log(); logger != nil { logger.Info("update check completed", "latest_version", latestVersion, "available", available, "package_type", s.packageType) }
	return UpdateInfo{
		CurrentVersion:s.currentVersion, HasRelease:true, LatestVersion:latestVersion,
		ReleaseName:release.Name, ReleaseURL:release.HTMLURL, ReleaseNotes:release.Body,
		PublishedAt:release.PublishedAt, UpdateAvailable:available, CurrentNewer:versionOrder<0,
		PackageType:s.packageType, AssetName:selected.Name, AssetSize:selected.Size,
	}, nil
}

func compareVersions(left, right string) int {
	parse := func(value string) []int {
		value = strings.TrimSpace(value)
		value = strings.TrimPrefix(strings.TrimPrefix(value, "v"), "V")
		value = strings.SplitN(value, "-", 2)[0]
		parts := strings.Split(value, ".")
		result := make([]int, len(parts))
		for i, part := range parts {
			result[i], _ = strconv.Atoi(part)
		}
		return result
	}
	a, b := parse(left), parse(right)
	for i := 0; i < len(a) || i < len(b); i++ {
		x, y := 0, 0
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x > y {
			return 1
		}
		if x < y {
			return -1
		}
	}
	return 0
}

func createUpdateWorkspace(applicationDir string) (string, error) {
	return os.MkdirTemp(applicationDir, ".ace-manager-update-*")
}

// findResumableWorkspace reuses a previous update workspace only when it contains
// a partial file for this exact release asset.
func findResumableWorkspace(root, assetName string) string {
	matches, _ := filepath.Glob(filepath.Join(root, ".ace-manager-update-*"))
	for i := len(matches)-1; i >= 0; i-- {
		info, err := os.Stat(filepath.Join(matches[i], assetName+".part"))
		if err == nil && info.Mode().IsRegular() && info.Size() > 0 { return matches[i] }
	}
	return ""
}

func (s *UpdateService) CancelUpdate() error {
	if s == nil { return errors.New("更新服务未初始化") }
	s.updateMu.Lock()
	cancel := s.updateCancel
	stage, _ := s.progressStage.Load().(string)
	s.updateMu.Unlock()
	if cancel == nil { return errors.New("当前没有可取消的更新任务") }
	if stage == "launching" || stage == "ready" { return errors.New("更新已进入安装阶段，无法取消") }
	cancel()
	return nil
}

func (s *UpdateService) InstallUpdate() (resultErr error) {
	if logger := s.log(); logger != nil {
		logger.Info("update installation requested")
		defer func() { if resultErr != nil { logger.Error("update installation failed", "error", resultErr) } }()
	}
	if s == nil || s.latest == nil || s.asset == nil {
		return errors.New("请先检查更新")
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.updateMu.Lock()
	if s.updateCancel != nil {
		s.updateMu.Unlock()
		cancel()
		return errors.New("更新任务正在进行")
	}
	s.updateCancel = cancel
	s.updateMu.Unlock()
	defer func() {
		wasCancelled := errors.Is(ctx.Err(), context.Canceled)
		cancel()
		s.updateMu.Lock()
		s.updateCancel = nil
		s.updateMu.Unlock()
		if wasCancelled {
			s.progressStage.Store("cancelled")
			if resultErr == nil { resultErr = errors.New("更新已取消") }
		}
	}()
	s.progressDownloaded.Store(0)
	s.progressTotal.Store(0)
	s.progressStartedAt.Store(0)
	s.progressStage.Store("preparing")
	if compareVersions(strings.TrimPrefix(s.latest.TagName, "v"), s.currentVersion) <= 0 {
		return errors.New("当前已经是最新版本")
	}
	// Keep the update workspace beside the running application instead of
	// relying on os.TempDir(). On Windows, TEMP/TMP may point inside the
	// portable application directory (or to an unexpected custom location),
	// which can create confusing directories such as "veHub" and make the
	// helper operate on an unintended path. The application directory is
	// already required to be writable for portable updates.
	workspaceRoot := s.applicationDir
	if s.packageType == "installer" { workspaceRoot = os.TempDir() }
	if s.tempRoot != "" {
		if err := os.MkdirAll(s.tempRoot, 0o700); err != nil { return fmt.Errorf("创建更新临时目录根目录失败：%w", err) }
		workspaceRoot = s.tempRoot
	}
	tempDir := findResumableWorkspace(workspaceRoot, s.asset.Name)
	if tempDir == "" {
		var err error
		tempDir, err = createUpdateWorkspace(workspaceRoot)
		if err != nil { return fmt.Errorf("创建更新临时目录失败：%w", err) }
	}
	packagePath := filepath.Join(tempDir, s.asset.Name)
	if err := s.downloadAndVerify(ctx, packagePath); err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			_ = os.RemoveAll(tempDir)
			s.progressStage.Store("cancelled")
			return errors.New("更新已取消")
		}
		// Keep non-cancelled partial downloads so a later attempt can resume.
		return err
	}
	if err := ctx.Err(); err != nil {
		_ = os.RemoveAll(tempDir)
		s.progressStage.Store("cancelled")
		return errors.New("更新已取消")
	}
	task := map[string]any{
		"pid": os.Getpid(),
		"root": s.applicationDir,
		"exe": s.executablePath,
		"package": packagePath,
		"package_type": s.packageType,
		"target_version": strings.TrimPrefix(s.latest.TagName, "v"),
		"temp_dir": tempDir,
	}
	taskBytes, err := json.Marshal(task)
	if err != nil {
		_ = os.RemoveAll(tempDir)
		return fmt.Errorf("生成更新任务失败：%w", err)
	}
	taskPath := filepath.Join(tempDir, "update-task.json")
	if err := os.WriteFile(taskPath, taskBytes, 0600); err != nil {
		_ = os.RemoveAll(tempDir)
		return fmt.Errorf("写入更新任务失败：%w", err)
	}
	if err := launchUpdateHelper(taskPath); err != nil {
		_ = os.RemoveAll(tempDir)
		return fmt.Errorf("启动独立 Go 更新进程失败：%w", err)
	}
	s.progressStage.Store("launching")
	if logger := s.log(); logger != nil { logger.Info("verified update package launched", "target_version", strings.TrimPrefix(s.latest.TagName, "v"), "package_type", s.packageType) }
	if s.quit != nil {
		// The helper independently waits for this process to exit before replacing the executable.
		go s.quit()
	}
	return nil
}

type idleTimeoutReader struct {
	reader io.Reader
	timer *time.Timer
}

func (r *idleTimeoutReader) Read(buffer []byte) (int, error) {
	n, err := r.reader.Read(buffer)
	if n > 0 {
		r.timer.Reset(60 * time.Second)
	}
	return n, err
}

func (s *UpdateService) downloadAndVerify(ctx context.Context, destination string) error {
	checksumsURL := ""
	for _, asset := range s.latest.Assets {
		if asset.Name == "SHA256SUMS" { checksumsURL = asset.BrowserDownloadURL; break }
	}
	if checksumsURL == "" { return errors.New("Release 缺少 SHA256SUMS，已取消更新") }

	// The checksum is always fetched from the canonical GitHub Release URL.
	checksumRequest, err := http.NewRequestWithContext(ctx, http.MethodGet, checksumsURL, nil)
	if err != nil { return fmt.Errorf("创建校验清单请求失败：%w", err) }
	checksumResponse, err := s.httpClient.Do(checksumRequest)
	if err != nil { return fmt.Errorf("下载校验清单失败：%w", err) }
	checksumData, readErr := io.ReadAll(io.LimitReader(checksumResponse.Body, 1<<20))
	checksumResponse.Body.Close()
	if readErr != nil { return fmt.Errorf("读取校验清单失败：%w", readErr) }
	if checksumResponse.StatusCode != http.StatusOK { return fmt.Errorf("下载校验清单失败：HTTP %d", checksumResponse.StatusCode) }

	expected := ""
	for _, line := range strings.Split(string(checksumData), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == s.asset.Name { expected = strings.ToLower(fields[0]); break }
	}
	if len(expected) != 64 { return fmt.Errorf("校验清单中没有 %s 的有效 SHA256", s.asset.Name) }
	if s.asset.Size <= 0 || s.asset.Size > 1<<30 { return fmt.Errorf("Release 更新包大小异常：%d 字节", s.asset.Size) }

	partialPath := destination + ".part"
	s.progressDownloaded.Store(0)
	s.progressTotal.Store(s.asset.Size)
	s.progressStartedAt.Store(time.Now().UnixNano())
	s.progressStage.Store("downloading")
	candidates, probeErr := s.fastestDownloadCandidates(ctx, s.asset.BrowserDownloadURL)
	if probeErr != nil {
		if logger := s.log(); logger != nil {
			logger.Warn("update source speed test failed; trying configured sources in order", "error", probeErr)
		}
	}
	if len(candidates) == 0 {
		return fmt.Errorf("没有可用的更新下载源：%w", probeErr)
	}
	var failures []string
	firstCandidate := true
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil { return err }
		if !firstCandidate { _ = os.Remove(partialPath) }
		firstCandidate = false
		s.progressDownloaded.Store(0)
		s.progressStartedAt.Store(time.Now().UnixNano())
		if logger := s.log(); logger != nil {
			logger.Info("trying update download source", "source", candidate.name, "probe_bytes_per_second", candidate.speed)
		}
		if err := s.downloadUpdateSource(ctx, partialPath, candidate.url, s.asset.Size); err != nil {
			_ = os.Remove(partialPath)
			if errors.Is(ctx.Err(), context.Canceled) { return ctx.Err() }
			failures = append(failures, candidate.name+": "+err.Error())
			continue
		}
		s.progressStage.Store("verifying")
		file, err := os.Open(partialPath)
		if err != nil {
			_ = os.Remove(partialPath)
			failures = append(failures, candidate.name+": 打开下载文件失败："+err.Error())
			continue
		}
		hash := sha256.New()
		written, copyErr := io.Copy(hash, file)
		closeErr := file.Close()
		if err := ctx.Err(); err != nil { _ = os.Remove(partialPath); return err }
		if copyErr != nil || closeErr != nil {
			_ = os.Remove(partialPath)
			if copyErr != nil { failures = append(failures, candidate.name+": 计算 SHA256 失败："+copyErr.Error()) } else { failures = append(failures, candidate.name+": 关闭下载文件失败："+closeErr.Error()) }
			continue
		}
		if written != s.asset.Size {
			_ = os.Remove(partialPath)
			failures = append(failures, fmt.Sprintf("%s: 文件大小不匹配，期望 %d 字节，实际 %d 字节", candidate.name, s.asset.Size, written))
			continue
		}
		actual := hex.EncodeToString(hash.Sum(nil))
		if actual != expected {
			_ = os.Remove(partialPath)
			failures = append(failures, fmt.Sprintf("%s: SHA256 校验失败（期望 %s，实际 %s）", candidate.name, expected, actual))
			continue
		}
		if s.packageType == "portable" {
			reader, zipErr := zip.OpenReader(partialPath)
			if zipErr != nil {
				_ = os.Remove(partialPath)
				failures = append(failures, candidate.name+": ZIP 文件无效："+zipErr.Error())
				continue
			}
			if len(reader.File) == 0 {
				_ = reader.Close()
				_ = os.Remove(partialPath)
				failures = append(failures, candidate.name+": ZIP 内容为空")
				continue
			}
			if closeErr := reader.Close(); closeErr != nil {
				_ = os.Remove(partialPath)
				failures = append(failures, candidate.name+": 关闭 ZIP 校验文件失败："+closeErr.Error())
				continue
			}
		}
		if err := os.Rename(partialPath, destination); err != nil {
			_ = os.Remove(partialPath)
			failures = append(failures, candidate.name+": 发布已验证更新包失败："+err.Error())
			continue
		}
		s.progressStage.Store("ready")
		if logger := s.log(); logger != nil {
			logger.Info("update package downloaded and verified", "source", candidate.name, "probe_bytes_per_second", candidate.speed, "bytes", written)
		}
		return nil
	}
	_ = os.Remove(partialPath)
	return fmt.Errorf("所有更新下载源均失败或未通过校验：%s", strings.Join(failures, "；"))
}



type updateDownloadCandidate struct {
	name string
	url string
	speed int64
}

func (s *UpdateService) updateDownloadCandidates(rawURL string) []updateDownloadCandidate {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return []updateDownloadCandidate{{name: "GitHub 官方源", url: rawURL}}
	}
	candidates := make([]updateDownloadCandidate, 0, len(defaultUpdateMirrors)+1)
	seen := map[string]bool{}
	for _, base := range defaultUpdateMirrors {
		base = strings.TrimSpace(base)
		if base == "" { continue }
		candidateURL := strings.TrimRight(base, "/") + "/" + rawURL
		if !seen[candidateURL] {
			seen[candidateURL] = true
			candidates = append(candidates, updateDownloadCandidate{name: strings.TrimRight(base, "/"), url: candidateURL})
		}
	}
	if !seen[rawURL] {
		candidates = append(candidates, updateDownloadCandidate{name: "GitHub 官方源", url: rawURL})
	}
	return candidates
}

// fastestDownloadCandidates probes all sources concurrently, then returns every
// responsive source ordered by measured throughput so a failed mirror can fall back.
func (s *UpdateService) fastestDownloadCandidates(parent context.Context, rawURL string) ([]updateDownloadCandidate, error) {
	candidates := s.updateDownloadCandidates(rawURL)
	if len(candidates) <= 1 { return candidates, nil }
	type probeResult struct { candidate updateDownloadCandidate; err error }
	results := make(chan probeResult, len(candidates))
	var wg sync.WaitGroup
	for _, candidate := range candidates {
		candidate := candidate
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(parent, 8*time.Second)
			defer cancel()
			request, err := http.NewRequestWithContext(ctx, http.MethodGet, candidate.url, nil)
			if err != nil { results <- probeResult{candidate:candidate, err:err}; return }
			request.Header.Set("Range", "bytes=0-262143")
			started := time.Now()
			client := &http.Client{Timeout:8*time.Second}
			response, err := client.Do(request)
			if err != nil { results <- probeResult{candidate:candidate, err:err}; return }
			defer response.Body.Close()
			if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusPartialContent {
				results <- probeResult{candidate:candidate, err:fmt.Errorf("HTTP %d", response.StatusCode)}
				return
			}
			n, readErr := io.Copy(io.Discard, io.LimitReader(response.Body, 256<<10))
			elapsed := time.Since(started).Seconds()
			if readErr != nil || n == 0 || elapsed <= 0 {
				if readErr == nil { readErr = errors.New("测速响应为空") }
				results <- probeResult{candidate:candidate, err:readErr}
				return
			}
			candidate.speed = int64(float64(n)/elapsed)
			results <- probeResult{candidate:candidate}
		}()
	}
	wg.Wait()
	close(results)
	var responsive []updateDownloadCandidate
	var unresponsive []updateDownloadCandidate
	var failures []string
	for result := range results {
		if result.err != nil {
			failures = append(failures, result.candidate.name+": "+result.err.Error())
			unresponsive = append(unresponsive, result.candidate)
			continue
		}
		responsive = append(responsive, result.candidate)
	}
	if len(responsive) == 0 {
		// A failed probe should not prevent a real download attempt; retain all
		// candidates in configured order and let the normal request decide.
		return candidates, fmt.Errorf("所有下载源测速均失败：%s", strings.Join(failures, "；"))
	}
	sort.SliceStable(responsive, func(i, j int) bool { return responsive[i].speed > responsive[j].speed })
	responsive = append(responsive, unresponsive...)
	if logger := s.log(); logger != nil {
		for _, candidate := range responsive {
			logger.Info("update source speed test completed", "source", candidate.name, "bytes_per_second", candidate.speed)
		}
	}
	return responsive, nil
}

func fileSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil { return 0 }
	return info.Size()
}

// downloadUpdateSource resumes a partial file with HTTP Range when supported.
// If a mirror ignores Range, it safely restarts that attempt from byte zero.
func (s *UpdateService) downloadUpdateSource(parent context.Context, partialPath, downloadURL string, total int64) error {
	offset := fileSize(partialPath)
	if offset > total { if err := os.Remove(partialPath); err != nil { return err }; offset = 0 }
	if offset == total { return nil }

	ctx, cancel := context.WithTimeout(parent, 30*time.Minute)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil { return fmt.Errorf("创建更新包下载请求失败：%w", err) }
	request.Header.Set("Accept", "application/octet-stream")
	if offset > 0 { request.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset)) }

	var idleTimedOut atomic.Bool
	idleTimer := time.AfterFunc(60*time.Second, func() { idleTimedOut.Store(true); cancel() })
	defer idleTimer.Stop()
	client := &http.Client{Timeout: 30*time.Minute}
	response, err := client.Do(request)
	if err != nil {
		if idleTimedOut.Load() { return errors.New("连续 60 秒没有收到下载数据，已切换备用下载源") }
		return fmt.Errorf("请求下载地址失败：%w", err)
	}
	defer response.Body.Close()

	if offset > 0 && response.StatusCode == http.StatusOK {
		// Server does not support byte ranges: restart cleanly.
		offset = 0
		if err := os.Remove(partialPath); err != nil && !os.IsNotExist(err) { return err }
	}
	if offset > 0 && response.StatusCode != http.StatusPartialContent {
		return fmt.Errorf("续传请求返回 HTTP %d", response.StatusCode)
	}
	if offset > 0 {
		contentRange := response.Header.Get("Content-Range")
		if !strings.HasPrefix(contentRange, fmt.Sprintf("bytes %d-", offset)) { return fmt.Errorf("续传范围不匹配：期望从 %d 字节继续，服务器返回 %q", offset, contentRange) }
	}
	if offset == 0 && response.StatusCode != http.StatusOK {
		return fmt.Errorf("下载请求返回 HTTP %d", response.StatusCode)
	}
	if response.ContentLength >= 0 && response.ContentLength != total-offset {
		return fmt.Errorf("响应大小不匹配：期望剩余 %d 字节，实际声明 %d 字节", total-offset, response.ContentLength)
	}

	flags := os.O_CREATE | os.O_WRONLY
	if offset > 0 { flags |= os.O_APPEND } else { flags |= os.O_TRUNC }
	file, err := os.OpenFile(partialPath, flags, 0600)
	if err != nil { return fmt.Errorf("创建更新包临时文件失败：%w", err) }
	s.progressDownloaded.Store(offset)
	written, copyErr := io.Copy(io.MultiWriter(file, updateProgressWriter{service:s}), io.LimitReader(&idleTimeoutReader{reader:response.Body,timer:idleTimer}, total-offset+1))
	syncErr := file.Sync()
	closeErr := file.Close()
	if err := parent.Err(); err != nil { return err }
	if idleTimedOut.Load() { return errors.New("下载连续 60 秒没有收到数据，已中止当前下载源") }
	if copyErr != nil { return fmt.Errorf("保存更新包失败：%w", copyErr) }
	if syncErr != nil { return fmt.Errorf("写入更新包磁盘失败：%w", syncErr) }
	if closeErr != nil { return fmt.Errorf("关闭更新包临时文件失败：%w", closeErr) }
	if written == 0 { return errors.New("下载服务器未返回数据") }
	if offset+written > total { return fmt.Errorf("下载数据超出预期大小：%d / %d", offset+written, total) }
	if offset+written < total { return fmt.Errorf("下载未完成：%d / %d 字节", offset+written, total) }
	return nil
}
