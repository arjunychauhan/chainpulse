package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/arjunychauhan/chainpulse/internal/config"
)

func TestCheckRPCs(t *testing.T) {
	rpcs := []config.RPCConfig{
		{
			Name: "rpc-1",
			URL:  "https://rpc-1.example.com",
		},
		{
			Name: "rpc-2",
			URL:  "https://rpc-2.example.com",
		},
		{
			Name: "rpc-3",
			URL:  "https://rpc-3.example.com",
		},
	}

	fakeChecker := func(
		_ context.Context,
		rpcURL string,
		timeout time.Duration,
		name string,
	) (*SuccessResult, error) {
		if name == "rpc-2" {
			return nil, fmt.Errorf("connection failed")
		}

		return &SuccessResult{
			RPCName: name,
			ChainID: 1,
		}, nil
	}

	results := checkRPCs(context.Background(), rpcs, 5*time.Second, fakeChecker)

	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(results))
	}

	if results[0].Success == nil {
		t.Fatal("rpc-1: expected success result")
	}

	if results[1].Failed == nil {
		t.Fatal("rpc-2: expected failed result")
	}

	if results[1].Failed.RPCName != "rpc-2" {
		t.Errorf(
			"expected failed RPC name %q, got %q",
			"rpc-2",
			results[1].Failed.RPCName,
		)
	}

	if results[1].Failed.Error == nil {
		t.Fatal("rpc-2: expected error")
	}

	if results[2].Success == nil {
		t.Fatal("rpc-3: expected success result")
	}
}

func TestCheckRPCs_AllSuccess(t *testing.T) {
	rpcs := []config.RPCConfig{
		{
			Name: "rpc-1",
			URL:  "https://rpc-1.example.com",
		},
		{
			Name: "rpc-2",
			URL:  "https://rpc-2.example.com",
		},
		{
			Name: "rpc-3",
			URL:  "https://rpc-3.example.com",
		},
	}

	fakeChecker := func(
		_ context.Context,
		rpcURL string,
		timeout time.Duration,
		name string,
	) (*SuccessResult, error) {
		return &SuccessResult{
			RPCName: name,
			ChainID: 1,
		}, nil
	}

	results := checkRPCs(context.Background(), rpcs, 5*time.Second, fakeChecker)

	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(results))
	}

	if results[0].Success == nil {
		t.Fatal("rpc-1: expected success result")
	}

	if results[1].Success == nil {
		t.Fatal("rpc-2: expected success result")
	}

	if results[2].Success == nil {
		t.Fatal("rpc-3: expected success result")
	}

	for i := 0; i < len(rpcs); i++ {
		if rpcs[i].Name != results[i].Success.RPCName {
			t.Errorf(
				"expected name %q, got %q",
				rpcs[i].Name,
				results[i].Success.RPCName,
			)
		}
	}
}
func TestCheckRPCs_PassesRPCDetails(t *testing.T) {
	rpcs := []config.RPCConfig{
		{
			Name: "rpc-1",
			URL:  "https://rpc-1.example.com",
		},
	}

	expectedTimeout := 5 * time.Second

	var receivedURL string
	var receivedTimeout time.Duration
	var receivedName string

	fakeChecker := func(
		_ context.Context,
		rpcURL string,
		timeout time.Duration,
		name string,
	) (*SuccessResult, error) {
		receivedURL = rpcURL
		receivedTimeout = timeout
		receivedName = name

		return &SuccessResult{
			RPCName: name,
			ChainID: 1,
		}, nil
	}

	checkRPCs(context.Background(), rpcs, expectedTimeout, fakeChecker)

	if receivedURL != rpcs[0].URL {
		t.Errorf("expected URL %q, got %q", rpcs[0].URL, receivedURL)
	}

	if receivedTimeout != expectedTimeout {
		t.Errorf("expected timeout %v, got %v", expectedTimeout, receivedTimeout)
	}

	if receivedName != rpcs[0].Name {
		t.Errorf("expected name %q, got %q", rpcs[0].Name, receivedName)
	}
}

func TestCheckRPCs_Concurrent(t *testing.T) {
	rpcs := []config.RPCConfig{
		{Name: "rpc-1", URL: "https://rpc-1.example.com"},
		{Name: "rpc-2", URL: "https://rpc-2.example.com"},
		{Name: "rpc-3", URL: "https://rpc-3.example.com"},
	}

	fakeChecker := func(
		_ context.Context,
		rpcURL string,
		timeout time.Duration,
		name string,
	) (*SuccessResult, error) {
		time.Sleep(200 * time.Millisecond)

		return &SuccessResult{
			RPCName: name,
			ChainID: 1,
		}, nil
	}

	start := time.Now()

	checkRPCs(context.Background(), rpcs, 5*time.Second, fakeChecker)

	elapsed := time.Since(start)

	if elapsed >= 500*time.Millisecond {
		t.Errorf("expected concurrent execution under 500ms, took %v", elapsed)
	}
}

func TestCheckWithRPC_AllHealthy(t *testing.T) {
	configContent := `
timeout: 5s
block_lag_threshold: 3
rpcs:
  - name: eth-a
    url: https://eth-a.example.com
  - name: eth-b
    url: https://eth-b.example.com
`

	configPath := writeTestConfig(t, configContent)

	fakeChecker := func(
		_ context.Context,
		rpcURL string,
		timeout time.Duration,
		name string,
	) (*SuccessResult, error) {
		blockNumber := uint64(100)
		if name == "eth-b" {
			blockNumber = 98
		}

		return &SuccessResult{
			RPCName:     name,
			ChainID:     1,
			BlockNumber: blockNumber,
		}, nil
	}

	got, stdout, stderr := runCLI(t, fakeChecker, "check", "--config", configPath)

	if got != 0 {
		t.Errorf("exit code = %d, want 0", got)
	}

	assertContains(t, stdout, "RPC:  eth-a", "RPC:  eth-b", "Lag: 2", "Status: HEALTHY")
	assertNotContains(t, stdout, "LAGGING", "FAILED")

	if stderr != "" {
		t.Errorf("expected empty stderr, got %q", stderr)
	}
}

func TestCheckWithRPC_LaggingRPC(t *testing.T) {
	configContent := `
timeout: 5s
block_lag_threshold: 3
rpcs:
  - name: eth-a
    url: https://eth-a.example.com
  - name: eth-b
    url: https://eth-b.example.com
`

	configPath := writeTestConfig(t, configContent)

	fakeChecker := func(
		_ context.Context,
		rpcURL string,
		timeout time.Duration,
		name string,
	) (*SuccessResult, error) {
		blockNumber := uint64(100)
		if name == "eth-b" {
			blockNumber = 96
		}

		return &SuccessResult{
			RPCName:     name,
			ChainID:     1,
			BlockNumber: blockNumber,
		}, nil
	}

	got, stdout, stderr := runCLI(t, fakeChecker, "check", "--config", configPath)

	if got != 1 {
		t.Errorf("exit code = %d, want 1", got)
	}

	assertContains(t, stdout, "RPC:  eth-b", "Lag: 4", "Status: LAGGING")

	if stderr != "" {
		t.Errorf("expected empty stderr, got %q", stderr)
	}
}

func TestCheckWithRPC_FailedRPC(t *testing.T) {
	configContent := `
timeout: 5s
block_lag_threshold: 3
rpcs:
  - name: eth-a
    url: https://eth-a.example.com
  - name: eth-b
    url: https://eth-b.example.com
`

	configPath := writeTestConfig(t, configContent)

	fakeChecker := func(
		_ context.Context,
		rpcURL string,
		timeout time.Duration,
		name string,
	) (*SuccessResult, error) {
		if name == "eth-b" {
			return nil, fmt.Errorf("connection failed")
		}

		return &SuccessResult{
			RPCName:     name,
			ChainID:     1,
			BlockNumber: 100,
		}, nil
	}

	got, stdout, stderr := runCLI(t, fakeChecker, "check", "--config", configPath)

	if got != 1 {
		t.Errorf("exit code = %d, want 1", got)
	}

	assertContains(t, stdout, "RPC:  eth-a", "Status: HEALTHY", "RPC: eth-b", "Status: FAILED", "Error: connection failed")

	if stderr != "" {
		t.Errorf("expected empty stderr, got %q", stderr)
	}
}

func writeTestConfig(t *testing.T, content string) string {
	t.Helper()

	configPath := t.TempDir() + "/chainpulse.yaml"

	if err := os.WriteFile(configPath, []byte(content), 0o600); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	return configPath
}

func TestCheckWithRPC_ConfigUsesConfiguredTimeout(t *testing.T) {
	configContent := `
timeout: 7s
block_lag_threshold: 3
rpcs:
  - name: eth-a
    url: https://eth-a.example.com
`

	configPath := writeTestConfig(t, configContent)

	var receivedTimeout time.Duration

	fakeChecker := func(
		_ context.Context,
		rpcURL string,
		timeout time.Duration,
		name string,
	) (*SuccessResult, error) {
		receivedTimeout = timeout

		return &SuccessResult{
			RPCName:     name,
			ChainID:     1,
			BlockNumber: 100,
		}, nil
	}

	got, _, stderr := runCLI(t, fakeChecker, "check", "--config", configPath, "--timeout", "1s")

	if got != 0 {
		t.Fatalf("exit code = %d, want 0", got)
	}

	if receivedTimeout != 7*time.Second {
		t.Errorf(
			"checker received timeout %v, want %v",
			receivedTimeout,
			7*time.Second,
		)
	}

	want := "Warning: --timeout is ignored with --config; set timeout in the config file\n"
	if stderr != want {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
}

func TestCheckWithRPC_ConfigDefaultTimeout(t *testing.T) {
	configPath := writeTestConfig(t, `
rpcs:
  - name: eth-a
    url: https://eth-a.example.com
`)

	var receivedTimeout time.Duration

	fakeChecker := func(_ context.Context, rpcURL string, timeout time.Duration, name string) (*SuccessResult, error) {
		receivedTimeout = timeout
		return &SuccessResult{RPCName: name, ChainID: 1, BlockNumber: 100}, nil
	}

	code, _, stderr := runCLI(t, fakeChecker, "check", "--config", configPath)

	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr %q)", code, stderr)
	}

	if receivedTimeout != config.DefaultTimeout {
		t.Errorf("timeout = %v, want default %v", receivedTimeout, config.DefaultTimeout)
	}

	if stderr != "" {
		t.Errorf("expected no warning without --timeout, got %q", stderr)
	}
}

func TestCheck_InvalidURLErrorDoesNotLeakURL(t *testing.T) {
	_, _, stderr := runCLI(t, noRPCCalls(t), "check", "--rpc", "wss://rpc.example.com/s3cr3t-api-key")

	if strings.Contains(stderr, "s3cr3t-api-key") {
		t.Errorf("error output leaks the URL: %q", stderr)
	}
}

func TestCheckSingleRPC_Success(t *testing.T) {
	var gotURL, gotName string
	var gotTimeout time.Duration

	fakeChecker := func(_ context.Context, rpcURL string, timeout time.Duration, name string) (*SuccessResult, error) {
		gotURL, gotTimeout, gotName = rpcURL, timeout, name

		return &SuccessResult{
			RPCName:     name,
			ChainID:     8453,
			BlockNumber: 51902461,
		}, nil
	}

	code, stdout, stderr := runCLI(t, fakeChecker, "check", "--rpc", "https://rpc.example.com", "--timeout", "3s")

	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr %q)", code, stderr)
	}

	if gotURL != "https://rpc.example.com" || gotTimeout != 3*time.Second || gotName != singleRPCName {
		t.Errorf("checker got (%q, %v, %q)", gotURL, gotTimeout, gotName)
	}

	assertContains(t, stdout, "RPC:  No name", "Chain ID:  8453", "Block Number:  51902461")
	assertNotContains(t, stdout, "Status:", "Lag:")
}

func TestCheckSingleRPC_DefaultTimeout(t *testing.T) {
	var gotTimeout time.Duration

	fakeChecker := func(_ context.Context, rpcURL string, timeout time.Duration, name string) (*SuccessResult, error) {
		gotTimeout = timeout
		return &SuccessResult{RPCName: name}, nil
	}

	if code, _, stderr := runCLI(t, fakeChecker, "check", "--rpc", "https://rpc.example.com"); code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr %q)", code, stderr)
	}

	if gotTimeout != config.DefaultTimeout {
		t.Errorf("timeout = %v, want %v", gotTimeout, config.DefaultTimeout)
	}
}

func TestCheckSingleRPC_Failure(t *testing.T) {
	fakeChecker := func(context.Context, string, time.Duration, string) (*SuccessResult, error) {
		return nil, fmt.Errorf("connection refused")
	}

	code, stdout, stderr := runCLI(t, fakeChecker, "check", "--rpc", "https://rpc.example.com")

	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}

	assertContains(t, stdout, "RPC: No name", "Status: FAILED", "Error: connection refused")

	if stderr != "" {
		t.Errorf("unhealthy RPCs should not print an error to stderr, got %q", stderr)
	}
}

func assertContains(t *testing.T, output string, want ...string) {
	t.Helper()

	for _, w := range want {
		if !strings.Contains(output, w) {
			t.Errorf("output missing %q:\n%s", w, output)
		}
	}
}

func assertNotContains(t *testing.T, output string, unwanted ...string) {
	t.Helper()

	for _, u := range unwanted {
		if strings.Contains(output, u) {
			t.Errorf("output unexpectedly contains %q:\n%s", u, output)
		}
	}
}

func TestCallRPCClient_StopsWhenContextCancelled(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	defer close(release)

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)

	start := time.Now()
	_, err := callRPCClient(ctx, server.URL, time.Minute, "slow")

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("callRPCClient took %v after cancellation", elapsed)
	}
}
