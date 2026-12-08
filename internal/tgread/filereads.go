package tgread

import (
	"errors"
	"path/filepath"
	"sort"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"

	"github.com/kevin-burns/tgreach/internal/fsread"
)

// fileFuncs read a file named by their first argument (Terraform and Terragrunt functions
// available in Terragrunt configuration). The file's content is part of the value, though
// the expression's text does not change when the file does.
var fileFuncs = map[string]bool{
	"file": true, "filebase64": true, "templatefile": true, "fileexists": true,
	"filemd5": true, "filesha1": true, "filesha256": true, "filesha512": true,
	"filebase64sha256": true, "filebase64sha512": true,
	"read_terragrunt_config": true, "read_tfvars_file": true, "sops_decrypt_file": true,
}

// maxReadDepth bounds read_terragrunt_config chains (a file reading a file reading ...).
const maxReadDepth = 8

// withReads is hash h combined with the content of every file node reads, resolved in
// scope. For read_terragrunt_config the read file's own reads count too. A path that does
// not evaluate makes the result "" (unknown: treated as changed), so an edit is never missed.
func (s *sources) withReads(h string, scope evalScope, node hclsyntax.Node) string {
	reads, ok := s.reads(scope, node, 0, map[string]bool{})
	if !ok {
		return ""
	}
	if len(reads) == 0 {
		return h
	}
	sort.Strings(reads)
	return combine(append([]string{h}, reads...))
}

// reads returns one entry per file read under node: its path and content hash.
func (s *sources) reads(scope evalScope, node hclsyntax.Node, depth int, seen map[string]bool) ([]string, bool) {
	var out []string
	ok := true
	_ = hclsyntax.VisitAll(node, func(n hclsyntax.Node) hcl.Diagnostics {
		c, isCall := n.(*hclsyntax.FunctionCallExpr)
		if !isCall || !fileFuncs[c.Name] || len(c.Args) == 0 || !ok {
			return nil
		}
		p, err := scope.evalString(c.Args[0])
		if err != nil {
			ok = false
			return nil
		}
		p = scope.abs(p)
		real := scope.fs.real(p)
		if seen[real] {
			return nil
		}
		seen[real] = true
		// Keyed by the path relative to the unit: blast reads the old revision from a
		// temporary directory, so absolute paths differ between the two sides.
		key := relPath(scope.unitDir, p)
		sum, err := fsread.Hash(real) // file(), templatefile(), ...: every byte is the value
		switch {
		case errors.Is(err, fsread.ErrNotRegular):
			// A device, FIFO or directory: never read (it could block or never end).
			out = append(out, key+"=not-a-regular-file")
			return nil
		case err != nil:
			out = append(out, key+"=absent") // fileexists, try(file(...)): absence is a value too
			return nil
		}
		if c.Name != "read_terragrunt_config" {
			out = append(out, key+"="+sum)
			return nil
		}
		// A configuration file: its HCL tokens, so a comment or formatting edit is no change.
		out = append(out, key+"="+s.fileHash(real))
		if depth >= maxReadDepth {
			ok = false
			return nil
		}
		body, err := parse(real)
		if err != nil {
			return nil // unparseable: its bytes are already in the hash
		}
		// In the read file, get_terragrunt_dir() is the file's own directory (1.2.3).
		inner := newFile(body, evalScope{fs: scope.fs, unitDir: scope.unitDir, tgDir: filepath.Dir(p), fileDir: filepath.Dir(real)})
		more, innerOK := s.reads(inner.scope, body, depth+1, seen)
		out = append(out, more...)
		ok = ok && innerOK
		return nil
	})
	return out, ok
}
