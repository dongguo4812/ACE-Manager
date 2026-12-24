package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dongguo4812/ACE-Manager/internal/ace"
	"github.com/dongguo4812/ACE-Manager/internal/logging"
)

func newPersistenceTestService(t *testing.T) (*AppService, func()) {
	t.Helper()
	root := t.TempDir()
	logger, err := logging.New(filepath.Join(root, "logs"), 30)
	if err != nil { t.Fatalf("create logger: %v", err) }
	service := &AppService{logger: logger, instanceStorePath: filepath.Join(root, "ace-instances.json")}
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
