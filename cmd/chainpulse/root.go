package main

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"
)

var (
	// errUnhealthy reports that at least one RPC failed or is lagging. The
	// results have already been printed, so it only sets the exit code.
	errUnhealthy = errors.New("one or more RPCs are unhealthy")

	// errNoCommand reports that chainpulse was run without a command. Help
	// has already been printed, so it only sets the exit code.
	errNoCommand = errors.New("no command specified")

	// errInterrupted reports that watch was stopped before any round of
	// checks completed. A notice has already been printed, so it only sets
	// the exit code.
	errInterrupted = errors.New("interrupted before any check completed")
)

const rootLong = `ChainPulse - EVM RPC monitoring CLI

ChainPulse checks EVM-compatible JSON-RPC endpoints for availability,
chain ID, block height, response latency and block lag.`

const rootExample = `  chainpulse check --rpc https://your-rpc-endpoint --timeout 10s
  chainpulse check --config chainpulse.yaml
  chainpulse watch --config chainpulse.yaml --interval 30s
  chainpulse version`

// newRootCmd builds the chainpulse command tree. checkRPC performs a single
// RPC check and is injected so that tests can avoid network access.
func newRootCmd(checkRPC RPCCheckFunc) *cobra.Command {
	root := &cobra.Command{
		Use:     "chainpulse",
		Short:   "EVM RPC monitoring CLI",
		Long:    rootLong,
		Example: rootExample,
		Version: version,

		// Errors are printed once, by execute.
		SilenceErrors: true,
		SilenceUsage:  true,

		// Without a command, print help and exit with code 1.
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cmd.Help(); err != nil {
				return err
			}
			return errNoCommand
		},
	}

	root.SetVersionTemplate("ChainPulse {{.Version}}\n")

	// Cobra adds the completion command. Suggest files only where a flag
	// asks for them: no command takes file arguments.
	root.CompletionOptions.SetDefaultShellCompDirective(cobra.ShellCompDirectiveNoFileComp)

	root.AddCommand(
		newCheckCmd(checkRPC),
		newWatchCmd(checkRPC),
		newVersionCmd(),
	)

	return root
}

// execute runs root with args and returns the process exit code: 0 on
// success, 1 on any error or unhealthy RPC. Cancelling ctx stops running
// checks.
func execute(ctx context.Context, root *cobra.Command, args []string, stdout, stderr io.Writer) int {
	// Cobra falls back to os.Args when args is nil.
	if args == nil {
		args = []string{}
	}

	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)

	cmd, err := root.ExecuteContextC(ctx)
	if err == nil {
		return 0
	}

	if !isSilentError(err) {
		fmt.Fprintln(stderr, "Error:", err)
		fmt.Fprintf(stderr, "Run '%s --help' for usage.\n", cmd.CommandPath())
	}

	return 1
}

// isSilentError reports whether err only sets the exit code, because its
// cause has already been reported.
func isSilentError(err error) bool {
	return errors.Is(err, errUnhealthy) ||
		errors.Is(err, errNoCommand) ||
		errors.Is(err, errInterrupted)
}
