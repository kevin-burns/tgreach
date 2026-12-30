# tgreach

![tgreach: what a Terragrunt change actually reaches, and which units it can prove are unaffected](docs/img/social-preview.png)

tgreach reads a Terragrunt live tree. Before you apply a change, it answers one question:
**which other units does this change actually affect, and which can you skip?**

Terragrunt already knows which units depend on which. When you change one unit,
`terragrunt find --filter '...network/vpc'` selects every unit that depends on it, however the
dependency is used. tgreach goes one level further. It reads the HCL of every unit and
module, and follows each dependency output to the inputs and resources that use it. Then it
combines that graph with the changed unit's plan. A dependent that only reads outputs the plan does not change
does not need to be planned.

The graph itself can be exported as JSON with `tgreach graph --json`, for tools that draw it
or query it ([schema](docs/graph-json.md)).

Status: **v0.2.0.** The commands below work and are tested against
Terraform's and Terragrunt's own output (see [Evidence](#evidence)). What is not known yet is how
it does on your estate. That is what this release is for: [tell us](#feedback).

Why it exists: [docs/WHY.md](docs/WHY.md).

## Example

A tag edit on a VPC that ten units depend on (from the test estate: 17 Terragrunt units on real
AWS, one resource each):

```
$ tgreach affected --live live --unit network/vpc --plan vpc.plan.json
network/vpc: outputs changing:
downstream units that consume them (0):
```

Terragrunt's own selection for the same change is the VPC plus all ten dependents. The tag
changes no output of the VPC unit, so none of the ten can see the change.

Renaming an SQS queue, which replaces it:

```
$ tgreach affected --live live --unit data/queue --plan queue.plan.json
data/queue: outputs changing: arn, url
downstream units that consume them (2): data/subscription, iam/policy
also plan, cannot be ruled out (1):
  data/queue-lookup: ordering-only dependency on data/queue (no data edge to reason with)
```

`data/queue-lookup` finds the queue by name through a data source and declares the order with
`dependencies { paths }`. No output links the two, so tgreach cannot prove it is safe and
keeps it. On real AWS, that unit's plan failed after the rename: it was still looking up the old
name. This is the rule throughout: **a unit is dropped only when tgreach can show why.**

## Install

With Homebrew (macOS and Linux):

```
brew install kevin-burns/tap/tgreach
```

Or download a binary for Linux, macOS or Windows from the
[releases page](https://github.com/kevin-burns/tgreach/releases), or install with Go
(go.mod pins 1.27.5):

```
go install github.com/kevin-burns/tgreach/cmd/tgreach@latest
tgreach version
```

The release binaries are not signed. On macOS, a binary downloaded with a browser is
quarantined. Remove the quarantine flag before the first run:
`xattr -d com.apple.quarantine tgreach-darwin-arm64`. Check a download against `SHA256SUMS`
on the release page.

`affected` needs a plan from Terraform or OpenTofu. `--filters` output is for Terragrunt 1.x
`run --all --filters-file`. Tested with Terraform 1.15.8 and Terragrunt 1.2.3.

## Use

### Before applying a change: `affected`

Plan the unit you changed, export the plan as JSON, and ask which dependents it reaches:

```
cd live/data/queue
terragrunt plan -out=tfplan.bin
terragrunt show -json tfplan.bin > /tmp/queue.plan.json
cd ../..
tgreach affected --live . --unit data/queue --plan /tmp/queue.plan.json
```

The plan's `output_changes` say which outputs will change. tgreach lists:

- **consume them**: units whose resources read a changed output.
- **also plan, cannot be ruled out**: units kept by the soundness floor, each with its reason
  (see below).

Add `--json` for machine-readable output, or `--filters` for a Terragrunt filters file:

```
tgreach affected --live . --unit data/queue --plan /tmp/queue.plan.json --filters > f.txt
terragrunt run --all --filters-file f.txt -- apply
```

The file lists the changed unit, then the affected units, then the kept ones with their reason
as a comment. Terragrunt orders the run by its own dependency graph. The changed unit is always
listed, so the file is never empty.

### From a git diff, without a plan: `blast`

```
tgreach blast --live . --since main            # working tree against main
tgreach blast --live . --since A --until B     # two revisions
tgreach blast --live . --since main --filters  # filters file, e.g. for a CI check
```

`blast` needs no cloud access. It compares the configuration at two revisions and seeds the
blocks whose content changed. It ignores comments and formatting.
It compares the code, not the values the code evaluates to. So a refactor that keeps every
value the same can still list units. Example: a literal moved into a local. `affected --plan`
reads the real plan and does not list them.

A block's content includes the files it reads. An edit to only one of these files seeds the
block that reads it:

- a `policy.json` read with `file()`, or a template
- a YAML file that a Terragrunt local decodes
- a file several `read_terragrunt_config` calls deep

tgreach works out each path from `path.module` and the module's locals. In a child module,
it also uses the arguments of the module call, or the variable's default. A conditional
(`var.env == "prod" ? "a.json" : "b.json"`) reads both files. Some paths are only partly known:

- Known up to a directory (`"${path.module}/policies/${var.name}.json"`): any file under that
  directory counts.
- Not known at all: any file in the live tree that is not configuration counts. Examples are
  a root module variable (tfvars or `TF_VAR_` may set it) and a module output.

Such a block is seeded more often than needed, but never missed.

Files a provider reads by itself count in the same way, for a fixed list of attributes:

- `archive_file` `source_dir` and `source_file`
- a `local_file` data source's `filename`
- a Lambda function or layer `filename`
- an S3, GCS or Azure blob object `source`
- a `helm_release` `chart` that is not from a repository

An edit to Lambda code alone seeds the `archive_file` that zips it. A file that a resource
writes (`archive_file` `output_path`) does not count where it is read. The resource that writes
it carries the change.

From the seeds, `blast` follows references to every resource the change can reach, in any unit.
It has no plan, so it assumes that every output of a changed resource may change. For that
reason it selects more than `affected` does. It applies the same soundness floor. With no
configuration change, `--filters` writes nothing and exits 3.

### In a pull request: `--markdown`

`affected` and `blast` take `--markdown` and print a PR comment instead of text: the units
downstream, the units that cannot be ruled out with their reason in a table, and the outputs or
units that changed. Units that could not be read come first, as a warning, because they make
the result incomplete. Resources and widened values are folded away. With nothing downstream
and nothing unreadable, the comment says so in one line. A long result is cut to fit GitHub's
comment limit, and the comment says how many lines it left out.

Under the count, the comment compares the result with the dependency graph: "Of the 7 units
that depend on the change, tgreach leaves out 4 (...)". A run by the dependency graph alone
would also plan those units. This is the gap between "I changed one thing" and a `run --all`
that plans everything downstream.

With `--exit-code`, a job can branch on the result without reading it:

- 0: nothing downstream
- 4: units downstream
- 5: some units cannot be ruled out or read

The comment starts with `<!-- tgreach -->`, so a workflow can update its earlier comment
instead of adding one per push. tgreach only prints. The workflow posts the comment, so the
tool needs no token. A GitHub Actions step, using `blast` (no cloud access needed):

```yaml
permissions:
  pull-requests: write
steps:
  - uses: actions/checkout@v4
    with:
      fetch-depth: 0            # blast --since needs the base revision
  - name: tgreach comment
    env:
      GH_TOKEN: ${{ github.token }}
      PR: ${{ github.event.pull_request.number }}
    run: |
      # the merge-base, not the tip of main: later commits on main are not this PR's
      base=$(git rev-parse --short=8 "$(git merge-base origin/${{ github.base_ref }} HEAD)")
      tgreach blast --live live --since "$base" --markdown > gs.md
      id=$(gh api "repos/$GITHUB_REPOSITORY/issues/$PR/comments" --paginate \
        --jq '.[] | select(.body | startswith("<!-- tgreach -->")) | .id' | head -1)
      if [ -n "$id" ]; then
        gh api -X PATCH "repos/$GITHUB_REPOSITORY/issues/comments/$id" -F body=@gs.md
      else
        gh pr comment "$PR" --body-file gs.md
      fi
```

Where CI already plans the changed unit, `affected --plan plan.json --markdown` gives the
narrower comment. If tgreach itself fails, the step above fails before posting and the
earlier comment stays up, describing an older push.
[examples/github-pr-comment.yml](examples/github-pr-comment.yml) is a complete workflow. It
downloads a release and folds several trees into one comment. It writes any error into the
comment and fails the job afterwards. It ran on a real pull request in the test estate. Example
comments: [docs/pr-comment-examples.md](docs/pr-comment-examples.md).

### Inspect what was read: `stats`

```
tgreach stats --live .
```

Counts units, nodes and edges, and lists every unit or file it could not read, with the error.
Run it once on a new repository: anything listed there is treated conservatively (see below).

It also lists configuration that tgreach can read but Terragrunt rejects, with the file and
line (`TERRAGRUNT WOULD REJECT`):

- a local that reads a dependency
- two `locals` blocks in one file
- `generate` without `if_exists`
- `include.X.dependency`
- `values` outside a stack
- `get_env` with no default, for a variable that is not set where tgreach runs
- a dependency `config_path` that does not exist

Each was checked against Terragrunt 1.2.3. Selection does
not change: Terragrunt cannot run such a unit, so no change reaches infrastructure through it.

Remote module sources (`git::...`) are read from a local clone with
`--source-map github.com/acme/modules=/path/to/clone` (repeatable). Any spelling of the
repository matches (`https://`, `git@github.com:acme/modules.git`, `ssh://`). GitHub names
match in any letter case. Modules installed by
`terraform init` are found through `.terraform/modules/modules.json`.

Registry module sources (`tfr://`) are read from the copy Terragrunt downloaded, so no
`--source-map` is needed after `terragrunt init` (or any run that downloads the source).
`tfr:///` with three slashes is the default registry: the OpenTofu Registry when Terragrunt
runs OpenTofu, the Terraform Registry when it runs Terraform. tgreach looks in the unit's
`.terragrunt-cache` for a git checkout of the module's repository (`terraform-PROVIDER-NAME`
under the namespace) at the tag of the `?version=`, `V` or `vV`. Only the files the repository
tracks are read, not the files Terragrunt adds. The unit stays unreadable, with the reason,
when no copy matches: a source with no `?version=`, a copy at another version, a registry that
serves archives instead of git, or a download directory moved with `TG_DOWNLOAD_DIR`.

`--source-map` also takes a registry module. Both public registries share one key,
`NAMESPACE/NAME/PROVIDER`, in any spelling (`tfr:///Azure/x/azurerm`,
`registry.terraform.io/Azure/x/azurerm`); a private registry keeps its host
(`tf.acme.example/acme/x/aws`). The directory is read as it is, so `stats`, the reports and
`graph --json` (`source_note`) say that the version was not checked. Checked with Terragrunt
1.2.4 and OpenTofu 1.13.14.

### For diagrams and other tools: `graph`

```
tgreach graph --live . --json > graph.json
tgreach graph --live . --json --units-only > units.json
```

Writes the whole graph as JSON: units and their dependencies (ordering-only ones marked), every
block with its kind and position, resource types, module call sources, and the edges between
blocks with the reason for each. What tgreach could not read is in the same document, so a
consumer can show it as unknown. The output is sorted and byte-identical on a re-run. The
schema and its compatibility rules are in [docs/graph-json.md](docs/graph-json.md).

### Terraform without Terragrunt: `--root`

A single Terraform root module works with `blast`, `stats`, `reach` and `graph`. Pass `--root DIR`
instead of `--live`:

```
tgreach blast --root terraform --since main
```

The root is one unit (`root`), so `blast` lists the resources inside it that a change can
reach, through module inputs, outputs, `depends_on` and providers. There is no `affected`
for a single root: its own plan already says what changes. tgreach does not read
`terraform_remote_state`, so it does not link separate Terraform roots to each other.

## Questions

**Does it work on plain Terraform, without Terragrunt?** Partly. `blast`, `stats`, `reach` and
`graph` take a single root module with `--root DIR`. tgreach does not read
`terraform_remote_state`, so it does not link separate roots to each other. `affected` needs
Terragrunt units. See [Terraform without Terragrunt](#terraform-without-terragrunt---root).

**Does it read Terraform state?** No. tgreach reads configuration only: HCL, the files it
names, and optionally one plan in JSON. It needs no state, no credentials and no network.
Drift and resources created outside code are out of scope.

**How is it different from Stategraph, Terramate or Terragrunt's own filters?**

- Terragrunt's `--filter` and Git filters select whole units by dependency. tgreach looks
  at which output a dependent reads. It also follows `read_terragrunt_config` dependencies,
  which Terragrunt's dependency graph does not include.
- Stategraph is a hosted product that keeps your state in its own database. tgreach is a
  local command over your repository. Nothing leaves it.
- Terramate's change detection selects stacks. tgreach selects units by the outputs they
  read.

tgreach is not a replacement for any of these. It answers one question before a plan:
which units can this change reach?

## The soundness floor: what is kept and why

tgreach never drops a dependent it cannot reason about. A dependent is kept, with the
reason printed, when:

| reason | what it means |
|---|---|
| ordering-only dependency | `dependencies { paths }`, `skip_outputs = true`, or a `dependency` block shadowed by a later one with the same label. There is no data edge to follow, so the coupling, if any, is invisible (a lookup by name, for example). |
| outputs reach nothing in this unit | a `dependency` block whose outputs are never read, or are read only into inputs the module does not declare (seen in a public repo, where only a hook script used them). Same reason: no data edge to follow. |
| unreadable | the unit's configuration could not be read. If its `dependency` blocks still could (only its module or source failed), it is kept only when something it depends on is selected. Otherwise it is kept for every change. |
| depends on X, which is kept | whatever a kept unit will do is unknown, so its dependents are kept too. |

Configuration tgreach does not parse is widened, never ignored. Two cases become one
opaque node each: a local module source that does not exist, and a module's `.tf.json` or
`.tofu` files. That node reaches everything in its module, and `stats` lists it. A value that enters a unit
outside `inputs` (`extra_arguments` env vars, `-var`, generated `.tfvars`) is treated as
reaching every root variable of the unit. Precision is traded away, never correctness.

## What tgreach does not see

Every report ends with an advisory line, because these are real gaps:

- **Values coupled by content, not by reference.** A data source that looks something up by
  name or tag, an ARN built from a string, an SSM parameter read by path. If no dependency
  declares the coupling, tgreach cannot know it exists. If one does (even
  `dependencies { paths }`), the floor keeps the unit.
- **External code.** `run_cmd`, hooks, provisioners and `external` data sources are not run.
- **Anything that is not a code change.** Drift, provider upgrades and changes made in the
  console. tgreach never reads state.
- **Changes spanning several units.** `affected` takes one unit's plan. Plan each changed unit,
  or use `blast` for the whole diff.

It is advisory. You still run the plans it selects.

## Evidence

How tgreach is tested, with the numbers as of 2026-12-08.

- **Against Terraform's own graph** (`terraform graph -type=plan`): every dependency between
  variables, locals, outputs, providers and resources that Terraform reports must also be
  reachable in tgreach's graph. 55 example roots from Azure Verified Modules and
  terraform-aws-modules: 3,933,447 pairs, 0 misses. Builds with one edge type deliberately
  removed are caught (5 of 5).
- **Against Terragrunt's own rendering** (`terragrunt render`): change each dependency's mock
  outputs and diff the whole render. tgreach must predict every change. 0 silent misses on 7
  corpora, including three written blind by an independent agent. An expanded dependency
  (`expansion { for_each }`) is perturbed one instance at a time, with the instances read off
  Terragrunt's own render. Two deliberately broken readers are caught.
- **Against Terragrunt's dependency graph** (`terragrunt find --dependencies`): with every
  output of a unit changed, every unit that depends on it must be selected or kept. 0 misses on
  the public tasking-manager repository (26 units, every remote source unmapped), the lab, and
  four more public repositories (126 units). The first run on those found two floor bugs, both
  fixed: a dependency whose outputs were read only into undeclared inputs, and two
  `dependency` blocks sharing a label. Deeper descendants that tgreach says no changed
  value reaches are listed apart and were checked by reading the modules.
- **On real infrastructure** (the test estate, 17 one-resource units on AWS): each change is a git
  commit. tgreach predicts, only the predicted units are applied, then every unit it left
  out is planned. A left-out unit with a pending change or a failing plan is a miss.
  30 changes, **0 misses**. tgreach's authors chose fifteen, and these lean towards
  renames that replace a resource. A separate agent chose fifteen more blind. It saw only the
  estate. Its brief: what would a small platform team plausibly change over a few weeks? It
  chose tags, encryption, retention, new outputs, IAM and policy edits, and one rename.

  | changes | dependents Terragrunt would plan | selected | median per change |
  |---|---|---|---|
  | authors' 15 | 46 | 13 (28%) | 1.0 |
  | blind 15 | 32 | 4 (12.5%) | 0.17 |
  | all 30 | 78 | 17 (22%) | 0.33 |

  A replacement changes the output that every dependent reads, so tgreach selects them
  all. Settings, tags and new outputs usually change no consumed output, so it selects few or
  none.
- **Against cheaper selections** (a second estate, 8 units built with dependencies declared
  in `_envcommon` includes and through `read_terragrunt_config`, units with several
  resources): 8 changes, 0 misses. tgreach selected 10 units where 7 changed. Terragrunt's
  own selection took 44 and missed one, because its DAG does not include a
  `read_terragrunt_config` dependency. A cheaper selection, "every dependent that reads a
  changed output, and all below it" from the merged configuration, took 13. It missed the same
  unit. With `read_terragrunt_config` followed too, it took 14 and missed none. On the first estate, one resource per
  unit and plain `dependency.x.outputs.y` references, that cheaper selection matches
  tgreach exactly: there, a short script would do.
- **Plain Terraform** (the same 17 resources as one root module on AWS): six edits. Each was
  blasted from the git diff and compared with Terraform's own plan. Every resource the plan
  changed was in the blast: 0 misses. That includes updates Terraform schedules only because a
  `depends_on` defers a data read.
  Without a plan, blast assumes that a changed resource changes all its outputs, so it is
  larger than the plan. A VPC tag edit reaches 12 of 17 resources, and the plan changes 2. A
  module-local edit (a rule's description) reaches exactly the 1 resource the plan changes.
- **Negative controls**: each control breaks one rule on purpose, and a test must go red. 166
  of 166 do. They cover the HCL and Terragrunt readers, file reads in change detection, the
  soundness floor, the PR comment, and the device and FIFO guard.

What this means for you:

- tgreach saves the most on in-place edits: a tag, a setting, a module change that alters
  no output. It saves most of all on units that many others depend on. There, Terragrunt plans
  the most for the least reason.
- On a change that replaces a resource, expect it to confirm Terragrunt's selection, not shrink
  it. The value there is the reasons it prints, and the units it keeps that a by-hand selection
  would miss.
- A unit coupled only by name (kept by the floor) is planned on every change upstream of it.

First contact with unfamiliar repositories: four public Terragrunt estates have 126 units.
tgreach read 79 of them at first contact, and 125 after two reader fixes. The one left
fails in Terragrunt too. Not yet shown: how large the saving is on a real team's
change history. Your estate is the missing evidence.

## Commands

```
tgreach affected --live DIR --unit UNIT --plan PLAN.json [--json | --filters | --markdown]
tgreach affected --live DIR --unit UNIT --all-outputs     # no plan: every output changes
tgreach blast    --live DIR --since REV [--until REV] [--json | --filters | --markdown]
tgreach blast    --live DIR --seed UNIT:REF [--seed ...]  # start from named nodes
tgreach stats    --live DIR
tgreach reach    --live|--root DIR [--all-kinds]          # raw reachability, for oracles
tgreach version
  --root DIR          a single Terraform root module instead of a live tree (unit "root")
  --source-map R=DIR  read remote repository or registry module R from a local directory (repeatable)
  --exit-code         affected, blast: exit 0 when nothing is downstream (or nothing changed),
                      4 when units are downstream, 5 when some cannot be ruled out or read
```

## Prediction log

`tools/predlog.py` records predictions on real changes and judges them after apply, so the miss
rate and the size of the selection are measured on your own estate:

```
predlog.py predict LIVE UNIT plan.json log.jsonl   # before apply; writes the filters file
terragrunt run --all --filters-file <file> -- apply
predlog.py judge LIVE log.jsonl ID                 # plans every left-out dependent
predlog.py report log.jsonl
```

It never applies anything itself. Its plans run with `-lock=false`. Use it only on estates
whose state you are allowed to plan.

## Prior art and where tgreach fits

Checked between 2026-11-24 and 2026-12-08 against each project's own documentation or README.
Tell us if one has moved on.

| Tool | What it does | What tgreach adds |
|---|---|---|
| Terragrunt `find`, `--filter`, Git filters | Selects whole units by dependency or by changed files | Selection by the output a dependent reads. It also follows `read_terragrunt_config` dependencies, and files read with `file()` and similar functions in `inputs`, `generate` and hooks. Terragrunt 1.2.4 warns that its filters do not track those files. |
| Terramate change detection | Selects changed stacks, and widens to their dependencies or dependents | Selection below the stack: a dependent that reads no changed output is left out, with the reason. |
| Stategraph | A hosted product. It computes a sub-unit blast radius from state held in its own database. | The same question, answered locally from configuration. Nothing leaves the repository. |
| Overmind CLI | Runs a Terraform plan and shows its blast radius in Overmind's app, from the live cloud | It starts from the HCL and the Terragrunt unit graph, before any plan. |
| Atlantis, Terragrunt Scale, Spacelift and similar | Plan on pull request, apply on merge | tgreach decides which units to plan. It complements these tools and does not replace them. |
| `terraform graph`, `-target` | The resource graph of one configuration, and manual targeting | Edges across Terragrunt units, and a selection with a reason for each unit. |
| Steampipe Terraform plugin | SQL over Terraform code, state and plan files | Reachability and selection. It has no SQL. |
| Rover, Inframap, terraviz.dev | Draw one configuration, state or plan | A decision about what to plan, not a picture. |

The closest open request is
[Terragrunt issue #7064](https://github.com/gruntwork-io/terragrunt/issues/7064): list the
outputs each unit consumes. If Terragrunt adds that, units with plain
`dependency.x.outputs.y` references get easier. Includes, `_envcommon`,
`read_terragrunt_config` and files read from disk still need a reader that follows them.

The method is change impact analysis over a dependency graph, close to program slicing:

- Mark Weiser, "Program Slicing", Proceedings of the 5th International Conference on Software
  Engineering (ICSE), 1981, pp. 439-449.
- Shawn A. Bohner and Robert S. Arnold (eds.), *Software Change Impact Analysis*, IEEE Computer
  Society Press, 1996.

The seed, blast and cone vocabulary comes from Stategraph's published description of its
approach. tgreach was built from that description only.

## Feedback

This is a first release, and feedback decides what comes next. Most useful, in this order:

1. **A miss**: a unit tgreach left out whose plan then changed. Open an issue with the
   change (a diff is enough), the selection, and the plan output of the missed unit.
2. **A unit it cannot read**: the `tgreach stats` lines for it. Anything unreadable is
   kept on every change, so each one costs you plans.
3. **A selection that looks too large**: the output with `--json`, and why you think a unit
   could be skipped.
4. **Whether it saved you anything**: how many units Terragrunt would plan for your typical
   change, and how many tgreach selects.

Strip anything private from configuration you paste. tgreach never needs state, plans of
other units, or credentials to reproduce a selection, only configuration.

## Licence

Apache-2.0. See [LICENSE](LICENSE).
