# Contributing to roost

Thanks for considering it! roost is small on purpose; contributions that keep
it small are the easiest to land.

## Ground rules (from the design, non-negotiable)

- **TDD.** Write the failing test first. PRs whose implementation commits
  precede their test commits will be asked to restructure.
- **No test may invoke real Docker or the network.** Shell-outs go through
  the `shell.Runner` interface (use `shell.Fake`); Cloudflare API code is
  tested against `httptest.Server`.
- **Two dependencies** (`cobra`, `yaml.v3`) — everything else is stdlib.
  PRs adding viper/testify/resty/Docker-SDK will be declined; it's not
  personal.
- **Never write into the user's app directories.** All artifacts belong under
  `~/.roost/build/`.
- **Errors are actionable.** `app "foo": path does not exist: /x/foo`, never
  a bare stack trace. Doctor findings always carry a remedy.
- Check [ROADMAP.md](ROADMAP.md) — especially the non-goals — before
  proposing features.

## Getting started

```bash
git clone https://github.com/cdrrazan/roost && cd roost
go test ./...            # green, fast, no Docker needed
golangci-lint run ./...  # zero issues expected
go build ./cmd/roost && ./roost --config examples/demo/config.yml list
```

Layout: `internal/config` (schema, hostnames), `internal/detect` (framework
rules + `testdata/` fixtures), `internal/generate` (templates → artifacts),
`internal/runner` (compose orchestration), `internal/tunnel` (Cloudflare),
`internal/doctor`, `internal/lifecycle`, `internal/shell` (the only package
allowed to call `os/exec`), `internal/state`, `internal/web` (the `roost web`
browser control panel — Material Design 3 UI over a `Controller` interface so
tests use a fake and never touch Docker), `internal/notify` (incident email).

## Adding a framework

The most welcome contribution. You'll touch:

1. `internal/detect/testdata/<framework>-app/` — a minimal fixture.
2. `internal/detect/detect_test.go` — the expected Detection (first!).
3. `internal/detect/detect.go` — the rule, in the right priority slot.
4. `internal/generate/templates/` — a Dockerfile template if none fits.
5. The table in `README.md` and `site/index.html`.

Remember the bind rule: start commands must listen on `0.0.0.0`, never
loopback — a loopback bind is a 502 from Caddy with healthy-looking app logs.

## Branches & deploys

- **`develop` is the default branch** — open all PRs against `develop`, not
  `main`. Feature and fix work lands here; CI runs on every push and PR.
- **`main` is the deploy branch.** Only a maintainer opens a PR from `develop`
  into `main`. Merging it triggers the **`deploy-web`** GitHub Action, which
  builds the binary (arch-detected), ships it to the box, and restarts the
  `roost-web` user service. So a merge to `main` is a release — keep it green.
- Don't push directly to `main`; go through `develop` + a PR.

## PRs

- Open against **`develop`**. One logical change per PR; reference an issue for
  anything non-obvious.
- `gofmt`, `go vet`, `golangci-lint run`, `go test -race ./...` all clean —
  CI checks the same.
- Fill in the pull request template's checklist, and add a line under
  `Unreleased` in [CHANGELOG.md](CHANGELOG.md) for anything user-facing.

## Branch names & commits

- **Branch:** `type/desc`, or `type/ISSUE-desc` when there's an issue
  (`feat/42-django-detection`, `fix/caddy-reload-race`). `type` is the
  Conventional Commit type below.
- **Commits** follow [Conventional Commits](https://www.conventionalcommits.org):
  `feat:` `fix:` `refactor:` `test:` `docs:` `style:` `chore:` `build:` `ci:`
  `perf:`, with an optional scope (`feat(detect): add Phoenix`). Imperative
  summary line; the body explains *why*.
- **One concern per commit.** A test commit precedes the implementation it
  covers (TDD); a refactor never rides along with a feature.

## Code style

- `gofmt` formatting and the `golangci-lint` config in `.golangci.yml`
  (standard linters plus `misspell` and `unconvert`). Don't relax the config
  in a feature PR.
- Go naming: `MixedCaps` / `mixedCaps`, never underscores; initialisms keep
  their case (`FQDN`, `URL`, `ID`); package names are short, lower-case, one
  word.
- Every exported identifier gets a doc comment that starts with its name.
  Inline comments explain *why*, not *what*.

## Supporting the project

If roost saves you time, you can support its development through
[GitHub Sponsors](https://github.com/sponsors/cdrrazan).

## Questions / conduct

Open a discussion or issue. Everyone interacting here is bound by the
[Code of Conduct](CODE_OF_CONDUCT.md).
