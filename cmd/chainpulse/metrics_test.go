package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/arjunychauhan/chainpulse/internal/config"
)

func TestMetrics_BeforeFirstRound(t *testing.T) {
	plan, _ := mixedRound(t)
	store := newMetricsStore(plan)

	var out bytes.Buffer
	store.write(&out)

	want := "" +
		"# HELP chainpulse_rounds_total Rounds of checks completed.\n" +
		"# TYPE chainpulse_rounds_total counter\n" +
		"chainpulse_rounds_total 0\n"

	if out.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestMetrics_AfterRound(t *testing.T) {
	plan, report := mixedRound(t)
	store := newMetricsStore(plan)
	store.record(watchTestStart, report)
	store.record(watchTestStart.Add(time.Minute), report)

	var out bytes.Buffer
	store.write(&out)
	got := out.String()

	assertContains(t, got,
		"# TYPE chainpulse_rounds_total counter\nchainpulse_rounds_total 2\n",
		"# TYPE chainpulse_last_round_timestamp_seconds gauge\n",
		fmt.Sprintf("chainpulse_last_round_timestamp_seconds %d\n", watchTestStart.Add(time.Minute).Unix()),

		`chainpulse_rpc_up{rpc="eth-main"} 1`+"\n",
		`chainpulse_rpc_up{rpc="eth-dead"} 0`+"\n",

		`chainpulse_rpc_status{rpc="eth-main",status="HEALTHY"} 1`+"\n",
		`chainpulse_rpc_status{rpc="eth-main",status="LAGGING"} 0`+"\n",
		`chainpulse_rpc_status{rpc="eth-backup",status="LAGGING"} 1`+"\n",
		`chainpulse_rpc_status{rpc="eth-dead",status="FAILED"} 1`+"\n",

		`chainpulse_rpc_chain_id{rpc="eth-main"} 1`+"\n",
		`chainpulse_rpc_block_number{rpc="eth-main"} 21000000`+"\n",
		`chainpulse_rpc_block_number{rpc="eth-backup"} 20999990`+"\n",
		`chainpulse_rpc_block_lag{rpc="eth-main"} 0`+"\n",
		`chainpulse_rpc_block_lag{rpc="eth-backup"} 10`+"\n",
		`chainpulse_rpc_latency_seconds{rpc="eth-main"} 0.123456`+"\n",
		`chainpulse_rpc_latency_seconds{rpc="eth-backup"} 1.5`+"\n",
	)

	// A failed RPC has no current block, lag or latency.
	for _, line := range strings.Split(got, "\n") {
		if strings.Contains(line, `rpc="eth-dead"`) &&
			!strings.HasPrefix(line, "chainpulse_rpc_up") &&
			!strings.HasPrefix(line, "chainpulse_rpc_status") {
			t.Errorf("unexpected series for failed RPC: %s", line)
		}
	}

	// URLs can hold API keys and must never be exposed.
	assertNotContains(t, got, "example.com")
}

func TestMetrics_SingleRPCHasNoLag(t *testing.T) {
	plan := checkPlan{
		rpcs:    []config.RPCConfig{{Name: singleRPCName, URL: "https://rpc.example.com"}},
		timeout: time.Second,
		single:  true,
	}

	report := runRound(context.Background(), plan, func(_ context.Context, _ string, _ time.Duration, name string) (*SuccessResult, error) {
		return &SuccessResult{RPCName: name, ChainID: 1, BlockNumber: 5}, nil
	})

	store := newMetricsStore(plan)
	store.record(watchTestStart, report)

	var out bytes.Buffer
	store.write(&out)

	assertContains(t, out.String(), `chainpulse_rpc_block_number{rpc="No name"} 5`)
	assertNotContains(t, out.String(), "chainpulse_rpc_block_lag")
}

func TestQuoteLabel(t *testing.T) {
	got := quoteLabel("a\"b\\c\nd")
	want := `"a\"b\\c\nd"`

	if got != want {
		t.Errorf("quoteLabel = %s, want %s", got, want)
	}
}

func TestMetrics_ServeHTTP(t *testing.T) {
	plan, report := mixedRound(t)
	store := newMetricsStore(plan)
	store.record(watchTestStart, report)

	rec := httptest.NewRecorder()
	store.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200", rec.Code)
	}

	if ct := rec.Header().Get("Content-Type"); ct != metricsContentType {
		t.Errorf("Content-Type = %q, want %q", ct, metricsContentType)
	}

	assertContains(t, rec.Body.String(), "chainpulse_rounds_total 1")

	rec = httptest.NewRecorder()
	store.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/metrics", nil))

	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST status = %d, want 405", rec.Code)
	}
}

func TestWatch_ServesMetrics(t *testing.T) {
	f := newFakeWatch(t, map[int]map[string]uint64{
		1: {"eth-a": 100, "eth-b": 90},
		2: {"eth-a": 101, "eth-b": 101},
	})

	var stdout, stderr bytes.Buffer
	var scraped []string

	// Scrape between rounds: run writes the metrics URL to stderr before the
	// first round, and calls wait from its own goroutine.
	f.onWait = func() {
		url := strings.TrimSpace(strings.TrimPrefix(stderr.String(), "Serving metrics at"))

		resp, err := http.Get(url)
		if err != nil {
			t.Errorf("scraping %q: %v", url, err)
			return
		}
		defer resp.Body.Close()

		body, _ := io.ReadAll(resp.Body)
		scraped = append(scraped, string(body))
	}

	err := f.watcher().run(context.Background(), watchOptions{
		checkOptions: checkOptions{configPath: watchConfig(t)},
		interval:     time.Minute,
		count:        2,
		metricsAddr:  "127.0.0.1:0",
	}, &stdout, &stderr)

	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if len(scraped) != 1 {
		t.Fatalf("expected 1 scrape, got %d", len(scraped))
	}

	assertContains(t, scraped[0],
		"chainpulse_rounds_total 1\n",
		`chainpulse_rpc_status{rpc="eth-b",status="LAGGING"} 1`,
		`chainpulse_rpc_block_lag{rpc="eth-b"} 10`,
	)

	// The server stops with watch.
	url := strings.TrimSpace(strings.TrimPrefix(stderr.String(), "Serving metrics at"))
	if resp, err := http.Get(url); err == nil {
		resp.Body.Close()
		t.Error("expected the metrics server to stop after watch returned")
	}
}
