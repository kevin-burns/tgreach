package fsread

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// The configuration under review can come from a pull request. A path in it, or a committed
// symlink, can name a FIFO or a device: reading one must fail at once, not block or exhaust memory.
func TestSpecialFilesAreRefusedWithoutBlocking(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip("no FIFOs here:", err)
	}
	link := filepath.Join(dir, "main.tf")
	if err := os.Symlink("/dev/zero", link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{fifo, link, dir} {
		done := make(chan error, 2)
		go func() { _, err := Read(p, 1<<20); done <- err }()
		go func() { _, err := Hash(p); done <- err }()
		for i := 0; i < 2; i++ {
			select {
			case err := <-done:
				if !errors.Is(err, ErrNotRegular) {
					t.Errorf("%s: err = %v, want ErrNotRegular", p, err)
				}
			case <-time.After(3 * time.Second):
				t.Fatalf("%s: read blocked", p)
			}
		}
	}
}

func TestReadCapAndHash(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := Read(p, 10); err != nil || string(b) != "0123456789" {
		t.Errorf("Read at the cap = %q, %v", b, err)
	}
	if _, err := Read(p, 9); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Read over the cap: err = %v, want ErrTooLarge", err)
	}
	h1, err := Hash(p)
	if err != nil || len(h1) != 64 {
		t.Fatalf("Hash = %q, %v", h1, err)
	}
	os.WriteFile(p, []byte("0123456780"), 0o600)
	if h2, _ := Hash(p); h2 == h1 {
		t.Error("Hash did not change with the content")
	}
	if _, err := Read(filepath.Join(t.TempDir(), "missing"), 10); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: err = %v, want not-exist", err)
	}
}
