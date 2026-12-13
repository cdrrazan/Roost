# roost architecture

roost is a single Go binary with no daemon. It reads one config file, works out
what each app needs, writes a Docker Compose stack under `~/.roost/build/`, and
shells out to `docker compose` and the Cloudflare API to run and expose it.
Docker's restart policy keeps the stack alive; roost only builds and steers it.

- [The pipeline](#the-pipeline)
- [Packages](#packages)
- [Request path](#request-path)
- [Runtime layout on disk](#runtime-layout-on-disk)
- [Design rules](#design-rules)

## The pipeline

`roost up` is the core path (`cmd/roost/run.go`):

```mermaid
flowchart LR
    cfg["config.yml<br/>(+ include: files)"] --> config["internal/config<br/>load · validate · resolve FQDNs"]
    config --> detect["internal/detect<br/>framework · port · db · redis"]
    detect --> plan["internal/generate<br/>Plan() → []App"]
    plan --> gen["internal/generate<br/>Generate() → ~/.roost/build/"]
    gen --> runner["internal/runner<br/>docker compose -p roost"]
    runner --> shell["internal/shell<br/>the only os/exec caller"]
    runner --> state["internal/state<br/>state.json (seeded apps, volume id)"]
```

1. **Config** loads `config.yml` (found via `--config`, `$ROOST_CONFIG`,
   `./roost.yml`, then `~/.roost/config.yml`), merges any `include:` files,
   resolves each app path to an absolute directory and each app to exactly one
   FQDN. `worker: true` apps resolve with no FQDN and get no route.
2. **Detect** inspects each folder and returns an explainable `Detection`: every
   inferred value names the signal that produced it. An unrecognised folder is
   an error, never a guess.
3. **Plan** combines config overrides with detection into `[]generate.App`.
4. **Generate** renders `compose.yml`, per-app Dockerfiles, the `Caddyfile`,
   the branded `error.html` page, and DB init scripts from the embedded
   `internal/generate/templates/*.tmpl`.
5. **Runner** drives `docker compose`: staggered starts, an idempotent setup
   step per DB app (`db:prepare` / `migrate`), a once-only seed, and a Caddy
   reload so the proxy never serves stale upstreams.

Exposing the stack is a separate step, `roost tunnel setup`
(`internal/tunnel`), which creates or adopts a Cloudflare Tunnel and one
wildcard DNS record per routing suffix. Because routing happens by host header
inside Caddy, adding an app later is a purely local change: no DNS call.

## Packages

| Package | Responsibility |
|---|---|
| `cmd/roost` | The cobra command tree (`root.go`) and the glue that wires real dependencies into `internal/` packages, including the `web.Controller` implementation. |
| `internal/config` | Schema, validation, path and hostname resolution, `include:`, comment-preserving edits for `roost add` / `remove`. |
| `internal/detect` | Priority-ordered framework rules; fixtures in `testdata/<framework>-app/`. |
| `internal/generate` | `Plan()` and `Generate()`: templates to artifacts, per-app DB credentials, health checks, volumes, labels. |
| `internal/runner` | Compose orchestration: up/down/status/logs/start/stop/restart, setup and seed, tunnel health classification. |
| `internal/tunnel` | Cloudflare API client, tunnel ensure/adopt, DNS planning, the optional edge maintenance Worker. |
| `internal/state` | `~/.roost/state.json`: what roost created remotely, so teardown removes only that. |
| `internal/doctor` | Preflight checks; every finding has a severity and a remedy, and `--fix` applies the safe subset. |
| `internal/lifecycle` | Boot-on-login units: launchd, systemd `--user`, Windows Task Scheduler. |
| `internal/web` | The `roost web` control panel, driven through a fakeable `Controller` interface. |
| `internal/notify` | Incident email over SMTP for the panel's health monitor. |
| `internal/source` | Git checkouts roost owns under `~/.roost/sources/` (`roost add --repo`). |
| `internal/shell` | The `Runner` interface: `Exec` for real, `Fake` for tests. |

Internal imports (non-test), so the dependency direction stays visible.
`cmd/roost` imports all of them and injects the real dependencies; for example
it passes `generate.RenderErrorPage()` to the tunnel Worker and builds the
`notify` mailer for the web panel.

```mermaid
flowchart TD
    doctor --> tunnel & state & shell
    tunnel --> state
    runner --> generate & shell
    generate --> config & detect
    source --> config & shell
    lifecycle --> shell
    web --> runner
```

## Request path

```mermaid
flowchart LR
    browser([Browser]) --> edge["Cloudflare edge<br/>wildcard DNS · optional Access"]
    edge -->|"tunnel down (1033)"| worker["roost-maintenance Worker<br/>(opt-in)"]
    edge --> cloudflared["cloudflared container"]
    cloudflared --> caddy["Caddy<br/>host-header routing"]
    caddy --> app1["app container"]
    caddy -->|"upstream down"| errpage["error.html"]
    app1 --> db[("MySQL / Postgres / Redis")]
```

The app-down page (served by Caddy) and the tunnel-down page (served by the
Worker) are the same bytes, both from `generate.RenderErrorPage()`. No app or
database publishes a host port; everything talks over the Compose network.

## Runtime layout on disk

| Path | What it is |
|---|---|
| `~/.roost/config.yml` | The only file you edit. |
| `~/.roost/credentials` | Cloudflare API token, mode 0600 enforced. `$CLOUDFLARE_API_TOKEN` also works. |
| `~/.roost/seed.env` | Optional shared demo credentials injected into every non-static app. |
| `~/.roost/panel.json` | Control-panel settings (never the SMTP password). |
| `~/.roost/state.json` | Tunnel ID, account, DNS records and Worker routes roost created; seeded apps. |
| `~/.roost/sources/` | Git checkouts cloned by `roost add --repo`. |
| `~/.roost/build/` | Every generated artifact. |
| `~/.roost/logs/` | Logs. |

## Design rules

These shape every package and are enforced in review (see
[CONTRIBUTING.md](../CONTRIBUTING.md)):

- **Never write into the user's app directories.**
- **Only `internal/shell` calls `os/exec`.** Everything else takes a
  `shell.Runner`, so tests use `shell.Fake` and never touch Docker or the
  network. Cloudflare code is tested against `httptest.Server`.
- **Two dependencies:** `cobra` and `yaml.v3`.
- **Actionable errors**, and start commands that bind `0.0.0.0`, never
  loopback.
- **No destructive remote changes** without `--force` / `--adopt`; teardown
  removes only what `state.json` records.
