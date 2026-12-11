package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/arjunychauhan/chainpulse/internal/config"
)

// webhookReceiver records the bodies posted to it.
type webhookReceiver struct {
	*httptest.Server

	mu     sync.Mutex
	bodies []string
	status int
}

func newWebhookReceiver(t *testing.T, status int) *webhookReceiver {
	t.Helper()

	r := &webhookReceiver{status: status}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)

		if req.Method != http.MethodPost || req.Header.Get("Content-Type") != "application/json" {
			t.Errorf("unexpected request: %s, Content-Type %q", req.Method, req.Header.Get("Content-Type"))
		}

		r.mu.Lock()
		r.bodies = append(r.bodies, string(body))
		r.mu.Unlock()

		w.WriteHeader(r.status)
	}))
	t.Cleanup(r.Close)

	return r
}

func (r *webhookReceiver) received() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.bodies...)
}

// firstAlerts returns the alerts for report as the first round of watch,
// with default alert settings.
func firstAlerts(plan checkPlan, report roundReport) []alertChange {
	return newAlertTracker(len(plan.rpcs), 1, 0).update(plan, watchTestStart, report)
}

// statusPlan has one RPC per name, all on chain 1.
func statusPlan(names ...string) checkPlan {
	plan := checkPlan{timeout: time.Second, threshold: 3}
	for _, name := range names {
		plan.rpcs = append(plan.rpcs, config.RPCConfig{Name: name, URL: "https://" + name + ".example.com"})
	}
	return plan
}

// statusRound builds a report in which each RPC has the given status.
func statusRound(statuses ...RPCStatus) roundReport {
	report := roundReport{statuses: statuses}

	for _, status := range statuses {
		switch status {
		case StatusFailed:
			report.results = append(report.results, &RPCResult{Failed: &FailedResult{Error: errors.New("connection refused")}})
			report.lags = append(report.lags, nil)
		default:
			lag := uint64(0)
			if status == StatusLagging {
				lag = 10
			}
			report.results = append(report.results, &RPCResult{Success: &SuccessResult{ChainID: 1, BlockNumber: 100}})
			report.lags = append(report.lags, &LagResult{Lag: lag, Status: status})
		}
	}

	return report
}

// alertSequence feeds one status per round, a minute apart, to a tracker
// for a single RPC and returns the alerts by round, from 1.
func alertSequence(confirm int, repeat time.Duration, statuses ...RPCStatus) map[int]alertChange {
	plan := statusPlan("rpc")
	tracker := newAlertTracker(1, confirm, repeat)

	alerts := make(map[int]alertChange)
	for i, status := range statuses {
		start := watchTestStart.Add(time.Duration(i) * time.Minute)
		for _, change := range tracker.update(plan, start, statusRound(status)) {
			alerts[i+1] = change
		}
	}

	return alerts
}

func roundsOf(alerts map[int]alertChange) []int {
	var rounds []int
	for round := range alerts {
		rounds = append(rounds, round)
	}
	sort.Ints(rounds)
	return rounds
}

func TestAlertTracker_FirstRoundReportsUnhealthyOnly(t *testing.T) {
	plan, report := mixedRound(t)

	changes := firstAlerts(plan, report)
	if len(changes) != 2 {
		t.Fatalf("expected 2 changes, got %+v", changes)
	}

	lagging, failed := changes[0], changes[1]

	if lagging.RPC != "eth-backup" || lagging.Status != StatusLagging || lagging.PreviousStatus != "" {
		t.Errorf("unexpected lagging change: %+v", lagging)
	}
	if lagging.Lag == nil || *lagging.Lag != 10 || lagging.BlockNumber == nil || *lagging.BlockNumber != 20999990 {
		t.Errorf("lagging change missing lag or block: %+v", lagging)
	}
	if !lagging.Since.Equal(watchTestStart) || lagging.Reminder {
		t.Errorf("lagging change: since %v, reminder %v", lagging.Since, lagging.Reminder)
	}

	if failed.RPC != "eth-dead" || failed.Status != StatusFailed || failed.Error != "connection refused" {
		t.Errorf("unexpected failed change: %+v", failed)
	}
	if failed.BlockNumber != nil || failed.Lag != nil {
		t.Errorf("failed change should have no block or lag: %+v", failed)
	}
}

func TestAlertTracker_ReportsEveryChangeByDefault(t *testing.T) {
	H, L, F := StatusHealthy, StatusLagging, StatusFailed

	alerts := alertSequence(1, 0, H, L, L, F, H)

	if got := roundsOf(alerts); fmt.Sprint(got) != "[2 4 5]" {
		t.Fatalf("alert rounds = %v, want [2 4 5]", got)
	}

	for round, want := range map[int][2]RPCStatus{2: {H, L}, 4: {L, F}, 5: {F, H}} {
		if c := alerts[round]; c.PreviousStatus != want[0] || c.Status != want[1] {
			t.Errorf("round %d: %s -> %s, want %s -> %s", round, c.PreviousStatus, c.Status, want[0], want[1])
		}
	}
}

func TestAlertTracker_ConfirmRoundsSuppressesFlapping(t *testing.T) {
	H, L, F := StatusHealthy, StatusLagging, StatusFailed

	// Flips that never hold for two rounds do not alert.
	if alerts := alertSequence(2, 0, H, H, L, H, L, H, F, H); len(alerts) != 0 {
		t.Errorf("expected no alerts while flapping, got rounds %v", roundsOf(alerts))
	}

	// A status that holds is alerted on in its second round, compared
	// with the last status alerted on.
	alerts := alertSequence(2, 0, H, H, L, L, L, H, L, H, H)

	if got := roundsOf(alerts); fmt.Sprint(got) != "[4 9]" {
		t.Fatalf("alert rounds = %v, want [4 9]", got)
	}

	lagging := alerts[4]
	if lagging.PreviousStatus != H || lagging.Status != L {
		t.Errorf("round 4: %s -> %s, want HEALTHY -> LAGGING", lagging.PreviousStatus, lagging.Status)
	}
	if want := watchTestStart.Add(2 * time.Minute); !lagging.Since.Equal(want) {
		t.Errorf("round 4: since %v, want the start of round 3 (%v)", lagging.Since, want)
	}

	if recovered := alerts[9]; recovered.PreviousStatus != L || recovered.Status != H {
		t.Errorf("round 9: %s -> %s, want LAGGING -> HEALTHY", recovered.PreviousStatus, recovered.Status)
	}
}

func TestAlertTracker_ConfirmRoundsAtStart(t *testing.T) {
	F, H := StatusFailed, StatusHealthy

	// Failing from the start: alerted once confirmed, with no previous
	// status.
	alerts := alertSequence(3, 0, F, F, F, F)
	if got := roundsOf(alerts); fmt.Sprint(got) != "[3]" || alerts[3].PreviousStatus != "" {
		t.Errorf("alerts = %+v, want one at round 3 with no previous status", alerts)
	}

	// A brief failure at start that recovers is never reported.
	if alerts := alertSequence(2, 0, F, H, H, H); len(alerts) != 0 {
		t.Errorf("expected no alerts, got rounds %v", roundsOf(alerts))
	}

	// One healthy round is enough of a baseline: a failure confirmed after
	// early flapping is a change from HEALTHY, not a failure since start.
	L := StatusLagging
	alerts = alertSequence(2, 0, H, L, H, F, F)
	if got := roundsOf(alerts); fmt.Sprint(got) != "[5]" || alerts[5].PreviousStatus != H {
		t.Errorf("alerts = %+v, want one at round 5 from HEALTHY", alerts)
	}
}

func TestAlertTracker_RepeatsWhileUnhealthy(t *testing.T) {
	H, L, F := StatusHealthy, StatusLagging, StatusFailed

	// Rounds are a minute apart; reminders are due every 3 minutes.
	alerts := alertSequence(1, 3*time.Minute, H, F, F, F, F, F, F, F, L, L, L, L, H, H, H, H)

	if got := roundsOf(alerts); fmt.Sprint(got) != "[2 5 8 9 12 13]" {
		t.Fatalf("alert rounds = %v, want [2 5 8 9 12 13]", got)
	}

	for _, round := range []int{5, 8, 12} {
		if c := alerts[round]; !c.Reminder || c.PreviousStatus != c.Status {
			t.Errorf("round %d: expected a reminder, got %+v", round, c)
		}
	}

	if c := alerts[8]; c.Status != F || !c.Since.Equal(watchTestStart.Add(time.Minute)) {
		t.Errorf("round 8: reminder should keep since at round 2, got %+v", c)
	}

	for _, round := range []int{2, 9, 13} {
		if c := alerts[round]; c.Reminder {
			t.Errorf("round %d: a change is not a reminder: %+v", round, c)
		}
	}

	// HEALTHY never gets reminders.
	if alerts := alertSequence(1, 3*time.Minute, H, H, H, H, H, H, H); len(alerts) != 0 {
		t.Errorf("expected no alerts for a healthy RPC, got rounds %v", roundsOf(alerts))
	}
}

func TestAlertBody_Formats(t *testing.T) {
	plan, report := mixedRound(t)

	tracker := newAlertTracker(len(plan.rpcs), 1, 0)
	tracker.update(plan, watchTestStart.Add(-time.Minute), statusRound(StatusHealthy, StatusHealthy, StatusHealthy))

	event := newAlertEvent(4, watchTestStart, report, tracker.update(plan, watchTestStart, report))

	wantText := "ChainPulse round 4: 1 healthy, 1 lagging, 1 failed\n" +
		"• eth-backup: HEALTHY -> LAGGING (10 blocks behind)\n" +
		"• eth-dead: HEALTHY -> FAILED (connection refused)"

	body, err := alertBody(config.WebhookSlack, event)
	if err != nil {
		t.Fatal(err)
	}
	var slack map[string]string
	if err := json.Unmarshal(body, &slack); err != nil || slack["text"] != wantText {
		t.Errorf("slack body = %s (err %v), want text %q", body, err, wantText)
	}

	body, err = alertBody(config.WebhookDiscord, event)
	if err != nil {
		t.Fatal(err)
	}
	var discord map[string]string
	if err := json.Unmarshal(body, &discord); err != nil || discord["content"] != wantText {
		t.Errorf("discord body = %s (err %v), want content %q", body, err, wantText)
	}

	body, err = alertBody(config.WebhookJSON, event)
	if err != nil {
		t.Fatal(err)
	}

	want := `{"source":"chainpulse","time":"2026-12-09T10:00:00Z","round":4,` +
		`"summary":{"healthy":1,"lagging":1,"failed":1},"changes":[` +
		`{"rpc":"eth-backup","previous_status":"HEALTHY","status":"LAGGING","since":"2026-12-09T10:00:00Z","chain_id":1,"block_number":20999990,"lag":10},` +
		`{"rpc":"eth-dead","previous_status":"HEALTHY","status":"FAILED","since":"2026-12-09T10:00:00Z","error":"connection refused"}]}`

	if string(body) != want {
		t.Errorf("json body\ngot:  %s\nwant: %s", body, want)
	}
}

func TestAlertText_FirstRoundHasNoPreviousStatus(t *testing.T) {
	plan, report := mixedRound(t)
	text := alertText(newAlertEvent(1, watchTestStart, report, firstAlerts(plan, report)))

	assertContains(t, text, "• eth-backup: LAGGING (10 blocks behind)", "• eth-dead: FAILED (connection refused)")
	assertNotContains(t, text, "->")
}

func TestAlertText_Reminder(t *testing.T) {
	change := alertChange{
		RPC:            "eth-dead",
		PreviousStatus: StatusFailed,
		Status:         StatusFailed,
		Since:          watchTestStart.Add(-90 * time.Minute),
		Reminder:       true,
		Error:          "connection refused",
	}

	event := newAlertEvent(7, watchTestStart, statusRound(StatusFailed), []alertChange{change})

	assertContains(t, alertText(event), "• eth-dead: still FAILED for 1h30m (connection refused)")

	body, _ := alertBody(config.WebhookJSON, event)
	assertContains(t, string(body), `"reminder":true`)
}

func TestFormatAge(t *testing.T) {
	tests := map[time.Duration]string{
		45 * time.Second:                      "45s",
		30 * time.Minute:                      "30m",
		90 * time.Minute:                      "1h30m",
		2 * time.Hour:                         "2h",
		time.Hour + 5*time.Second:             "1h0m5s",
		10*time.Minute + 400*time.Millisecond: "10m",
	}

	for in, want := range tests {
		if got := formatAge(in); got != want {
			t.Errorf("formatAge(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestTruncate(t *testing.T) {
	if got := truncate("héllo", 10); got != "héllo" {
		t.Errorf("truncate short = %q", got)
	}
	if got := truncate("héllo wörld", 5); got != "héll…" {
		t.Errorf("truncate long = %q", got)
	}
}

func TestSendAlerts(t *testing.T) {
	ok := newWebhookReceiver(t, http.StatusNoContent)
	broken := newWebhookReceiver(t, http.StatusInternalServerError)

	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	const secret = "s3cr3t-token"
	hooks := []config.WebhookConfig{
		{Name: "ok", URL: ok.URL + "/hook", Format: config.WebhookJSON},
		{Name: "broken", URL: broken.URL + "/" + secret, Format: config.WebhookSlack},
		{Name: "closed", URL: closed.URL + "/" + secret, Format: config.WebhookDiscord},
	}

	plan, report := mixedRound(t)
	event := newAlertEvent(1, watchTestStart, report, firstAlerts(plan, report))

	results := sendAlerts(context.Background(), http.DefaultClient, hooks, event)

	if results[0].Webhook != "ok" || results[0].Err != nil {
		t.Errorf("ok: %+v", results[0])
	}
	if results[1].Webhook != "broken" || results[1].Err == nil || results[1].Err.Error() != "HTTP 500" {
		t.Errorf("broken: %+v", results[1])
	}
	if results[2].Webhook != "closed" || results[2].Err == nil {
		t.Errorf("closed: %+v", results[2])
	}

	for _, r := range results {
		// The host may appear, as in "dial tcp HOST:PORT"; the path, which
		// holds the token, must not.
		if r.Err != nil && strings.Contains(r.Err.Error(), secret) {
			t.Errorf("%s: error leaks the webhook URL: %v", r.Webhook, r.Err)
		}
	}

	if got := len(ok.received()); got != 1 {
		t.Errorf("ok received %d alerts, want 1", got)
	}

	summary := describeAlertResults(results)
	if !strings.HasPrefix(summary, "sent to ok; failed for broken (HTTP 500), closed (") {
		t.Errorf("summary = %q", summary)
	}
}

func TestWatch_SendsAlertsOnChanges(t *testing.T) {
	hook := newWebhookReceiver(t, http.StatusOK)

	path := writeTestConfig(t, `
timeout: 5s
block_lag_threshold: 3
rpcs:
  - name: eth-a
    url: https://eth-a.example.com
  - name: eth-b
    url: https://eth-b.example.com
webhooks:
  - name: ops
    url: `+hook.URL+`
`)

	f := newFakeWatch(t, map[int]map[string]uint64{
		1: {"eth-a": 100, "eth-b": 100}, // all healthy: no alert
		2: {"eth-a": 110, "eth-b": 101}, // eth-b lagging
		3: {"eth-a": 120, "eth-b": 101}, // still lagging: no alert
		4: {"eth-a": 130, "eth-b": 130}, // recovered
	})

	var stdout, stderr bytes.Buffer
	err := f.watcher().run(context.Background(), watchOptions{
		checkOptions: checkOptions{configPath: path, output: outputTable},
		interval:     time.Minute,
		count:        4,
		metricsAddr:  "127.0.0.1:0",
	}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	bodies := hook.received()
	if len(bodies) != 2 {
		t.Fatalf("expected 2 alerts, got %d: %q", len(bodies), bodies)
	}

	var first, second alertEvent
	if err := json.Unmarshal([]byte(bodies[0]), &first); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(bodies[1]), &second); err != nil {
		t.Fatal(err)
	}

	if first.Round != 2 || len(first.Changes) != 1 || first.Changes[0].RPC != "eth-b" ||
		first.Changes[0].Status != StatusLagging || first.Changes[0].PreviousStatus != StatusHealthy {
		t.Errorf("unexpected first alert: %s", bodies[0])
	}

	if second.Round != 4 || len(second.Changes) != 1 || second.Changes[0].Status != StatusHealthy {
		t.Errorf("unexpected second alert: %s", bodies[1])
	}

	if got := strings.Count(stdout.String(), "Alert: sent to ops\n"); got != 2 {
		t.Errorf("expected 2 alert lines, got %d:\n%s", got, stdout.String())
	}
}

func TestWatch_AlertsOnUnhealthyStartAndShowsFailures(t *testing.T) {
	hook := newWebhookReceiver(t, http.StatusBadGateway)

	path := writeTestConfig(t, `
timeout: 5s
rpcs:
  - name: eth-a
    url: https://eth-a.example.com
  - name: eth-b
    url: https://eth-b.example.com
webhooks:
  - name: pager
    url: `+hook.URL+`
    format: slack
`)

	f := newFakeWatch(t, map[int]map[string]uint64{1: {"eth-a": 100}})

	w := f.watcher()
	w.live = true

	var stdout, stderr bytes.Buffer
	_ = w.run(context.Background(), watchOptions{
		checkOptions: checkOptions{configPath: path, output: outputTable},
		interval:     time.Minute,
		count:        1,
	}, &stdout, &stderr)

	bodies := hook.received()
	if len(bodies) != 1 || !strings.Contains(bodies[0], "eth-b: FAILED (connection failed)") {
		t.Fatalf("expected one slack alert for eth-b, got %q", bodies)
	}

	assertContains(t, lastFrame(stdout.String()),
		"Last alert:\n  10:00:00  round 1  failed for pager (HTTP 502)\n",
	)
}

func TestMetrics_AlertCounters(t *testing.T) {
	plan, _ := mixedRound(t)
	plan.webhooks = []config.WebhookConfig{{Name: "ops"}, {Name: "pager"}}

	store := newMetricsStore(plan)
	store.recordAlerts([]alertResult{{Webhook: "ops"}, {Webhook: "pager", Err: io.EOF}})
	store.recordAlerts([]alertResult{{Webhook: "ops"}, {Webhook: "unknown"}})

	var out bytes.Buffer
	store.write(&out)

	assertContains(t, out.String(),
		"# TYPE chainpulse_alerts_total counter\n",
		`chainpulse_alerts_total{webhook="ops",result="sent"} 2`+"\n",
		`chainpulse_alerts_total{webhook="ops",result="failed"} 0`+"\n",
		`chainpulse_alerts_total{webhook="pager",result="sent"} 0`+"\n",
		`chainpulse_alerts_total{webhook="pager",result="failed"} 1`+"\n",
	)
	assertNotContains(t, out.String(), "unknown")
}

func TestWatch_AlertConfirmRoundsFromConfig(t *testing.T) {
	hook := newWebhookReceiver(t, http.StatusOK)

	path := writeTestConfig(t, `
timeout: 5s
block_lag_threshold: 3
alert_confirm_rounds: 2
rpcs:
  - name: eth-a
    url: https://eth-a.example.com
  - name: eth-b
    url: https://eth-b.example.com
webhooks:
  - name: ops
    url: `+hook.URL+`
`)

	f := newFakeWatch(t, map[int]map[string]uint64{
		1: {"eth-a": 100, "eth-b": 100},
		2: {"eth-a": 110, "eth-b": 101}, // eth-b lagging once
		3: {"eth-a": 120, "eth-b": 120}, // back: flap, no alert
		4: {"eth-a": 130},               // eth-b failed
		5: {"eth-a": 140},               // still failed: confirmed
	})

	var stdout, stderr bytes.Buffer
	_ = f.watcher().run(context.Background(), watchOptions{
		checkOptions: checkOptions{configPath: path, output: outputTable},
		interval:     time.Minute,
		count:        5,
	}, &stdout, &stderr)

	bodies := hook.received()
	if len(bodies) != 1 {
		t.Fatalf("expected 1 alert, got %d: %q", len(bodies), bodies)
	}

	var event alertEvent
	if err := json.Unmarshal([]byte(bodies[0]), &event); err != nil {
		t.Fatal(err)
	}

	c := event.Changes[0]
	if event.Round != 5 || c.RPC != "eth-b" || c.PreviousStatus != StatusHealthy || c.Status != StatusFailed {
		t.Errorf("unexpected alert: %s", bodies[0])
	}

	if want := watchTestStart.Add(3 * time.Minute); !c.Since.Equal(want) {
		t.Errorf("since = %v, want the start of round 4 (%v)", c.Since, want)
	}

	// The table still shows every raw change; only alerts are held back.
	assertContains(t, stdout.String(), "eth-b: HEALTHY -> LAGGING", "eth-b: LAGGING -> HEALTHY")
}
