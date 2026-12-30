# `tgreach graph --json`: the graph as JSON

`tgreach graph` writes the dependency graph tgreach builds, so another tool can draw or query
it without parsing HCL. tgreach provides the facts and the consumer decides how to show them.
The document holds nothing specific to a cloud: no icons, no service names, no provider
assumptions beyond the resource type as written.

```
tgreach graph --live live --json > graph.json
tgreach graph --live live --json --units-only > units.json
tgreach graph --root terraform --json > graph.json
tgreach graph --live live --json --source-map github.com/acme/modules=../modules
```

`--json` is required (it is the only format). `--live`, `--root` and `--source-map` mean what
they mean for the other commands. `--units-only` leaves out the node level (see
[Level](#level)). `--since` and `--until` are refused: the export describes one tree, not a
change.

## Contract

- `schema_version` is `1`. Fields may be **added** without changing it. Removing or renaming a
  field, or changing what a field or value means, increments it. A consumer should ignore
  fields it does not know and refuse a `schema_version` it does not know.
- **Deterministic.** Every list is sorted, so the same tree gives byte-identical output.
- **Paths are relative to the tree** given with `--live` or `--root`, with `/` separators. A
  module beside the tree is written `../modules/vpc`. The output does not depend on where the
  repository is checked out. Inside free text (`error`, `why`) only paths under the tree are
  made relative.
- Lists are `[]` when empty, never `null`. An optional string field is absent when it has no
  value.
- **Advisory**, like every tgreach output: references carried by values (lookups by name or
  tag, SSM, constructed ARNs), external code (`run_cmd`, hooks, provisioners) and drift are not
  modelled. The `advisory` field says so in every document.

Not in the document: content hashes (tgreach uses them for `blast --since` and may change what
they cover in any release), and the `TERRAGRUNT WOULD REJECT` lint from `stats`.

## Top level

```json
{
  "schema_version": 1,
  "tgreach_version": "dev",
  "input": "live",
  "level": "node",
  "units": [],
  "unit_dependencies": [],
  "nodes": [],
  "edges": [],
  "widenings": [],
  "unresolved": [],
  "unreadable_units": [],
  "not_read": [],
  "advisory": "advisory: value-coupled references, external code and drift are not modelled"
}
```

| Field | Meaning |
|---|---|
| `input` | `live` (a Terragrunt tree) or `root` (one Terraform/OpenTofu root module, read as the unit `root`) |
| `level` | `node`, or `unit` with `--units-only` |

### Level

With `--units-only`, `level` is `unit` and the keys `nodes`, `edges` and `unresolved` are
**absent**, not empty. An absent key means "not exported". An empty list means "there are
none".

## Units

```json
{ "name": "network", "readable": true, "source": "../../modules/vpc", "source_dir": "../modules/vpc" }
```

| Field | Meaning |
|---|---|
| `name` | the unit's directory relative to the tree; the prefix of every node `id` in it |
| `readable` | `false` when its configuration could not be read (see `unreadable_units`) |
| `source` | `terraform.source` as Terragrunt evaluates it. Absent when the unit sets none (its own directory is the module). A source that evaluates to an absolute path (`get_repo_root()`) is made relative to the tree, keeping any `//subdir` |
| `source_dir` | the module directory read. Absent when the source did not resolve, for example a remote source with no `--source-map` |
| `source_note` | what tgreach did not check when it resolved the source, for example `version 0.5.0 not checked: read from the --source-map directory as it is`. Absent when nothing |

A unit with a remote `source` that did not resolve is unreadable, but its `source` string is
still exported. A consumer can identify a registry or AVM module from it even though its
resources are not visible. A registry source (`tfr://`) resolves without `--source-map` when
Terragrunt has downloaded it (see the README); `source_dir` is then inside the unit's
`.terragrunt-cache`.

## Unit dependencies

```json
{ "dependent": "app", "dependency": "network", "ordering_only": false }
```

One entry per pair, from `dependency` blocks (including those in files read with
`read_terragrunt_config`) and `dependencies { paths }`. A dependency on a stack directory is
listed once per unit in the stack. `ordering_only` is `true` when the declaration carries no
data: `dependencies { paths }`, `skip_outputs = true`, a label declared twice (the shadowed
unit), and every dependency of an unreadable unit. Draw it as order, not data flow.

`ordering_only: false` says a dependency is declared for data. It does not say that data
arrives: the node edges with reason `unit_input` show which outputs reach which variables.

## Nodes

A node is one block of configuration.

```json
{
  "id": "network:module.subnet.aws_subnet.this",
  "unit": "network",
  "module": "module.subnet",
  "ref": "aws_subnet.this",
  "kind": "resource",
  "layer": "terraform",
  "pos": "../modules/subnet/main.tf:4",
  "type": "aws_subnet",
  "provider_prefix": "aws"
}
```

| Field | Meaning |
|---|---|
| `id` | `unit:ref`, or `unit:module.ref` inside a module; the same spelling `blast --seed` takes |
| `unit` | the unit; for `layer: stack`, the stack file's directory (not a unit) |
| `module` | `""` for the root module, `module.a.module.b` for nested calls; `terragrunt` or `stack` for the layers below |
| `ref` | the block's address inside its module: `aws_vpc.main`, `data.aws_ami.base`, `var.x`, `local.y`, `output.z`, `module.subnet`, `provider.aws`, `provider.aws.east` |
| `kind` | `resource`, `data`, `variable`, `local`, `output`, `module`, `provider`, or `placeholder` |
| `layer` | `terraform`; `terragrunt` for a unit's Terragrunt configuration, for example `dependency.x`, `local.x`, `values.x`, `terraform.source`, `other-channels`; `stack` for a stack file's `local.x` and `values.x`. Treat the refs of these two layers as names, not a closed list |
| `pos` | `file:line` of the block. For `other-channels`, the unit directory alone. Absent for placeholders of unreadable units |

### Resources and data sources

| Field | Meaning |
|---|---|
| `type` | the resource type as written: `azurerm_virtual_network`, `aws_vpc`, `google_compute_network`. No `data.` prefix |
| `provider_prefix` | the type up to its first `_`. This is the provider Terraform infers when the block sets no `provider` argument. It is not checked against `required_providers`, so a `provider = google-beta` override does not show here. The `provider` edge, when there is one, names the configuration actually used |

### Module calls

| Field | Meaning |
|---|---|
| `source` | the `source` argument as written: `../modules/vpc`, `Azure/avm-res-network-virtualnetwork/azurerm`, `git::https://...`. Absent when it is not a literal string |
| `source_dir` | the directory read for it: a local path, or where `terraform init` installed it (`.terraform/modules/modules.json`). Absent when none was found. The call is then one opaque node and a widening says why |

When `source_dir` is absent, nothing inside the module is in the graph: there are no nodes
with that `module` prefix.

### Placeholders

| `placeholder` | Stands for |
|---|---|
| `unreadable_unit` | a unit whose configuration could not be read (`ref` is `unit.unreadable`). Downstream units that read its outputs depend on this node |
| `unread_config` | files in a module that tgreach does not parse (`.tf.json`, `.tofu`) |

A placeholder is never a resource. Draw it as unknown.

## Edges

```json
{ "dependency": "iam:output.instance_profile", "dependent": "app:var.instance_profile", "reasons": ["unit_input"] }
```

An edge says that `dependent` depends on `dependency`: a change to the dependency can reach
the dependent. Both ends are node `id`s. `reasons` lists every reason recorded for the pair,
sorted:

| Reason | The dependent... |
|---|---|
| `reference` | refers to the dependency in an expression |
| `depends_on` | lists it in `depends_on` |
| `replace_triggered_by` | lists it in `lifecycle.replace_triggered_by` |
| `provider` | uses this provider configuration |
| `module_input` | is a child module variable set from the caller's expression |
| `module_output` | reads a child module's output |
| `unit_input` | is a unit variable set from a dependency's output (Terragrunt `inputs`, stack values). The same variable also depends on the `terragrunt` node `dependency.x`, which stands for the block: a `config_path` edit reaches what it feeds |
| `widened` | is reached only through a widening (below), not through a reference |

An edge whose only reason is `widened` is an over-approximation that keeps the blast sound. It
is not a data flow: draw it as uncertain, or leave it out.

## Honesty fields

These say where the graph is incomplete or deliberately coarse. A consumer should show them as
uncertain, never as fact.

### `widenings`

```json
{ "at": "root:module.remote", "why": "module source not on disk: terraform-aws-modules/vpc/aws; treated as one opaque node", "reaches_nodes": 0 }
```

A place where tgreach gave up precision. `at` is a node `id` and `reaches_nodes` counts the
nodes it was widened into. Some widenings are structural and appear for every unit:
`terraform.source` (a module revision bump may change anything in the unit) and
`other-channels` (values that reach the run outside `inputs`). These describe how coarse a
blast is. They do not cast doubt on the nodes and edges themselves. The ones that mark missing
information are the opaque module calls, `for_each`/`count`/`depends_on` on module calls, and
unread files.

### `unresolved` (node level only)

```json
{ "node": "live/env/app:aws_thing.from_file", "references": ["live/env/app:aws_vpc.this"] }
```

References that matched no node, by the node that makes them. An entry
`(dependent missing) <- X` means a value from `X` was passed to a variable the module does not
declare. Terraform ignores it, so it reaches nothing.

### `unreadable_units`

```json
{ "unit": "live/remote-near", "error": "remote source \"git::https://example.com/acme/mods.git//x?ref=v1\": map \"example.com/acme/mods\" to a local clone with --source-map", "dependencies_known": true }
```

`dependencies_known` is `true` when the unit's `dependency` blocks were still read, so its
`unit_dependencies` are listed (all `ordering_only`). When `false`, what it depends on is
unknown.

### `not_read`

Parts of readable units that became one opaque node: local module sources that do not exist,
and files in a syntax tgreach does not parse. Each entry is `unit: what`.
