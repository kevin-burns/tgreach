// Package gitrev is an adapter: it materialises a directory of a git repository as it was at
// a revision, so the readers can load the old configuration exactly as they load the new one.
// Nothing else in tgreach knows about git.
package gitrev

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Checkout returns a temporary directory holding dir as it was at rev (any revision git
// accepts), and a cleanup function. The whole repository is extracted, so relative paths that
// leave dir (../modules, root.hcl above it) still resolve.
//
// Installed modules (.terraform directories) are untracked; the working tree's are linked into
// the old tree, so a remote module does not look "added" just because it was not in git. A
// change of module source or version is still visible: it changes the module call's content.
func Checkout(dir, rev string) (string, func(), error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", nil, err
	}
	top, err := run(abs, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", nil, err
	}
	top = strings.TrimSpace(top)
	if top, err = filepath.EvalSymlinks(top); err != nil {
		return "", nil, err
	}
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return "", nil, err
	}
	rel, err := filepath.Rel(top, abs)
	if err != nil {
		return "", nil, err
	}
	// rev is user input. It must never reach git as an option, and git archive gets only the
	// commit it resolves to.
	if strings.HasPrefix(rev, "-") {
		return "", nil, fmt.Errorf("unknown revision %q", rev)
	}
	sha, err := run(top, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}")
	if err != nil {
		return "", nil, fmt.Errorf("unknown revision %q", rev)
	}
	sha = strings.TrimSpace(sha)
	tmp, err := os.MkdirTemp("", "tgreach-rev-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(tmp) }
	archive := exec.Command("git", "archive", "--format=tar", sha) // #nosec G204 -- a resolved commit hash, no shell
	archive.Dir = top
	untar := exec.Command("tar", "-x", "-C", tmp) // #nosec G204 -- tmp is our own MkdirTemp directory
	pipe, err := archive.StdoutPipe()
	if err != nil {
		cleanup()
		return "", nil, err
	}
	untar.Stdin = pipe
	var stderr strings.Builder
	archive.Stderr = &stderr
	if err := untar.Start(); err != nil {
		cleanup()
		return "", nil, err
	}
	if err := archive.Run(); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("git archive %s: %v %s", rev, err, stderr.String())
	}
	if err := untar.Wait(); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("tar: %w", err)
	}
	if err := linkInstalled(abs, filepath.Join(tmp, rel)); err != nil {
		cleanup()
		return "", nil, err
	}
	return filepath.Join(tmp, rel), cleanup, nil
}

// linkInstalled symlinks every .terraform directory under from into the same place under to.
func linkInstalled(from, to string) error {
	return filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		if d.Name() == ".git" || d.Name() == ".terragrunt-cache" {
			return filepath.SkipDir
		}
		if d.Name() != ".terraform" {
			return nil
		}
		rel, _ := filepath.Rel(from, p)
		dst := filepath.Join(to, rel)
		if _, err := os.Lstat(dst); err == nil {
			return filepath.SkipDir // tracked in git (unusual): keep the revision's copy
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
			return err
		}
		// #nosec G122 -- p is in the user's own working tree and dst in our MkdirTemp directory
		if err := os.Symlink(p, dst); err != nil {
			return err
		}
		return filepath.SkipDir
	})
}

func run(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...) // #nosec G204 -- fixed git subcommands; user revisions are checked in Checkout
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return string(out), nil
}

// Head is what a git checkout holds at HEAD.
type Head struct {
	Remote string   // remote.origin.url, "" when none
	Commit string   // HEAD
	Tags   []string // tags pointing at HEAD
	Files  []string // files tracked at HEAD, slash-separated
}

// ReadHead reports the checkout whose top directory is dir: a directory with a .git of its
// own, such as a module Terragrunt downloaded. A directory inside another repository is
// refused, so the live tree's own repository is never mistaken for a download.
//
// It reads objects and config only: no index, so no fsmonitor, hooks or filters run. The
// checkout was made by Terragrunt on this machine; its config comes from that clone.
func ReadHead(dir string) (Head, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return Head{}, err
	}
	if fi, err := os.Lstat(filepath.Join(abs, ".git")); err != nil || !fi.IsDir() {
		return Head{}, fmt.Errorf("%s: not a git checkout", dir)
	}
	top, err := run(abs, "rev-parse", "--show-toplevel")
	if err != nil {
		return Head{}, err
	}
	want, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return Head{}, err
	}
	if got, err := filepath.EvalSymlinks(strings.TrimSpace(top)); err != nil || got != want {
		return Head{}, fmt.Errorf("%s: not the top of its git checkout", dir)
	}
	var h Head
	commit, err := run(abs, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return Head{}, err
	}
	h.Commit = strings.TrimSpace(commit)
	if remote, err := run(abs, "config", "--get", "remote.origin.url"); err == nil {
		h.Remote = strings.TrimSpace(remote)
	}
	tags, err := run(abs, "tag", "--points-at", h.Commit)
	if err != nil {
		return Head{}, err
	}
	h.Tags = strings.Fields(tags)
	files, err := run(abs, "ls-tree", "-r", "-z", "--name-only", h.Commit)
	if err != nil {
		return Head{}, err
	}
	for _, f := range strings.Split(files, "\x00") {
		if f != "" {
			h.Files = append(h.Files, f)
		}
	}
	return h, nil
}
