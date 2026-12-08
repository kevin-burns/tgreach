package hclread

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kevin-burns/tgreach/internal/graph"
)

// Configuration from a pull request can name a device: file("/dev/zero") in a resource, or a
// committed symlink main.tf -> /dev/zero. Loading must finish, not block or exhaust memory.
func TestHostilePathsDoNotHang(t *testing.T) {
	if _, err := os.Stat("/dev/zero"); err != nil {
		t.Skip("no /dev/zero")
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.tf"), []byte(`resource "terraform_data" "r" { input = file("/dev/zero") }`+"\n"), 0o644)
	sub := filepath.Join(dir, "mod")
	os.MkdirAll(sub, 0o755)
	if err := os.Symlink("/dev/zero", filepath.Join(sub, "main.tf")); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "b.tf"), []byte(`module "m" { source = "./mod" }`+"\n"), 0o644)
	done := make(chan error, 1)
	go func() {
		_, err := LoadModule(graph.New(), "root", dir, nil)
		done <- err
	}()
	select {
	case <-done: // an error is fine (the module is unreadable); finishing is the point
	case <-time.After(10 * time.Second):
		t.Fatal("loading configuration that names /dev/zero blocked")
	}
}
