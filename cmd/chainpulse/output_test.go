package main

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/arjunychauhan/chainpulse/internal/config"
)

// mixedRound checks three RPCs on one chain: one healthy, one lagging and
// one failed.
func mixedRound(t *testing.T) (checkPlan, roundReport) {
	t.Helper()

	plan := checkPlan{
		rpcs: []config.RPCConfig{
			{Name: "eth-main", URL: "https://a.example.com"},
			{Name: "eth-backup", URL: "https://b.example.com"},
			{Name: "eth-dead", URL: "https://c.example.com"},
		},
		timeout:   time.Second,
		threshold: 3,
	}

	blocks := map[string]uint64{"eth-main": 21000000, "eth-backup": 20999990}
	latency := map[string]time.Duration{"eth-main": 123456 * time.Microsecond, "eth-backup": 1500 * time.Millisecond}

	report := runRound(context.Background(), plan, func(_ context.Context, _ string, _ time.Duration, name string) (*SuccessResult, error) {
		block, ok := blocks[name]
		if !ok {
			return nil, errors.New("connection refused")
		}
		return &SuccessResult{RPCName: name, ChainID: 1, BlockNumber: block, TotalLatency: latency[name]}, nil
	})

	return plan, report
}

func TestPrintTable(t *testing.T) {
	plan, report := mixedRound(t)

	var out bytes.Buffer
	printRound(&out, plan, report, outputTable)

	want := "" +
		"RPC         STATUS   CHAIN  BLOCK     LAG  LATENCY\n" +
		"eth-main    HEALTHY  1      21000000  0    123ms\n" +
		"eth-backup  LAGGING  1      20999990  10   1.5s\n" +
		"eth-dead    FAILED   -      -         -    -\n" +
		"Errors:\n" +
		"  eth-dead: connection refused\n"

	if out.String() != want {
		t.Errorf("table mismatch\ngot:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestPrintTable_SingleRPCHasNoLag(t *testing.T) {
	plan := checkPlan{
		rpcs:    []config.RPCConfig{{Name: singleRPCName, URL: "https://rpc.example.com"}},
		timeout: time.Second,
		single:  true,
	}

	report := runRound(context.Background(), plan, func(_ context.Context, _ string, _ time.Duration, name string) (*SuccessResult, error) {
		return &SuccessResult{RPCName: name, ChainID: 137, BlockNumber: 5, TotalLatency: 40 * time.Millisecond}, nil
	})

	var out bytes.Buffer
	printRound(&out, plan, report, outputTable)

	assertContains(t, out.String(), "No name  HEALTHY  137    5      -    40ms\n")
	assertNotContains(t, out.String(), "Errors:")
}

func TestPrintRound_ListMatchesCheckOutput(t *testing.T) {
	plan, report := mixedRound(t)

	for _, format := range []outputFormat{outputList, ""} {
		var got, want bytes.Buffer
		printRound(&got, plan, report, format)
		printReport(&want, report)

		if got.String() != want.String() {
			t.Errorf("format %q: list output differs from printReport", format)
		}
	}
}

func TestCheck_OutputTable(t *testing.T) {
	path := writeTestConfig(t, `
timeout: 5s
rpcs:
  - name: eth-a
    url: https://eth-a.example.com
  - name: eth-b
    url: https://eth-b.example.com
`)

	checker := func(_ context.Context, _ string, _ time.Duration, name string) (*SuccessResult, error) {
		return &SuccessResult{RPCName: name, ChainID: 1, BlockNumber: 100}, nil
	}

	var stdout, stderr bytes.Buffer
	err := runCheck(context.Background(), checkOptions{configPath: path, output: outputTable}, checker, &stdout, &stderr)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	assertContains(t, stdout.String(),
		"RPC    STATUS   CHAIN  BLOCK  LAG  LATENCY\n",
		"eth-a  HEALTHY  1      100    0    0s\n",
		"eth-b  HEALTHY  1      100    0    0s\n",
	)
	assertNotContains(t, stdout.String(), "Block Number:")
}

func TestOutputFormat_Set(t *testing.T) {
	var f outputFormat

	for _, valid := range []string{"list", "table"} {
		if err := f.Set(valid); err != nil || string(f) != valid {
			t.Errorf("Set(%q) = %v, format %q", valid, err, f)
		}
	}

	for _, invalid := range []string{"", "json", "TABLE"} {
		if err := f.Set(invalid); err == nil {
			t.Errorf("Set(%q): expected an error", invalid)
		}
	}
}

func TestFormatLatency(t *testing.T) {
	tests := map[time.Duration]string{
		0:                         "0s",
		750 * time.Microsecond:    "750µs",
		123456 * time.Microsecond: "123ms",
		1500 * time.Millisecond:   "1.5s",
		2*time.Second + 345678901: "2.346s",
	}

	for in, want := range tests {
		if got := formatLatency(in); got != want {
			t.Errorf("formatLatency(%v) = %q, want %q", in, got, want)
		}
	}
}
