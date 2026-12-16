package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/arjunychauhan/chainpulse/internal/config"
)

// webhookTimeout bounds each webhook request, so that a slow receiver
// delays the next round by at most this long.
const webhookTimeout = 10 * time.Second

// discordMaxContent is the longest message Discord accepts.
const discordMaxContent = 2000

// alertChange is one RPC to alert on: its status changed, it started out
// unhealthy, or it is still unhealthy and a reminder is due.
type alertChange struct {
	RPC string `json:"rpc"`

	// PreviousStatus is the status last alerted on. It is omitted for an
	// RPC that has not had a confirmed status before, such as one that is
	// already failing when watch starts.
	PreviousStatus RPCStatus `json:"previous_status,omitempty"`
	Status         RPCStatus `json:"status"`

	// Since is the start of the first round in a row with Status.
	Since time.Time `json:"since"`

	// Reminder marks a repeated alert for an RPC that is still unhealthy.
	Reminder bool `json:"reminder,omitempty"`

	ChainID     *uint64 `json:"chain_id,omitempty"`
	BlockNumber *uint64 `json:"block_number,omitempty"`
	Lag         *uint64 `json:"lag,omitempty"`
	Error       string  `json:"error,omitempty"`
}

// statusSummary counts the RPCs with each status.
type statusSummary struct {
	Healthy int `json:"healthy"`
	Lagging int `json:"lagging"`
	Failed  int `json:"failed"`
}

// alertEvent is the JSON body sent to json-format webhooks.
type alertEvent struct {
	Source  string        `json:"source"`
	Time    time.Time     `json:"time"`
	Round   int           `json:"round"`
	Summary statusSummary `json:"summary"`
	Changes []alertChange `json:"changes"`
}

// alertResult is the outcome of sending one alert to one webhook.
type alertResult struct {
	Webhook string
	Err     error
}

// alertTracker decides, round by round, which status changes to alert on.
//
// A new status is alerted on once it has held for confirmRounds rounds in a
// row, and changes are measured against the status last alerted on, not the
// previous round. An RPC that flaps between HEALTHY and LAGGING faster than
// that never alerts. While an RPC stays LAGGING or FAILED, the alert is
// repeated every repeatInterval, if that is not zero.
type alertTracker struct {
	confirmRounds  int
	repeatInterval time.Duration
	rpcs           []rpcAlertState
}

// rpcAlertState is what alertTracker remembers about one RPC.
type rpcAlertState struct {
	// reported is the status last alerted on, or "" before the first one.
	// The first HEALTHY status is recorded at once, without an alert.
	reported   RPCStatus
	reportedAt time.Time

	// streak counts the rounds in a row with status streakStatus, which
	// began in the round that started at since.
	streakStatus RPCStatus
	streak       int
	since        time.Time
}

func newAlertTracker(rpcs, confirmRounds int, repeatInterval time.Duration) *alertTracker {
	if confirmRounds < 1 {
		confirmRounds = 1
	}

	return &alertTracker{
		confirmRounds:  confirmRounds,
		repeatInterval: repeatInterval,
		rpcs:           make([]rpcAlertState, rpcs),
	}
}

// update records a round that started at start and returns what to alert
// on: confirmed status changes and reminders that are due.
func (t *alertTracker) update(plan checkPlan, start time.Time, report roundReport) []alertChange {
	var changes []alertChange

	for i, rpc := range plan.rpcs {
		state := &t.rpcs[i]
		status := report.statuses[i]

		if status == state.streakStatus {
			state.streak++
		} else {
			state.streakStatus = status
			state.streak = 1
			state.since = start
		}

		// A healthy baseline sends nothing, so it needs no confirmation.
		// Without it, an RPC that flaps early on and then fails would be
		// reported as failing since watch started.
		if state.reported == "" && status == StatusHealthy {
			state.reported = status
			state.reportedAt = start
			continue
		}

		if state.streak < t.confirmRounds {
			continue
		}

		var change alertChange

		switch {
		case status != state.reported:
			change = alertChange{PreviousStatus: state.reported}

		case status != StatusHealthy && t.repeatInterval > 0 && start.Sub(state.reportedAt) >= t.repeatInterval:
			change = alertChange{PreviousStatus: status, Reminder: true}

		default:
			continue
		}

		change.RPC = rpc.Name
		change.Status = status
		change.Since = state.since.UTC()
		fillAlertDetails(&change, i, report)

		state.reported = status
		state.reportedAt = start

		changes = append(changes, change)
	}

	return changes
}

// fillAlertDetails adds the round's block, lag or error for the RPC at
// index i.
func fillAlertDetails(change *alertChange, i int, report roundReport) {
	if result := report.results[i]; result.Failed != nil {
		change.Error = result.Failed.Error.Error()
	} else {
		chainID, block := result.Success.ChainID, result.Success.BlockNumber
		change.ChainID = &chainID
		change.BlockNumber = &block
	}

	if lag := report.lags[i]; lag != nil {
		value := lag.Lag
		change.Lag = &value
	}
}

// summarize counts the RPCs with each status in report.
func summarize(report roundReport) statusSummary {
	var summary statusSummary
	for _, status := range report.statuses {
		switch status {
		case StatusHealthy:
			summary.Healthy++
		case StatusLagging:
			summary.Lagging++
		case StatusFailed:
			summary.Failed++
		}
	}
	return summary
}

func newAlertEvent(round int, start time.Time, report roundReport, changes []alertChange) alertEvent {
	return alertEvent{
		Source:  "chainpulse",
		Time:    start.UTC(),
		Round:   round,
		Summary: summarize(report),
		Changes: changes,
	}
}

// alertText is the chat message sent to Slack and Discord.
func alertText(event alertEvent) string {
	var b strings.Builder

	fmt.Fprintf(&b, "ChainPulse round %d: %d healthy, %d lagging, %d failed",
		event.Round, event.Summary.Healthy, event.Summary.Lagging, event.Summary.Failed)

	for _, c := range event.Changes {
		b.WriteString("\n• ")
		b.WriteString(c.RPC)
		b.WriteString(": ")

		switch {
		case c.Reminder:
			fmt.Fprintf(&b, "still %s for %s", c.Status, formatAge(event.Time.Sub(c.Since)))
		case c.PreviousStatus != "":
			fmt.Fprintf(&b, "%s -> %s", c.PreviousStatus, c.Status)
		default:
			b.WriteString(string(c.Status))
		}

		switch {
		case c.Status == StatusFailed:
			fmt.Fprintf(&b, " (%s)", c.Error)
		case c.Status == StatusLagging && c.Lag != nil:
			fmt.Fprintf(&b, " (%d blocks behind)", *c.Lag)
		}
	}

	return b.String()
}

// alertBody encodes event in a webhook's format.
func alertBody(format config.WebhookFormat, event alertEvent) ([]byte, error) {
	switch format {
	case config.WebhookSlack:
		return json.Marshal(map[string]string{"text": alertText(event)})
	case config.WebhookDiscord:
		return json.Marshal(map[string]string{"content": truncate(alertText(event), discordMaxContent)})
	default:
		return json.Marshal(event)
	}
}

// formatAge prints d in whole seconds without trailing zero units, such as
// "45m" or "1h30m".
func formatAge(d time.Duration) string {
	s := d.Round(time.Second).String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// truncate shortens s to at most max characters.
func truncate(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max-1]) + "…"
}

// sendAlerts posts event to every webhook at once and returns one result
// per webhook, in order.
func sendAlerts(ctx context.Context, client *http.Client, hooks []config.WebhookConfig, event alertEvent) []alertResult {
	results := make([]alertResult, len(hooks))

	var wg sync.WaitGroup
	for i, hook := range hooks {
		wg.Add(1)
		go func(i int, hook config.WebhookConfig) {
			defer wg.Done()
			results[i] = alertResult{Webhook: hook.Name, Err: sendAlert(ctx, client, hook, event)}
		}(i, hook)
	}
	wg.Wait()

	return results
}

// sendAlert posts event to one webhook. Errors never include the webhook's
// URL, which is a secret.
func sendAlert(ctx context.Context, client *http.Client, hook config.WebhookConfig, event alertEvent) error {
	body, err := alertBody(hook.Format, event)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, webhookTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook.URL, bytes.NewReader(body))
	if err != nil {
		return errors.New("invalid webhook URL")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "ChainPulse/"+version)

	resp, err := client.Do(req)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			return urlErr.Err
		}
		return err
	}
	defer resp.Body.Close()

	// Drain a little of the body so the connection can be reused.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	return nil
}

// describeAlertResults summarizes where an alert went, such as
// "sent to ops-slack; failed for pager (HTTP 500)".
func describeAlertResults(results []alertResult) string {
	var sent, failed []string

	for _, r := range results {
		if r.Err == nil {
			sent = append(sent, r.Webhook)
		} else {
			failed = append(failed, fmt.Sprintf("%s (%v)", r.Webhook, r.Err))
		}
	}

	var parts []string
	if len(sent) > 0 {
		parts = append(parts, "sent to "+strings.Join(sent, ", "))
	}
	if len(failed) > 0 {
		parts = append(parts, "failed for "+strings.Join(failed, ", "))
	}

	return strings.Join(parts, "; ")
}
