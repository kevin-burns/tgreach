#!/bin/sh
# Negative controls for internal/fsread (see mutate-graph.sh): the reader that keeps hostile
# configuration (a FIFO, /dev/zero, a huge file) from blocking or exhausting memory. Switch off
# one rule at a time and require the fsread or hclread tests to go red. Restores the file on exit.
set -u
cd "$(dirname "$0")/.." || exit 2
f=internal/fsread/fsread.go
cp $f /tmp/gs-fsread.go.bak
trap 'cp /tmp/gs-fsread.go.bak '$f EXIT
fail=0
pkgs="./internal/fsread ./internal/hclread"
# shellcheck disable=SC2086
go test -timeout 120s $pkgs >/dev/null 2>&1 || { echo "BASELINE RED: fix the tests before running controls"; exit 2; }
mut() { # name anchor replacement
  cp /tmp/gs-fsread.go.bak $f
  python3 -W ignore::SyntaxWarning -c "p='$f';s=open(p).read();assert s.count('''$2''')==1,'anchor';open(p,'w').write(s.replace('''$2''','''$3''',1))" || { echo "ANCHOR MISSING: $1"; fail=1; return; }
  # shellcheck disable=SC2086
  if go test -timeout 60s $pkgs >/dev/null 2>&1; then echo "STILL GREEN: $1"; fail=1; else echo "red: $1"; fi
}
mut "regular files only"      '	if !fi.Mode().IsRegular() {' '	if false {'
# The size cap is checked twice: from stat (early) and while reading (a file that grows after
# the stat, which no test can stage reliably). Either catches an oversized file alone, so one
# control switches off both.
cp /tmp/gs-fsread.go.bak $f
python3 -c "p='$f';s=open(p).read();a='	if fi.Size() > max {';b='	if int64(len(b)) > max {';assert s.count(a)==1 and s.count(b)==1,'anchor';open(p,'w').write(s.replace(a,'	if false {').replace(b,'	if false {'))" || { echo "ANCHOR MISSING: size cap"; fail=1; }
# shellcheck disable=SC2086
if go test -timeout 60s $pkgs >/dev/null 2>&1; then echo "STILL GREEN: size cap (both checks)"; fail=1; else echo "red: size cap (both checks)"; fi
exit $fail
