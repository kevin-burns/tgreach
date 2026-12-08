#!/bin/sh
# Negative controls for the PR comment (cmd/tgreach/markdown.go), as in mutate-graph.sh:
# switch off one rule at a time and require the cmd tests to go red. Restores the file on exit.
set -u
cd "$(dirname "$0")/.." || exit 2
f=cmd/tgreach/markdown.go
cp $f /tmp/gs-markdown.go.bak
trap 'cp /tmp/gs-markdown.go.bak '$f EXIT
fail=0
go test -timeout 120s ./cmd/tgreach >/dev/null 2>&1 || { echo "BASELINE RED: fix the tests before running controls"; exit 2; }
mut() { # name anchor replacement
  cp /tmp/gs-markdown.go.bak $f
  python3 -W ignore::SyntaxWarning -c "p='$f';s=open(p).read();assert s.count('''$2''')==1,'anchor';open(p,'w').write(s.replace('''$2''','''$3''',1))" || { echo "ANCHOR MISSING: $1"; fail=1; return; }
  if go test -timeout 60s ./cmd/tgreach >/dev/null 2>&1; then echo "STILL GREEN: $1"; fail=1; else echo "red: $1"; fi
}
mut "marker first"                 '	w.line(commentMarker)' '	_ = commentMarker'
mut "unreadable warning"           '	if n := len(c.Unreadable); n > 0 {' '	if n := len(c.Unreadable); n < 0 {'
mut "nothing downstream needs readable" '&& len(c.Unreadable) == 0 {' '{'
# shellcheck disable=SC2016  # the anchor is Go source with a raw string, not shell
mut "pipe escaped in cells"        'strings.ReplaceAll(oneLine(s), "|", `\|`)' 'oneLine(s)'
mut "list stops at the budget"     '		if len(s)+1 > w.left-reserve {' '		if false {'
mut "backtick in a code span"      '	if strings.Contains(s, "`") {' '	if false {'
mut "units sorted"                 '		w.list(sorted(c.Affected),' '		w.list(c.Affected,'
mut "no change is not nothing downstream" '	if len(c.Changed)+len(c.Removed) == 0 {' '	if false {'
mut "exit: kept or unreadable is unsure"  '	case len(c.Kept)+len(c.Unreadable) > 0:' '	case false:'
mut "exit: downstream"                    '	case len(c.Affected) > 0:
		return exitDownstream' '	case false:
		return exitDownstream'
mut "dependency-graph comparison"         '		if n := len(c.Dependents); n > 0 {' '		if n := len(c.Dependents); n < 0 {'
mut "left-out excludes kept units"        '			for _, k := range c.Kept {
				in[k.Unit] = true' '			for _, k := range c.Kept {
				_ = k'
exit $fail
