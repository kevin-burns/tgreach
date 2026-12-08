#!/bin/sh
# Negative controls for internal/hclread: switch off one edge class at a time and require the
# tests to go red. A class that stays green is not tested. Restores the file on exit.
set -u
cd "$(dirname "$0")/../internal/hclread" || exit 2
cp hclread.go /tmp/gs-hclread.bak
trap 'cp /tmp/gs-hclread.bak hclread.go' EXIT
fail=0
# A control is only meaningful against a green baseline: every mutant of a red suite is "red".
go test -timeout 120s . >/dev/null 2>&1 || { echo "BASELINE RED: fix the tests before running controls"; exit 2; }
mut() {
  cp /tmp/gs-hclread.bak hclread.go
  python3 -c "p='hclread.go';s=open(p).read();assert s.count('''$2''')==1,'anchor';open(p,'w').write(s.replace('''$2''','''$3''',1))" || { echo "ANCHOR MISSING: $1"; fail=1; return; }
  if go test -timeout 60s . >/dev/null 2>&1; then echo "STILL GREEN: $1"; fail=1; else echo "red: $1"; fi
}
mut "provider edges" 'l.providerEdge(b, module)' '_ = 0'
mut "nested blocks"  'l.bodyRefs(target, module, nb.Body, why, opaque, inner)' '_ = inner'
mut "dynamic scope"  'inner[it] = true' '_ = it'
mut "module widen"   'if fe || ct || dep {' 'if false {'
mut "over-widening"  'if fe || ct || dep {' 'if true {'
mut "module input"   'l.refsTo(l.id(child, "var."+attr), module, a.Expr, graph.ModuleInput, opaque, nil)' '_ = child'
mut "opaque module"  'return []graph.ID{call}' 'return nil'
mut "locals"         'case "locals":' 'case "locals-disabled":'
mut "whole-module refs"   'if out := moduleOutput(t); out != "" {' 'if out := moduleOutput(t); true {'
mut "module output level" '			return a.Name' '			return ""'
mut "installed module" 'childDir = d // remote source installed by init' '_ = d'
mut "provider meta-arg" 'body = withoutAttr(body, "provider")' '_ = body'
mut "missing local module opaque" 'opaque[name] = true
				l.g.Widen' '_ = name
				l.g.Widen'
mut "resource. prefix" 'return []graph.ID{l.id(module, parts[1]+"."+parts[2])}' 'return nil'
mut "hash ignores comments" 'if t.Type == hclsyntax.TokenComment || t.Type == hclsyntax.TokenNewline || t.Type == hclsyntax.TokenEOF {' 'if t.Type == hclsyntax.TokenEOF {'
mut "hash on nodes"          'Pos: pos(b.pos), Hash: h})' 'Pos: pos(b.pos)})'
mut "providers map"     'ref = "provider." + to' '_ = to'
mut "unread files opaque" 'l.g.AddEdge(n.ID, at, graph.Reference)' '_ = at'
mut "unread files reported" 'l.missing = append(l.missing, prefixModule(module, f+" not read (JSON or OpenTofu syntax); one opaque node"))' '_ = f'
mut "unread files hashed" 'h.Write(src)' '_ = src'
exit $fail
