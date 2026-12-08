First public release. tgreach reads a Terragrunt live tree (or a Terraform root module) and
reports which units a change reaches, and which it can show are unaffected.

- `affected --plan`: from the changed unit's plan, the units that consume the outputs it
  changes, plus every unit it cannot rule out, each with a reason.
- `blast --since REV`: the same from a git diff, with no plan and no cloud access. Files a block
  reads (`file()`, templates, `read_terragrunt_config`, files a provider reads) count as part
  of the block.
- `--markdown`: a pull request comment, updated in place by the example workflow in
  `examples/github-pr-comment.yml`. `--filters`: a Terragrunt filters file. `--json`.
  `--exit-code`: 0 nothing downstream, 4 units downstream, 5 some cannot be ruled out or read.
- `stats`: what it read, what it could not, and configuration Terragrunt would reject.

Tested against `terraform graph`, `terragrunt render` and Terragrunt's dependency graph, and on
real AWS (30 changes, 0 missed units). See the README for the evidence and the limits.

Feedback wanted, misses first: see the issue templates.
