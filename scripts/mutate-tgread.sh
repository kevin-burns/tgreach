#!/bin/sh
# Negative controls for internal/tgread (see mutate-hclread.sh): switch off one edge class at a
# time and require the tests to go red. Restores the files on exit.
set -u
cd "$(dirname "$0")/../internal/tgread" || exit 2
for f in tgread.go stack.go eval.go lint.go registry.go; do cp $f /tmp/gs-$f.bak; done
trap 'for f in tgread.go stack.go eval.go lint.go registry.go; do cp /tmp/gs-$f.bak $f; done' EXIT
fail=0
# A control is only meaningful against a green baseline: every mutant of a red suite is "red".
go test -timeout 120s . >/dev/null 2>&1 || { echo "BASELINE RED: fix the tests before running controls"; exit 2; }
mut() { # file name anchor replacement
  for f in tgread.go stack.go eval.go lint.go registry.go; do cp /tmp/gs-$f.bak $f; done
  python3 -c "p='$1';s=open(p).read();assert s.count('''$3''')==1,'anchor';open(p,'w').write(s.replace('''$3''','''$4''',1))" || { echo "ANCHOR MISSING: $2"; fail=1; return; }
  if go test -timeout 60s . >/dev/null 2>&1; then echo "STILL GREEN: $2"; fail=1; else echo "red: $2"; fi
}
mut tgread.go "dependency outputs"   'return []graph.ID{{Unit: dep, Ref: "output." + rest[1]}}' 'return nil'
mut tgread.go "terragrunt locals"    'froms = []graph.ID{tgLocal(w.u, parts[1])}' '_ = 0'
mut tgread.go "values"               'froms = []graph.ID{id}' '_ = id'
mut stack.go  "stack locals/values"  'g.AddEdge(from, tg, graph.UnitInput)' '_ = from'
mut stack.go  "nested stack values"  'stackRefsInto(g, from, expr, []graph.ID{stackNode(s, "values", k)})' '_ = expr'
mut stack.go  "autoinclude"          'pre = append(pre, nb.Body)' '_ = nb'
mut tgread.go "unit.X.path"          'f.deps[b.Labels[0]] = siblings[p]' '_ = p'
mut tgread.go "source map"           'return moduleSource{dir: filepath.Join(local, sub)}, nil' 'return moduleSource{dir: local}, nil'
mut eval.go   "find_in_parent_folders" 'return cty.StringVal(filepath.Join(d, name)), nil' 'return cty.StringVal(d), nil'
mut eval.go   "dirname"              'return filepath.Dir(a[0].AsString()), nil' 'return a[0].AsString(), nil'
mut eval.go   "get_terragrunt_dir"   'return s.tgDir, nil' 'return s.fileDir, nil'
mut eval.go   "file locals"          'known[k] = v' 'progress = true; _ = v'
mut tgread.go "include.NAME.dependency" 'dep, ok := f.deps[rest[1]]' 'dep, ok := "", false'
mut tgread.go "include.NAME.inputs"  'w.refsInto(item.ValueExpr, f.deps, targets, depth+1)' '_ = item'
mut tgread.go "read_terragrunt_config deps" 'u.reads[k] = rf' '_ = rf'
mut tgread.go "unreadable reaches dependents" 'return []graph.ID{{Unit: dep, Ref: Unreadable}}' 'return nil'
mut tgread.go "failure isolation"    'failed = append(failed, f)
				return nil' 'return err'
mut tgread.go "generate contents"    'u.extra = append(u.extra, hclread.Extra{Name: name, Src: []byte(contents)})' '_ = contents'
mut tgread.go "generate unevaluable fails" 'return fmt.Errorf("generate %v: contents: %w", b.Labels, err)' 'continue'
mut eval.go   "file()"               'b, err := fsread.Read(s.fs.real(found[0]), fsread.MaxConfig)' 'b, err := []byte(nil), error(nil)'
mut tgread.go "generate unknowns wired" 'w.refsInto(gen.expr, u.deps, targets, 0)' '_ = targets'
mut eval.go   "placeholder structure guard" 'unsafe = fmt.Errorf("%s:%d: unknown %s decides the structure"' '_ = fmt.Errorf("%s:%d: unknown %s decides the structure"'
mut tgread.go "values.* widening"    'froms = []graph.ID{all} // values was not an object literal' '_ = all'
mut tgread.go "stack unit dedupe"    'if u.stack != nil || !fromStack[u.name] {' 'if true {'
mut stack.go  "generated-dir overlay" 'opts.fs = opts.fs.with(genDir, srcDir)' '_ = srcDir'
mut tgread.go "dependency enabled=false" 'v.Type() == cty.Bool && v.False() {' 'false {'
mut eval.go   "unknown not absent"   'known[k] = cty.DynamicVal' '_ = k'
mut stack.go  "values in unit scope" 'uopts.values = sc.evalValues(vals)' '_ = uopts'
mut eval.go   "real try()"           '"try":        tryfunc.TryFunc,' '"try": stdlib.CoalesceFunc,'
mut tgread.go "include locals in scope" 'f.scope.include = iv' '_ = iv'
mut stack.go  "unit.X.path variable"   'scope.paths["unit"] = cty.ObjectVal(unitPaths)' '_ = unitPaths'
mut stack.go  "autoinclude in stack scope" 'uopts.preScope, uopts.preStack = &stackScope, s' '_ = stackScope'
mut tgread.go "autoinclude locals are stack locals" 'froms = []graph.ID{stackNode(w.stackLocal, "local", parts[1])}' 'froms = nil'
mut tgread.go "all input definitions wired" 'w.refsInto(item.ValueExpr, u.deps, []graph.ID{{Unit: u.name, Ref: "var." + key}}, 0)' 'if f != u.files[0] && f.stack == nil { continue }; w.refsInto(item.ValueExpr, u.deps, []graph.ID{{Unit: u.name, Ref: "var." + key}}, 0)'
mut tgread.go "dependency on a stack dir" 'return w.stackOutputs(s, rest)' 'return nil'
mut tgread.go "generated nested stack dedupe" 'if len(r.stacks) > 0 && nested[r.stacks[0].name] {' 'if false {'
mut tgread.go "failure dedupe"       'if f.fromStack || !fromStack[f.Unit] {' 'if true {'
mut eval.go   "get_parent_terragrunt_dir label" 'd, ok := s.includeDirs[args[0].AsString()]' 'd, ok := s.unitDir, true'
mut tgread.go "input text in var hash" 'n.Hash = combine(append([]string{n.Hash}, extra...))' '_ = extra'
mut tgread.go "dependency node edges" 'froms = append(froms, id)' '_ = id'
mut tgread.go "source node always"   'if u.sourceAt != nil {' 'if u.sourceExpr != nil {'
mut tgread.go "other channels widened" 'g.Widen(other, w.allVars(),' 'g.Widen(other, nil,'
mut tgread.go "other channels hashed" 'otherHashes = append(otherHashes, srcs.withReads(srcs.hash(e.Range()), f.scope, e))' '_ = e'
mut tgread.go "floor: dependencies paths"  'u.orderOnly = append(u.orderOnly, filepath.ToSlash(rel))' '_ = rel'
mut tgread.go "floor: skip_outputs"        'u.skipOut[b.Labels[0]] = true' '_ = b'
mut tgread.go "floor: unreadable marked"   'g.MarkUnitUnreadable(f.Unit, f.salvaged != nil)' '_ = f'
mut tgread.go "deterministic other-channel hash" 'sort.Strings(otherHashes) // expressions come from maps: order must not matter' '// unsorted'
# "read file content in hash" moved to mutate-filereads.sh ("tg: locals read files"): the
# one-level read_terragrunt_config special case was replaced by withReads (2026-12-02).
mut tgread.go "salvage: deps-known only when salvaged" 'g.MarkUnitUnreadable(f.Unit, f.salvaged != nil)' 'g.MarkUnitUnreadable(f.Unit, true)'
mut tgread.go "salvage: lenient re-read"  'f.salvaged, _ = readUnit(live, dir, dir, nil, nil, lenient)' '_ = lenient'
mut tgread.go "salvage: lenient source"   'u.source, u.sourceOnly, u.sourceNote = ms.dir, ms.only, ms.note // "" on error: no module dir
			if err != nil {
				if opts.lenient {' 'u.source, u.sourceOnly, u.sourceNote = ms.dir, ms.only, ms.note // "" on error: no module dir
			if err != nil {
				if false {'
mut tgread.go "salvage: deps recorded"    'addUnitDeps(g, f.salvaged, byName, func(string) bool { return true }, true)' '_ = byName'
mut tgread.go "salvage: module failure"   'Err: fmt.Errorf("module %s: %w", u.source, err), salvaged: u})' 'Err: fmt.Errorf("module %s: %w", u.source, err)})'
mut tgread.go "reads deps are data"       'return u.skipOut[depBase(label)] }, false)' 'return u.skipOut[depBase(label)] }, true)'
mut stack.go  "stack enabled = false drops" '			if v.False() {
				continue' '			if false {
				continue'
mut stack.go  "stack enabled unknown reported" 'Err: fmt.Errorf("%s %q: enabled is not a static boolean", b.Type, c.label), fromStack: true})
				continue' 'Err: nil})
				failed = failed[:len(failed)-1]
				continue'
mut stack.go  "stack include adds blocks" '			out = append(out, ib)' '			_ = ib'
mut tgread.go "terraform.source from the generated dir" 'resolveSource(u.dir, src, opts, f.scope.fs)' 'resolveSource(tmpl, src, opts, f.scope.fs)'
mut stack.go  "stack source from the generated dir" 'ms, err := resolveSource(genDir, src, opts, opts.fs)' 'ms, err := resolveSource(srcDir, src, opts, opts.fs)'
mut stack.go  "unit/stack expansion instances" 'insts, expanded = is, true' 'insts, expanded = is[:0], true'
mut stack.go  "expansion: per-instance enabled" '		sc.iter = c.vars
		if a, ok' '		if a, ok'
mut stack.go  "expansion: duplicate path" 'if other, dup := genBy[c.gd]; dup {' 'if other, dup := genBy[c.gd]; false && dup {'
mut stack.go  "expansion: unit.x[k].path" 'instPaths[b.Type][b.Labels[0]][in.key] = obj' '_ = obj'
mut tgread.go "expansion: stack outputs instance" 'if u, ok := s.units[one]; ok {' 'if u, ok := s.units[one]; false && ok {'
mut tgread.go "dependency expansion instances" 'f.deps[label+"["+in.key+"]"] = filepath.ToSlash(rel)' '_ = rel'
mut tgread.go "expanded dependency instance key" 'froms = w.depOutputs(d, parts[3:]) // dependency.x["k"]...: that instance' 'froms = nil; _ = d'
mut stack.go  "stack autoinclude adds blocks" '				blocks = append(blocks, ab)' '				_ = ab'
mut stack.go  "stack autoinclude replaces same name" 'b.Labels[0] == ab.Labels[0] {' 'false {'
mut stack.go  "stack autoinclude resolves in declaring stack" '			return add.scope' '			return scope'
mut tgread.go "added unit values from declaring stack" '		if u.valuesFrom != nil {' '		if false {'
mut stack.go  "added stack values from declaring stack" '	if s.valuesFrom != nil {' '	if false {'
mut stack.go  "stack autoinclude rejects dependency" 'return fail(fmt.Errorf("stack %q: autoinclude may hold only unit and stack blocks, not %s", c.label, ib.Type))' 'continue'
mut tgread.go "outputs block: mock feeds the output" '					if out := (graph.ID{Unit: u.name, Ref: "output." + b.Labels[0]}); g.Has(out) {' '					if out := (graph.ID{Unit: u.name, Ref: "output." + b.Labels[0]}); false {'
mut tgread.go "outputs block: mock_strategy feeds mocks" '					g.AddEdge(id, m, graph.UnitInput)' '					_ = m'
mut tgread.go "outputs block: locals in mocks" '					for _, a := range b.Body.Attributes {
						w.refsInto(a.Expr, u.deps, []graph.ID{id}, 0)
					}
					if out' '					if out'
mut tgread.go "outputs block not an other channel" '"dependency", "dependencies", "outputs":' '"dependency", "dependencies":'
mut eval.go   "generate: get_env placeholder" '			external[c.Name] = true' '			_ = c'
mut eval.go   "generate: get_env deciding structure refused" '				if c, ok := m.(*hclsyntax.FunctionCallExpr); ok && external[c.Name] && unsafe == nil {' '				if c, ok := m.(*hclsyntax.FunctionCallExpr); ok && false && unsafe == nil {'
mut eval.go   "path_relative_to_include" '				return relPath(inc, s.unitDir)' '				return relPath(s.unitDir, inc)'
mut eval.go   "path_relative_from_include" '				return relPath(s.unitDir, inc)' '				return relPath(inc, s.unitDir)'
mut eval.go   "include fn: included file dir" '					return cty.StringVal(f(s.fileDir)), nil' '					return cty.StringVal(f(s.unitDir)), nil'
mut eval.go   "include fn: by label" '					return cty.StringVal(f(d)), nil
				}
				switch' '					return cty.StringVal(f(s.unitDir)), nil
				}
				switch'
mut eval.go   "include fn: the only include" '						return cty.StringVal(f(d)), nil
					}
				}' '						return cty.StringVal(f(s.unitDir)), nil
					}
				}'
mut tgread.go "duplicate dependency label: shadowed kept" '				u.orderOnly = append(u.orderOnly, shadowed)' '				_ = shadowed'
mut lint.go   "lint: locals roots" '						if root := t.RootName(); !localRoots[root] {' '						if root := t.RootName(); false && !localRoots[root] {'
mut lint.go   "lint: second locals block" 'if locals++; locals == 2 {' 'if locals++; locals == 0 {'
mut lint.go   "lint: generate if_exists" '				if _, ok := b.Body.Attributes["if_exists"]; !ok {' '				if _, ok := b.Body.Attributes["if_exists"]; ok {'
mut lint.go   "lint: values outside a stack" 'case parts[0] == "values" && f.scope.values == cty.NilVal:' 'case parts[0] == "values" && false:'
mut lint.go   "lint: values allowed in a stack unit" 'case parts[0] == "values" && f.scope.values == cty.NilVal:' 'case parts[0] == "values":'
mut lint.go   "lint: include dependency" 'case parts[0] == "include" && len(parts) >= 3 && parts[2] == "dependency":' 'case false:'
mut lint.go   "lint: get_env unset" '					if _, set := os.LookupEnv(v.AsString()); !set {' '					if _, set := os.LookupEnv(v.AsString()); set {'
mut lint.go   "lint: file warnings collected" '		ws = append(ws, f.warnings...)' '		_ = f.warnings'
mut lint.go   "lint: read file warnings collected" '		ws = append(ws, rf.warnings...)' '		_ = rf'
mut tgread.go "lint: missing dependency directory" '	if siblings == nil && !f.scope.fs.exists(cp) {' '	if false {'
mut tgread.go "lint: warnings reach the result" '		res.Warnings = append(res.Warnings, lintUnit(live, u)...)' '		_ = u'
mut tgread.go "lint: stack sibling paths not checked" '	if siblings == nil && !f.scope.fs.exists(cp) {' '	if !f.scope.fs.exists(cp) {'
mut tgread.go "source map: user@ stripped" '	if i := strings.LastIndex(host, "@"); i >= 0 { // user@ (git@github.com)' '	if i := strings.LastIndex(host, "@"); false && i >= 0 {'
mut tgread.go "source map: scp-like host:path" '		r = host + "/" + r[len(host)+1:]' '		_ = 0'
mut tgread.go "source map: GitHub case folded" '		r = strings.ToLower(r)' '		_ = 0'
mut tgread.go   "registry: only tracked files"   '		reads.Only = u.sourceOnly' '		reads.Only = nil'
mut registry.go "registry: download is this module" '|| !a.isRepo(got.Remote) ' ''
mut registry.go "registry: download at the version" ' || !hasVersion(got.Tags, a.version)' ''
mut registry.go "registry: public hosts share a key" 'if a.host != "" && !publicRegistries[a.host] {' 'if a.host != "" {'
mut registry.go "registry: two commits refused" 'if match != "" && got.Commit != co.Commit {' 'if false {'
exit $fail
