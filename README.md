# ChainPulse

A lightweight Go CLI for monitoring and troubleshooting EVM-compatible blockchain RPC endpoints.

ChainPulse checks RPC availability, chain IDs, block heights, response latency, and block lag across multiple endpoints.

## Features

- **RPC health checks** — verify that EVM JSON-RPC endpoints respond successfully.
- **Multi-RPC checks** — check multiple endpoints concurrently using a YAML configuration file.
- **Block lag detection** — compare block heights between endpoints belonging to the same chain.
- **Configurable lag threshold** — set the maximum acceptable block lag, defaulting to 3 blocks.
- **Continuous monitoring** — `chainpulse watch` re-runs the checks on an interval and updates a live, colored table in place, with a list of recent status changes.
- **Prometheus metrics** — `chainpulse watch --metrics-addr :9184` serves the latest results at `/metrics` for Prometheus to scrape.
- **REST API** — `chainpulse watch --api-addr 127.0.0.1:8080` serves the latest results as JSON.
- **Webhook alerts** — `watch` posts to Slack, Discord or any JSON webhook when an RPC's status changes.
- **Docker support** — a small, non-root image and a ready-to-use `compose.yaml`.
- **Shell completion** — for Bash, Zsh, fish and PowerShell.
- **Table or list output** — `--output table` for one row per RPC, `--output list` for full detail.
- **Latency measurement** — measure chain ID and block number request latency.
- **Timeout support** — use context-aware RPC requests with configurable timeouts.
- **Failure handling** — distinguish RPC failures from endpoints that are lagging.
- **CI-friendly exit codes** — exit `1` when any RPC fails or lags, so checks can gate scripts and pipelines.
- **Built-in help and version commands** — `chainpulse help`, `chainpulse check --help`, `chainpulse watch --help`, and `chainpulse version`.
- **Prebuilt release binaries** — Linux, macOS, and Windows archives with SHA-256 checksums.
- **Unit tests** — test RPC behavior, configuration, concurrency, and lag analysis.

## Requirements

- Go 1.27.1 or compatible toolchain for the version specified in `go.mod`.
- Access to EVM-compatible JSON-RPC endpoints.

## Installation

### Option 1: Download a prebuilt binary (recommended)

Download the archive for your operating system and architecture from the [ChainPulse v0.6.0 release page](https://github.com/arjunychauhan/chainpulse/releases/tag/v0.6.0).

| Platform            | Download                                |
| ------------------- | --------------------------------------- |
| Linux x86-64        | `chainpulse_v0.6.0_linux_amd64.tar.gz`  |
| Linux ARM64         | `chainpulse_v0.6.0_linux_arm64.tar.gz`  |
| macOS Intel         | `chainpulse_v0.6.0_darwin_amd64.tar.gz` |
| macOS Apple Silicon | `chainpulse_v0.6.0_darwin_arm64.tar.gz` |
| Windows x86-64      | `chainpulse_v0.6.0_windows_amd64.zip`   |

Download `SHA256SUMS` from the same release to verify the archive's integrity.

For example, on macOS Apple Silicon:

```bash
curl -fLO https://github.com/arjunychauhan/chainpulse/releases/download/v0.6.0/chainpulse_v0.6.0_darwin_arm64.tar.gz
curl -fLO https://github.com/arjunychauhan/chainpulse/releases/download/v0.6.0/SHA256SUMS

grep 'chainpulse_v0.6.0_darwin_arm64.tar.gz' SHA256SUMS \
  | shasum -a 256 -c -

tar -xzf chainpulse_v0.6.0_darwin_arm64.tar.gz
chmod +x chainpulse
./chainpulse version
```

Expected output:

```text
ChainPulse v0.6.0
```

### Option 2: Build from source

Requirements: Go 1.27.1 or a compatible toolchain for the version declared in `go.mod`.

```bash
git clone https://github.com/arjunychauhan/chainpulse.git
cd chainpulse
go build -o chainpulse ./cmd/chainpulse
./chainpulse version
```

A locally built executable reports `ChainPulse dev` unless a version is injected through linker flags.

### Option 3: Docker

Images for linux/amd64 and linux/arm64 are published to the GitHub Container Registry from v0.6.0 on. No login is needed:

```bash
docker run --rm ghcr.io/arjunychauhan/chainpulse:v0.6.0 check --rpc https://your-rpc-endpoint
```

The `latest` tag is the newest stable release.

To use a config file, mount it into the container. This example is for Bash; in PowerShell, put it on one line:

```bash
docker run --rm -it \
  -v "$PWD/chainpulse.yaml:/etc/chainpulse/chainpulse.yaml:ro" \
  ghcr.io/arjunychauhan/chainpulse:v0.6.0 watch --config /etc/chainpulse/chainpulse.yaml
```

`-it` gives `watch` a terminal, so it updates the table in place. Without it, rounds are appended, which suits `docker logs`.

To build the image yourself, run `docker build -t chainpulse .` in a clone of the repository.

To keep ChainPulse running in the background, use Compose from a clone. It builds the image and uses the `chainpulse.yaml` in the current directory:

```bash
docker compose up -d --build
docker compose logs -f
docker compose down
```

[`compose.yaml`](compose.yaml) serves both Prometheus metrics and the REST API at `http://127.0.0.1:9184`.

- The image contains only the binary and CA certificates, with no shell. It runs as UID `65532`, so on Linux the mounted config file must be readable by that user.
- Config files are never copied into the image, because they can contain API keys.
- Inside a container, `127.0.0.1` is the container itself. Use `--metrics-addr :9184` or `--api-addr :9184` there, and limit access where you publish the port, as `compose.yaml` does.
- To check a node running on the host with Docker Desktop, use `http://host.docker.internal:8545` rather than `localhost`.
- To set the version that `chainpulse version` reports, add `--build-arg VERSION=v0.6.0` to `docker build`.

### Shell completion

`chainpulse completion SHELL` prints a completion script for commands, flags, `--output` values and YAML config files. `chainpulse` must be on your `PATH`. To load it in the current session:

```bash
source <(chainpulse completion bash)     # Bash; needs the bash-completion package
source <(chainpulse completion zsh)      # Zsh
chainpulse completion fish | source      # fish
```

```powershell
chainpulse completion powershell | Out-String | Invoke-Expression
```

To load it in every session, add that line to your shell's startup file (`$PROFILE` in PowerShell). `chainpulse completion SHELL --help` has more options.

## Usage

### Commands

| Command                    | Description                                 |
| -------------------------- | ------------------------------------------- |
| `chainpulse check [flags]` | Check one or more EVM RPC endpoints         |
| `chainpulse watch [flags]` | Check EVM RPC endpoints repeatedly until stopped |
| `chainpulse completion SHELL` | Print a completion script for `bash`, `zsh`, `fish` or `powershell` |
| `chainpulse version`       | Print the ChainPulse version (also `--version`, `-v`) |
| `chainpulse help`          | Show the help message (also `--help`, `-h`) |

Running `chainpulse` with no command prints the help message and exits with code `1`. An unknown command prints an error and the help message, and also exits with code `1`.

### `check` flags

| Flag           | Description                           | Default |
| -------------- | ------------------------------------- | ------- |
| `--rpc`        | EVM JSON-RPC endpoint URL to check    | —       |
| `--config`     | Path to a ChainPulse YAML config file | —       |
| `--timeout`    | RPC request timeout (single-RPC mode) | `10s`   |
| `--output`     | Output format: `list` or `table`      | `list`  |
| `--help`, `-h` | Show `check` usage                    | —       |

Exactly one of `--rpc` or `--config` is required; they cannot be used together. `--timeout` must be greater than zero. In config mode the timeout comes from the config file, and `--timeout` is not used.

### Check a single RPC endpoint

```bash
go run ./cmd/chainpulse check \
  --rpc https://your-rpc-endpoint \
  --timeout 10s
```

Example output:

```text
RPC:  No name
Chain ID:  8453
Block Number:  51902461
Chain Latency:  20ms
Block Latency:  15ms
Total Latency:  35ms
```

The values above are illustrative.

Single-RPC mode does not perform lag analysis, so it prints no `Lag` or `Status` lines on success. It exits with `0` if the endpoint responds and `1` if the request fails.

### Check multiple RPC endpoints

Create a `chainpulse.yaml` configuration file:

```yaml
timeout: 5s
block_lag_threshold: 3

rpcs:
  - name: ethereum
    url: https://your-primary-ethereum-rpc

  - name: ethereum-backup
    url: https://your-backup-ethereum-rpc
```

Run the checks:

```bash
go run ./cmd/chainpulse check --config chainpulse.yaml
```

ChainPulse checks the configured RPCs concurrently and prints the results in configuration order.

Example output:

```text
RPC:  ethereum
Chain ID:  1
Block Number:  21500000
Chain Latency:  42ms
Block Latency:  38ms
Total Latency:  80ms
Lag: 0
Status: HEALTHY
------------------------------------------
RPC: ethereum-backup
Status: FAILED
Error: context deadline exceeded
------------------------------------------
```

The values above are illustrative.

### Configuration options

| Option                | Description                                   | Default               |
| --------------------- | --------------------------------------------- | --------------------- |
| `timeout`             | Timeout for each RPC check, such as `5s`      | `10s`                 |
| `block_lag_threshold` | Maximum acceptable block lag, in blocks       | `3`                   |
| `rpcs`                | List of RPC endpoints to check                | At least one required |
| `rpcs[].name`         | Unique name for an endpoint                   | Required              |
| `rpcs[].url`          | Endpoint URL, using `http` or `https`         | Required              |
| `webhooks`            | Webhooks that `watch` alerts on status changes | None                 |
| `webhooks[].name`     | Unique name for a webhook                     | Required              |
| `webhooks[].url`      | Webhook URL, using `http` or `https`          | Required              |
| `webhooks[].format`   | `json`, `slack` or `discord`                  | `json`                |
| `alert_confirm_rounds` | Rounds in a row a new status must hold before `watch` alerts on it, `1` to `100` | `1` |
| `alert_repeat_interval` | How often to repeat the alert while an RPC stays unhealthy, such as `30m`; `0` turns reminders off | `0` |

The lag threshold is measured in blocks. A threshold of `3` means that an endpoint may be up to three blocks behind the highest block reported by successful endpoints on the same chain and still be considered healthy. An explicit threshold of `0` is supported.

### Configuration validation

ChainPulse validates the whole file before checking any RPC, and reports every problem it finds at once:

- `timeout` must be a duration with a unit, such as `5s` or `500ms`, greater than zero and at most `10m`. A bare number such as `5` is rejected rather than read as nanoseconds.
- `block_lag_threshold` must be a whole number of blocks, `0` or greater.
- `rpcs` must list at least one endpoint. Each needs a non-empty `name`, unique within the file, and a `url` that uses `http` or `https` and includes a host. Leading and trailing spaces are ignored.
- Each entry in `webhooks` needs a non-empty `name`, unique among webhooks, a `url` that uses `http` or `https` and includes a host, and a `format` of `json`, `slack` or `discord` if one is given.
- `alert_confirm_rounds` must be a whole number from `1` to `100`. `alert_repeat_interval` must be a duration with a unit, either `0` or at least `1m`.
- Unknown options, such as a misspelled `block_lag_treshold`, are rejected.

Error messages never include RPC or webhook URLs, which often contain API keys or tokens. This also applies to errors from failed requests, such as an unreachable host, which name the host but not the full URL. For example:

```text
Error: loading config: chainpulse.yaml: invalid configuration:
  - timeout must be greater than zero
  - rpcs[0] (ethereum): url must use http or https, got "wss"
  - rpcs[1] (ethereum): duplicate name, also used by rpcs[0]
Run 'chainpulse check --help' for usage.
```

The `--rpc` flag is validated the same way. `--timeout` applies only to `--rpc`; with `--config`, ChainPulse prints a warning and uses the timeout from the file.

### Watch RPC endpoints continuously

`watch` runs the same checks as `check`, once per interval, until you press Ctrl+C:

```bash
go run ./cmd/chainpulse watch --config chainpulse.yaml --interval 30s
```

It accepts every `check` flag (`--rpc`, `--config`, `--timeout`, `--output`, with the same rules), plus:

| Flag             | Description                                                    | Default |
| ---------------- | -------------------------------------------------------------- | ------- |
| `--interval`     | Time between the starts of two rounds of checks; at least `1s` | `30s`   |
| `--count`        | Number of rounds to run; `0` runs until interrupted            | `0`     |
| `--output`       | Output format: `table` or `list`                               | `table` |
| `--metrics-addr` | Serve Prometheus metrics at this address, such as `:9184`      | off     |
| `--api-addr`     | Serve the JSON REST API at this address, such as `127.0.0.1:8080` | off |

In a terminal, `watch` shows a single table and updates it in place after every round, instead of printing a new table each time:

```text
ChainPulse watch  chainpulse.yaml  every 30s  (Ctrl+C to stop)
Round 12 at 10:05:30  |  next round at 10:06:00

RPC              STATUS   CHAIN  BLOCK     LAG  LATENCY
ethereum         HEALTHY  1      21000013  0    142ms
ethereum-backup  LAGGING  1      21000000  13   587ms
archive          FAILED   -      -         -    -
Errors:
  archive: context deadline exceeded

Summary: 1 healthy, 1 lagging, 1 failed

Recent changes:
  10:05:00  round 11  archive: HEALTHY -> FAILED
  10:05:30  round 12  ethereum-backup: HEALTHY -> LAGGING
```

The values above are illustrative. Statuses are colored green, yellow and red; set `NO_COLOR=1` to turn colors off. The title line shows `checking round N...` while a round is running. The last 10 status changes are kept on screen, and the final table stays visible after you stop `watch`.

`LATENCY` is the combined time of the `eth_chainId` and `eth_blockNumber` requests. `LAG` shows `-` in single-RPC mode, where there is nothing to compare against. With `--rpc`, the title shows `--rpc` rather than the URL, which can contain an API key.

When output is redirected to a file or pipe, or with `--output list`, each round is printed below the previous one instead, so it can be logged:

```text
=== Round 2 at 2026-12-09T10:00:30Z ===
RPC              STATUS   CHAIN  BLOCK     LAG  LATENCY
ethereum         HEALTHY  1      21000013  0    142ms
ethereum-backup  LAGGING  1      21000000  13   587ms
Summary: 1 healthy, 1 lagging, 0 failed
Changes:
  ethereum-backup: HEALTHY -> LAGGING
```

`--output list` prints the same per-RPC detail as `check` in place of the table.

Intervals are measured from the start of one round to the start of the next. If a round takes longer than the interval, the next round starts as soon as it finishes. Pressing Ctrl+C cancels any requests in flight, discards the unfinished round, and prints `Stopped.` to stderr; pressing it a second time ends ChainPulse immediately.

`watch` reads the config file once, when it starts. Restart it to pick up changes.

### Webhook alerts

List webhooks in the config file and `watch` posts an alert to each of them whenever an RPC's status changes, such as `HEALTHY -> LAGGING` or `FAILED -> HEALTHY`:

```yaml
webhooks:
  - name: ops-slack
    url: https://hooks.slack.com/services/T000/B000/XXXX
    format: slack
  - name: ops-discord
    url: https://discord.com/api/webhooks/0000/XXXX
    format: discord
  - name: pager
    url: https://alerts.example.com/chainpulse
    # format: json is the default
```

When an alert is sent:

- After the first round, for every RPC that is not healthy, so a problem that exists when `watch` starts is not missed.
- After every later round in which at least one RPC's status changed. An RPC that stays `LAGGING` or `FAILED` is not alerted on again, unless reminders are on (see below).
- All changes in a round go into one request per webhook. Webhooks are sent to concurrently, each with a 10-second timeout and no retries.
- `check` never sends alerts, and `watch --rpc` has no config file, so it has no webhooks.

#### Flapping and reminders

An endpoint whose lag hovers around `block_lag_threshold` can flip between `HEALTHY` and `LAGGING` every round. Two options keep alerts useful:

```yaml
alert_confirm_rounds: 3      # alert only on a status that holds for 3 rounds in a row
alert_repeat_interval: 30m   # remind every 30 minutes while an RPC stays unhealthy
```

- With `alert_confirm_rounds: N`, a new status is alerted on in its Nth round in a row. Changes are compared with the status last alerted on, not the previous round, so `HEALTHY -> LAGGING -> HEALTHY` within fewer than N rounds sends nothing. Recoveries need N rounds too. An RPC's first healthy round counts as its starting point straight away, because recording it sends nothing.
- With `alert_repeat_interval`, an RPC that stays `LAGGING` or `FAILED` is alerted on again each time the interval has passed since its last alert. `HEALTHY` RPCs never get reminders. Reminders are checked once per round, so they arrive at the first round after the interval.
- The table's `Recent changes` list still shows every change as it happens; these options only affect alerts.

`slack` and `discord` send a chat message:

```text
ChainPulse round 12: 1 healthy, 1 lagging, 1 failed
• ethereum-backup: HEALTHY -> LAGGING (13 blocks behind)
• archive: still FAILED for 1h30m (context deadline exceeded)
```

`json` sends a JSON event to any HTTP endpoint:

```json
{
  "source": "chainpulse",
  "time": "2026-12-09T10:05:30Z",
  "round": 12,
  "summary": { "healthy": 1, "lagging": 1, "failed": 0 },
  "changes": [
    {
      "rpc": "ethereum-backup",
      "previous_status": "HEALTHY",
      "status": "LAGGING",
      "since": "2026-12-09T10:04:30Z",
      "chain_id": 1,
      "block_number": 21000000,
      "lag": 13
    }
  ]
}
```

`previous_status` is the status last alerted on; it is left out for an RPC that is unhealthy from the start. `since` is when the RPC's current status began, which with `alert_confirm_rounds` is earlier than the alert. Reminders have `"reminder": true`, and `previous_status` equal to `status`. `chain_id` and `block_number` are left out for a failed RPC, which has an `error` instead, and `lag` is left out in single-RPC mode. Requests are `POST`s with `Content-Type: application/json` and `User-Agent: ChainPulse/VERSION`; any `2xx` response counts as delivered.

The outcome of each alert is shown below the table, for example `Last alert: 10:05:30  round 12  sent to ops-slack; failed for pager (HTTP 502)`. Alerts that fail are not retried, but they are counted in `chainpulse_alerts_total`. Webhook URLs are secrets: keep the config file out of version control when it contains them.

### Prometheus metrics

With `--metrics-addr`, `watch` serves the results of the latest completed round in the Prometheus text format at `http://ADDR/metrics`:

```bash
go run ./cmd/chainpulse watch --config chainpulse.yaml --metrics-addr :9184
```

| Metric                                    | Type    | Description                                                              |
| ----------------------------------------- | ------- | ------------------------------------------------------------------------ |
| `chainpulse_rounds_total`                 | counter | Rounds of checks completed                                               |
| `chainpulse_alerts_total{webhook,result}` | counter | Alerts sent to each webhook, with `result` `sent` or `failed` (only with webhooks) |
| `chainpulse_last_round_timestamp_seconds` | gauge   | Unix time at which the latest completed round started                    |
| `chainpulse_rpc_up{rpc}`                  | gauge   | `1` if the RPC answered in the latest round, `0` if it failed            |
| `chainpulse_rpc_status{rpc,status}`       | gauge   | `1` for the RPC's current status (`HEALTHY`, `LAGGING`, `FAILED`), `0` for the others |
| `chainpulse_rpc_chain_id{rpc}`            | gauge   | Chain ID reported by the RPC                                             |
| `chainpulse_rpc_block_number{rpc}`        | gauge   | Latest block number reported by the RPC                                  |
| `chainpulse_rpc_block_lag{rpc}`           | gauge   | Blocks behind the highest block observed on the same chain (config mode) |
| `chainpulse_rpc_latency_seconds{rpc}`     | gauge   | Combined latency of the `eth_chainId` and `eth_blockNumber` requests     |

The `rpc` label is the RPC's name from the config file (`No name` with `--rpc`). URLs are never exposed, because they can contain API keys. Per-RPC metrics appear after the first round completes. Block, lag and latency metrics are left out for an RPC that failed in the latest round, so stale values are not reported as current.

A Prometheus scrape config:

```yaml
scrape_configs:
  - job_name: chainpulse
    static_configs:
      - targets: ["localhost:9184"]
```

An example alert for an endpoint that has not been healthy for five minutes:

```yaml
- alert: RPCUnhealthy
  expr: chainpulse_rpc_status{status="HEALTHY"} == 0
  for: 5m
```

`:9184` listens on every network interface; use `127.0.0.1:9184` to accept scrapes from the local machine only. If the address cannot be used, `watch` exits with an error before running any checks.

### REST API

With `--api-addr`, `watch` serves the results of the latest completed round as JSON:

```bash
go run ./cmd/chainpulse watch --config chainpulse.yaml --api-addr 127.0.0.1:8080
curl http://127.0.0.1:8080/api/v1/status
```

| Endpoint                  | Description                                                          |
| ------------------------- | -------------------------------------------------------------------- |
| `GET /api/v1/status`      | Every RPC in the latest round, with a summary                        |
| `GET /api/v1/rpcs/{name}` | One RPC by its config name, URL-encoded if needed; `404` if unknown  |
| `GET /healthz`            | `200` while ChainPulse is running, whatever the state of the RPCs    |

```json
{
  "round": 12,
  "checked_at": "2026-12-09T10:05:30Z",
  "interval_seconds": 30,
  "healthy": false,
  "summary": { "healthy": 1, "lagging": 0, "failed": 1 },
  "rpcs": [
    {
      "name": "ethereum",
      "status": "HEALTHY",
      "chain_id": 1,
      "block_number": 21000013,
      "lag": 0,
      "latency_ms": 142.318
    },
    { "name": "archive", "status": "FAILED", "error": "context deadline exceeded" }
  ]
}
```

`/api/v1/rpcs/{name}` returns the same `round`, `checked_at` and `interval_seconds`, with a single `rpc` object. A failed RPC has an `error` instead of chain, block, lag and latency, and `lag` is left out with `--rpc`.

- Until the first round completes, the `/api/v1` endpoints answer `503`. After that, `/api/v1/status` answers `200` even when RPCs are unhealthy; read `healthy` to tell.
- Requests never trigger checks; they return the latest round. `checked_at` is when that round started.
- The API is read-only and has no authentication. RPC URLs are never included, but names, block data and error messages are, so prefer `127.0.0.1` unless the network is trusted. `:8080` listens on every interface.
- `--api-addr` and `--metrics-addr` can be given the same address to serve both from one port.

## Block lag detection

ChainPulse groups successful RPC results by chain ID. For each chain, it finds the highest observed block number and calculates each endpoint's lag:

```text
lag = highest observed block - endpoint block number
```

For example, with a threshold of `3`:

| RPC     | Block | Lag | Status    |
| ------- | ----: | --: | --------- |
| `eth-a` |   100 |   0 | `HEALTHY` |
| `eth-b` |    98 |   2 | `HEALTHY` |
| `eth-c` |    96 |   4 | `LAGGING` |

RPCs on different chain IDs are analyzed separately.

**Important limitation:** the highest observed block is a comparison reference, not proof of the canonical chain head. An endpoint reporting an anomalously high block can distort the comparison. ChainPulse's current lag calculation does not implement quorum-based or canonical-head verification.

## Statuses and exit codes

### RPC statuses

| Status    | Meaning                                                               |
| --------- | --------------------------------------------------------------------- |
| `HEALTHY` | RPC check succeeded and block lag is within the configured threshold. |
| `LAGGING` | RPC check succeeded, but block lag exceeds the threshold.             |
| `FAILED`  | The RPC request failed.                                               |

### Exit codes

| Code | Meaning                                                                          |
| ---: | -------------------------------------------------------------------------------- |
|  `0` | All checked RPCs are healthy.                                                    |
|  `1` | At least one RPC failed, an RPC is lagging, or the command encountered an error. |

These exit codes make ChainPulse suitable for basic shell scripts and CI checks.

For `watch`, the exit code describes the last completed round: `0` if every RPC was healthy in it, `1` if any RPC failed or was lagging. `watch` also exits with `1` if it is stopped before any round completes. With `--count 1`, `watch` behaves like `check` with a round header and summary.

## Development

Run all tests:

```bash
go test ./...
```

Run tests with the race detector:

```bash
go test -race ./...
```

Run static analysis:

```bash
go vet ./...
```

Check RPC package coverage:

```bash
go test -cover ./internal/rpc
```

Build the CLI:

```bash
go build ./cmd/chainpulse
```

Build with an injected version string, as the release workflow does:

```bash
go build -trimpath -ldflags="-s -w -X main.version=v0.6.0" -o chainpulse ./cmd/chainpulse
```

## Continuous integration and releases

The **CI** workflow (`.github/workflows/ci.yml`) runs on pushes and pull requests to `main`. It fails if any of these checks fail:

1. `gofmt` reports unformatted Go files.
2. `go mod tidy` changes `go.mod` or `go.sum`.
3. `go vet ./...`
4. `go test ./...`
5. `go test -race ./...`
6. `go build ./cmd/chainpulse`
7. The Docker image builds and runs.

Run the same checks locally before opening a pull request:

```bash
gofmt -l $(git ls-files '*.go')
go mod tidy && git diff --exit-code -- go.mod go.sum
go vet ./...
go test ./...
go test -race ./...
go build -o chainpulse ./cmd/chainpulse
```

The **Release** workflow (`.github/workflows/release.yml`) runs when a `v*` tag is pushed. It tests the code, builds binaries for linux/amd64, linux/arm64, darwin/amd64, darwin/arm64, and windows/amd64 with the tag injected as the version, generates `SHA256SUMS`, and publishes a GitHub release with generated notes. It then calls the **Docker image** workflow (`.github/workflows/docker.yml`), which publishes `ghcr.io/arjunychauhan/chainpulse`. To publish the image for an existing tag, run that workflow by hand from the repository's **Actions** tab.

```bash
git tag v0.7.0
git push origin v0.7.0
```

## Project structure

```text
chainpulse/
├── .github/
│   └── workflows/
│       ├── ci.yml
│       ├── docker.yml
│       └── release.yml
├── cmd/
│   └── chainpulse/
│       ├── main.go
│       ├── main_test.go
│       ├── root.go
│       ├── version.go
│       ├── version_test.go
│       ├── alert.go
│       ├── alert_test.go
│       ├── api.go
│       ├── api_test.go
│       ├── check.go
│       ├── check_test.go
│       ├── lag.go
│       ├── lag_test.go
│       ├── metrics.go
│       ├── metrics_test.go
│       ├── output.go
│       ├── output_test.go
│       ├── server.go
│       ├── terminal_other.go
│       ├── terminal_windows.go
│       ├── view.go
│       ├── view_test.go
│       ├── watch.go
│       └── watch_test.go
├── internal/
│   ├── config/
│   │   ├── config.go
│   │   └── config_test.go
│   └── rpc/
│       ├── client.go
│       └── client_test.go
├── .dockerignore
├── chainpulse.yaml
├── compose.yaml
├── Dockerfile
├── go.mod
├── go.sum
└── README.md
```

## Roadmap

- [x] Multiple RPC endpoint checks
- [x] Block height and block lag detection
- [x] Response latency measurement
- [x] Continuous RPC health monitoring
- [x] Prometheus metrics
- [x] Webhook alerts
- [x] REST API
- [x] Docker support
- [x] Shell completion
- [x] Production release binaries

## Why ChainPulse?

Blockchain applications depend on reliable RPC infrastructure. An endpoint being reachable does not necessarily mean it is synchronized or responsive enough for an application.

ChainPulse provides a lightweight foundation for checking RPC availability, latency, and relative block synchronization from the command line.

## License

A license has not yet been selected. Until one is added, don't assume that the repository grants permission to redistribute or modify the software.
