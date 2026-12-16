package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/spf13/cobra"
)

const (
	// defaultWatchInterval is the default time between the starts of two
	// rounds of checks.
	defaultWatchInterval = 30 * time.Second

	// minWatchInterval keeps watch from flooding RPC providers.
	minWatchInterval = time.Second
)

type watchOptions struct {
	checkOptions

	interval time.Duration

	// count is the number of rounds to run; 0 means until interrupted.
	count int

	// metricsAddr, if set, is where Prometheus metrics are served.
	metricsAddr string

	// apiAddr, if set, is where the REST API is served. It may equal
	// metricsAddr, in which case one server serves both.
	apiAddr string
}

const watchLong = `Check EVM RPC endpoints repeatedly until stopped.

watch runs the same checks as check, once per --interval. In a terminal,
it shows one table and updates it in place after every round, with colored
statuses (set NO_COLOR to turn colors off) and a list of recent status
changes, such as HEALTHY -> LAGGING.

When output is redirected to a file or pipe, or with --output list, each
round is printed below the previous one instead, with its time, a summary
and the RPCs whose status changed.

Webhooks listed in the config file get an alert whenever an RPC's status
changes, and after the first round for every RPC that is not healthy. Set
alert_confirm_rounds in the config file to alert only on a status that
holds for that many rounds, and alert_repeat_interval to repeat the alert
while an RPC stays unhealthy.

With --metrics-addr, watch also serves the latest round's results as
Prometheus metrics at http://ADDR/metrics. Metrics are labelled with RPC
names, never URLs.

With --api-addr, watch also serves the latest round's results as JSON at
http://ADDR/api/v1/status. The API is read-only and has no authentication.
It can share an address with --metrics-addr.

A round that takes longer than --interval is followed by the next round at
once. Press Ctrl+C to stop; a round in progress is cancelled and discarded.
Use --count to stop after a fixed number of rounds.

Exit code 0 means every RPC was healthy in the last completed round. Exit
code 1 means an RPC failed or was lagging in that round, no round completed,
or the command encountered an error.`

const watchExample = `  chainpulse watch --config chainpulse.yaml
  chainpulse watch --config chainpulse.yaml --interval 1m
  chainpulse watch --rpc https://your-rpc-endpoint --interval 10s --count 6
  chainpulse watch --config chainpulse.yaml --metrics-addr :9184
  chainpulse watch --config chainpulse.yaml --api-addr 127.0.0.1:8080`

// watcher runs rounds of checks. now and wait are injected so that tests can
// run without real delays.
type watcher struct {
	checkRPC RPCCheckFunc
	now      func() time.Time

	// wait blocks for d, or until ctx is cancelled, in which case it
	// returns ctx.Err().
	wait func(ctx context.Context, d time.Duration) error

	// live redraws a single table in place instead of printing each round
	// below the last. It applies only to --output table.
	live bool

	// color colors statuses in live mode.
	color bool

	// webhookClient sends alerts. nil means http.DefaultClient.
	webhookClient *http.Client
}

func newWatchCmd(checkRPC RPCCheckFunc) *cobra.Command {
	var opts watchOptions

	cmd := &cobra.Command{
		Use:     "watch",
		Short:   "Check EVM RPC endpoints repeatedly",
		Long:    watchLong,
		Example: watchExample,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.timeoutSet = cmd.Flags().Changed("timeout")

			w := watcher{
				checkRPC: checkRPC,
				now:      time.Now,
				wait:     sleepContext,
			}

			// Redraw in place only on a terminal: logs and pipes get every
			// round appended.
			if f, ok := cmd.OutOrStdout().(*os.File); ok && ansiTerminal(f) {
				w.live = true
				w.color = os.Getenv("NO_COLOR") == ""
			}

			return w.run(cmd.Context(), opts, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}

	addTargetFlags(cmd, &opts.checkOptions)
	addOutputFlag(cmd, &opts.output, outputTable)

	flags := cmd.Flags()
	flags.DurationVar(&opts.interval, "interval", defaultWatchInterval, "time between the starts of two rounds of checks")
	flags.IntVar(&opts.count, "count", 0, "number of rounds to run; 0 runs until interrupted")
	flags.StringVar(&opts.metricsAddr, "metrics-addr", "", `serve Prometheus metrics at this address, such as ":9184"`)
	flags.StringVar(&opts.apiAddr, "api-addr", "", `serve the JSON REST API at this address, such as "127.0.0.1:8080"`)

	return cmd
}

// run checks the RPCs in opts once per interval, writing each round to
// stdout. It returns errUnhealthy when the last completed round had a failed
// or lagging RPC, and errInterrupted when no round completed.
func (w watcher) run(ctx context.Context, opts watchOptions, stdout, stderr io.Writer) error {
	if opts.interval < minWatchInterval {
		return fmt.Errorf("--interval must be at least %s", minWatchInterval)
	}

	if opts.count < 0 {
		return errors.New("--count must not be negative")
	}

	plan, err := resolvePlan(opts.checkOptions, stderr)
	if err != nil {
		return err
	}

	var metrics *metricsStore
	var api *apiStore

	if opts.metricsAddr != "" {
		metrics = newMetricsStore(plan)
		mux := http.NewServeMux()
		mux.Handle("/metrics", metrics)

		shared := opts.apiAddr == opts.metricsAddr
		if shared {
			api = newAPIStore(plan, opts.interval)
			api.register(mux)
		}

		server, err := startHTTPServer("--metrics-addr", opts.metricsAddr, mux)
		if err != nil {
			return err
		}
		defer server.shutdown()

		fmt.Fprintln(stderr, "Serving metrics at", server.url("/metrics"))
		if shared {
			fmt.Fprintln(stderr, "Serving API at", server.url(apiStatusPath))
		}
	}

	if opts.apiAddr != "" && api == nil {
		api = newAPIStore(plan, opts.interval)
		mux := http.NewServeMux()
		api.register(mux)

		server, err := startHTTPServer("--api-addr", opts.apiAddr, mux)
		if err != nil {
			return err
		}
		defer server.shutdown()

		fmt.Fprintln(stderr, "Serving API at", server.url(apiStatusPath))
	}

	view := w.newView(opts, plan, stdout)
	alerts := newAlertTracker(len(plan.rpcs), plan.alertConfirmRounds, plan.alertRepeatInterval)

	var last *roundReport
	var nextStart time.Time

	for round := 1; opts.count == 0 || round <= opts.count; round++ {
		if round > 1 {
			if err := w.wait(ctx, nextStart.Sub(w.now())); err != nil {
				break
			}
		}

		view.checking(round)

		start := w.now()
		nextStart = start.Add(opts.interval)

		report := runRound(ctx, plan, w.checkRPC)

		// Requests cancelled by Ctrl+C would show as failures.
		if ctx.Err() != nil {
			break
		}

		view.show(round, start, report)

		if metrics != nil {
			metrics.record(start, report)
		}

		if api != nil {
			api.record(round, start, report)
		}

		if len(plan.webhooks) > 0 {
			if changes := alerts.update(plan, start, report); len(changes) > 0 {
				event := newAlertEvent(round, start, report, changes)
				results := sendAlerts(ctx, w.client(), plan.webhooks, event)

				// Requests cancelled by Ctrl+C would show as failures.
				if ctx.Err() != nil {
					last = &report
					break
				}

				view.alerted(start, results)

				if metrics != nil {
					metrics.recordAlerts(results)
				}
			}
		}

		last = &report
	}

	if ctx.Err() != nil {
		view.stopped()
		fmt.Fprintln(stderr, "Stopped.")
	}

	if last == nil {
		return errInterrupted
	}

	if !last.healthy() {
		return errUnhealthy
	}

	return nil
}

// client returns the HTTP client for webhooks.
func (w watcher) client() *http.Client {
	if w.webhookClient != nil {
		return w.webhookClient
	}
	return http.DefaultClient
}

// newView picks how rounds are shown: a table redrawn in place on a
// terminal, or each round printed below the last.
func (w watcher) newView(opts watchOptions, plan checkPlan, stdout io.Writer) roundView {
	if !w.live || opts.output != outputTable {
		return &appendView{w: stdout, plan: plan, format: opts.output}
	}

	source := opts.configPath
	if plan.single {
		// The URL can contain an API key, so it is not shown.
		source = "--rpc"
	}

	return newLiveView(stdout, plan, source, opts.interval, w.color)
}

// printSummary writes how many RPCs had each status.
func printSummary(w io.Writer, report roundReport) {
	counts := make(map[RPCStatus]int)
	for _, status := range report.statuses {
		counts[status]++
	}

	fmt.Fprintf(w, "Summary: %d healthy, %d lagging, %d failed\n",
		counts[StatusHealthy], counts[StatusLagging], counts[StatusFailed])
}

// printChanges lists every RPC whose status differs between two rounds of
// the same plan. It prints nothing when no status changed.
func printChanges(w io.Writer, plan checkPlan, prev, curr roundReport) {
	header := false

	for i, rpc := range plan.rpcs {
		if prev.statuses[i] == curr.statuses[i] {
			continue
		}

		if !header {
			fmt.Fprintln(w, "Changes:")
			header = true
		}

		fmt.Fprintf(w, "  %s: %s -> %s\n", rpc.Name, prev.statuses[i], curr.statuses[i])
	}
}

// sleepContext waits for d, or until ctx is cancelled.
func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}

	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
