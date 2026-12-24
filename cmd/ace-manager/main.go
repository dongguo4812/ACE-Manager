package main

import (
 "flag"
 "fmt"
 "os"
 "github.com/dongguo4812/ACE-Manager/internal/ace"
 "github.com/dongguo4812/ACE-Manager/internal/monitor"
)

func main() {
 watch := flag.Bool("watch", false, "watch Riot/League process start events")
 scan := flag.Bool("scan", false, "scan configured roots for SGuard64.exe")
 flag.Parse()
 if *scan {
  results, err := ace.Scan(ace.DefaultScanRoots(), 8)
  if err != nil { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
  for _, item := range results {
   fmt.Printf("%s\tversion=%s\tsha256=%s\tsignature=%s\n", item.Path, item.Version, item.SHA256, item.Signature)
  }
  return
 }
 if *watch {
  if err := monitor.Watch(); err != nil { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
  return
 }
 flag.Usage()
}
