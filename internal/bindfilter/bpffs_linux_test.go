//go:build linux

package bindfilter

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// A missing /sys/fs/bpf, or one that is not a BPF file system, is its own
// reason in the security check (ReasonBPFFS), not "the kernel refused".
func TestCheckBPFFS(t *testing.T) {
	dir := t.TempDir()
	err := checkBPFFS(filepath.Join(dir, "bpf"))
	if !errors.Is(err, ErrNoBPFFS) || !strings.Contains(err.Error(), "is missing") {
		t.Errorf("missing folder: %v", err)
	}
	if err := checkBPFFS(dir); !errors.Is(err, ErrNoBPFFS) {
		t.Errorf("a folder that is not a BPF file system: %v", err)
	}
}
