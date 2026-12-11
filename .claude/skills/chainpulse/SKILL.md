---
name: chainpulse
description: Work on the ChainPulse Go CLI (EVM RPC health, latency and block-lag checker). Use when changing, testing, building or running chainpulse — the check/version/help commands, chainpulse.yaml config, lag analysis, the internal/rpc client, or anything that must pass the repo's CI (gofmt, go mod tidy, vet, test, race, build).
---

# ChainPulse

Go CLI that checks EVM JSON-RPC endpoints: availability, chain ID, block height,
latency, and block lag between endpoints on the same chain. Module:
`github.com/arjunychauhan/chainpulse`, Go version from `go.mod`.

## Layout

- `cmd/chainpulse/main.go` — `run(args, stdout, stderr) int` dispatches `check`, `version`, `help` (`--help`, `-h`). No args prints help and returns 1. `version` is a `var` injected via `-ldflags "-X main.version=..."`; local builds print `ChainPulse dev`.
- `cmd/chainpulse/check.go` — `check` command: `--rpc URL --timeout D` (single) or `--config FILE` (multi, concurrent, output in config order).
- `cmd/chainpulse/lag.go` — groups successful results by chain ID; `lag = highest observed block - endpoint block`; `lag > threshold` → `LAGGING`.
- `cmd/chainpulse/root.go` — new, in-progress cobra root command (not wired in yet). Don't assume `main.go` uses cobra; check before editing.
- `internal/config` — YAML loading/validation (`gopkg.in/yaml.v3`).
- `internal/rpc` — context-aware JSON-RPC client (`eth_chainId`, `eth_blockNumber`).

## Behaviour to preserve

- Statuses: `HEALTHY`, `LAGGING`, `FAILED`. Failed RPCs are excluded from the lag reference.
- Exit codes: `0` only when every RPC is healthy; `1` for any failure, lag, or command error. Scripts and CI depend on this.
- Config: `timeout` required and > 0; `block_lag_threshold` defaults to `3`, and an explicit `0` must stay distinct from "unset"; `rpcs` non-empty; each needs a unique, non-empty `name` and non-empty `url`.
- Different chain IDs are analyzed separately. The highest observed block is a reference, not the canonical head (no quorum) — don't claim otherwise in docs or output.

## Verify a change (same gates as `.github/workflows/ci.yml`)

Run these before calling work done; CI fails on any of them:

```bash
gofmt -l $(git ls-files '*.go')          # must print nothing
go mod tidy && git diff --exit-code -- go.mod go.sum
go vet ./...
go test ./...
go test -race ./...
go build -o chainpulse ./cmd/chainpulse
```

Note: adding a dependency (e.g. cobra) means `go.mod`/`go.sum` must be tidy and committed together with the code that imports it, or the tidy check fails.

## Running it

```bash
go run ./cmd/chainpulse check --rpc https://your-rpc-endpoint --timeout 10s
go run ./cmd/chainpulse check --config chainpulse.yaml
go run ./cmd/chainpulse version
```

Live checks need network access to real RPC endpoints; prefer unit tests to verify logic (`internal/rpc` tests use `httptest` servers — follow that pattern for new RPC tests). Never put real provider URLs containing API keys in committed files.

## Conventions

- Tests sit beside code (`*_test.go`); add or update tests with every behaviour change, including CLI help/flag text (`main_test.go`, `check_test.go`).
- Keep README in sync when flags, config options, statuses, exit codes, or the project structure change.
- Releases are cut by pushing a `v*` tag (`.github/workflows/release.yml`); README install links reference the current release version.
- Work on a branch and open a PR into `main`; commit messages use conventional prefixes (`feat:`, `fix:`, `docs:`).
