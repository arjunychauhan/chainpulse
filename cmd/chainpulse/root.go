package main

import (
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
)

const rootLong = `ChainPulse - EVM RPC monitoring CLI

ChainPulse checks EVM-compatible JSON-RPC endpoints for availability,
chain ID, block height, response latency and block lag.`

const rootExample = `  chainpulse check --rpc https://your-rpc-endpoint --timeout 10s
  chainpulse check --config chainpulse.yaml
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

	// Shell completion is planned for a later phase.
	root.CompletionOptions.DisableDefaultCmd = true

	root.AddCommand(
		newCheckCmd(checkRPC),
		newVersionCmd(),
	)

	return root
}

// execute runs root with args and returns the process exit code: 0 on
// success, 1 on any error or unhealthy RPC.
func execute(root *cobra.Command, args []string, stdout, stderr io.Writer) int {
	// Cobra falls back to os.Args when args is nil.
	if args == nil {
		args = []string{}
	}

	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)

	cmd, err := root.ExecuteC()
	if err == nil {
		return 0
	}

	if !errors.Is(err, errUnhealthy) && !errors.Is(err, errNoCommand) {
		fmt.Fprintln(stderr, "Error:", err)
		fmt.Fprintf(stderr, "Run '%s --help' for usage.\n", cmd.CommandPath())
	}

	return 1
}
