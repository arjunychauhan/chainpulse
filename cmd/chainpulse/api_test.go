package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/arjunychauhan/chainpulse/internal/config"
)

// requestAPI sends one request to store's routes.
func requestAPI(store *apiStore, method, path string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	store.register(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func TestAPI_BeforeFirstRound(t *testing.T) {
	plan, _ := mixedRound(t)
	store := newAPIStore(plan, time.Minute)

	for path, want := range map[string]int{
		"/healthz":              http.StatusOK,
		"/api/v1/status":        http.StatusServiceUnavailable,
		"/api/v1/rpcs/eth-main": http.StatusServiceUnavailable,
	} {
		if rec := requestAPI(store, http.MethodGet, path); rec.Code != want {
			t.Errorf("GET %s = %d, want %d", path, rec.Code, want)
		}
	}
}

func TestAPI_Status(t *testing.T) {
	plan, report := mixedRound(t)
	store := newAPIStore(plan, 30*time.Second)
	store.record(4, watchTestStart, report)

	rec := requestAPI(store, http.MethodGet, "/api/v1/status")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}

	want := `{"round":4,"checked_at":"2026-12-09T10:00:00Z","interval_seconds":30,"healthy":false,` +
		`"summary":{"healthy":1,"lagging":1,"failed":1},"rpcs":[` +
		`{"name":"eth-main","status":"HEALTHY","chain_id":1,"block_number":21000000,"lag":0,"latency_ms":123.456},` +
		`{"name":"eth-backup","status":"LAGGING","chain_id":1,"block_number":20999990,"lag":10,"latency_ms":1500},` +
		`{"name":"eth-dead","status":"FAILED","error":"connection refused"}]}` + "\n"

	if got := rec.Body.String(); got != want {
		t.Errorf("body\ngot:  %s\nwant: %s", got, want)
	}

	// URLs can hold API keys and must never be exposed.
	assertNotContains(t, rec.Body.String(), "example.com")
}

func TestAPI_RPC(t *testing.T) {
	plan := checkPlan{rpcs: []config.RPCConfig{{Name: "main net/1"}}, single: true}
	store := newAPIStore(plan, time.Second)
	store.record(1, watchTestStart, roundReport{
		results:  []*RPCResult{{Success: &SuccessResult{ChainID: 1, BlockNumber: 5}}},
		lags:     []*LagResult{nil},
		statuses: []RPCStatus{StatusHealthy},
	})

	// Names may need escaping in the path.
	rec := requestAPI(store, http.MethodGet, "/api/v1/rpcs/main%20net%2F1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	assertContains(t, rec.Body.String(), `"round":1`, `"rpc":{"name":"main net/1","status":"HEALTHY"`)

	// Single-RPC mode has no lag.
	assertNotContains(t, rec.Body.String(), `"lag"`)

	if rec := requestAPI(store, http.MethodGet, "/api/v1/rpcs/other"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown RPC = %d, want 404", rec.Code)
	}
}

func TestAPI_IsReadOnly(t *testing.T) {
	plan, report := mixedRound(t)
	store := newAPIStore(plan, time.Second)
	store.record(1, watchTestStart, report)

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		if rec := requestAPI(store, method, "/api/v1/status"); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s = %d, want 405", method, rec.Code)
		}
	}
}

func TestWatch_ServesAPI(t *testing.T) {
	get := func(url string) string {
		resp, err := http.Get(url)
		if err != nil {
			t.Errorf("GET %s: %v", url, err)
			return ""
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return string(body)
	}

	for name, metricsAddr := range map[string]string{
		"alone":               "",
		"shared with metrics": "127.0.0.1:0",
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeWatch(t, map[int]map[string]uint64{
				1: {"eth-a": 100, "eth-b": 90},
				2: {"eth-a": 101, "eth-b": 101},
			})

			var stdout, stderr bytes.Buffer
			var status, metrics string

			// run announces the URL before the first round, and calls wait
			// from its own goroutine, so reading stderr here is safe.
			f.onWait = func() {
				url := regexp.MustCompile(`Serving API at (\S+)`).FindStringSubmatch(stderr.String())[1]
				status = get(url)
				if metricsAddr != "" {
					metrics = get(strings.TrimSuffix(url, apiStatusPath) + "/metrics")
				}
			}

			err := f.watcher().run(context.Background(), watchOptions{
				checkOptions: checkOptions{configPath: watchConfig(t)},
				interval:     time.Minute,
				count:        2,
				metricsAddr:  metricsAddr,
				apiAddr:      "127.0.0.1:0",
			}, &stdout, &stderr)
			if err != nil {
				t.Fatalf("expected no error, got %v", err)
			}

			assertContains(t, status, `"round":1`, `"name":"eth-b","status":"LAGGING"`)
			if metricsAddr != "" {
				assertContains(t, metrics, "chainpulse_rounds_total 1\n")
			}
		})
	}
}
