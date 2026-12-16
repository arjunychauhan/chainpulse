package main

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"
)

// apiStatusPath serves every RPC in the latest round.
const apiStatusPath = "/api/v1/status"

// apiRPC is one RPC in an API response. Fields that a failed RPC cannot
// have are left out rather than reported as zero. The RPC's URL is never
// exposed, because it can contain an API key.
type apiRPC struct {
	Name        string    `json:"name"`
	Status      RPCStatus `json:"status"`
	ChainID     *uint64   `json:"chain_id,omitempty"`
	BlockNumber *uint64   `json:"block_number,omitempty"`
	Lag         *uint64   `json:"lag,omitempty"`
	LatencyMS   *float64  `json:"latency_ms,omitempty"`
	Error       string    `json:"error,omitempty"`
}

// apiRound identifies the round a response describes. Clients can compare
// checked_at with interval_seconds to notice stale data.
type apiRound struct {
	Round           uint64    `json:"round"`
	CheckedAt       time.Time `json:"checked_at"`
	IntervalSeconds float64   `json:"interval_seconds"`
}

type apiStatusResponse struct {
	apiRound
	Healthy bool          `json:"healthy"`
	Summary statusSummary `json:"summary"`
	RPCs    []apiRPC      `json:"rpcs"`
}

type apiRPCResponse struct {
	apiRound
	RPC apiRPC `json:"rpc"`
}

type apiError struct {
	Error string `json:"error"`
}

// apiStore holds the latest completed round for the REST API. It is safe for
// concurrent use.
type apiStore struct {
	plan     checkPlan
	interval time.Duration

	mu sync.Mutex

	// latest is replaced, never modified, once set.
	latest *apiStatusResponse
}

func newAPIStore(plan checkPlan, interval time.Duration) *apiStore {
	return &apiStore{plan: plan, interval: interval}
}

// record stores a completed round that started at start.
func (s *apiStore) record(round int, start time.Time, report roundReport) {
	response := &apiStatusResponse{
		apiRound: apiRound{
			Round:           uint64(round),
			CheckedAt:       start.UTC(),
			IntervalSeconds: s.interval.Seconds(),
		},
		Healthy: report.healthy(),
		Summary: summarize(report),
		RPCs:    make([]apiRPC, len(report.results)),
	}

	for i, result := range report.results {
		rpc := apiRPC{Name: s.plan.rpcs[i].Name, Status: report.statuses[i]}

		if result.Failed != nil {
			rpc.Error = result.Failed.Error.Error()
		} else {
			success := *result.Success
			latency := float64(success.TotalLatency.Microseconds()) / 1000

			rpc.ChainID = &success.ChainID
			rpc.BlockNumber = &success.BlockNumber
			rpc.LatencyMS = &latency
		}

		if report.lags[i] != nil {
			lag := report.lags[i].Lag
			rpc.Lag = &lag
		}

		response.RPCs[i] = rpc
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.latest = response
}

// register adds the API's routes to mux. The GET patterns also accept HEAD,
// and make mux answer other methods with 405.
func (s *apiStore) register(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET "+apiStatusPath, s.serveStatus)
	mux.HandleFunc("GET /api/v1/rpcs/{name}", s.serveRPC)
}

// latestRound returns the latest round. Before the first one completes, it
// answers the request with 503 and returns nil.
func (s *apiStore) latestRound(w http.ResponseWriter) *apiStatusResponse {
	s.mu.Lock()
	latest := s.latest
	s.mu.Unlock()

	if latest == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{"no round of checks has completed yet"})
	}

	return latest
}

func (s *apiStore) serveStatus(w http.ResponseWriter, _ *http.Request) {
	if latest := s.latestRound(w); latest != nil {
		writeJSON(w, http.StatusOK, latest)
	}
}

func (s *apiStore) serveRPC(w http.ResponseWriter, r *http.Request) {
	latest := s.latestRound(w)
	if latest == nil {
		return
	}

	for _, rpc := range latest.RPCs {
		if rpc.Name == r.PathValue("name") {
			writeJSON(w, http.StatusOK, apiRPCResponse{apiRound: latest.apiRound, RPC: rpc})
			return
		}
	}

	writeJSON(w, http.StatusNotFound, apiError{"unknown RPC"})
}

func writeJSON(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)

	// The client may have gone away; there is nobody left to tell.
	_ = json.NewEncoder(w).Encode(value)
}
