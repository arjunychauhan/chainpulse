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
