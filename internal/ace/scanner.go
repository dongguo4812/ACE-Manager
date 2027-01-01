package ace

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

type SignatureStatus string

const (
	SignatureValid SignatureStatus = "valid"
	SignatureInvalid SignatureStatus = "invalid"
	SignatureUnsigned SignatureStatus = "unsigned"
	SignatureUnverified SignatureStatus = "unable_to_verify"
)

type Instance struct {
	Path string `json:"path"`
	Version string `json:"version"`
	SHA256 string `json:"sha256"`
	Signature string `json:"signature"`
	SignatureStatus SignatureStatus `json:"signatureStatus"`
	Signer string `json:"signer"`
	SignatureDetail string `json:"signatureDetail"`
	Change string `json:"change,omitempty"`
	PreviousSHA256 string `json:"previousSha256,omitempty"`
	ManuallyVerified bool `json:"manuallyVerified"`
	VerifiedAt string `json:"verifiedAt,omitempty"`
}

type ScanIssue struct {
	Path string `json:"path"`
	Error string `json:"error"`
	Category string `json:"category"`
}

type ScanProgress struct {
	CurrentPath string
	ScannedDirectories int
	FoundCandidates int
}

type ScanResult struct {
	Instances []Instance
	Issues []ScanIssue
	Progress ScanProgress
}

type signatureEvidence struct {
	Version string `json:"version"`
	Status string `json:"status"`
	Signer string `json:"signer"`
	Message string `json:"message"`
	Error string `json:"error,omitempty"`
}

func DefaultScanRoots() []string {
	if runtime.GOOS != "windows" { return nil }
	var roots []string
	for _, drive := range windowsDriveRoots() {
		for _, rel := range []string{"\\Riot Games", "\\Games", "\\Game", "\\Tencent", "\\WeGameApps", "\\Program Files", "\\Program Files (x86)"} {
			p := drive + rel
			if st, err := os.Stat(p); err == nil && st.IsDir() { roots = append(roots, p) }
		}
	}
	return roots
}

func Scan(roots []string, maxDepth int) ([]Instance, error) {
	result, err := ScanContext(context.Background(), roots, maxDepth, nil)
	return result.Instances, err
}

func ScanContext(ctx context.Context, roots []string, maxDepth int, report func(ScanProgress)) (ScanResult, error) {
	if maxDepth < 0 { return ScanResult{}, fmt.Errorf("最大扫描深度不能小于 0") }
	result := ScanResult{Instances: []Instance{}, Issues: []ScanIssue{}}
	var evidenceReader func(string) (signatureEvidence, error) = readWindowsEvidence
	if runtime.GOOS == "windows" {
		worker, workerErr := startWindowsEvidenceWorker(ctx)
		if workerErr == nil {
			defer worker.Close()
			evidenceReader = worker.Read
		} else {
			result.Issues = append(result.Issues, ScanIssue{Path: "powershell.exe", Error: "无法启动复用的签名信息工作进程，将逐文件读取: " + workerErr.Error(), Category: "signature_worker"})
		}
	}
	seen := map[string]bool{}
	for _, root := range roots {
		if err := ctx.Err(); err != nil { return result, err }
		if strings.TrimSpace(root) == "" { continue }
		root = filepath.Clean(root)
		info, err := os.Stat(root)
		if err != nil {
			result.Issues = append(result.Issues, ScanIssue{Path: root, Error: err.Error(), Category: "root_access"})
			continue
		}
		if !info.IsDir() {
			result.Issues = append(result.Issues, ScanIssue{Path: root, Error: "指定路径不是文件夹", Category: "invalid_root"})
			continue
		}
		walkErr := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
			if err := ctx.Err(); err != nil { return err }
			result.Progress.CurrentPath = path
			if walkErr != nil {
				result.Issues = append(result.Issues, ScanIssue{Path: path, Error: walkErr.Error(), Category: "path_access"})
				return nil
			}
			if entry.IsDir() {
				result.Progress.ScannedDirectories++
				rel, _ := filepath.Rel(root, path)
				depth := 0
				if rel != "." { depth = strings.Count(rel, string(os.PathSeparator)) + 1 }
				if depth > maxDepth { return filepath.SkipDir }
				name := strings.ToLower(entry.Name())
				if name == "windows" || name == "system volume information" || name == "$recycle.bin" { return filepath.SkipDir }
				if report != nil { report(result.Progress) }
				return nil
			}
			if !strings.EqualFold(entry.Name(), "SGuard64.exe") { return nil }
			key := strings.ToLower(filepath.Clean(path))
			if seen[key] { return nil }
			seen[key] = true
			item, inspectErr := inspectWithEvidence(path, evidenceReader)
			if inspectErr != nil {
				result.Issues = append(result.Issues, ScanIssue{Path: path, Error: inspectErr.Error(), Category: "file_inspection"})
				return nil
			}
			result.Instances = append(result.Instances, item)
			result.Progress.FoundCandidates = len(result.Instances)
			if report != nil { report(result.Progress) }
			return nil
		})
		if walkErr != nil {
			if errors.Is(walkErr, context.Canceled) { return result, walkErr }
			result.Issues = append(result.Issues, ScanIssue{Path: root, Error: walkErr.Error(), Category: "walk"})
		}
	}
	return result, nil
}

func inspect(path string) (Instance, error) {
	return inspectWithEvidence(path, readWindowsEvidence)
}

func inspectWithEvidence(path string, readEvidence func(string) (signatureEvidence, error)) (Instance, error) {
	file, err := os.Open(path)
	if err != nil { return Instance{}, fmt.Errorf("打开候选文件失败: %w", err) }
	defer file.Close()
	info, err := file.Stat()
	if err != nil { return Instance{}, fmt.Errorf("读取文件属性失败: %w", err) }
	if !info.Mode().IsRegular() { return Instance{}, fmt.Errorf("候选路径不是普通文件") }
	if err := validatePE(file, info.Size()); err != nil { return Instance{}, err }
	hash := sha256.New()
	if _, err := file.Seek(0, 0); err != nil { return Instance{}, fmt.Errorf("定位文件失败: %w", err) }
	if _, err := io.Copy(hash, file); err != nil { return Instance{}, fmt.Errorf("计算 SHA-256 失败: %w", err) }
	item := Instance{
		Path: path, Version: "无法读取", SHA256: hex.EncodeToString(hash.Sum(nil)),
		Signature: "无法验证", SignatureStatus: SignatureUnverified,
		SignatureDetail: "当前平台尚未提供 Authenticode 验证",
	}
	if runtime.GOOS == "windows" {
		evidence, evidenceErr := readEvidence(path)
		if evidenceErr != nil {
			item.SignatureDetail = "Windows 签名/版本信息读取失败: " + evidenceErr.Error()
		} else {
			if evidence.Version != "" { item.Version = evidence.Version }
			item.Signer = evidence.Signer
			item.SignatureDetail = evidence.Message
			item.Signature = evidence.Status
			item.SignatureStatus = classifySignature(evidence.Status)
			if item.SignatureStatus == SignatureUnverified && item.SignatureDetail == "" {
				item.SignatureDetail = "Windows 未返回可识别或可验证的签名状态"
			}
		}
	}
	// 检查读取期间文件是否被修改或替换，避免哈希与签名证据来自不同版本。
	openedAfter, err := file.Stat()
	if err != nil { return Instance{}, fmt.Errorf("复查候选文件属性失败: %w", err) }
	currentPathInfo, err := os.Stat(path)
	if err != nil { return Instance{}, fmt.Errorf("复查候选路径失败: %w", err) }
	if !os.SameFile(info, currentPathInfo) || openedAfter.Size() != info.Size() || !openedAfter.ModTime().Equal(info.ModTime()) {
		return Instance{}, fmt.Errorf("扫描期间候选文件发生变化或被替换，请重新扫描")
	}
	return item, nil
}

// windowsEvidenceWorker 在一次扫描期间复用同一个 PowerShell 进程，避免每个候选文件
// 都重新创建 powershell.exe。请求和响应均使用单行 Base64(JSON/UTF-8) 协议。
type windowsEvidenceWorker struct {
	cmd *exec.Cmd
	stdin io.WriteCloser
	stdout *bufio.Reader
}

func startWindowsEvidenceWorker(ctx context.Context) (*windowsEvidenceWorker, error) {
	const script = "$ErrorActionPreference='Stop'; while(($line=[Console]::In.ReadLine()) -ne $null){ try { $p=[Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($line)); $f=Get-Item -LiteralPath $p; $s=Get-AuthenticodeSignature -LiteralPath $p; $m=''; if($s.StatusMessage){$m=$s.StatusMessage}; $o=[pscustomobject]@{Version=$f.VersionInfo.FileVersion;Status=$s.Status.ToString();Signer=$(if($s.SignerCertificate){$s.SignerCertificate.Subject}else{''});Message=$m}; } catch { $o=[pscustomobject]@{Error=$_.Exception.Message}; }; $j=$o | ConvertTo-Json -Compress; [Console]::Out.WriteLine([Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($j))); }"
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	configureHiddenWindow(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil { return nil, err }
	stdout, err := cmd.StdoutPipe()
	if err != nil { return nil, err }
	worker := &windowsEvidenceWorker{cmd: cmd, stdin: stdin, stdout: bufio.NewReader(stdout)}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil { return nil, err }
	return worker, nil
}

func (w *windowsEvidenceWorker) Read(path string) (signatureEvidence, error) {
	if _, err := fmt.Fprintln(w.stdin, base64.StdEncoding.EncodeToString([]byte(path))); err != nil {
		return signatureEvidence{}, fmt.Errorf("向 PowerShell 工作进程发送请求失败: %w", err)
	}
	line, err := w.stdout.ReadString('\n')
	if err != nil { return signatureEvidence{}, fmt.Errorf("读取 PowerShell 工作进程响应失败: %w", err) }
	evidence, err := decodeWindowsEvidence([]byte(strings.TrimSpace(line)))
	if err != nil { return signatureEvidence{}, err }
	if evidence.Error != "" { return signatureEvidence{}, fmt.Errorf("PowerShell 读取文件证据失败: %s", evidence.Error) }
	return evidence, nil
}

func (w *windowsEvidenceWorker) Close() {
	if w == nil { return }
	_ = w.stdin.Close()
	if err := w.cmd.Wait(); err != nil {
		// 扫描取消时 CommandContext 会终止子进程；关闭阶段不覆盖原始扫描结果。
		return
	}
}

func readWindowsEvidence(path string) (signatureEvidence, error) {
	// 独立调用（非批量扫描）仍使用一次性进程，路径通过环境变量传递而非拼接脚本。
	const script = "$ErrorActionPreference='Stop'; $p=$env:ACE_MANAGER_FILE_PATH; $f=Get-Item -LiteralPath $p; $s=Get-AuthenticodeSignature -LiteralPath $p; $m=''; if($s.StatusMessage){$m=$s.StatusMessage}; $json=[pscustomobject]@{Version=$f.VersionInfo.FileVersion;Status=$s.Status.ToString();Signer=$(if($s.SignerCertificate){$s.SignerCertificate.Subject}else{''});Message=$m} | ConvertTo-Json -Compress; [Console]::Write([Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($json)))"
	cmd := exec.Command("powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), "ACE_MANAGER_FILE_PATH="+path)
	configureHiddenWindow(cmd)
	output, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) { return signatureEvidence{}, fmt.Errorf("PowerShell 退出码 %d: %s", exitErr.ExitCode(), strings.TrimSpace(string(exitErr.Stderr))) }
		return signatureEvidence{}, err
	}
	return decodeWindowsEvidence(output)
}

func decodeWindowsEvidence(output []byte) (signatureEvidence, error) {
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(output)))
	if err != nil { return signatureEvidence{}, fmt.Errorf("解码 Windows 证据失败: %w", err) }
	var evidence signatureEvidence
	if err := json.Unmarshal(decoded, &evidence); err != nil { return signatureEvidence{}, fmt.Errorf("解析 Windows 证据失败: %w", err) }
	return evidence, nil
}

func classifySignature(status string) SignatureStatus {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "valid":
		return SignatureValid
	case "hashmismatch":
		return SignatureInvalid
	case "notsigned":
		return SignatureUnsigned
	default:
		return SignatureUnverified
	}
}

func validatePE(file *os.File, size int64) error {
	if size < 64 { return fmt.Errorf("文件过短，不是有效的 PE 可执行文件") }
	header := make([]byte, 64)
	if _, err := file.ReadAt(header, 0); err != nil { return fmt.Errorf("读取 DOS 头失败: %w", err) }
	if string(header[:2]) != "MZ" { return fmt.Errorf("缺少 MZ DOS 签名") }
	offset := int64(binary.LittleEndian.Uint32(header[0x3c:0x40]))
	if offset < 64 || offset > size-4 { return fmt.Errorf("PE 头偏移超出文件范围") }
	signature := make([]byte, 4)
	if _, err := file.ReadAt(signature, offset); err != nil { return fmt.Errorf("读取 PE 签名失败: %w", err) }
	if string(signature) != "PE\x00\x00" { return fmt.Errorf("缺少 PE 文件签名") }
	return nil
}
