// Package fsread reads the files that the configuration under review names. That configuration
// may come from a pull request, so a path in it, or a committed symlink, can point at a device,
// a FIFO or a very large file. Only regular files are read: Read up to a size cap, Hash in a
// stream. The check and the read are separate steps; whoever can swap a file between them
// already controls the machine.
package fsread

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
)

// MaxConfig caps a file read to be parsed (HCL, JSON). Larger: ErrTooLarge.
const MaxConfig = 64 << 20

var (
	ErrNotRegular = errors.New("not a regular file")
	ErrTooLarge   = errors.New("file too large")
)

func regular(p string) (os.FileInfo, error) {
	fi, err := os.Stat(p) // follows symlinks: the target decides
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: %w", p, ErrNotRegular)
	}
	return fi, nil
}

// Read returns the content of the regular file p, at most max bytes.
func Read(p string, max int64) ([]byte, error) {
	fi, err := regular(p)
	if err != nil {
		return nil, err
	}
	if fi.Size() > max {
		return nil, fmt.Errorf("%s: %d bytes: %w", p, fi.Size(), ErrTooLarge)
	}
	f, err := os.Open(p) // #nosec G304 -- reading the files the configuration names is the job
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() // read-only: nothing to lose on close
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("%s: %w", p, ErrTooLarge)
	}
	return b, nil
}

// Hash returns the hex SHA-256 of the regular file p, streamed: any size, constant memory.
func Hash(p string) (string, error) {
	if _, err := regular(p); err != nil {
		return "", err
	}
	f, err := os.Open(p) // #nosec G304 -- as in Read
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }() // read-only: nothing to lose on close
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
