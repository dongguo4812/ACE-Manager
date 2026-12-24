package ace
import("context";"crypto/sha256";"encoding/hex";"errors";"fmt";"os";"os/exec";"path/filepath";"runtime";"strings")
type Instance struct{Path string `json:"path"`;Version string `json:"version"`;SHA256 string `json:"sha256"`;Signature string `json:"signature"`}
type ScanIssue struct{Path string `json:"path"`;Error string `json:"error"`}
type ScanProgress struct{CurrentPath string;ScannedDirectories int;FoundCandidates int}
type ScanResult struct{Instances []Instance;Issues []ScanIssue;Progress ScanProgress}
func DefaultScanRoots()[]string{if runtime.GOOS!="windows"{return nil};var roots []string;for _,drive:=range []string{"C:","D:","E:","F:"}{for _,rel:=range []string{"\\Riot Games","\\Games","\\Game","\\Tencent","\\WeGameApps","\\Program Files","\\Program Files (x86)"}{p:=drive+rel;if st,e:=os.Stat(p);e==nil&&st.IsDir(){roots=append(roots,p)}}};return roots}
func Scan(roots []string,maxDepth int)([]Instance,error){r,e:=ScanContext(context.Background(),roots,maxDepth,nil);return r.Instances,e}
func ScanContext(ctx context.Context,roots []string,maxDepth int,report func(ScanProgress))(ScanResult,error){
 if maxDepth<0{return ScanResult{},fmt.Errorf("最大扫描深度不能小于 0")}
 result:=ScanResult{Instances:[]Instance{},Issues:[]ScanIssue{}};seen:=map[string]bool{}
 for _,root:=range roots{if e:=ctx.Err();e!=nil{return result,e};if strings.TrimSpace(root)==""{continue};root=filepath.Clean(root)
  info,e:=os.Stat(root);if e!=nil{result.Issues=append(result.Issues,ScanIssue{root,e.Error()});continue};if !info.IsDir(){result.Issues=append(result.Issues,ScanIssue{root,"指定路径不是文件夹"});continue}
  walkErr:=filepath.WalkDir(root,func(path string,d os.DirEntry,e error)error{if e:=ctx.Err();e!=nil{return e};result.Progress.CurrentPath=path
   if e!=nil{result.Issues=append(result.Issues,ScanIssue{path,e.Error()});return nil}
   if d.IsDir(){result.Progress.ScannedDirectories++;rel,_:=filepath.Rel(root,path);depth:=0;if rel!="."{depth=strings.Count(rel,string(os.PathSeparator))+1};if depth>maxDepth{return filepath.SkipDir};n:=strings.ToLower(d.Name());if n=="windows"||n=="system volume information"||n=="$recycle.bin"{return filepath.SkipDir};if report!=nil{report(result.Progress)};return nil}
   if !strings.EqualFold(d.Name(),"SGuard64.exe"){return nil};key:=strings.ToLower(filepath.Clean(path));if seen[key]{return nil};seen[key]=true
   item,err:=inspect(path);if err!=nil{result.Issues=append(result.Issues,ScanIssue{path,err.Error()});return nil};result.Instances=append(result.Instances,item);result.Progress.FoundCandidates=len(result.Instances);if report!=nil{report(result.Progress)};return nil
  })
  if walkErr!=nil{if errors.Is(walkErr,context.Canceled){return result,walkErr};result.Issues=append(result.Issues,ScanIssue{root,walkErr.Error()})}
 }
 return result,nil
}
func inspect(path string)(Instance,error){data,e:=os.ReadFile(path);if e!=nil{return Instance{},e};sum:=sha256.Sum256(data);item:=Instance{Path:path,SHA256:hex.EncodeToString(sum[:]),Version:"unknown",Signature:"unverified"};if len(data)<2||string(data[:2])!="MZ"{return Instance{},os.ErrInvalid}
 if runtime.GOOS=="windows"{script:="$p=$args[0]; $v=(Get-Item -LiteralPath $p).VersionInfo.FileVersion; $s=Get-AuthenticodeSignature -LiteralPath $p; [pscustomobject]@{Version=$v;Status=$s.Status.ToString();Signer=if($s.SignerCertificate){$s.SignerCertificate.Subject}else{''}} | ConvertTo-Json -Compress";if out,err:=exec.Command("powershell.exe","-NoProfile","-NonInteractive","-Command",script,path).Output();err==nil{item.Signature=strings.TrimSpace(string(out))}}
 return item,nil
}