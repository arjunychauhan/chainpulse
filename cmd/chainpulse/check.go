package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/arjunychauhan/chainpulse/internal/config"
	client "github.com/arjunychauhan/chainpulse/internal/rpc"
	"github.com/spf13/cobra"
)

// singleRPCName labels the endpoint checked with --rpc.
const singleRPCName = "No name"

type SuccessResult struct {
	RPCName        string
	ChainID        uint64
	BlockNumber    uint64
	ChainIDLatency time.Duration
	BlockLatency   time.Duration
	TotalLatency   time.Duration
}

type FailedResult struct {
	RPCName string
	Error   error
}

type RPCResult struct {
	Success *SuccessResult
	Failed  *FailedResult
}

type RPCCheckResult struct {
	Index  int
	Result *RPCResult
}

// RPCCheckFunc checks one RPC. It must stop when ctx is cancelled.
type RPCCheckFunc func(
	ctx context.Context,
	rpcURL string,
	timeout time.Duration,
	name string,
) (*SuccessResult, error)

func callRPCClient(ctx context.Context, rpcURL string, timeout time.Duration, name string) (*SuccessResult, error) {
	rpcClient := client.NewClient(rpcURL)

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	chainID, chainLatency, err := rpcClient.ChainID(ctx)
	if err != nil {
		return nil, err
	}

	blockNumber, blockLatency, err := rpcClient.BlockNumber(ctx)
	if err != nil {
		return nil, err
	}

	return &SuccessResult{
		ChainID:        chainID,
		BlockNumber:    blockNumber,
		BlockLatency:   blockLatency,
		ChainIDLatency: chainLatency,
		TotalLatency:   blockLatency + chainLatency,
		RPCName:        name,
	}, nil
}

// checkRPCs checks rpcs concurrently and returns their results in the same
// order.
func checkRPCs(
	ctx context.Context,
	rpcs []config.RPCConfig,
	timeout time.Duration,
	checkRPC RPCCheckFunc,
) []*RPCResult {
	resultsChan := make(chan RPCCheckResult, len(rpcs))

	for i, rpc := range rpcs {
		go func(i int, rpc config.RPCConfig) {
			data, err := checkRPC(ctx, rpc.URL, timeout, rpc.Name)

			if err != nil {
				resultsChan <- RPCCheckResult{
					Index: i,
					Result: &RPCResult{
						Failed: &FailedResult{
							RPCName: rpc.Name,
							Error:   err,
						},
					},
				}
				return
			}

			resultsChan <- RPCCheckResult{
				Index: i,
				Result: &RPCResult{
					Success: data,
				},
			}
		}(i, rpc)
	}

	results := make([]*RPCResult, len(rpcs))

	for i := 0; i < len(rpcs); i++ {
		result := <-resultsChan
		results[result.Index] = result.Result
	}

	return results
}

type checkOptions struct {
	rpcURL     string
	configPath string
	timeout    time.Duration
	output     outputFormat

	// timeoutSet reports whether --timeout was given explicitly.
	timeoutSet bool
}

// addTargetFlags registers the flags that select which RPCs to check. check
// and watch share them.
func addTargetFlags(cmd *cobra.Command, opts *checkOptions) {
	flags := cmd.Flags()
	flags.StringVar(&opts.rpcURL, "rpc", "", "EVM JSON-RPC endpoint URL to check")
	flags.StringVar(&opts.configPath, "config", "", "path to a ChainPulse YAML config file")
	flags.DurationVar(&opts.timeout, "timeout", config.DefaultTimeout, "RPC request timeout when using --rpc")

	// This fails only for a flag that does not exist.
	_ = cmd.MarkFlagFilename("config", "yaml", "yml")

	cmd.MarkFlagsOneRequired("rpc", "config")
	cmd.MarkFlagsMutuallyExclusive("rpc", "config")
}

const checkLong = `Check one or more EVM RPC endpoints.

With --rpc, ChainPulse checks a single endpoint and reports its chain ID,
block number and latency.

With --config, ChainPulse checks every endpoint in a YAML config file
concurrently, compares block heights between endpoints on the same chain,
and reports each endpoint as HEALTHY, LAGGING or FAILED. The timeout comes
from the config file; --timeout applies only to --rpc.

Exit code 0 means every checked RPC is healthy. Exit code 1 means an RPC
failed, an RPC is lagging, or the command encountered an error.`

const checkExample = `  chainpulse check --rpc https://your-rpc-endpoint --timeout 10s
  chainpulse check --config chainpulse.yaml
  chainpulse check --config chainpulse.yaml --output table`

func newCheckCmd(checkRPC RPCCheckFunc) *cobra.Command {
	var opts checkOptions

	cmd := &cobra.Command{
		Use:     "check",
		Short:   "Check one or more EVM RPC endpoints",
		Long:    checkLong,
		Example: checkExample,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.timeoutSet = cmd.Flags().Changed("timeout")
			return runCheck(cmd.Context(), opts, checkRPC, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}

	addTargetFlags(cmd, &opts)
	addOutputFlag(cmd, &opts.output, outputList)

	return cmd
}

// checkPlan is a validated set of RPCs to check.
type checkPlan struct {
	rpcs      []config.RPCConfig
	timeout   time.Duration
	threshold uint64

	// webhooks receive alerts from watch, as alertConfirmRounds and
	// alertRepeatInterval direct. check does not use them.
	webhooks            []config.WebhookConfig
	alertConfirmRounds  int
	alertRepeatInterval time.Duration

	// single reports whether the plan came from --rpc. Single-RPC checks
	// have nothing to compare against, so they skip lag analysis.
	single bool
}

// resolvePlan validates opts and loads the config file, if any. Warnings go
// to stderr.
func resolvePlan(opts checkOptions, stderr io.Writer) (checkPlan, error) {
	if opts.configPath != "" {
		if opts.timeoutSet {
			fmt.Fprintln(stderr, "Warning: --timeout is ignored with --config; set timeout in the config file")
		}

		cfg, err := config.Load(opts.configPath)
		if err != nil {
			return checkPlan{}, fmt.Errorf("loading config: %w", err)
		}

		return checkPlan{
			rpcs:      cfg.RPCs,
			timeout:   cfg.Timeout,
			threshold: cfg.BlockLagThreshold,
			webhooks:  cfg.Webhooks,

			alertConfirmRounds:  cfg.AlertConfirmRounds,
			alertRepeatInterval: cfg.AlertRepeatInterval,
		}, nil
	}

	// Cobra counts an explicit --rpc "" as set.
	if opts.rpcURL == "" {
		return checkPlan{}, errors.New("--rpc or --config is required")
	}

	if err := config.ValidateRPCURL(opts.rpcURL); err != nil {
		return checkPlan{}, fmt.Errorf("--rpc %w", err)
	}

	if opts.timeout <= 0 {
		return checkPlan{}, errors.New("--timeout must be greater than zero")
	}

	if opts.timeout > config.MaxTimeout {
		return checkPlan{}, fmt.Errorf("--timeout must be at most %s", config.MaxTimeout)
	}

	return checkPlan{
		rpcs:    []config.RPCConfig{{Name: singleRPCName, URL: opts.rpcURL}},
		timeout: opts.timeout,
		single:  true,
	}, nil
}

// roundReport holds the outcome of checking every RPC in a plan once.
type roundReport struct {
	results []*RPCResult

	// lags holds the lag analysis for each result, in the same order. It is
	// nil for failed RPCs and in single-RPC mode.
	lags []*LagResult

	// statuses holds each RPC's status, in the same order as results.
	statuses []RPCStatus
}

// healthy reports whether every RPC in the round is HEALTHY.
func (r roundReport) healthy() bool {
	for _, status := range r.statuses {
		if status != StatusHealthy {
			return false
		}
	}
	return true
}

// runRound checks every RPC in plan once.
func runRound(ctx context.Context, plan checkPlan, checkRPC RPCCheckFunc) roundReport {
	results := checkRPCs(ctx, plan.rpcs, plan.timeout, checkRPC)

	report := roundReport{
		results:  results,
		lags:     make([]*LagResult, len(results)),
		statuses: make([]RPCStatus, len(results)),
	}

	var resultLags []LagResult
	if !plan.single {
		resultLags = analyzeLag(results, plan.threshold)
	}

	lagIndex := 0

	for i, result := range results {
		switch {
		case result.Failed != nil:
			report.statuses[i] = StatusFailed
		case plan.single:
			report.statuses[i] = StatusHealthy
		default:
			report.lags[i] = &resultLags[lagIndex]
			report.statuses[i] = resultLags[lagIndex].Status
			lagIndex++
		}
	}

	return report
}

// printReport writes every result in the round, in plan order.
func printReport(w io.Writer, report roundReport) {
	for i, result := range report.results {
		if result.Failed != nil {
			printFailedResult(w, result.Failed)
			continue
		}

		printSuccessResult(w, result.Success, report.lags[i])
	}
}

// runCheck runs the check command, writing results to stdout and warnings
// to stderr. It returns errUnhealthy when any RPC failed or is lagging.
func runCheck(ctx context.Context, opts checkOptions, checkRPC RPCCheckFunc, stdout, stderr io.Writer) error {
	plan, err := resolvePlan(opts, stderr)
	if err != nil {
		return err
	}

	report := runRound(ctx, plan, checkRPC)
	printRound(stdout, plan, report, opts.output)

	if !report.healthy() {
		return errUnhealthy
	}

	return nil
}

func printSuccessResult(w io.Writer, data *SuccessResult, resultLag *LagResult) {
	fmt.Fprintln(w, "RPC: ", data.RPCName)
	fmt.Fprintln(w, "Chain ID: ", data.ChainID)
	fmt.Fprintln(w, "Block Number: ", data.BlockNumber)
	fmt.Fprintln(w, "Chain Latency: ", data.ChainIDLatency)
	fmt.Fprintln(w, "Block Latency: ", data.BlockLatency)
	fmt.Fprintln(w, "Total Latency: ", data.TotalLatency)

	if resultLag != nil {
		fmt.Fprintln(w, "Lag:", resultLag.Lag)
		fmt.Fprintln(w, "Status:", resultLag.Status)
	}

	fmt.Fprintln(w, "------------------------------------------")
}

func printFailedResult(w io.Writer, result *FailedResult) {
	fmt.Fprintln(w, "RPC:", result.RPCName)
	fmt.Fprintln(w, "Status: FAILED")
	fmt.Fprintln(w, "Error:", result.Error)
	fmt.Fprintln(w, "------------------------------------------")
}
