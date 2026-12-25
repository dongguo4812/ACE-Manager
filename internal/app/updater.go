package app

import (
 "context"
	"encoding/json"
 "fmt"
 "io"
 "net/http"
 "strconv"
 "strings"
 "time"
)

// GetAppVersion 返回当前桌面程序版本。
func(s *Service)GetAppVersion()string{return s.version}

// CheckForUpdates 从 GitHub Releases 查询最新正式版本；不下载或替换本地程序。
func(s *Service)CheckForUpdates()(UpdateInfo,error){
 info:=UpdateInfo{CurrentVersion:s.version}
 ctx,cancel:=context.WithTimeout(context.Background(),12*time.Second);defer cancel()
 req,err:=http.NewRequestWithContext(ctx,http.MethodGet,"https://api.github.com/repos/dongguo4812/ACE-Manager/releases/latest",nil)
 if err!=nil{return info,fmt.Errorf("创建版本检查请求失败: %w",err)}
 req.Header.Set("Accept","application/vnd.github+json")
 req.Header.Set("User-Agent","ACE-Manager-Version-Checker")
 req.Header.Set("X-GitHub-Api-Version","2022-11-28")
 resp,err:=(&http.Client{Timeout:12*time.Second}).Do(req)
 if err!=nil{return info,fmt.Errorf("连接 GitHub 检查更新失败: %w",err)}
 defer resp.Body.Close()
 if resp.StatusCode==http.StatusNotFound{return info,nil}
 if resp.StatusCode!=http.StatusOK{return info,fmt.Errorf("GitHub 版本服务返回 HTTP %d",resp.StatusCode)}
 var release struct{TagName string `json:"tag_name"`;Name string `json:"name"`;Body string `json:"body"`;HTMLURL string `json:"html_url"`;PublishedAt string `json:"published_at"`;Draft bool `json:"draft"`;Prerelease bool `json:"prerelease"`}
 if err:=json.NewDecoder(io.LimitReader(resp.Body,2<<20)).Decode(&release);err!=nil{return info,fmt.Errorf("解析 GitHub 版本信息失败: %w",err)}
 if release.Draft||release.Prerelease||strings.TrimSpace(release.TagName)==""{return info,nil}
 info.HasRelease=true
 info.LatestVersion=strings.TrimSpace(release.TagName)
 info.ReleaseName=release.Name
 if info.ReleaseName==""{info.ReleaseName=info.LatestVersion}
 info.ReleaseNotes=release.Body
 notes:=[]rune(info.ReleaseNotes);if len(notes)>12000{info.ReleaseNotes=string(notes[:12000])+"\n\n（更新说明过长，已截断）"}
 info.ReleaseURL=release.HTMLURL
 info.PublishedAt=release.PublishedAt
 versionOrder:=compareAppVersions(info.LatestVersion,s.version)
 info.UpdateAvailable=versionOrder>0
 info.CurrentNewer=versionOrder<0
 s.logger.Info("版本检查完成","current_version",s.version,"latest_version",info.LatestVersion,"update_available",info.UpdateAvailable)
 return info,nil
}

func compareAppVersions(left,right string)int{
 parse:=func(value string)([]int,string,bool){
  value=strings.TrimSpace(strings.TrimPrefix(value,"v"))
  value=strings.SplitN(value,"+",2)[0]
  core,pre,hasPre:=strings.Cut(value,"-")
  parts:=strings.Split(core,".")
  if len(parts)==0||len(parts)>3{return nil,"",false}
  nums:=make([]int,3)
  for i,part:=range parts{n,err:=strconv.Atoi(part);if err!=nil||n<0{return nil,"",false};nums[i]=n}
  if !hasPre{pre=""}
  return nums,pre,true
 }
 a,ap,aok:=parse(left);b,bp,bok:=parse(right)
 if !aok||!bok{if left>right{return 1};if left<right{return -1};return 0}
 for i:=range a{if a[i]>b[i]{return 1};if a[i]<b[i]{return -1}}
 if ap==""&&bp!=""{return 1};if ap!=""&&bp==""{return -1}
 if ap>bp{return 1};if ap<bp{return -1};return 0
}

