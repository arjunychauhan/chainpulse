package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "chainpulse.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	return path
}

func TestLoad(t *testing.T) {
	path := writeConfig(t, `
timeout: 5s
block_lag_threshold: 3
rpcs:
  - name: New rpc
    url: https://example.com
`)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	want := Config{
		Timeout:           5 * time.Second,
		BlockLagThreshold: 3,
		RPCs:              []RPCConfig{{Name: "New rpc", URL: "https://example.com"}},
	}

	if cfg.Timeout != want.Timeout || cfg.BlockLagThreshold != want.BlockLagThreshold ||
		len(cfg.RPCs) != 1 || cfg.RPCs[0] != want.RPCs[0] {
		t.Errorf("Load() = %+v, want %+v", *cfg, want)
	}
}

func TestLoad_FileNotFound(t *testing.T) {
	_, err := Load("does-not-exist.yaml")

	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected a not-exist error, got %v", err)
	}
}

func TestLoad_ErrorIncludesPath(t *testing.T) {
	path := writeConfig(t, "rpcs: []\n")

	_, err := Load(path)
	if err == nil || !strings.HasPrefix(err.Error(), path+": ") {
		t.Fatalf("expected error prefixed with %q, got %v", path, err)
	}

	var vErr *ValidationError
	if !errors.As(err, &vErr) {
		t.Errorf("expected a *ValidationError, got %T", err)
	}
}

func TestParse_Defaults(t *testing.T) {
	cfg, err := Parse([]byte(`
rpcs:
  - name: ethereum
    url: https://example.com
`))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	if cfg.Timeout != DefaultTimeout {
		t.Errorf("Timeout = %v, want default %v", cfg.Timeout, DefaultTimeout)
	}

	if cfg.BlockLagThreshold != DefaultBlockLagThreshold {
		t.Errorf("BlockLagThreshold = %d, want default %d", cfg.BlockLagThreshold, DefaultBlockLagThreshold)
	}
}

func TestParse_ExplicitZeroThreshold(t *testing.T) {
	cfg, err := Parse([]byte(`
block_lag_threshold: 0
rpcs:
  - name: ethereum
    url: https://example.com
`))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	if cfg.BlockLagThreshold != 0 {
		t.Errorf("BlockLagThreshold = %d, want 0", cfg.BlockLagThreshold)
	}
}

func TestParse_TrimsNamesAndURLs(t *testing.T) {
	cfg, err := Parse([]byte(`
rpcs:
  - name: "  ethereum  "
    url: "  https://example.com  "
`))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	if got := cfg.RPCs[0]; got.Name != "ethereum" || got.URL != "https://example.com" {
		t.Errorf("RPC = %+v, want trimmed name and URL", got)
	}
}

func TestParse_AcceptedValues(t *testing.T) {
	tests := []struct {
		name string
		yaml string
	}{
		{"milliseconds timeout", "timeout: 500ms"},
		{"maximum timeout", "timeout: 10m"},
		{"large threshold", "block_lag_threshold: 1000"},
		{"http URL", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.yaml + `
rpcs:
  - name: a
    url: http://localhost:8545
  - name: b
    url: HTTPS://user:pass@rpc.example.com/v1/key?x=1
`))
			if err != nil {
				t.Errorf("Parse() error: %v", err)
			}
		})
	}
}

func TestParse_Errors(t *testing.T) {
	const validRPC = `
rpcs:
  - name: ethereum
    url: https://example.com
`

	tests := []struct {
		name string
		yaml string
		want []string
	}{
		{
			name: "empty file",
			yaml: "",
			want: []string{"config file is empty"},
		},
		{
			name: "comments only",
			yaml: "# nothing here\n",
			want: []string{"config file is empty"},
		},
		{
			name: "invalid YAML",
			yaml: "timeout: [invalid\nrpcs:\n  - name: test\n",
			want: []string{"invalid YAML:"},
		},
		{
			name: "top level is a list",
			yaml: "- https://example.com\n",
			want: []string{"line 1: expected a mapping of options, got a YAML seq"},
		},
		{
			name: "unknown option",
			yaml: "block_lag_treshold: 5" + validRPC,
			want: []string{`line 1: unknown option "block_lag_treshold"`},
		},
		{
			name: "unknown RPC option",
			yaml: "rpcs:\n  - name: a\n    url: https://example.com\n    uri: https://example.com\n",
			want: []string{`line 4: unknown option "uri"`},
		},
		{
			name: "rpcs is a mapping",
			yaml: "rpcs:\n  name: a\n",
			want: []string{"line 2: expected a list of RPCs, got a YAML map"},
		},
		{
			name: "RPC entry is a string",
			yaml: "rpcs:\n  - https://example.com\n",
			want: []string{"line 2: expected an RPC with name and url, got a YAML str"},
		},
		{
			name: "name is a list",
			yaml: "rpcs:\n  - name: [a]\n    url: https://example.com\n",
			want: []string{"line 2: expected a string, got a YAML seq"},
		},
		{
			name: "timeout without unit",
			yaml: "timeout: 5" + validRPC,
			want: []string{`line 1: "5" is not a valid duration; use a value with a unit, such as 5s or 500ms`},
		},
		{
			name: "timeout not a duration",
			yaml: "timeout: soon" + validRPC,
			want: []string{`line 1: "soon" is not a valid duration`},
		},
		{
			name: "zero timeout",
			yaml: "timeout: 0s" + validRPC,
			want: []string{"timeout must be greater than zero"},
		},
		{
			name: "negative timeout",
			yaml: "timeout: -1s" + validRPC,
			want: []string{"timeout must be greater than zero"},
		},
		{
			name: "timeout too long",
			yaml: "timeout: 11m" + validRPC,
			want: []string{"timeout must be at most 10m0s, got 11m0s"},
		},
		{
			name: "negative threshold",
			yaml: "block_lag_threshold: -1" + validRPC,
			want: []string{"line 1: block_lag_threshold must not be negative, got -1"},
		},
		{
			name: "fractional threshold",
			yaml: "block_lag_threshold: 2.5" + validRPC,
			want: []string{`line 1: block_lag_threshold must be a whole number of blocks, got "2.5"`},
		},
		{
			name: "string threshold",
			yaml: `block_lag_threshold: "3"` + validRPC,
			want: []string{`block_lag_threshold must be a whole number of blocks, got "3"`},
		},
		{
			name: "no RPCs",
			yaml: "timeout: 5s\n",
			want: []string{"rpcs must list at least one RPC"},
		},
		{
			name: "empty RPC list",
			yaml: "rpcs: []\n",
			want: []string{"rpcs must list at least one RPC"},
		},
		{
			name: "missing name and URL",
			yaml: "rpcs:\n  - name: \"  \"\n",
			want: []string{"rpcs[0]: name is required", "rpcs[0]: url is required"},
		},
		{
			name: "duplicate names after trimming",
			yaml: "rpcs:\n  - name: eth\n    url: https://a.example.com\n  - name: \" eth \"\n    url: https://b.example.com\n",
			want: []string{"rpcs[1] (eth): duplicate name, also used by rpcs[0]"},
		},
		{
			name: "URL without scheme",
			yaml: "rpcs:\n  - name: eth\n    url: rpc.example.com\n",
			want: []string{"rpcs[0] (eth): url must start with http:// or https://"},
		},
		{
			name: "websocket URL",
			yaml: "rpcs:\n  - name: eth\n    url: wss://rpc.example.com\n",
			want: []string{`rpcs[0] (eth): url must use http or https, got "wss"`},
		},
		{
			name: "URL without host",
			yaml: "rpcs:\n  - name: eth\n    url: https:///path\n",
			want: []string{"rpcs[0] (eth): url must include a host"},
		},
		{
			name: "unparseable URL",
			yaml: "rpcs:\n  - name: eth\n    url: \"https://exa mple.com\"\n",
			want: []string{"rpcs[0] (eth): url is not a valid URL"},
		},
		{
			name: "decoding continues after a bad value",
			yaml: "timeout: 5\nblock_lag_treshold: 2\nblock_lag_threshold: -1" + validRPC,
			want: []string{
				`line 1: "5" is not a valid duration`,
				`line 2: unknown option "block_lag_treshold"`,
				"line 3: block_lag_threshold must not be negative",
			},
		},
		{
			name: "host and port without scheme",
			yaml: "rpcs:\n  - name: eth\n    url: localhost:8545\n",
			want: []string{"rpcs[0] (eth): url must start with http:// or https://"},
		},
		{
			name: "every problem is reported",
			yaml: "timeout: 0s\nrpcs:\n  - name: a\n  - url: ftp://example.com\n",
			want: []string{
				"timeout must be greater than zero",
				"rpcs[0] (a): url is required",
				"rpcs[1]: name is required",
				`rpcs[1]: url must use http or https, got "ftp"`,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Parse([]byte(tt.yaml))
			if err == nil {
				t.Fatalf("Parse() = %+v, want error", *cfg)
			}

			var vErr *ValidationError
			if !errors.As(err, &vErr) {
				t.Fatalf("expected *ValidationError, got %T: %v", err, err)
			}

			msg := err.Error()
			for _, w := range tt.want {
				if !strings.Contains(msg, w) {
					t.Errorf("error missing %q:\n%s", w, msg)
				}
			}

			if len(tt.want) > 1 && len(vErr.Problems) != len(tt.want) {
				t.Errorf("got %d problems, want %d:\n%s", len(vErr.Problems), len(tt.want), msg)
			}

			if strings.Contains(msg, "config.raw") {
				t.Errorf("error exposes internal type names:\n%s", msg)
			}
		})
	}
}

func TestParse_ErrorsDoNotLeakURLs(t *testing.T) {
	const secret = "s3cr3t-api-key"

	for _, u := range []string{
		"wss://rpc.example.com/" + secret,
		"rpc.example.com/" + secret,
		"https://exa mple.com/" + secret,
		"https:///" + secret,
	} {
		_, err := Parse([]byte("rpcs:\n  - name: eth\n    url: \"" + u + "\"\n"))
		if err == nil {
			t.Fatalf("expected error for %q", u)
		}

		if strings.Contains(err.Error(), secret) {
			t.Errorf("error for %q leaks the URL: %v", u, err)
		}
	}
}

func TestValidationErrorFormat(t *testing.T) {
	err := &ValidationError{Problems: []string{"first", "second"}}

	want := "invalid configuration:\n  - first\n  - second"
	if err.Error() != want {
		t.Errorf("Error() = %q, want %q", err.Error(), want)
	}
}

func TestValidateRPCURL(t *testing.T) {
	valid := []string{
		"http://localhost:8545",
		"https://rpc.example.com",
		"https://rpc.example.com/v2/key",
		"http://127.0.0.1:8545",
		"http://[::1]:8545",
	}

	for _, u := range valid {
		if err := ValidateRPCURL(u); err != nil {
			t.Errorf("ValidateRPCURL(%q) = %v, want nil", u, err)
		}
	}

	invalid := []string{
		"",
		"localhost:8545",
		"ws://localhost:8546",
		"https://",
		"https://:8545",
		"://missing-scheme",
	}

	for _, u := range invalid {
		if err := ValidateRPCURL(u); err == nil {
			t.Errorf("ValidateRPCURL(%q) = nil, want error", u)
		}
	}
}

func TestParse_Webhooks(t *testing.T) {
	cfg, err := Parse([]byte(`
rpcs:
  - name: eth
    url: https://rpc.example.com
webhooks:
  - name: generic
    url: https://hooks.example.com/a
  - name: " ops "
    url: " https://hooks.slack.com/services/x "
    format: Slack
  - name: chat
    url: https://discord.com/api/webhooks/1/x
    format: discord
`))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	want := []WebhookConfig{
		{Name: "generic", URL: "https://hooks.example.com/a", Format: WebhookJSON},
		{Name: "ops", URL: "https://hooks.slack.com/services/x", Format: WebhookSlack},
		{Name: "chat", URL: "https://discord.com/api/webhooks/1/x", Format: WebhookDiscord},
	}

	if len(cfg.Webhooks) != len(want) {
		t.Fatalf("got %d webhooks, want %d", len(cfg.Webhooks), len(want))
	}

	for i := range want {
		if cfg.Webhooks[i] != want[i] {
			t.Errorf("webhooks[%d] = %+v, want %+v", i, cfg.Webhooks[i], want[i])
		}
	}
}

func TestParse_NoWebhooks(t *testing.T) {
	cfg, err := Parse([]byte("rpcs:\n  - name: eth\n    url: https://rpc.example.com\n"))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}

	if len(cfg.Webhooks) != 0 {
		t.Errorf("expected no webhooks, got %+v", cfg.Webhooks)
	}
}

func TestParse_WebhookErrors(t *testing.T) {
	const secret = "s3cr3t-hook-token"

	_, err := Parse([]byte(`
rpcs:
  - name: eth
    url: https://rpc.example.com
webhooks:
  - url: https://hooks.example.com/a
  - name: ops
  - name: ops
    url: "ftp://hooks.example.com/` + secret + `"
  - name: pager
    url: https://hooks.example.com/b
    format: teams
`))

	var vErr *ValidationError
	if !errors.As(err, &vErr) {
		t.Fatalf("expected *ValidationError, got %v", err)
	}

	msg := err.Error()
	for _, want := range []string{
		"webhooks[0]: name is required",
		"webhooks[1] (ops): url is required",
		"webhooks[2] (ops): duplicate name, also used by webhooks[1]",
		`webhooks[2] (ops): url must use http or https, got "ftp"`,
		`webhooks[3] (pager): format must be json, slack or discord, got "teams"`,
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("error missing %q:\n%s", want, msg)
		}
	}

	if len(vErr.Problems) != 5 {
		t.Errorf("got %d problems, want 5:\n%s", len(vErr.Problems), msg)
	}

	if strings.Contains(msg, secret) {
		t.Errorf("error leaks the webhook URL:\n%s", msg)
	}
}

func TestParse_WebhookWrongType(t *testing.T) {
	_, err := Parse([]byte("rpcs:\n  - name: eth\n    url: https://rpc.example.com\nwebhooks: yes\n"))
	if err == nil || !strings.Contains(err.Error(), "expected a list of webhooks") {
		t.Errorf("error = %v, want it to mention a list of webhooks", err)
	}
}

func TestParse_AlertSettings(t *testing.T) {
	const rpcs = "rpcs:\n  - name: eth\n    url: https://rpc.example.com\n"

	cfg, err := Parse([]byte(rpcs))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	if cfg.AlertConfirmRounds != 1 || cfg.AlertRepeatInterval != 0 {
		t.Errorf("defaults = %d, %v; want 1, 0", cfg.AlertConfirmRounds, cfg.AlertRepeatInterval)
	}

	cfg, err = Parse([]byte(rpcs + "alert_confirm_rounds: 3\nalert_repeat_interval: 30m\n"))
	if err != nil {
		t.Fatalf("Parse() error: %v", err)
	}
	if cfg.AlertConfirmRounds != 3 || cfg.AlertRepeatInterval != 30*time.Minute {
		t.Errorf("got %d, %v; want 3, 30m", cfg.AlertConfirmRounds, cfg.AlertRepeatInterval)
	}

	cfg, err = Parse([]byte(rpcs + "alert_repeat_interval: 0s\n"))
	if err != nil || cfg.AlertRepeatInterval != 0 {
		t.Errorf("explicit 0s: got %v, err %v", cfg, err)
	}

	tests := []struct {
		yaml string
		want string
	}{
		{"alert_confirm_rounds: 0\n", "alert_confirm_rounds must be between 1 and 100, got 0"},
		{"alert_confirm_rounds: 101\n", "alert_confirm_rounds must be between 1 and 100, got 101"},
		{"alert_confirm_rounds: -2\n", "alert_confirm_rounds must be between 1 and 100, got -2"},
		{"alert_confirm_rounds: two\n", `alert_confirm_rounds must be a whole number of rounds, got "two"`},
		{"alert_confirm_rounds: 1.5\n", `alert_confirm_rounds must be a whole number of rounds, got "1.5"`},
		{"alert_repeat_interval: 30\n", `"30" is not a valid duration`},
		{"alert_repeat_interval: 30s\n", "alert_repeat_interval must be 0 (off) or at least 1m0s, got 30s"},
		{"alert_repeat_interval: -5m\n", "alert_repeat_interval must not be negative"},
	}

	for _, tt := range tests {
		_, err := Parse([]byte(rpcs + tt.yaml))
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%q: error = %v, want it to contain %q", tt.yaml, err, tt.want)
		}
	}
}
