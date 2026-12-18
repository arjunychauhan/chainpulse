package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// runCLI runs the chainpulse command tree with a fake RPC checker and returns
// the exit code and captured output.
func runCLI(t *testing.T, checkRPC RPCCheckFunc, args ...string) (int, string, string) {
	t.Helper()

	var stdout, stderr bytes.Buffer
	code := execute(context.Background(), newRootCmd(checkRPC), args, &stdout, &stderr)

	return code, stdout.String(), stderr.String()
}

// noRPCCalls fails the test if a command performs an RPC check.
func noRPCCalls(t *testing.T) RPCCheckFunc {
	return func(context.Context, string, time.Duration, string) (*SuccessResult, error) {
		t.Error("unexpected RPC check")
		return nil, nil
	}
}

func TestRootHelp(t *testing.T) {
	for _, args := range [][]string{{"help"}, {"--help"}, {"-h"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, stdout, stderr := runCLI(t, noRPCCalls(t), args...)

			if code != 0 {
				t.Errorf("exit code = %d, want 0", code)
			}

			for _, want := range []string{
				"ChainPulse - EVM RPC monitoring CLI",
				"Usage:",
				"Available Commands:",
				"check",
				"watch",
				"version",
			} {
				if !strings.Contains(stdout, want) {
					t.Errorf("help output missing %q:\n%s", want, stdout)
				}
			}

			if stderr != "" {
				t.Errorf("expected empty stderr, got %q", stderr)
			}
		})
	}
}

func TestCompletionScripts(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		t.Run(shell, func(t *testing.T) {
			code, stdout, stderr := runCLI(t, noRPCCalls(t), "completion", shell)

			if code != 0 || stderr != "" {
				t.Errorf("exit code = %d, stderr %q", code, stderr)
			}
			assertContains(t, stdout, "for chainpulse", "__complete")
		})
	}
}

func TestCompletionSuggestions(t *testing.T) {
	// The last line is the directive: 4 means no file names, 8 means only
	// files with the listed extensions.
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{"commands", []string{""}, []string{"check\t", "watch\t", "version\t", "completion\t", ":4\n"}},
		{"output values", []string{"watch", "--output", ""}, []string{"table\t", "list\t", ":4\n"}},
		{"config files", []string{"check", "--config", ""}, []string{"yaml\nyml\n:8\n"}},
		{"no files for rpc", []string{"check", "--rpc", ""}, []string{":4\n"}},
		{"no files as arguments", []string{"version", ""}, []string{":4\n"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, _ := runCLI(t, noRPCCalls(t), append([]string{"__complete"}, tt.args...)...)

			if code != 0 {
				t.Errorf("exit code = %d, want 0", code)
			}
			assertContains(t, stdout, tt.want...)
		})
	}
}

func TestRootNoCommand(t *testing.T) {
	code, stdout, stderr := runCLI(t, noRPCCalls(t))

	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}

	if !strings.Contains(stdout, "Usage:") {
		t.Errorf("expected usage on stdout, got %q", stdout)
	}

	if stderr != "" {
		t.Errorf("expected empty stderr, got %q", stderr)
	}
}

func TestRootNilArgsDoesNotReadOSArgs(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := execute(context.Background(), newRootCmd(noRPCCalls(t)), nil, &stdout, &stderr)

	if code != 1 {
		t.Errorf("exit code = %d, want 1 (help for no command)", code)
	}
}

func TestRootUnknownCommand(t *testing.T) {
	code, stdout, stderr := runCLI(t, noRPCCalls(t), "unknown")

	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}

	if !strings.Contains(stderr, `unknown command "unknown"`) {
		t.Errorf("expected unknown command error on stderr, got %q", stderr)
	}

	if !strings.Contains(stderr, "Run 'chainpulse --help' for usage.") {
		t.Errorf("expected usage hint on stderr, got %q", stderr)
	}

	if stdout != "" {
		t.Errorf("expected empty stdout, got %q", stdout)
	}
}

func TestRootUnknownFlag(t *testing.T) {
	code, _, stderr := runCLI(t, noRPCCalls(t), "--bad-flag")

	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}

	if !strings.Contains(stderr, "unknown flag: --bad-flag") {
		t.Errorf("expected unknown flag error, got %q", stderr)
	}
}

func TestVersion(t *testing.T) {
	for _, args := range [][]string{{"version"}, {"--version"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, stdout, stderr := runCLI(t, noRPCCalls(t), args...)

			if code != 0 {
				t.Errorf("exit code = %d, want 0", code)
			}

			if stdout != "ChainPulse dev\n" {
				t.Errorf("stdout = %q, want %q", stdout, "ChainPulse dev\n")
			}

			if stderr != "" {
				t.Errorf("expected empty stderr, got %q", stderr)
			}
		})
	}
}

func TestVersionRejectsArguments(t *testing.T) {
	code, _, stderr := runCLI(t, noRPCCalls(t), "version", "extra")

	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}

	if !strings.Contains(stderr, "Run 'chainpulse version --help' for usage.") {
		t.Errorf("expected version usage hint, got %q", stderr)
	}
}

func TestCheckHelp(t *testing.T) {
	for _, args := range [][]string{
		{"check", "--help"},
		{"check", "-h"},
		{"help", "check"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, stdout, stderr := runCLI(t, noRPCCalls(t), args...)

			if code != 0 {
				t.Errorf("exit code = %d, want 0", code)
			}

			for _, want := range []string{
				"chainpulse check [flags]",
				"--rpc string",
				"--config string",
				"--timeout duration",
				"(default 10s)",
				"--output format",
				"(default list)",
				"Exit code 0",
			} {
				if !strings.Contains(stdout, want) {
					t.Errorf("check help missing %q:\n%s", want, stdout)
				}
			}

			if stderr != "" {
				t.Errorf("expected empty stderr, got %q", stderr)
			}
		})
	}
}

func TestCheckFlagErrors(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{
			name:    "unknown flag",
			args:    []string{"check", "--bad-flag"},
			wantErr: "unknown flag: --bad-flag",
		},
		{
			name:    "single-dash long flag",
			args:    []string{"check", "-rpc", "https://example.com"},
			wantErr: "unknown shorthand flag",
		},
		{
			name:    "missing rpc and config",
			args:    []string{"check"},
			wantErr: "[rpc config]",
		},
		{
			name:    "rpc and config together",
			args:    []string{"check", "--rpc", "https://example.com", "--config", "chainpulse.yaml"},
			wantErr: "[rpc config]",
		},
		{
			name:    "empty rpc",
			args:    []string{"check", "--rpc", ""},
			wantErr: "--rpc or --config is required",
		},
		{
			name:    "invalid timeout value",
			args:    []string{"check", "--rpc", "https://example.com", "--timeout", "soon"},
			wantErr: `invalid argument "soon" for "--timeout"`,
		},
		{
			name:    "zero timeout",
			args:    []string{"check", "--rpc", "https://example.com", "--timeout", "0s"},
			wantErr: "--timeout must be greater than zero",
		},
		{
			name:    "negative timeout",
			args:    []string{"check", "--rpc", "https://example.com", "--timeout=-1s"},
			wantErr: "--timeout must be greater than zero",
		},
		{
			name:    "timeout too long",
			args:    []string{"check", "--rpc", "https://example.com", "--timeout", "11m"},
			wantErr: "--timeout must be at most 10m0s",
		},
		{
			name:    "rpc without scheme",
			args:    []string{"check", "--rpc", "localhost:8545"},
			wantErr: "--rpc must start with http:// or https://",
		},
		{
			name:    "rpc with unsupported scheme",
			args:    []string{"check", "--rpc", "wss://rpc.example.com/secret-key"},
			wantErr: `--rpc must use http or https, got "wss"`,
		},
		{
			name: "invalid config",
			args: []string{"check", "--config", writeTestConfig(t, "timeout: 5\nrpcs:\n  - name: eth\n    url: ftp://example.com\n")},
			wantErr: "invalid configuration:\n" +
				"  - line 1: \"5\" is not a valid duration; use a value with a unit, such as 5s or 500ms",
		},
		{
			name:    "positional argument",
			args:    []string{"check", "https://example.com"},
			wantErr: `unknown command "https://example.com"`,
		},
		{
			name:    "config file not found",
			args:    []string{"check", "--config", "nonexistent-chainpulse-config.yaml"},
			wantErr: "loading config:",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runCLI(t, noRPCCalls(t), tt.args...)

			if code != 1 {
				t.Errorf("exit code = %d, want 1", code)
			}

			if !strings.Contains(stderr, tt.wantErr) {
				t.Errorf("stderr = %q, want it to contain %q", stderr, tt.wantErr)
			}

			if !strings.Contains(stderr, "Run 'chainpulse check --help' for usage.") {
				t.Errorf("expected check usage hint, got %q", stderr)
			}

			if stdout != "" {
				t.Errorf("expected empty stdout, got %q", stdout)
			}
		})
	}
}

func TestWatchHelp(t *testing.T) {
	for _, args := range [][]string{
		{"watch", "--help"},
		{"help", "watch"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, stdout, stderr := runCLI(t, noRPCCalls(t), args...)

			if code != 0 {
				t.Errorf("exit code = %d, want 0", code)
			}

			assertContains(t, stdout,
				"chainpulse watch [flags]",
				"--rpc string",
				"--config string",
				"--timeout duration",
				"--interval duration",
				"(default 30s)",
				"--count int",
				`--output format`,
				`(default table)`,
				"--metrics-addr string",
				"--api-addr string",
				"Webhooks listed in the config file",
				"Ctrl+C",
				"Exit code 0",
			)

			if stderr != "" {
				t.Errorf("expected empty stderr, got %q", stderr)
			}
		})
	}
}

func TestWatchFlagErrors(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{
			name:    "missing rpc and config",
			args:    []string{"watch"},
			wantErr: "[rpc config]",
		},
		{
			name:    "rpc and config together",
			args:    []string{"watch", "--rpc", "https://example.com", "--config", "chainpulse.yaml"},
			wantErr: "[rpc config]",
		},
		{
			name:    "interval too short",
			args:    []string{"watch", "--rpc", "https://example.com", "--interval", "500ms"},
			wantErr: "--interval must be at least 1s",
		},
		{
			name:    "invalid interval value",
			args:    []string{"watch", "--rpc", "https://example.com", "--interval", "often"},
			wantErr: `invalid argument "often" for "--interval"`,
		},
		{
			name:    "negative count",
			args:    []string{"watch", "--rpc", "https://example.com", "--count", "-1"},
			wantErr: "--count must not be negative",
		},
		{
			name:    "zero timeout",
			args:    []string{"watch", "--rpc", "https://example.com", "--timeout", "0s"},
			wantErr: "--timeout must be greater than zero",
		},
		{
			name:    "config file not found",
			args:    []string{"watch", "--config", "nonexistent-chainpulse-config.yaml"},
			wantErr: "loading config:",
		},
		{
			name:    "positional argument",
			args:    []string{"watch", "https://example.com"},
			wantErr: `unknown command "https://example.com"`,
		},
		{
			name:    "unknown output format",
			args:    []string{"watch", "--rpc", "https://example.com", "--output", "json"},
			wantErr: `invalid argument "json" for "--output" flag: must be "list" or "table"`,
		},
		{
			name:    "invalid metrics address",
			args:    []string{"watch", "--rpc", "https://example.com", "--metrics-addr", "not-an-address"},
			wantErr: "--metrics-addr:",
		},
		{
			name:    "invalid API address",
			args:    []string{"watch", "--rpc", "https://example.com", "--api-addr", "not-an-address"},
			wantErr: "--api-addr:",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runCLI(t, noRPCCalls(t), tt.args...)

			if code != 1 {
				t.Errorf("exit code = %d, want 1", code)
			}

			if !strings.Contains(stderr, tt.wantErr) {
				t.Errorf("stderr = %q, want it to contain %q", stderr, tt.wantErr)
			}

			if !strings.Contains(stderr, "Run 'chainpulse watch --help' for usage.") {
				t.Errorf("expected watch usage hint, got %q", stderr)
			}

			if stdout != "" {
				t.Errorf("expected empty stdout, got %q", stdout)
			}
		})
	}
}

func TestWatchExitCodes(t *testing.T) {
	healthy := func(_ context.Context, rpcURL string, timeout time.Duration, name string) (*SuccessResult, error) {
		return &SuccessResult{RPCName: name, ChainID: 1, BlockNumber: 100}, nil
	}

	failing := func(context.Context, string, time.Duration, string) (*SuccessResult, error) {
		return nil, errors.New("connection failed")
	}

	args := []string{"watch", "--rpc", "https://rpc.example.com", "--count", "1"}

	code, stdout, stderr := runCLI(t, healthy, args...)
	if code != 0 {
		t.Errorf("healthy: exit code = %d, want 0 (stderr %q)", code, stderr)
	}
	assertContains(t, stdout, "=== Round 1 at ", "Summary: 1 healthy, 0 lagging, 0 failed")

	code, stdout, stderr = runCLI(t, failing, args...)
	if code != 1 {
		t.Errorf("failing: exit code = %d, want 1", code)
	}
	assertContains(t, stdout,
		"RPC      STATUS  CHAIN  BLOCK  LAG  LATENCY\n",
		"No name  FAILED  -      -      -    -\n",
		"Errors:\n  No name: connection failed\n",
		"Summary: 0 healthy, 0 lagging, 1 failed",
	)
	if stderr != "" {
		t.Errorf("failing: expected empty stderr, got %q", stderr)
	}

	// --output list prints the same per-RPC blocks as check.
	code, stdout, _ = runCLI(t, failing, append(args, "--output", "list")...)
	if code != 1 {
		t.Errorf("failing, list: exit code = %d, want 1", code)
	}
	assertContains(t, stdout, "Status: FAILED", "Error: connection failed")
	assertNotContains(t, stdout, "LATENCY")
}

func TestWatchInterruptedBeforeFirstRound(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	checker := func(ctx context.Context, rpcURL string, timeout time.Duration, name string) (*SuccessResult, error) {
		return nil, ctx.Err()
	}

	var stdout, stderr bytes.Buffer
	code := execute(ctx, newRootCmd(checker), []string{"watch", "--rpc", "https://rpc.example.com"}, &stdout, &stderr)

	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}

	if stdout.String() != "" {
		t.Errorf("expected empty stdout, got %q", stdout.String())
	}

	// Only the stop notice: no error message or usage hint.
	if stderr.String() != "Stopped.\n" {
		t.Errorf("stderr = %q, want %q", stderr.String(), "Stopped.\n")
	}
}
