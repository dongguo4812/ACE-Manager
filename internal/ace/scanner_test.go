package ace

import (
 "os"
 "path/filepath"
 "testing"
)

func TestInspectRejectsNonPEFile(t *testing.T) {
 path := filepath.Join(t.TempDir(), "SGuard64.exe")
 if err := os.WriteFile(path, []byte("not an executable"), 0600); err != nil {
  t.Fatal(err)
 }
 if _, err := inspect(path); err == nil {
  t.Fatal("expected a non-PE candidate to be rejected")
 }
}

func TestScanIgnoresMissingRoots(t *testing.T) {
 results, err := Scan([]string{filepath.Join(t.TempDir(), "missing")}, 4)
 if err != nil {
  t.Fatalf("Scan returned unexpected error: %v", err)
 }
 if len(results) != 0 {
  t.Fatalf("expected no candidates, got %d", len(results))
 }
}
