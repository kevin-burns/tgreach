package gitrev

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func TestCheckoutGivesTheOldTreeAndInstalledModules(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init", "-q")
	live := filepath.Join(repo, "infra", "live")
	os.MkdirAll(live, 0o755)
	os.WriteFile(filepath.Join(live, "main.tf"), []byte("# v1\n"), 0o644)
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-qm", "v1")
	os.WriteFile(filepath.Join(live, "main.tf"), []byte("# v2\n"), 0o644)
	// Installed modules are untracked (in .terraform); the old tree must still see them.
	os.MkdirAll(filepath.Join(live, ".terraform", "modules"), 0o755)
	os.WriteFile(filepath.Join(live, ".terraform", "modules", "modules.json"), []byte("{}"), 0o644)

	old, cleanup, err := Checkout(live, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	b, err := os.ReadFile(filepath.Join(old, "main.tf"))
	if err != nil || string(b) != "# v1\n" {
		t.Fatalf("old tree main.tf = %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(old, ".terraform", "modules", "modules.json")); err != nil {
		t.Errorf("installed modules not visible in the old tree: %v", err)
	}
	cleanup()
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("cleanup left %s", old)
	}
}

func TestCheckoutUnknownRevisionFails(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init", "-q")
	if _, _, err := Checkout(repo, "no-such-rev"); err == nil {
		t.Fatal("expected an error for an unknown revision")
	}
}

// A revision is user input (--since, --until) that reaches git's command line. One that looks
// like an option must be refused, never passed on: `git archive --output=F` writes a file.
func TestCheckoutRefusesOptionLikeRevisions(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init", "-q")
	os.WriteFile(filepath.Join(repo, "main.tf"), []byte("# v1\n"), 0o644)
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-qm", "v1")
	out := filepath.Join(t.TempDir(), "written.tar")
	for _, rev := range []string{"--output=" + out, "-o" + out, "--remote=x"} {
		if dir, cleanup, err := Checkout(repo, rev); err == nil {
			cleanup()
			t.Errorf("Checkout(%q) accepted an option as a revision (dir %s)", rev, dir)
		}
	}
	if _, err := os.Stat(out); err == nil {
		t.Errorf("an option-like revision made git write %s", out)
	}
}

func TestReadHeadReportsRemoteTagsAndTrackedFiles(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init", "-q")
	os.MkdirAll(filepath.Join(repo, "modules", "sub"), 0o755)
	os.WriteFile(filepath.Join(repo, "main.tf"), []byte("# m\n"), 0o644)
	os.WriteFile(filepath.Join(repo, "modules", "sub", "main.tf"), []byte("# s\n"), 0o644)
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-qm", "v1")
	git(t, repo, "tag", "v1.0.0")
	git(t, repo, "remote", "add", "origin", "https://github.com/acme/terraform-aws-net")
	// What Terragrunt adds to the working directory is not tracked.
	os.WriteFile(filepath.Join(repo, "backend.tf"), []byte("# generated\n"), 0o644)

	h, err := ReadHead(repo)
	if err != nil {
		t.Fatal(err)
	}
	if h.Remote != "https://github.com/acme/terraform-aws-net" || len(h.Commit) < 40 {
		t.Errorf("remote %q commit %q", h.Remote, h.Commit)
	}
	if len(h.Tags) != 1 || h.Tags[0] != "v1.0.0" {
		t.Errorf("tags = %v", h.Tags)
	}
	if want := []string{"main.tf", "modules/sub/main.tf"}; len(h.Files) != 2 || h.Files[0] != want[0] || h.Files[1] != want[1] {
		t.Errorf("files = %v, want %v (backend.tf is untracked)", h.Files, want)
	}
}

func TestReadHeadRefusesADirectoryInsideAnotherRepository(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init", "-q")
	inner := filepath.Join(repo, "live", ".terragrunt-cache", "a", "b")
	os.MkdirAll(inner, 0o755)
	if _, err := ReadHead(inner); err == nil {
		t.Fatal("a directory without its own .git was read as a checkout")
	}
	// A .git that is not the checkout's top (a stray directory) is refused too.
	os.MkdirAll(filepath.Join(inner, ".git"), 0o755)
	if _, err := ReadHead(inner); err == nil {
		t.Fatal("a stray .git directory inside the live repository was read as a checkout")
	}
}
