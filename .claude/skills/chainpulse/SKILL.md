---
name: chainpulse
description: Work on the ChainPulse Go CLI (EVM RPC health, latency and block-lag checker). Use when changing, testing, building or running chainpulse — the check/watch/version commands, live table output, Prometheus metrics, REST API, webhook alerts, shell completion, Docker image and compose.yaml, chainpulse.yaml config, lag analysis, the internal/rpc client, or anything that must pass the repo's CI (gofmt, go mod tidy, vet, test, race, build).
---

# ChainPulse

Go CLI that checks EVM JSON-RPC endpoints: availability, chain ID, block height,
latency, and block lag between endpoints on the same chain. `watch` re-runs the
checks continuously, with a live table, Prometheus metrics and webhook alerts.
Module: `github.com/arjunychauhan/chainpulse`, Go version from `go.mod`.
Dependencies: `spf13/cobra` and `gopkg.in/yaml.v3` only; prefer the standard
library over adding more (metrics and webhooks are hand-written on purpose).

## Layout

All commands live in `cmd/chainpulse` (package `main`):

- `main.go` — sets up a signal context (first Ctrl+C cancels it, a second kills the process) and calls `run(ctx, args, stdout, stderr) int`.
- `root.go` — Cobra root command and `execute`, which maps errors to exit codes. `errUnhealthy`, `errNoCommand` and `errInterrupted` are "silent": they only set exit code 1, because their cause was already printed.
- `version.go` — `version` is a `var` injected with `-ldflags "-X main.version=..."`; local builds print `ChainPulse dev`.
- `check.go` — `check` command; shared target flags (`--rpc`/`--config`/`--timeout`, via `addTargetFlags`); `resolvePlan` (validated `checkPlan`: RPCs, timeout, threshold, webhooks, alert settings); `runRound` (one concurrent round → `roundReport` with results, lags and statuses in config order).
- `lag.go` — groups successful results by chain ID; `lag = highest observed block - endpoint block`; `lag > threshold` → `LAGGING`.
- `output.go` — `--output table|list` (`outputFormat` is a pflag value) and `printTable` (tabwriter; errors listed below the table; optional status colors).
- `watch.go` — `watch` command: `--interval` (≥1s, measured start to start), `--count`, `--metrics-addr`, `--api-addr`, `--output` (default `table`). `watcher` has injectable `checkRPC`, `now` and `wait` so tests run without real delays.
- `view.go` — how rounds are shown: `appendView` (each round below the last: logs, pipes, `--output list`) or `liveView` (one table redrawn in place with ANSI cursor-up, plus recent changes and last alert). `liveScreen` does the redraw.
- `terminal_windows.go` / `terminal_other.go` — `ansiTerminal(f)`: live mode only on a real terminal. Windows turns on VT processing through `SetConsoleMode` (syscall, no x/sys dependency). `NO_COLOR` disables colors.
- `metrics.go` — hand-written Prometheus text format at `/metrics` (`metricsStore`).
- `api.go` — read-only JSON REST API for `--api-addr` (`apiStore`): `/api/v1/status`, `/api/v1/rpcs/{name}`, `/healthz`.
- `server.go` — `startHTTPServer`, used by metrics and the API; equal `--metrics-addr` and `--api-addr` share one server.
- `alert.go` — webhook alerts: `alertTracker` (confirmation rounds, reminders, change detection), payload formats (`json`, `slack`, `discord`), `sendAlerts` (concurrent, 10s timeout, no retries).
- Shell completion is Cobra's `completion` command. Files are suggested only for `--config`; test suggestions by running `__complete` (`TestCompletionSuggestions`).
- `internal/config` — YAML loading and validation (`gopkg.in/yaml.v3`, `KnownFields`); reports every problem at once as a `*ValidationError`.
- `internal/rpc` — context-aware JSON-RPC client (`eth_chainId`, `eth_blockNumber`).

In the repository root:

- `Dockerfile` — multi-stage, cross-compiled, distroless and non-root. `.dockerignore` is an allowlist, so config files with API keys never enter the build context; add new source directories to both files.
- `.github/workflows/docker.yml` — publishes the multi-platform image to `ghcr.io/arjunychauhan/chainpulse` with the workflow's own token; called by `release.yml` after a release, or run by hand for an existing tag.
- `compose.yaml` — runs `watch` with metrics and the API on `127.0.0.1:9184`.

## Behaviour to preserve

- Statuses: `HEALTHY`, `LAGGING`, `FAILED`. Failed RPCs are excluded from the lag reference. Single-RPC mode (`--rpc`) has no lag analysis.
- Exit codes: `0` only when every RPC is healthy (for `watch`: in the last completed round); `1` for any failure, lag, command error, or `watch` stopped before any round completed. Scripts and CI depend on this.
- Config: `timeout` defaults to `10s`, must have a unit, be > 0 and ≤ `10m`; `block_lag_threshold` defaults to `3`, and an explicit `0` must stay distinct from "unset"; `rpcs` non-empty, each with a unique, non-empty `name` and an http(s) `url`; `webhooks[]` need a unique `name`, an http(s) `url` and `format` `json` (default), `slack` or `discord`; `alert_confirm_rounds` 1–100 (default 1); `alert_repeat_interval` 0 (off) or ≥ `1m`. Unknown keys are rejected.
- **URLs are secrets.** RPC and webhook URLs often carry API keys or tokens. They must never appear in errors, terminal output, metrics labels, API responses or alert payloads. `internal/rpc` strips the URL from `*url.Error` (`redactURL`); validation errors name the field, not the value. Labels and titles use RPC names, and `--rpc` mode shows `--rpc`, not the URL. Add a leak test for any new error path.
- Alerts compare against the status last alerted on, not the previous round. A first HEALTHY status is recorded without an alert or confirmation. `check` never alerts.
- Live mode is only for terminals: redirected output must stay plain appended text, with no escape codes.
- Different chain IDs are analyzed separately. The highest observed block is a reference, not the canonical head (no quorum). Don't claim otherwise in docs or output.

## Verify a change (same gates as `.github/workflows/ci.yml`)

Run these before calling work done; CI fails on any of them:

```bash
gofmt -l $(git ls-files '*.go')          # must print nothing
go mod tidy && git diff --exit-code -- go.mod go.sum
go vet ./...
go test ./...
go test -race ./...
go build -o chainpulse ./cmd/chainpulse
docker build -t chainpulse .             # needs Docker running
```

Windows notes for this checkout:

- `core.autocrlf=true`, so working files have CRLF and `gofmt -l` lists every file. Check LF content instead: `tr -d '\r' < FILE | gofmt -l`. CI on Linux sees LF.
- `-race` needs cgo and gcc, which this machine doesn't have. With Docker running, use `docker run --rm -v "C:/code/chainpulse:/src:ro" -w /src golang:1.27 go test -race ./...` (in Git Bash, set `MSYS_NO_PATHCONV=1` first). CI runs it too.
- Vet the other platforms too, because of the build-tagged terminal files: `GOOS=linux go vet ./...` and `GOOS=darwin go vet ./...`.
- `httptest` handlers that block on `r.Context().Done()` can hang `server.Close()` on Windows. Also release them with a channel that the test closes.

## Running it

```bash
go run ./cmd/chainpulse check --rpc https://your-rpc-endpoint --timeout 10s
go run ./cmd/chainpulse check --config chainpulse.yaml --output table
go run ./cmd/chainpulse watch --config chainpulse.yaml --interval 30s
go run ./cmd/chainpulse watch --config chainpulse.yaml --metrics-addr 127.0.0.1:9184
go run ./cmd/chainpulse version
```

Live checks need network access to real RPC endpoints. Prefer unit tests to verify logic:

- `internal/rpc` tests use `httptest` servers; follow that pattern for new RPC tests.
- `watch` tests use `fakeWatch` (scripted block numbers per round, fake clock). Set `w.live = true` to test the live view, and use `lastFrame`/`stripANSI` to read its output.
- Webhook tests use `newWebhookReceiver`. Alert logic tests use `alertSequence`.

Live mode can't be seen through a piped shell. Ask the user to try it in a real terminal. Never put real provider URLs containing API keys, or real webhook URLs, in committed files.

## Conventions

- Tests sit beside code (`*_test.go`). Add or update tests with every behaviour change, including CLI help and flag text (`main_test.go`).
- Keep the README in sync when flags, config options, metrics, alert payloads, statuses, exit codes or the project structure change.
- Releases are cut by pushing a `v*` tag (`.github/workflows/release.yml`); README install links reference the current release version.
- Work on a branch and open a PR into `main`; commit messages use conventional prefixes (`feat:`, `fix:`, `docs:`). Keep unrelated changes in separate commits, and stage files by name, not with `git add .`.
- The user may ask for changes to be left uncommitted. Then give them the commit commands instead of running them.
