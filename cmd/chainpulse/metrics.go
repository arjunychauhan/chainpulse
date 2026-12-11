package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// metricsContentType is the Prometheus text exposition format, version 0.0.4.
const metricsContentType = "text/plain; version=0.0.4; charset=utf-8"

// metricsShutdownTimeout bounds how long watch waits for scrapes in flight
// when it stops.
const metricsShutdownTimeout = 5 * time.Second

// metricsStore holds the latest completed round for /metrics. It is safe for
// concurrent use.
//
// Series are labelled with the RPC name only: RPC URLs can contain API keys
// and are never exposed.
type metricsStore struct {
	plan checkPlan

	mu        sync.Mutex
	rounds    uint64
	lastRound time.Time
	report    *roundReport

	// alerts counts alerts per webhook: [0] sent, [1] failed.
	alerts map[string]*[2]uint64
}

func newMetricsStore(plan checkPlan) *metricsStore {
	m := &metricsStore{plan: plan, alerts: make(map[string]*[2]uint64)}
	for _, hook := range plan.webhooks {
		m.alerts[hook.Name] = new([2]uint64)
	}
	return m
}

// recordAlerts counts the outcome of sending one alert to each webhook.
func (m *metricsStore) recordAlerts(results []alertResult) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for _, r := range results {
		counts := m.alerts[r.Webhook]
		if counts == nil {
			continue
		}

		if r.Err == nil {
			counts[0]++
		} else {
			counts[1]++
		}
	}
}

// record stores a completed round that started at start.
func (m *metricsStore) record(start time.Time, report roundReport) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.rounds++
	m.lastRound = start
	m.report = &report
}

func (m *metricsStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", metricsContentType)
	m.write(w)
}

// write renders every metric in the Prometheus text format. Per-RPC series
// appear only after the first round completes; block, lag and latency
// series are left out for RPCs that failed in the latest round, so that
// stale values are not reported as current.
func (m *metricsStore) write(w io.Writer) {
	m.mu.Lock()
	defer m.mu.Unlock()

	writeFamily(w, "chainpulse_rounds_total", "counter", "Rounds of checks completed.")
	fmt.Fprintf(w, "chainpulse_rounds_total %d\n", m.rounds)

	if len(m.plan.webhooks) > 0 {
		writeFamily(w, "chainpulse_alerts_total", "counter", "Alerts sent to each webhook, by result.")
		for _, hook := range m.plan.webhooks {
			counts := m.alerts[hook.Name]
			fmt.Fprintf(w, "chainpulse_alerts_total{webhook=%s,result=\"sent\"} %d\n", quoteLabel(hook.Name), counts[0])
			fmt.Fprintf(w, "chainpulse_alerts_total{webhook=%s,result=\"failed\"} %d\n", quoteLabel(hook.Name), counts[1])
		}
	}

	if m.report == nil {
		return
	}

	report := m.report

	writeFamily(w, "chainpulse_last_round_timestamp_seconds", "gauge", "Unix time at which the latest completed round started.")
	fmt.Fprintf(w, "chainpulse_last_round_timestamp_seconds %d\n", m.lastRound.Unix())

	writeFamily(w, "chainpulse_rpc_up", "gauge", "Whether the RPC answered in the latest round (1) or failed (0).")
	for i, result := range report.results {
		up := 0
		if result.Success != nil {
			up = 1
		}
		fmt.Fprintf(w, "chainpulse_rpc_up{rpc=%s} %d\n", m.label(i), up)
	}

	writeFamily(w, "chainpulse_rpc_status", "gauge", "The RPC's status in the latest round: 1 for its status, 0 for the others.")
	for i := range report.results {
		for _, status := range []RPCStatus{StatusHealthy, StatusLagging, StatusFailed} {
			value := 0
			if report.statuses[i] == status {
				value = 1
			}
			fmt.Fprintf(w, "chainpulse_rpc_status{rpc=%s,status=%q} %d\n", m.label(i), status, value)
		}
	}

	writeFamily(w, "chainpulse_rpc_chain_id", "gauge", "Chain ID reported by the RPC.")
	m.eachSuccess(func(i int, s *SuccessResult) {
		fmt.Fprintf(w, "chainpulse_rpc_chain_id{rpc=%s} %d\n", m.label(i), s.ChainID)
	})

	writeFamily(w, "chainpulse_rpc_block_number", "gauge", "Latest block number reported by the RPC.")
	m.eachSuccess(func(i int, s *SuccessResult) {
		fmt.Fprintf(w, "chainpulse_rpc_block_number{rpc=%s} %d\n", m.label(i), s.BlockNumber)
	})

	if !m.plan.single {
		writeFamily(w, "chainpulse_rpc_block_lag", "gauge", "Blocks behind the highest block observed on the same chain.")
		for i, lag := range report.lags {
			if lag != nil {
				fmt.Fprintf(w, "chainpulse_rpc_block_lag{rpc=%s} %d\n", m.label(i), lag.Lag)
			}
		}
	}

	writeFamily(w, "chainpulse_rpc_latency_seconds", "gauge", "Combined latency of the eth_chainId and eth_blockNumber requests.")
	m.eachSuccess(func(i int, s *SuccessResult) {
		fmt.Fprintf(w, "chainpulse_rpc_latency_seconds{rpc=%s} %g\n", m.label(i), s.TotalLatency.Seconds())
	})
}

// eachSuccess calls fn for every RPC that answered in the latest round.
func (m *metricsStore) eachSuccess(fn func(i int, s *SuccessResult)) {
	for i, result := range m.report.results {
		if result.Success != nil {
			fn(i, result.Success)
		}
	}
}

// label returns the quoted, escaped name of the RPC at index i.
func (m *metricsStore) label(i int) string {
	return quoteLabel(m.plan.rpcs[i].Name)
}

func writeFamily(w io.Writer, name, kind, help string) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, kind)
}

var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

// quoteLabel quotes a label value as the Prometheus text format requires.
func quoteLabel(value string) string {
	return `"` + labelEscaper.Replace(value) + `"`
}

// metricsServer serves a metricsStore at /metrics.
type metricsServer struct {
	server   *http.Server
	listener net.Listener
}

// startMetricsServer listens on addr and serves store in the background.
// Listening happens before it returns, so a bad address is reported at once.
func startMetricsServer(addr string, store *metricsStore) (*metricsServer, error) {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("--metrics-addr: %w", err)
	}

	mux := http.NewServeMux()
	mux.Handle("/metrics", store)

	server := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	// Serve returns ErrServerClosed after shutdown. Any other error only
	// stops scrapes; watch's checks and terminal output carry on.
	go func() { _ = server.Serve(listener) }()

	return &metricsServer{server: server, listener: listener}, nil
}

// url returns the address scrapers should use.
func (s *metricsServer) url() string {
	return "http://" + s.listener.Addr().String() + "/metrics"
}

// shutdown stops the server, waiting briefly for scrapes in flight.
func (s *metricsServer) shutdown() {
	ctx, cancel := context.WithTimeout(context.Background(), metricsShutdownTimeout)
	defer cancel()

	_ = s.server.Shutdown(ctx)
}
