package perfmeasure

import (
 "testing"
 "time"
)

func TestCompareCalculatesRates(t *testing.T){
 start:=time.Date(2026,12,24,10,0,0,0,time.UTC)
 before:=Sample{PID:7,CapturedAt:start,CPUTime100ns:0,ReadBytes:100,WriteBytes:200,ReadOperations:1,WriteOperations:2,IOAvailable:true}
 after:=Sample{PID:7,CapturedAt:start.Add(time.Second),CPUTime100ns:10_000_000,ReadBytes:1100,WriteBytes:2200,ReadOperations:11,WriteOperations:22,IOAvailable:true}
 delta,err:=Compare(before,after)
 if err!=nil{t.Fatalf("Compare() error = %v",err)}
 if delta.CPUPercent!=100||delta.ReadBytesPerSecond!=1000||delta.WriteBytesPerSecond!=2000||delta.ReadOperationsPerSecond!=10||delta.WriteOperationsPerSecond!=20{t.Fatalf("unexpected delta: %+v",delta)}
}

func TestCompareRejectsPIDReuseAndCounterRollback(t *testing.T){
 start:=time.Now()
 cases:=[]struct{name string;before,after Sample}{
  {"pid mismatch",Sample{PID:1,CapturedAt:start},Sample{PID:2,CapturedAt:start.Add(time.Second)}},
  {"counter rollback",Sample{PID:1,CapturedAt:start,CPUTime100ns:10},Sample{PID:1,CapturedAt:start.Add(time.Second),CPUTime100ns:9}},
  {"pid reused",Sample{PID:1,CapturedAt:start,CreationTime100ns:10},Sample{PID:1,CapturedAt:start.Add(time.Second),CreationTime100ns:20}},
 }
 for _,tc:=range cases{t.Run(tc.name,func(t *testing.T){if _,err:=Compare(tc.before,tc.after);err==nil{t.Fatal("expected invalid samples to be rejected")}})}
}

func TestCompareKeepsCPUWhenIOIsUnavailable(t *testing.T) {
 start:=time.Now()
 before:=Sample{PID:9,CapturedAt:start,CPUTime100ns:0,IOError:"I/O access denied"}
 after:=Sample{PID:9,CapturedAt:start.Add(time.Second),CPUTime100ns:5_000_000,IOError:"I/O access denied"}
 delta,err:=Compare(before,after)
 if err!=nil{t.Fatalf("Compare() error = %v",err)}
 if delta.CPUPercent!=50{t.Fatalf("CPUPercent = %v, want 50",delta.CPUPercent)}
 if delta.IOAvailable||delta.ReadBytesPerSecond!=0||delta.WriteBytesPerSecond!=0{t.Fatalf("I/O should be unavailable: %+v",delta)}
 if delta.IOError!="I/O access denied"{t.Fatalf("IOError = %q",delta.IOError)}
}
