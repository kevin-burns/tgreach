#!/bin/sh
# Negative controls for file reads in change detection (internal/hclread/filereads.go,
# internal/tgread/filereads.go and where they are wired): switch off one rule at a time and
# require the hclread or tgread tests to go red. Restores the files on exit.
set -u
cd "$(dirname "$0")/.." || exit 2
FILES="internal/hclread/filereads.go internal/hclread/hclread.go internal/tgread/filereads.go internal/tgread/tgread.go"
# $FILES is a space-separated list of paths without spaces: word splitting is intended.
# shellcheck disable=SC2086
for f in $FILES; do cp "$f" "/tmp/gs-$(echo "$f" | tr / _).bak"; done
# shellcheck disable=SC2086
restore() { for f in $FILES; do cp "/tmp/gs-$(echo "$f" | tr / _).bak" "$f"; done; }
trap restore EXIT
fail=0
go test -timeout 120s ./internal/hclread ./internal/tgread >/dev/null 2>&1 || { echo "BASELINE RED: fix the tests before running controls"; exit 2; }
mut() { # file name anchor replacement
  restore
  python3 -c "p='$1';s=open(p).read();assert s.count('''$3''')==1,'anchor';open(p,'w').write(s.replace('''$3''','''$4''',1))" || { echo "ANCHOR MISSING: $2"; fail=1; return; }
  if go test -timeout 60s ./internal/hclread ./internal/tgread >/dev/null 2>&1; then echo "STILL GREEN: $2"; fail=1; else echo "red: $2"; fi
}
T=internal/tgread; H=internal/hclread
mut $T/tgread.go    "tg: locals read files"      'h := srcs.withReads(srcs.hash(a.SrcRange), f.scope, a.Expr)' 'h := srcs.hash(a.SrcRange)'
mut $T/tgread.go    "tg: other channels read files" 'otherHashes = append(otherHashes, srcs.withReads(srcs.hash(e.Range()), f.scope, e))' 'otherHashes = append(otherHashes, srcs.hash(e.Range()))'
mut $T/tgread.go    "tg: other channels always widened" '	if len(otherHashes) > 1 {' '	if false {'
mut $T/filereads.go "tg: nested read_terragrunt_config" '		out = append(out, more...)' '		_ = more'
mut $T/filereads.go "tg: read config by HCL tokens" '		out = append(out, key+"="+s.fileHash(real))' '		out = append(out, key+"="+string(b))'
mut $T/filereads.go "tg: keyed relative to the unit" '		key := relPath(scope.unitDir, p)' '		key := real'
mut $H/filereads.go "tf: tree skips configuration files" '		if skipConfig && (configExt[filepath.Ext(p)] || strings.HasSuffix(p, ".tf.json")) {' '		if false {'
mut $H/filereads.go "tf: keyed relative to the root" '	if r, err := filepath.Rel(l.root, p); err == nil {' '	if r, err := filepath.Rel(l.root, p); false && err == nil {'
mut $H/filereads.go "tf: prefix stops at the unknown part" '			break' '			continue'
mut $H/hclread.go   "tf: node hash reads files" '		h := l.withReads(HashRange(l.srcs[b.full.Filename], b.full), scope, body, typ)' '		h := HashRange(l.srcs[b.full.Filename], b.full)'
mut $H/filereads.go "tf: literal path read" '		return []string{l.fileEntry(p)}' '		return []string{l.dirHash(filepath.Dir(p))}'
mut $H/filereads.go "tf: known prefix directory" '		return []string{l.dirHash(l.abs(s.dir, prefix))}' '		_ = prefix'
mut $H/filereads.go "tf: unknown path falls back to the tree" '		parts = append(parts, l.treeHash(b))' '		_ = b'
mut $H/filereads.go "tf: provider-read attributes" '		parts = append(parts, l.providerReads(s, body, typ)...)' '		_ = body'
mut $H/filereads.go "tf: provider-read path is a directory" '		parts = append(parts, l.pathParts(s, a.Expr, true)...)' '		parts = append(parts, l.pathParts(s, a.Expr, false)...)'
mut $H/filereads.go "tf: written paths skipped" '	return len(vs) > 0' '	return false'
mut $H/filereads.go "tf: only written paths skipped (not module outputs)" '		if len(p) < 3 || !writtenPaths[p[0]+"."+p[2]] {' '		if len(p) < 3 {'
mut $H/filereads.go "tf: data local_file reads filename" '	"data.local_file":              {"filename"},' ''
mut $H/hclread.go   "tf: data sources typed data.*" '			typ = "data." + strings.SplitN(strings.TrimPrefix(b.id.Ref, "data."), ".", 2)[0]' '			typ = strings.SplitN(strings.TrimPrefix(b.id.Ref, "data."), ".", 2)[0]'
mut $H/filereads.go "tf: locals evaluate" '			locals[p[1]] = s.local(p[1])' '			locals[p[1]] = cty.DynamicVal'
mut $H/filereads.go "tf: bare local followed" '			if x, ok := s.locals[name]; ok && !s.walking[name] {' '			if x, ok := s.locals[name]; false && ok && !s.walking[name] {'
mut $H/filereads.go "tf: bare child var followed to the caller" '				if x, ok := s.call.args[name]; ok {' '				if x, ok := s.call.args[name]; false && ok {'
mut $H/hclread.go   "tf: child var takes the call argument" '			if x, passed := call.args[name]; passed {' '			if x, passed := call.args[name]; false && passed {'
mut $H/hclread.go   "tf: child var default" '				if a, has := b.body.Attributes["default"]; has {' '				if a, has := b.body.Attributes["default"]; false && has {'
mut $H/filereads.go "tf: conditional reads both results" '		return append(l.pathParts(s, c.TrueResult, asDir), l.pathParts(s, c.FalseResult, asDir)...)' '		return l.pathParts(s, c.TrueResult, asDir)'
mut $H/filereads.go "tf: conditional is not the tree" '		return append(l.pathParts(s, c.TrueResult, asDir), l.pathParts(s, c.FalseResult, asDir)...)' '		_ = c'
exit $fail
