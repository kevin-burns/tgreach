# Contributing

Issues first: a miss, an unreadable unit or a selection that looks wrong, with the smallest
configuration that shows it (see the issue templates). A failing fixture is worth more than a fix.

For code:

- `go vet ./...` and `go test ./...` must pass.
- Every rule that keeps tgreach sound has a negative control in `scripts/mutate-*.sh`: the
  script breaks the rule on purpose and a test must go red. A new rule comes with its control;
  run the scripts before opening a pull request (`for s in scripts/mutate-*.sh; do $s; done`).
- Fixtures under `internal/*/testdata` must be valid for the Terragrunt version the README
  names. When a construct is new, render the fixture with `terragrunt render` first.
- When in doubt, keep the unit. tgreach may select too much; it must never leave out a unit
  it cannot show is unaffected.
