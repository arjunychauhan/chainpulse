package main

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

// runCLI runs the chainpulse command tree with a fake RPC checker and returns
// the exit code and captured output.
func runCLI(t *testing.T, checkRPC RPCCheckFunc, args ...string) (int, string, string) {
	t.Helper()

	var stdout, stderr bytes.Buffer
	code := execute(newRootCmd(checkRPC), args, &stdout, &stderr)

	return code, stdout.String(), stderr.String()
}

// noRPCCalls fails the test if a command performs an RPC check.
func noRPCCalls(t *testing.T) RPCCheckFunc {
	return func(string, time.Duration, string) (*SuccessResult, error) {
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

func TestRootHelpDoesNotListCompletion(t *testing.T) {
	_, stdout, _ := runCLI(t, noRPCCalls(t), "--help")

	if strings.Contains(stdout, "completion") {
		t.Errorf("completion command should be disabled:\n%s", stdout)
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

	code := execute(newRootCmd(noRPCCalls(t)), nil, &stdout, &stderr)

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
