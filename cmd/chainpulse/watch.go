package main

import (
	"context"
	"errors"
	"fmt"
	"io"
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
}

const watchLong = `Check EVM RPC endpoints repeatedly until stopped.

watch runs the same checks as check, once per --interval, and prints each
round as a table with its time and a summary. Use --output list for the
same per-RPC output as check. From the second round on, watch also lists
every RPC whose status changed, such as HEALTHY -> LAGGING.

With --metrics-addr, watch also serves the latest round's results as
Prometheus metrics at http://ADDR/metrics. Metrics are labelled with RPC
names, never URLs.

A round that takes longer than --interval is followed by the next round at
once. Press Ctrl+C to stop; a round in progress is cancelled and discarded.
Use --count to stop after a fixed number of rounds.

Exit code 0 means every RPC was healthy in the last completed round. Exit
code 1 means an RPC failed or was lagging in that round, no round completed,
or the command encountered an error.`

const watchExample = `  chainpulse watch --config chainpulse.yaml
  chainpulse watch --config chainpulse.yaml --interval 1m
  chainpulse watch --rpc https://your-rpc-endpoint --interval 10s --count 6
  chainpulse watch --config chainpulse.yaml --metrics-addr :9184`

// watcher runs rounds of checks. now and wait are injected so that tests can
// run without real delays.
type watcher struct {
	checkRPC RPCCheckFunc
	now      func() time.Time

	// wait blocks for d, or until ctx is cancelled, in which case it
	// returns ctx.Err().
	wait func(ctx context.Context, d time.Duration) error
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

			return w.run(cmd.Context(), opts, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}

	addTargetFlags(cmd, &opts.checkOptions)
	addOutputFlag(cmd, &opts.output, outputTable)

	flags := cmd.Flags()
	flags.DurationVar(&opts.interval, "interval", defaultWatchInterval, "time between the starts of two rounds of checks")
	flags.IntVar(&opts.count, "count", 0, "number of rounds to run; 0 runs until interrupted")
	flags.StringVar(&opts.metricsAddr, "metrics-addr", "", `serve Prometheus metrics at this address, such as ":9184"`)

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

	if opts.metricsAddr != "" {
		metrics = newMetricsStore(plan)

		server, err := startMetricsServer(opts.metricsAddr, metrics)
		if err != nil {
			return err
		}
		defer server.shutdown()

		fmt.Fprintln(stderr, "Serving metrics at", server.url())
	}

	var last *roundReport
	var nextStart time.Time

	for round := 1; opts.count == 0 || round <= opts.count; round++ {
		if round > 1 {
			if err := w.wait(ctx, nextStart.Sub(w.now())); err != nil {
				break
			}
		}

		start := w.now()
		nextStart = start.Add(opts.interval)

		report := runRound(ctx, plan, w.checkRPC)

		// Requests cancelled by Ctrl+C would show as failures.
		if ctx.Err() != nil {
			break
		}

		if round > 1 {
			fmt.Fprintln(stdout)
		}

		fmt.Fprintf(stdout, "=== Round %d at %s ===\n", round, start.Format(time.RFC3339))
		printRound(stdout, plan, report, opts.output)
		printSummary(stdout, report)

		if last != nil {
			printChanges(stdout, plan, *last, report)
		}

		if metrics != nil {
			metrics.record(start, report)
		}

		last = &report
	}

	if ctx.Err() != nil {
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
