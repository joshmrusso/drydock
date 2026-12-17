package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/joshmrusso/drydock/internal/doctor"
)

// doctorEnv builds the doctor environment; tests replace it with fakes.
var doctorEnv = doctor.OSEnv

func init() {
	register("doctor", command{summary: "check that Drydock's dependencies are installed and configured", run: runDoctor})
}

// repoList is a repeatable --repo flag.
type repoList []string

func (r *repoList) String() string { return strings.Join(*r, ",") }

func (r *repoList) Set(v string) error {
	if v == "" {
		return fmt.Errorf("empty repo dir")
	}
	*r = append(*r, v)
	return nil
}

func runDoctor(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("doctor", flag.ContinueOnError)
	flags.SetOutput(stderr)
	var repos repoList
	flags.Var(&repos, "repo", "target repo dir to check for Beads isolation (repeatable)")
	asJSON := flags.Bool("json", false, "print the report as JSON")
	if err := flags.Parse(args); err != nil {
		return exitUsage
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: drydock doctor [--repo dir ...] [--json]")
		return exitUsage
	}
	abs := make([]string, 0, len(repos))
	for _, r := range repos {
		a, err := filepath.Abs(r)
		if err != nil {
			fmt.Fprintf(stderr, "drydock doctor: %v\n", err)
			return exitUsage
		}
		abs = append(abs, a)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	rep := doctor.Run(ctx, doctorEnv(abs))

	write := doctor.WriteText
	if *asJSON {
		write = doctor.WriteJSON
	}
	if err := write(stdout, rep); err != nil {
		fmt.Fprintf(stderr, "drydock doctor: %v\n", err)
		return exitUsage
	}
	if rep.ExitCode != 0 {
		return exitFail
	}
	return exitOK
}
