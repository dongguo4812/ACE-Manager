package ace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
}

func DefaultScanRoots() []string {
	if runtime.GOOS != "windows" { return nil }
	var roots []string
	for _, drive := range []string{"C:", "D:", "E:", "F:"} {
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
			item, inspectErr := inspect(path)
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
	file, err := os.Open(path)
	if err != nil { return Instance{}, fmt.Errorf("打开候选文件失败: %w", err) }
	defer file.Close()
	info, err := file.Stat()
	if err != nil { return Instance{}, fmt.Errorf("读取文件属性失败: %w", err) }
	if !info.Mode().IsRegular() { return Instance{}, fmt.Errorf("候选路径不是普通文件") }
	hash := sha256.New()
	if _, err := file.Seek(0, 0); err != nil { return Instance{}, fmt.Errorf("定位文件失败: %w", err) }
	if _, err := ioCopy(hash, file); err != nil { return Instance{}, fmt.Errorf("计算 SHA-256 失败: %w", err) }
	item := Instance{
		Path: path, Version: "无法读取", SHA256: hex.EncodeToString(hash.Sum(nil)),
		Signature: "无法验证", SignatureStatus: SignatureUnverified,
		SignatureDetail: "当前平台尚未提供 Authenticode 验证",
	}
	if runtime.GOOS == "windows" {
		evidence, evidenceErr := readWindowsEvidence(path)
		if evidenceErr != nil {
			item.SignatureDetail = "Windows 签名/版本信息读取失败: " + evidenceErr.Error()
			return item, nil
		}
		if evidence.Version != "" { item.Version = evidence.Version }
		item.Signer = evidence.Signer
		item.SignatureDetail = evidence.Message
		item.Signature = evidence.Status
		switch strings.ToLower(evidence.Status) {
		case "valid":
			item.SignatureStatus = SignatureValid
		case "hashmismatch":
			item.SignatureStatus = SignatureInvalid
		case "notsigned":
			item.SignatureStatus = SignatureUnsigned
		case "nottrusted", "unknownerror", "incompatible", "error":
			item.SignatureStatus = SignatureUnverified
		default:
			item.SignatureStatus = SignatureUnverified
			if item.SignatureDetail == "" { item.SignatureDetail = "Windows 未返回可识别的签名状态" }
		}
	}
	return item, nil
}

// ioCopy is kept small so inspection errors can be annotated at the call site.
func ioCopy(dst interface{ Write([]byte) (int, error) }, src interface{ Read([]byte) (int, error) }) (int64, error) {
	var total int64
	buf := make([]byte, 128*1024)
	for {
		n, readErr := src.Read(buf)
		if n > 0 {
			written, writeErr := dst.Write(buf[:n])
			total += int64(written)
			if writeErr != nil { return total, writeErr }
			if written != n { return total, fmt.Errorf("短写入") }
		}
		if readErr != nil {
			if errors.Is(readErr, os.ErrClosed) { return total, readErr }
			if readErr.Error() == "EOF" { return total, nil }
			return total, readErr
		}
	}
}

func readWindowsEvidence(path string) (signatureEvidence, error) {
	// Pass the path as an argument, never interpolate it into PowerShell source.
	const script = "$ErrorActionPreference='Stop'; $p=$args[0]; $f=Get-Item -LiteralPath $p; $s=Get-AuthenticodeSignature -LiteralPath $p; $m=''; if($s.StatusMessage){$m=$s.StatusMessage}; [pscustomobject]@{Version=$f.VersionInfo.FileVersion;Status=$s.Status.ToString();Signer=$(if($s.SignerCertificate){$s.SignerCertificate.Subject}else{''});Message=$m} | ConvertTo-Json -Compress"
	cmd := exec.Command("powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script, path)
	output, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) { return signatureEvidence{}, fmt.Errorf("PowerShell 退出码 %d: %s", exitErr.ExitCode(), strings.TrimSpace(string(exitErr.Stderr))) }
		return signatureEvidence{}, err
	}
	var evidence signatureEvidence
	if err := json.Unmarshal(output, &evidence); err != nil { return signatureEvidence{}, fmt.Errorf("解析 Windows 证据失败: %w", err) }
	return evidence, nil
}
