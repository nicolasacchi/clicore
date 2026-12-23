//go:build unix

package receipts

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Opening a FIFO for writing blocks until somebody reads it.
func TestFIFOIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "receipts.jsonl")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skip(err)
	}
	if err := appendLine(path, []byte("x\n"), 1000); err == nil {
		t.Error("wrote to a FIFO")
	}
}

func TestLoosePermissionsAreTightened(t *testing.T) {
	path := filepath.Join(t.TempDir(), "receipts.jsonl")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := appendLine(path, []byte("x\n"), 1000); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
}
