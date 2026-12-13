# Releasing and deploying roost

roost ships two ways, each driven by a GitHub Actions workflow:

| What | Trigger | Workflow |
|---|---|---|
| Release binaries + Homebrew formula | push a `v*` tag | [`.github/workflows/release.yml`](../.github/workflows/release.yml) |
| The `roost web` control panel on the always-on box | merge to `main` (or run it by hand) | [`.github/workflows/deploy-web.yml`](../.github/workflows/deploy-web.yml) |

CI ([`.github/workflows/ci.yml`](../.github/workflows/ci.yml)) runs `gofmt`,
`go vet`, `go test -race ./...` and `golangci-lint` on every push to `main` /
`develop` and on every pull request.

## Branch flow

`feature → develop → main`. Pull requests target `develop`. A maintainer opens
the `develop → main` PR, and merging it deploys, so `main` must stay green.

## Release binaries

1. Move the `Unreleased` entries in [CHANGELOG.md](../CHANGELOG.md) under a new
   version heading.
2. Tag `main` with a SemVer tag and push it:
   ```bash
   git tag v1.2.3 && git push origin v1.2.3
   ```
3. `release.yml` runs GoReleaser ([`.goreleaser.yaml`](../.goreleaser.yaml)):
   - builds `CGO_ENABLED=0` binaries for darwin and linux, amd64 and arm64,
     stamping the version with `-X main.version={{.Version}}`;
   - publishes `roost_<os>_<arch>.tar.gz` archives and `checksums.txt` to the
     GitHub release;
   - pushes a Homebrew formula to `cdrrazan/homebrew-tap` that also depends on
     `cloudflared`.

Required repository secret: `HOMEBREW_TAP_GITHUB_TOKEN` (push access to the
tap). `GITHUB_TOKEN` is provided by Actions.

Users then install with `brew install cdrrazan/tap/roost` or
[`install.sh`](../install.sh), which downloads the latest release archive for
their OS and architecture into `/usr/local/bin` (override with `INSTALL_DIR`).

## Control panel deploy

The box runs a prebuilt binary at `/usr/local/bin/roost`. It has no Go
toolchain and no source clone. `deploy-web.yml`:

1. skips cleanly, with a notice, when the deploy secrets aren't set;
2. detects the box CPU architecture over SSH;
3. builds a static `linux/<arch>` binary;
4. copies it over, installs it, and restarts only the `roost-web` systemd
   **user** service. The app stack (`roost.service`) keeps running.

There is no paths filter: the binary embeds the templates, so a non-`.go`
change can still change what ships. A concurrency group serializes runs.

### One-time setup

1. Create a dedicated deploy key and add its public half to the box user's
   `~/.ssh/authorized_keys`:
   ```bash
   ssh-keygen -t ed25519 -f roost-deploy -N ""
   ```
2. Add repository secrets:

   | Secret | Value |
   |---|---|
   | `DEPLOY_SSH_KEY` | the private key `roost-deploy` |
   | `DEPLOY_HOST` | box IP or hostname |
   | `DEPLOY_USER` | the box user |
   | `DEPLOY_PORT` | optional, defaults to `22` |

3. The box needs passwordless `sudo`, lingering enabled
   (`loginctl enable-linger <user>`) and the `roost-web` user unit installed.
   [`scripts/roost-box-bootstrap.sh`](../scripts/roost-box-bootstrap.sh) sets
   up a fresh box; see [`scripts/README.md`](../scripts/README.md).

## Related

- [runbook.md](runbook.md): copy-paste commands for syncing the binary,
  adding apps and day-to-day ops.
- [configuration.md](configuration.md): every `config.yml` key.
