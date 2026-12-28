# 25 — vxlint advisory pilot

`vxlint` is the Go linter component of the [vxc](https://github.com/versatile-sh/vxc)
suite (MIT): it runs syntax rules and typed analyzers over a module, reads
golangci-lint configuration files, and prints findings in text, JSON, SARIF or
GitHub-annotation form. Tinyfin runs it in CI as an **advisory** pilot beside
the existing blocking gates (`gofmt`, `go vet`, `go test`, conformance).

## Pin and workflow

| Item | Pin |
|---|---|
| Release | `v0.6.1` (published 2026-12-21) |
| Release commit / action SHA | `f294fdab951fa11f1544691d10059a07d6a4937c` |
| Workflow action | `versatile-sh/vxc@f294fdab951fa11f1544691d10059a07d6a4937c # v0.6.1` |
| Action input `version` | `0.6.1` (required when the action is pinned by commit) |
| Workflow job | `vxlint` — **`vxlint (advisory)`** in `.github/workflows/ci.yml` |

The job runs on `pull_request` and on pushes to `main`, installs Go with the
same pinned `actions/setup-go` commit as the other jobs, and installs the
release with the official composite action. The action verifies the release
archive against the release's `SHA256SUMS`, runs `vxc lint -full-parse` without
a fixer, and annotates findings (`-format github`). No `-fix`, no `vxfmt` and
no SARIF upload are used. The job sets `continue-on-error: true`, so a finding
never fails a pull request or a push; its only non-default token permission is
`pull-requests: read`, used by `only-new-issues` to read a pull request's
patch.

There is no committed `.vxlint.yml`: with no configuration, vxlint runs
golangci-lint's default set (`errcheck`, `govet`, `ineffassign`, `staticcheck`,
`unused`), matching `golangci-lint run` with no config. The tree has
pre-existing findings under that set, which is why the job reports only new
lines on pull requests and pushed commits rather than the whole tree on every
run. A config is deliberately deferred until promotion.

## Why advisory

- **Pre-1.0 and very new.** `v0.6.1` is the current patch release of a tool
  whose repository was created on 2026-12-08 — 20 days old at adoption — with
  its configuration and behaviour still changing release to release.
- **Parity still being proven.** Upstream issue
  [#824](https://github.com/versatile-sh/vxc/issues/824) ("Prove
  golangci-lint 2.16.0 parity and benchmark against it on main") is open, and
  open divergence reports such as
  [#866](https://github.com/versatile-sh/vxc/issues/866) (issue limits can
  differ from golangci-lint inside a package) are unresolved.
- **Small maintainer base.** Two primary maintainers hold the project; adopt
  as a pilot rather than making it a required check while the bus factor and
  release policy are still forming.
- **The existing gates cover correctness.** Formatting, vet, tests and the
  conformance suite stay blocking; vxlint adds early signal without changing
  merge criteria.

## Run locally

Use the pinned release archive (same release the workflow installs), picking
the archive for your OS and architecture:

```sh
curl -fsSLO https://github.com/versatile-sh/vxc/releases/download/v0.6.1/vxc_0.6.1_linux_amd64.tar.gz
curl -fsSLO https://github.com/versatile-sh/vxc/releases/download/v0.6.1/SHA256SUMS
grep 'vxc_0.6.1_linux_amd64.tar.gz' SHA256SUMS | sha256sum -c -
tar -xzf vxc_0.6.1_linux_amd64.tar.gz
./vxc_0.6.1_linux_amd64/vxc lint -full-parse .
```

Alternatively, build the pinned module (vxc requires Go 1.27.3 or newer; older
Go toolchains with `GOTOOLCHAIN=auto` switch automatically):

```sh
go install vxc.versatile.sh/cmd/vxc@v0.6.1 vxc.versatile.sh/cmd/vxc/vxc-typed@v0.6.1
vxc lint -full-parse .
```

To see only findings on lines changed since `main`:

```sh
vxc lint -full-parse -new-from-rev origin/main .
```

Do not add `-fix`, `-diff` or run `vxfmt`: the pilot is read-only.

## Seeing findings

- **CI:** the `vxlint (advisory)` job log and the pull request's annotations
  list each finding as `file:line:col: message (linter)`. Pull requests report
  only findings on added lines; pushes to `main` report the pushed range.
- **Locally:** `vxc lint -full-parse .` prints findings with their source line
  on stdout, ends with counts by linter, and exits 1 when there are any (exit 2
  for a configuration or load error). The default text format is used; CI uses
  the action's GitHub annotation format.

## Promotion criteria to blocking

Promote vxlint to a blocking gate only when all of the following hold:

1. **Observation window:** 2–4 weeks of runs on pull requests and `main` with
   no unexplained findings, false positives, crashes or tool failures, and
   every reported finding triaged (fixed, or explicitly accepted in writing).
2. **Explicit configuration:** a reviewed `.vxlint.yml` (or a pinned
   `.golangci.yml` the tool reads) selects the rules and levels Tinyfin wants;
   there is no reliance on the implicit default set, and the disposition of
   pre-existing findings is decided (fixed or baselined).
3. **Parity and upstream health:** issue #824 (golangci-lint 2.16.0 parity)
   and any open divergence affecting the enabled rules (such as #866) are
   closed or demonstrably do not affect them; the pinned release has no known
   security issue and the project has a stable release/security process.
4. **Pin ownership:** a maintainer owns the pin — bumping the action commit
   SHA and `version` input together, verifying `SHA256SUMS`, and reviewing the
   change in a pull request (never `@latest`).
5. **Then switch the gate:** remove `continue-on-error: true` and, once the
   full-tree baseline is green, make the job a required check. Keep
   `only-new-issues: true` until the baseline is clean, then run the whole
   tree.
