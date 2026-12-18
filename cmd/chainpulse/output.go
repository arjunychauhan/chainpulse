package main

import (
	"fmt"
	"io"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

// outputFormat selects how a round of results is printed.
type outputFormat string

const (
	// outputList prints one block of lines per RPC.
	outputList outputFormat = "list"

	// outputTable prints one row per RPC, with errors listed below.
	outputTable outputFormat = "table"
)

// String, Set and Type let outputFormat be used as a pflag.Value.
func (f *outputFormat) String() string { return string(*f) }

func (f *outputFormat) Set(value string) error {
	switch outputFormat(value) {
	case outputList, outputTable:
		*f = outputFormat(value)
		return nil
	default:
		return fmt.Errorf("must be %q or %q", outputList, outputTable)
	}
}

func (f *outputFormat) Type() string { return "format" }

// addOutputFlag registers --output with the given default.
func addOutputFlag(cmd *cobra.Command, format *outputFormat, def outputFormat) {
	*format = def
	cmd.Flags().Var(format, "output", `output format: "table" or "list"`)

	// This fails only for a flag that does not exist.
	_ = cmd.RegisterFlagCompletionFunc("output", cobra.FixedCompletions(
		[]cobra.Completion{
			cobra.CompletionWithDesc(string(outputTable), "one row per RPC"),
			cobra.CompletionWithDesc(string(outputList), "full detail per RPC"),
		},
		cobra.ShellCompDirectiveNoFileComp,
	))
}

// printRound writes every result in the round, in plan order.
func printRound(w io.Writer, plan checkPlan, report roundReport, format outputFormat) {
	if format == outputTable {
		printTable(w, plan, report, false)
		return
	}

	printReport(w, report)
}

// noValue fills table cells that do not apply, such as the block number of
// a failed RPC.
const noValue = "-"

// printTable writes one row per RPC. Errors are listed after the table, so
// that long messages do not stretch it. With color, statuses are colored
// with ANSI escape codes.
func printTable(w io.Writer, plan checkPlan, report roundReport, color bool) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "RPC\t%s\tCHAIN\tBLOCK\tLAG\tLATENCY\n", paint("STATUS", ansiDefault, color))

	for i, result := range report.results {
		name := plan.rpcs[i].Name
		status := paint(string(report.statuses[i]), statusColor[report.statuses[i]], color)

		if result.Failed != nil {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", name, status, noValue, noValue, noValue, noValue)
			continue
		}

		success := result.Success
		lag := noValue
		if report.lags[i] != nil {
			lag = strconv.FormatUint(report.lags[i].Lag, 10)
		}

		fmt.Fprintf(tw, "%s\t%s\t%d\t%d\t%s\t%s\n",
			name, status, success.ChainID, success.BlockNumber, lag, formatLatency(success.TotalLatency))
	}

	tw.Flush()

	header := false
	for i, result := range report.results {
		if result.Failed == nil {
			continue
		}

		if !header {
			fmt.Fprintln(w, "Errors:")
			header = true
		}

		fmt.Fprintf(w, "  %s: %v\n", plan.rpcs[i].Name, result.Failed.Error)
	}
}

// formatLatency rounds d to a precision that suits a table column.
func formatLatency(d time.Duration) string {
	if d < time.Millisecond {
		return d.Round(time.Microsecond).String()
	}
	return d.Round(time.Millisecond).String()
}

// ANSI color codes. tabwriter counts escape codes as text, so every code
// used in the STATUS column, the header's included, has the same length,
// which keeps the column aligned.
const (
	ansiDefault = "\x1b[39m"
	ansiGreen   = "\x1b[32m"
	ansiYellow  = "\x1b[33m"
	ansiRed     = "\x1b[31m"
	ansiReset   = "\x1b[0m"
)

var statusColor = map[RPCStatus]string{
	StatusHealthy: ansiGreen,
	StatusLagging: ansiYellow,
	StatusFailed:  ansiRed,
}

// paint wraps text in code when color is on.
func paint(text, code string, color bool) string {
	if !color {
		return text
	}
	return code + text + ansiReset
}
