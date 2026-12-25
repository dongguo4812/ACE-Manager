package app

import (
	"os"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/dongguo4812/ACE-Manager/internal/ace"
	"github.com/dongguo4812/ACE-Manager/internal/logging"
	"github.com/dongguo4812/ACE-Manager/internal/processwatch"
)

func newPersistenceTestService(t *testing.T) (*Service, func()) {
	t.Helper()
	root := t.TempDir()
	logger, err := logging.New(filepath.Join(root, "logs"), 30)
	if err != nil { t.Fatalf("create logger: %v", err) }
	service := &Service{logger: logger, instanceStorePath: filepath.Join(root, "ace-instances.json"), priorityRestorePath: filepath.Join(root, "priority-restore.json"), priorityRestore: map[uint32]priorityRestoreRecord{}}
	return service, func() { _ = logger.Close() }
}

func TestCompareAndPersistInstancesTracksChanges(t *testing.T) {
	service, cleanup := newPersistenceTestService(t)
	defer cleanup()

	items := []ace.Instance{{Path: `D:\Games\ACE\SGuard64.exe`, SHA256: "hash-one"}}
	if err := service.compareAndPersistInstances(&items); err != nil { t.Fatalf("persist first scan: %v", err) }
	if items[0].Change != "new" { t.Fatalf("first scan change = %q, want new", items[0].Change) }

	items = []ace.Instance{{Path: `d:\games\ace\sguard64.exe`, SHA256: "hash-one"}}
	if err := service.compareAndPersistInstances(&items); err != nil { t.Fatalf("persist unchanged scan: %v", err) }
	if items[0].Change != "unchanged" { t.Fatalf("unchanged scan change = %q, want unchanged", items[0].Change) }

	items = []ace.Instance{{Path: `D:\Games\ACE\SGuard64.exe`, SHA256: "hash-two"}}
	if err := service.compareAndPersistInstances(&items); err != nil { t.Fatalf("persist modified scan: %v", err) }
	if items[0].Change != "modified" || items[0].PreviousSHA256 != "hash-one" {
		t.Fatalf("modified scan metadata = %+v", items[0])
	}
}

func TestCompareAndPersistInstancesPreservesCorruptSnapshot(t *testing.T) {
	service, cleanup := newPersistenceTestService(t)
	defer cleanup()

	original := []byte("{invalid snapshot")
	if err := os.WriteFile(service.instanceStorePath, original, 0600); err != nil { t.Fatalf("write fixture: %v", err) }
	items := []ace.Instance{{Path: `D:\Games\SGuard64.exe`, SHA256: "hash"}}
	if err := service.compareAndPersistInstances(&items); err == nil { t.Fatal("expected corrupt snapshot to return an error") }
	actual, err := os.ReadFile(service.instanceStorePath)
	if err != nil { t.Fatalf("read preserved snapshot: %v", err) }
	if string(actual) != string(original) { t.Fatalf("corrupt snapshot was overwritten: %q", actual) }
}

func TestApplyProcessEventTracksLifecycleAndPIDReuse(t *testing.T) {
 status:=ProcessMonitorStatus{ActiveProcesses:[]processwatch.Event{}}
 snapshot:=processwatch.Event{Type:"snapshot",ProcessName:"SGuard64.exe",ProcessID:42,ExecutablePath:`D:\Games\SGuard64.exe`}
 applyProcessEvent(&status,snapshot)
 if len(status.ActiveProcesses)!=1 { t.Fatalf("snapshot active count = %d, want 1",len(status.ActiveProcesses)) }
 started:=snapshot
 started.Type="start"
 started.ExecutablePath=`E:\Games\SGuard64.exe`
 applyProcessEvent(&status,started)
 if len(status.ActiveProcesses)!=1 || status.ActiveProcesses[0].ExecutablePath!=started.ExecutablePath { t.Fatalf("start did not update existing PID: %+v",status.ActiveProcesses) }
 // A stale stop event for a different process name must not remove a reused PID.
 applyProcessEvent(&status,processwatch.Event{Type:"stop",ProcessName:"LeagueClient.exe",ProcessID:42})
 if len(status.ActiveProcesses)!=1 { t.Fatal("stale stop event removed a different process that reused the PID") }
 applyProcessEvent(&status,processwatch.Event{Type:"stop",ProcessName:"SGuard64.exe",ProcessID:42})
 if len(status.ActiveProcesses)!=0 { t.Fatalf("matching stop left active processes: %+v",status.ActiveProcesses) }
}

func TestCleanupExitedPriorityRecordRemovesOnlyMatchingExpiredRecord(t *testing.T) {
 service,cleanup:=newPersistenceTestService(t)
 defer cleanup()
 service.priorityRestore[42]=priorityRestoreRecord{PID:42,ProcessName:"SGuard64.exe",CreationTime100ns:100,OriginalPriority:32,AppliedPriority:64,AppliedAt:"2026-12-24T10:00:00Z"}
 service.monitorStatus.ActiveProcesses=[]processwatch.Event{}
 service.cleanupExitedPriorityRecord(processwatch.Event{Type:"stop",ProcessName:"SGuard64.exe",ProcessID:42,Timestamp:"2026-12-24T10:00:01Z"})
 if _,ok:=service.priorityRestore[42];ok{t.Fatal("exited process restore record was not removed")}
 data,err:=os.ReadFile(service.priorityRestorePath)
 if err!=nil{t.Fatalf("read persisted restore records: %v",err)}
 var records map[uint32]priorityRestoreRecord
 if err=json.Unmarshal(data,&records);err!=nil{t.Fatalf("decode persisted restore records: %v",err)}
 if _,ok:=records[42];ok{t.Fatal("exited process restore record remains persisted")}
}

func TestCleanupExitedPriorityRecordKeepsNewerPIDReuse(t *testing.T) {
 service,cleanup:=newPersistenceTestService(t)
 defer cleanup()
 service.priorityRestore[42]=priorityRestoreRecord{PID:42,ProcessName:"SGuard64.exe",CreationTime100ns:100,OriginalPriority:32,AppliedPriority:64,AppliedAt:"2026-12-24T10:00:00Z"}
 service.monitorStatus.ActiveProcesses=[]processwatch.Event{{Type:"start",ProcessName:"SGuard64.exe",ProcessID:42,Timestamp:"2026-12-24T10:00:02Z"}}
 service.cleanupExitedPriorityRecord(processwatch.Event{Type:"stop",ProcessName:"SGuard64.exe",ProcessID:42,Timestamp:"2026-12-24T10:00:01Z"})
 if _,ok:=service.priorityRestore[42];!ok{t.Fatal("stale stop event removed restore record for a newer process")}
}

func TestManualVerificationPersistsUntilFileChanges(t *testing.T) {
 service,cleanup:=newPersistenceTestService(t)
 defer cleanup()
 path:=filepath.Join(t.TempDir(),"SGuard64.exe")
 content:=[]byte("verified fixture")
 if err:=os.WriteFile(path,content,0600);err!=nil{t.Fatalf("write fixture: %v",err)}
 digest:=sha256.Sum256(content)
 hash:=hex.EncodeToString(digest[:])
 items:=[]ace.Instance{{Path:path,SHA256:hash}}
 if err:=service.compareAndPersistInstances(&items);err!=nil{t.Fatalf("persist initial instance: %v",err)}
 if err:=service.SetACEInstanceVerification(path,true);err!=nil{t.Fatalf("mark instance verified: %v",err)}
 items=[]ace.Instance{{Path:path,SHA256:hash}}
 if err:=service.compareAndPersistInstances(&items);err!=nil{t.Fatalf("persist unchanged instance: %v",err)}
 if !items[0].ManuallyVerified || items[0].VerifiedAt=="" {t.Fatalf("manual verification was not preserved: %+v",items[0])}
 if err:=os.WriteFile(path,[]byte("changed fixture"),0600);err!=nil{t.Fatalf("modify fixture: %v",err)}
 items=[]ace.Instance{{Path:path,SHA256:"changed-hash"}}
 if err:=service.compareAndPersistInstances(&items);err!=nil{t.Fatalf("persist modified instance: %v",err)}
 if items[0].ManuallyVerified || items[0].VerifiedAt!="" {t.Fatalf("verification should be cleared after content changes: %+v",items[0])}
}

func TestManualVerificationRejectsStaleFileHash(t *testing.T) {
 service,cleanup:=newPersistenceTestService(t)
 defer cleanup()
 path:=filepath.Join(t.TempDir(),"SGuard64.exe")
 original:=[]byte("original fixture")
 if err:=os.WriteFile(path,original,0600);err!=nil{t.Fatalf("write fixture: %v",err)}
 digest:=sha256.Sum256(original)
 items:=[]ace.Instance{{Path:path,SHA256:hex.EncodeToString(digest[:])}}
 if err:=service.compareAndPersistInstances(&items);err!=nil{t.Fatalf("persist snapshot: %v",err)}
 if err:=os.WriteFile(path,[]byte("replaced fixture"),0600);err!=nil{t.Fatalf("replace fixture: %v",err)}
 if err:=service.SetACEInstanceVerification(path,true);err==nil{t.Fatal("expected stale file hash to be rejected")}
}

func TestApplyProcessEventIgnoresStaleStopAfterPIDReuse(t *testing.T) {
 status:=ProcessMonitorStatus{ActiveProcesses:[]processwatch.Event{{Type:"start",ProcessName:"SGuard64.exe",ProcessID:77,Timestamp:"2026-12-24T10:00:02Z"}}}
 applyProcessEvent(&status,processwatch.Event{Type:"stop",ProcessName:"SGuard64.exe",ProcessID:77,Timestamp:"2026-12-24T10:00:01Z"})
 if len(status.ActiveProcesses)!=1{t.Fatalf("stale stop removed newer process: %+v",status.ActiveProcesses)}
 applyProcessEvent(&status,processwatch.Event{Type:"stop",ProcessName:"SGuard64.exe",ProcessID:77,Timestamp:"2026-12-24T10:00:03Z"})
 if len(status.ActiveProcesses)!=0{t.Fatalf("newer stop did not remove process: %+v",status.ActiveProcesses)}
}

func TestPriorityAdjustmentRequiresCurrentManuallyVerifiedInstance(t *testing.T) {
 service,cleanup:=newPersistenceTestService(t)
 defer cleanup()
 path:=filepath.Join(t.TempDir(),"SGuard64.exe")
 content:=[]byte("verified ACE fixture")
 if err:=os.WriteFile(path,content,0600);err!=nil{t.Fatalf("write fixture: %v",err)}
 digest:=sha256.Sum256(content)
 items:=[]ace.Instance{{Path:path,SHA256:hex.EncodeToString(digest[:])}}
 if err:=service.compareAndPersistInstances(&items);err!=nil{t.Fatalf("persist scan: %v",err)}
 if err:=service.requireManuallyVerifiedACEInstance(path);err==nil{t.Fatal("unverified instance must not be eligible for priority changes")}
 if err:=service.SetACEInstanceVerification(path,true);err!=nil{t.Fatalf("mark verified: %v",err)}
 if err:=service.requireManuallyVerifiedACEInstance(path);err!=nil{t.Fatalf("verified unchanged instance should be eligible: %v",err)}
 if err:=os.WriteFile(path,[]byte("changed ACE fixture"),0600);err!=nil{t.Fatalf("change fixture: %v",err)}
 if err:=service.requireManuallyVerifiedACEInstance(path);err==nil{t.Fatal("changed file must not be eligible for priority changes")}
}

func TestGetACEScanStatusReturnsIndependentSlices(t *testing.T) {
	service := &Service{
		scans: map[string]*scanTask{
			"scan-1": {
				status: ACEScanStatus{
					ID: "scan-1",
					Instances: []ace.Instance{{Path: "original-path"}},
					Issues: []ace.ScanIssue{{Path: "original-issue", Error: "original-error"}},
				},
			},
		},
	}

	status, err := service.GetACEScanStatus("scan-1")
	if err != nil {
		t.Fatalf("get scan status: %v", err)
	}
	status.Instances[0].Path = "mutated-path"
	status.Issues[0].Error = "mutated-error"

	stored := service.scans["scan-1"].status
	if stored.Instances[0].Path != "original-path" {
		t.Fatalf("returned status shares instance storage: %+v", stored.Instances)
	}
	if stored.Issues[0].Error != "original-error" {
		t.Fatalf("returned status shares issue storage: %+v", stored.Issues)
	}
}


func TestMigrateLegacyApplicationDataPreservesExistingVerificationSnapshot(t *testing.T) {
	legacyDir := t.TempDir()
	appDir := t.TempDir()
	legacySnapshot := []byte(`[{"path":"D:\\Games\\SGuard64.exe","manuallyVerified":true,"sha256":"verified-hash"}]`)
	if err := os.WriteFile(filepath.Join(legacyDir, "ace-instances.json"), legacySnapshot, 0600); err != nil {
		t.Fatalf("write legacy snapshot: %v", err)
	}
	if err := migrateLegacyApplicationData(legacyDir, appDir); err != nil {
		t.Fatalf("migrate legacy data: %v", err)
	}
	migrated, err := os.ReadFile(filepath.Join(appDir, "ace-instances.json"))
	if err != nil {
		t.Fatalf("read migrated snapshot: %v", err)
	}
	if string(migrated) != string(legacySnapshot) {
		t.Fatalf("migrated snapshot changed: %s", migrated)
	}

	currentSnapshot := []byte("[]")
	if err := os.WriteFile(filepath.Join(appDir, "ace-instances.json"), currentSnapshot, 0600); err != nil {
		t.Fatalf("replace destination snapshot: %v", err)
	}
	if err := migrateLegacyApplicationData(legacyDir, appDir); err != nil {
		t.Fatalf("run migration with existing destination: %v", err)
	}
	actual, err := os.ReadFile(filepath.Join(appDir, "ace-instances.json"))
	if err != nil {
		t.Fatalf("read existing destination: %v", err)
	}
	if string(actual) != string(currentSnapshot) {
		t.Fatalf("migration overwrote existing destination: %s", actual)
	}
}
