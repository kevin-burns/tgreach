#!/bin/sh
# Negative controls for the soundness floor in internal/graph (see mutate-tgread.sh): switch off
# one rule at a time and require the graph or tgread tests to go red. Restores the file on exit.
set -u
cd "$(dirname "$0")/.." || exit 2
f=internal/graph/preview.go
cp $f /tmp/gs-preview.go.bak
trap 'cp /tmp/gs-preview.go.bak '$f EXIT
fail=0
go test -timeout 120s ./internal/graph ./internal/tgread >/dev/null 2>&1 || { echo "BASELINE RED: fix the tests before running controls"; exit 2; }
mut() { # name anchor replacement
  cp /tmp/gs-preview.go.bak $f
  python3 -c "p='$f';s=open(p).read();assert s.count('''$2''')==1,'anchor';open(p,'w').write(s.replace('''$2''','''$3''',1))" || { echo "ANCHOR MISSING: $1"; fail=1; return; }
  if go test -timeout 60s ./internal/graph ./internal/tgread >/dev/null 2>&1; then echo "STILL GREEN: $1"; fail=1; else echo "red: $1"; fi
}
mut "floor: unreadable, deps unknown" 'sel.Kept[u] = "unreadable: its dependencies are unknown"' '_ = u'
mut "floor: unreadable downstream"    'case g.unreadable[d] && (selected[on] || sel.Kept[on] != ""):' 'case false:'
mut "floor: dependents of kept"       'case sel.Kept[on] != "":' 'case false:'
mut "floor: ordering-only"            'case selected[on] && g.unitDeps[d][on]:' 'case false:'
mut "floor: data dependency, no edge" 'case selected[on] && !crosses[[2]string{on, d}]:' 'case false:'
mut "floor: reasons in sorted order"    '	sort.Strings(ons)' '	_ = ons'
mut "dependents: transitive"       '				queue = append(queue, d)' '				_ = d'
mut "dependents: given units left out" '		if !given[d] {' '		if true {'
exit $fail
