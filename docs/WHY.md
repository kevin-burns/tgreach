# Why tgreach exists

A tag edit on a VPC that ten Terragrunt units depend on. Terragrunt plans eleven units. The
plan of the VPC unit changes no output, so none of the other ten can see the edit: tgreach
selects none of them.

That gap is the reason for this tool. It is the "I only changed one thing" moment: a one-line
change, and a run that plans every unit downstream. Most of those plans come back clean, and reading
them costs a reviewer time.

## Where it came from

I build Terragrunt estates from a generator: a written spec becomes a graph of units, and the
graph becomes HCL. Because the generator made the graph, it knows what depends on what.

Most teams have no generator. Their estate was written by hand and grew over time, with
`_envcommon` includes, `read_terragrunt_config` and files read with `file()`. The graph is
still there, but only implicitly, in the code. tgreach works in the opposite direction from the
generator: it reads the existing code and recovers the graph, then uses it before you apply a
change.

## What Terragrunt already does, and what it does not

Terragrunt knows which units depend on which, and selects a changed unit's dependents. It
selects whole units: a dependent is planned whether it reads the output that changed or another
one. tgreach follows each dependency output into the inputs and resources that use it, and with
the changed unit's plan it can tell the two apart.

Two more gaps, both measured or documented:

- On an estate whose dependencies are declared through `read_terragrunt_config` (the pattern
  the Terragrunt docs show for shared dependency files), Terragrunt's own selection over eight
  real changes took 44 units and missed one that changed, because its dependency graph does not
  include that kind of dependency. tgreach selected 10 and missed none.
- Terragrunt 1.2.4 added a tip, `read-not-tracked`: its Git and reading filters do not track a
  file read in `inputs`, `generate` or hooks. tgreach's `blast` hashes the files a block reads,
  so an edit to only a `policy.json` or a template seeds the block that reads it.

## The rule: drop a unit only with a reason

A tool that skips a plan it should have run is worse than no tool. tgreach keeps every unit it
cannot reason about and prints why: an ordering-only dependency, a unit it could not read, a
dependent of a kept unit. In one test a unit found a queue by name through a data source, with
no output linking the two. tgreach kept it; after the rename, that unit's plan failed on real
AWS.

It is tested against Terraform's and Terragrunt's own output, and on real AWS: 30 changes, 0
missed units, 17 of 78 dependents selected. The numbers and how they were measured are in the
[README](../README.md#evidence).

## When you do not need it

If every unit has one resource and reads its dependencies as plain `dependency.x.outputs.y`,
a short script that matches changed outputs to consumers selects the same units. tgreach earns
its place on estates that grew the usual way: includes, `_envcommon`, `read_terragrunt_config`,
stacks, files read from disk.

It reads configuration only. It needs no state, no credentials and no server, and it never
changes anything.

## What next

Run `tgreach stats` on your estate, then `tgreach blast --since main` on your next change, and
[tell us what happened](../README.md#feedback): a missed unit, a unit it cannot read, or what it
saved you.
