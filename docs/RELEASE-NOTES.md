Security and hardening release. Upgrade if tgreach runs on configuration you do not control,
such as pull requests in CI.

- **Hostile configuration could hang tgreach (fixed).** A path in the configuration, or a
  committed symlink, that names a device or a FIFO (`file("/dev/zero")`, `main.tf ->
  /dev/zero`) made v0.1.0 block or exhaust memory. tgreach now reads regular files only,
  caps what it parses (64 MiB) and streams what it hashes. A device or FIFO named by the
  configuration is recorded, never read.
- **golang.org/x/text v0.31.0 -> v0.44.0** for GO-2026-5970 (an infinite loop on invalid
  input), which govulncheck found reachable from HCL template evaluation.
- **Revisions are never passed to git as options.** `--since` and `--until` values that start
  with `-` are refused, and `git archive` receives only the resolved commit hash. v0.1.0
  already rejected such values through `git rev-parse --verify`. This change removes the reliance on it.
- CI and the pre-commit hooks now run golangci-lint, gosec, govulncheck, gitleaks and
  actionlint. See SECURITY.md to report a vulnerability.
