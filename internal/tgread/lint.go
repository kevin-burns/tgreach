package tgread

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
)

// Warning is configuration tgreach reads but Terragrunt rejects (each case checked
// against Terragrunt 1.2.3). It changes no selection: Terragrunt cannot run the unit, so no
// change reaches infrastructure through it. It is reported so that a first read of a new
// repository says what Terragrunt would say.
type Warning struct {
	Unit string
	Pos  string // file:line, the file relative to the live directory when it is inside it
	Msg  string
}

// localRoots: the only variables Terragrunt allows in locals ("Locals can only reference
// these variables: local, include, feature, values").
var localRoots = map[string]bool{"local": true, "include": true, "feature": true, "values": true}

// lintUnit checks the unit's own and included files.
func lintUnit(live string, u *unit) []Warning {
	var ws []Warning
	add := func(r hcl.Range, msg string) {
		ws = append(ws, Warning{Unit: u.name, Pos: posText(live, r), Msg: msg})
	}
	for _, f := range u.files {
		if f.stack != nil {
			// A stack autoinclude body is written in the stack file under the stack's rules,
			// which were not checked against Terragrunt: no warning is claimed for it. No
			// fixture shows a difference either way, so this guard has no negative control.
			continue
		}
		locals := 0
		for _, b := range f.body.Blocks {
			switch b.Type {
			case "locals":
				if locals++; locals == 2 {
					add(b.DefRange(), "a second locals block in one file (Terragrunt: Duplicate locals block)")
				}
				for name, a := range b.Body.Attributes {
					for _, t := range a.Expr.Variables() {
						if root := t.RootName(); !localRoots[root] {
							add(a.Expr.Range(), fmt.Sprintf("local %s reads %s; Terragrunt allows only local, include, feature and values in locals", name, root))
						}
					}
				}
			case "generate":
				if _, ok := b.Body.Attributes["if_exists"]; !ok {
					add(b.DefRange(), fmt.Sprintf("generate %q has no if_exists (required by Terragrunt)", strings.Join(b.Labels, ".")))
				}
			}
		}
		_ = hclsyntax.VisitAll(f.body, func(n hclsyntax.Node) hcl.Diagnostics {
			switch e := n.(type) {
			case *hclsyntax.ScopeTraversalExpr:
				parts := traversalParts(e.Traversal)
				switch {
				case parts[0] == "values" && f.scope.values == cty.NilVal:
					add(e.Range(), "values."+strings.Join(parts[1:], ".")+" in a unit no stack generates (Terragrunt: There is no variable named \"values\"; a catalog unit inside the live tree?)")
				case parts[0] == "include" && len(parts) >= 3 && parts[2] == "dependency":
					add(e.Range(), strings.Join(parts, ".")+": Terragrunt does not expose an include's dependency blocks (the value is null)")
				}
			case *hclsyntax.FunctionCallExpr:
				if e.Name != "get_env" || len(e.Args) != 1 {
					return nil
				}
				if v, d := e.Args[0].Value(nil); !d.HasErrors() && v.IsKnown() && v.Type() == cty.String {
					if _, set := os.LookupEnv(v.AsString()); !set {
						add(e.Range(), fmt.Sprintf("get_env(%q) has no default and %s is not set here; Terragrunt fails unless it is set where it runs", v.AsString(), v.AsString()))
					}
				}
			}
			return nil
		})
		ws = append(ws, f.warnings...)
	}
	// Files read with read_terragrunt_config: only what was found reading them (a
	// config_path that does not exist, resolved from the read file's own directory).
	for _, rf := range u.reads {
		ws = append(ws, rf.warnings...)
	}
	for i := range ws {
		ws[i].Unit = u.name
	}
	sort.Slice(ws, func(i, j int) bool {
		if ws[i].Pos != ws[j].Pos {
			return ws[i].Pos < ws[j].Pos
		}
		return ws[i].Msg < ws[j].Msg
	})
	return ws
}

func posText(live string, r hcl.Range) string {
	name := r.Filename
	if rel, err := filepath.Rel(live, name); err == nil && !strings.HasPrefix(rel, "..") {
		name = filepath.ToSlash(rel)
	}
	return fmt.Sprintf("%s:%d", name, r.Start.Line)
}
