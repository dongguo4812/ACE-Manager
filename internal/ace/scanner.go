package ace

import (
 "crypto/sha256"
 "encoding/hex"
 "os"
 "os/exec"
 "path/filepath"
 "runtime"
 "strings"
)

type Instance struct {
 Path string
 Version string
 SHA256 string
 Signature string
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
 seen := map[string]bool{}
 var found []Instance
 for _, root := range roots {
  if strings.TrimSpace(root) == "" { continue }
  root = filepath.Clean(root)
  _ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
   if err != nil { return nil }
   if d.IsDir() {
    rel, _ := filepath.Rel(root, path)
    depth := 0
    if rel != "." { depth = strings.Count(rel, string(os.PathSeparator)) + 1 }
    if depth > maxDepth { return filepath.SkipDir }
    n := strings.ToLower(d.Name())
    if n == "windows" || n == "system volume information" || n == "$recycle.bin" { return filepath.SkipDir }
    return nil
   }
   if !strings.EqualFold(d.Name(), "SGuard64.exe") { return nil }
   key := strings.ToLower(path)
   if seen[key] { return nil }
   seen[key] = true
   if item, e := inspect(path); e == nil { found = append(found, item) }
   return nil
  })
 }
 return found, nil
}

func inspect(path string) (Instance, error) {
 data, err := os.ReadFile(path)
 if err != nil { return Instance{}, err }
 sum := sha256.Sum256(data)
 item := Instance{Path:path, SHA256:hex.EncodeToString(sum[:]), Version:"unknown", Signature:"unverified"}
 if len(data) < 2 || string(data[:2]) != "MZ" { return Instance{}, os.ErrInvalid }
 if runtime.GOOS == "windows" {
  script := "$p=$args[0]; $v=(Get-Item -LiteralPath $p).VersionInfo.FileVersion; $s=Get-AuthenticodeSignature -LiteralPath $p; [pscustomobject]@{Version=$v;Status=$s.Status.ToString();Signer=if($s.SignerCertificate){$s.SignerCertificate.Subject}else{''}} | ConvertTo-Json -Compress"
  if out, e := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script, path).Output(); e == nil {
   item.Signature = strings.TrimSpace(string(out))
  }
 }
 return item, nil
}
