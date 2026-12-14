Feature release: the graph tgreach builds can now be exported as JSON.

- **`tgreach graph --json`.** Writes the whole graph so another tool can draw or query it
  without parsing HCL. It includes units with their `terraform.source` and the dependencies
  between them (ordering-only ones marked). Each block comes with its kind and position, each
  resource and data source with its type and provider prefix, and each module call with its
  source as written and the directory read for it. Every edge carries the reasons it exists.
  What tgreach could not read is in the same document: widenings, unresolved references,
  unreadable units and files not read. A consumer can show these as unknown, never as fact.
  Nothing in the output is specific to a cloud. Works with `--live`, `--root` and
  `--source-map`. `--units-only` leaves out the block level.
- **A documented, versioned schema.** `docs/graph-json.md` describes every
  field, starting at `schema_version: 1`. New fields may be added without changing the
  version; any other change increments it. The output is sorted and byte-identical on a
  re-run, and paths are relative to the tree, so it does not depend on where the repository
  is checked out.
- **Edge reasons are deterministic.** When the same edge was recorded for two reasons (for
  example a reference and a `depends_on` to the same resource), only the first was kept, and
  which came first depended on map order. Every reason is now kept. No earlier output printed
  reasons, so this changes nothing you have seen before.
- **Go 1.27.5** for GO-2026-7038 (excessive memory use when decoding JSON in `encoding/json`),
  which govulncheck found reachable from HCL evaluation, the plan reader and the export.
