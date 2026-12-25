package app

import (
 "encoding/json"
 "fmt"
 "os"
 "github.com/dongguo4812/ACE-Manager/internal/autostart"
)

func(s *Service)GetLogSettings()LogSettings{s.mu.RLock();defer s.mu.RUnlock();return LogSettings{RetentionDays:s.settings.LogRetentionDays,LogDirectory:s.logger.LogDir(),AutoStartMonitor:s.settings.AutoStartMonitor,LaunchAtLogin:s.settings.LaunchAtLogin,MinimizeToTray:s.settings.MinimizeToTray}}
func(s *Service)SetLogRetentionDays(days int)error{if days<0||days>3650{return fmt.Errorf("log retention must be between 0 and 3650 days")};s.mu.Lock();defer s.mu.Unlock();next:=s.settings;next.LogRetentionDays=days;data,e:=json.MarshalIndent(next,"","  ");if e!=nil{return fmt.Errorf("encode application settings: %w",e)};tmp:=s.settingsPath+".tmp";if e=os.WriteFile(tmp,data,0600);e!=nil{return fmt.Errorf("write temporary settings file: %w",e)};if e=os.Rename(tmp,s.settingsPath);e!=nil{_ = os.Remove(tmp);return fmt.Errorf("replace application settings: %w",e)};if e=s.logger.SetRetentionDays(days);e!=nil{s.logger.Error("apply new log retention setting","days",days,"error",e);return fmt.Errorf("apply log retention: %w",e)};s.settings=next;s.logger.Info("log retention setting updated","retention_days",days);return nil}

// SetMonitorAutoStart 保存是否在应用启动时自动开启进程监控。
func(s *Service)SetMonitorAutoStart(enabled bool)error{
 s.mu.Lock()
 defer s.mu.Unlock()
 next:=s.settings
 next.AutoStartMonitor=enabled
 data,err:=json.MarshalIndent(next,"","  ")
 if err!=nil{return fmt.Errorf("encode application settings: %w",err)}
 tmp:=s.settingsPath+".tmp"
 if err=os.WriteFile(tmp,data,0600);err!=nil{return fmt.Errorf("write temporary settings file: %w",err)}
 if err=os.Rename(tmp,s.settingsPath);err!=nil{_ = os.Remove(tmp);return fmt.Errorf("replace application settings: %w",err)}
 s.settings=next
 s.logger.Info("进程监控自动启动设置已更新","enabled",enabled)
 return nil
}

 // SetLaunchAtLogin 配置当前 Windows 用户登录时启动 ACE Manager。
func(s *Service)SetLaunchAtLogin(enabled bool)error{
 s.mu.Lock()
 defer s.mu.Unlock()
 if err:=autostart.SetLaunchAtLogin(enabled);err!=nil{return err}
 next:=s.settings
 next.LaunchAtLogin=enabled
 data,err:=json.MarshalIndent(next,"","  ")
 if err!=nil{_ = autostart.SetLaunchAtLogin(s.settings.LaunchAtLogin);return fmt.Errorf("encode application settings: %w",err)}
 tmp:=s.settingsPath+".tmp"
 if err=os.WriteFile(tmp,data,0600);err!=nil{_ = autostart.SetLaunchAtLogin(s.settings.LaunchAtLogin);return fmt.Errorf("write temporary settings file: %w",err)}
 if err=os.Rename(tmp,s.settingsPath);err!=nil{_ = os.Remove(tmp);_ = autostart.SetLaunchAtLogin(s.settings.LaunchAtLogin);return fmt.Errorf("replace application settings: %w",err)}
 s.settings=next
 s.logger.Info("开机自启动设置已更新","enabled",enabled)
 return nil
}

// SetMinimizeToTray 保存最小化到系统托盘设置，并立即更新窗口行为。
func(s *Service)SetMinimizeToTray(enabled bool)error{
 s.mu.Lock()
 next:=s.settings
 next.MinimizeToTray=enabled
 data,err:=json.MarshalIndent(next,"","  ")
 if err!=nil{s.mu.Unlock();return fmt.Errorf("encode application settings: %w",err)}
 tmp:=s.settingsPath+".tmp"
 if err=os.WriteFile(tmp,data,0600);err!=nil{s.mu.Unlock();return fmt.Errorf("write temporary settings file: %w",err)}
 if err=os.Rename(tmp,s.settingsPath);err!=nil{_ = os.Remove(tmp);s.mu.Unlock();return fmt.Errorf("replace application settings: %w",err)}
 s.settings=next
 changed:=s.minimizeToTrayChanged
 s.mu.Unlock()
 if changed!=nil{changed(enabled)}
 s.logger.Info("最小化到系统托盘设置已更新","enabled",enabled)
 return nil
}

