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

type RPCCheckFunc func(
	rpcURL string,
	timeout time.Duration,
	name string,
) (*SuccessResult, error)

func callRPCClient(rpcURL string, timeout time.Duration, name string) (*SuccessResult, error) {
	rpcClient := client.NewClient(rpcURL)

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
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

func checkRPCs(
	rpcs []config.RPCConfig,
	timeout time.Duration,
	checkRPC RPCCheckFunc,
) ([]*RPCResult, error) {
	resultsChan := make(chan RPCCheckResult, len(rpcs))

	for i, rpc := range rpcs {
		go func(i int, rpc config.RPCConfig) {
			data, err := checkRPC(rpc.URL, timeout, rpc.Name)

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

	return results, nil
}

type checkOptions struct {
	rpcURL     string
	configPath string
	timeout    time.Duration

	// timeoutSet reports whether --timeout was given explicitly.
	timeoutSet bool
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
  chainpulse check --config chainpulse.yaml`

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
			return runCheck(opts, checkRPC, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}

	flags := cmd.Flags()
	flags.StringVar(&opts.rpcURL, "rpc", "", "EVM JSON-RPC endpoint URL to check")
	flags.StringVar(&opts.configPath, "config", "", "path to a ChainPulse YAML config file")
	flags.DurationVar(&opts.timeout, "timeout", config.DefaultTimeout, "RPC request timeout when using --rpc")

	cmd.MarkFlagsOneRequired("rpc", "config")
	cmd.MarkFlagsMutuallyExclusive("rpc", "config")

	return cmd
}

// runCheck runs the check command, writing results to stdout and warnings
// to stderr. It returns errUnhealthy when any RPC failed or is lagging.
func runCheck(opts checkOptions, checkRPC RPCCheckFunc, stdout, stderr io.Writer) error {
	if opts.configPath != "" {
		if opts.timeoutSet {
			fmt.Fprintln(stderr, "Warning: --timeout is ignored with --config; set timeout in the config file")
		}
		return runConfigCheck(opts.configPath, checkRPC, stdout)
	}

	// Cobra counts an explicit --rpc "" as set.
	if opts.rpcURL == "" {
		return errors.New("--rpc or --config is required")
	}

	if err := config.ValidateRPCURL(opts.rpcURL); err != nil {
		return fmt.Errorf("--rpc %w", err)
	}

	if opts.timeout <= 0 {
		return errors.New("--timeout must be greater than zero")
	}

	if opts.timeout > config.MaxTimeout {
		return fmt.Errorf("--timeout must be at most %s", config.MaxTimeout)
	}

	data, err := checkRPC(opts.rpcURL, opts.timeout, singleRPCName)
	if err != nil {
		printFailedResult(stdout, &FailedResult{
			RPCName: singleRPCName,
			Error:   err,
		})
		return errUnhealthy
	}

	printSuccessResult(stdout, data, nil)

	return nil
}

func runConfigCheck(configPath string, checkRPC RPCCheckFunc, stdout io.Writer) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}

	results, err := checkRPCs(cfg.RPCs, cfg.Timeout, checkRPC)
	if err != nil {
		return err
	}

	resultLags := analyzeLag(results, cfg.BlockLagThreshold)
	lagIndex := 0

	for _, result := range results {
		if result.Failed != nil {
			printRPCResult(stdout, result, nil)
			continue
		}

		printRPCResult(stdout, result, &resultLags[lagIndex])
		lagIndex++
	}

	if hasUnhealthyRPCs(results, cfg.BlockLagThreshold) {
		return errUnhealthy
	}

	return nil
}

func printRPCResult(w io.Writer, result *RPCResult, resultLag *LagResult) {
	if result.Failed != nil {
		printFailedResult(w, result.Failed)
		return
	}

	if result.Success != nil && resultLag != nil {
		printSuccessResult(w, result.Success, resultLag)
	}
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
