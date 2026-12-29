// Command euicc manages eSIM profiles interactively or from scripts.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/charmbracelet/x/term"
	"github.com/damonto/euicc-go/cmd/euicc/app"
	"github.com/damonto/euicc-go/cmd/euicc/cli"
	"github.com/damonto/euicc-go/cmd/euicc/tui"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin, stdout *os.File, stderr io.Writer) int {
	backend := app.Hardware{}
	cmd, err := cli.Parse(args)
	if err != nil {
		return cli.Usage(err, stdout, stderr)
	}
	version, interactive := cmd.InteractiveVersion()
	if !interactive {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return cmd.Run(ctx, stdin, stdout, stderr, backend)
	}
	if !term.IsTerminal(stdin.Fd()) || !term.IsTerminal(stdout.Fd()) {
		fmt.Fprintln(stderr, "euicc requires an interactive terminal. Run euicc --help for CLI commands.")
		return 2
	}
	if err := tui.RunWithVersion(backend, stdin, stdout, version); err != nil {
		fmt.Fprintf(stderr, "euicc: %v\n", err)
		return 1
	}
	return 0
}
