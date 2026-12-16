// Command drydock is a personal spec-driven agent factory.
// See specs/0001-drydock-v1/spec.md.
package main

import (
	"fmt"
	"io"
	"os"
	"sort"
)

// Exit codes shared by all subcommands.
const (
	exitOK    = 0 // success
	exitFail  = 1 // the command ran and found a problem (failing checks, failed doctor check)
	exitUsage = 2 // bad invocation or configuration
)

// command is one `drydock <name>` subcommand. Subcommands live in cmd/drydock/<name>*.go
// and register themselves in commands.
type command struct {
	summary string
	run     func(args []string, stdout, stderr io.Writer) int
}

// commands is the subcommand table. Each subcommand file adds its entry in an init func.
var commands = map[string]command{}

func register(name string, c command) {
	if _, dup := commands[name]; dup {
		panic("drydock: duplicate command " + name)
	}
	commands[name] = c
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return exitUsage
	}
	switch args[0] {
	case "help", "-h", "--help":
		usage(stdout)
		return exitOK
	}
	c, ok := commands[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "drydock: unknown command %q\n\n", args[0])
		usage(stderr)
		return exitUsage
	}
	return c.run(args[1:], stdout, stderr)
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "usage: drydock <command> [arguments]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "commands:")
	names := make([]string, 0, len(commands))
	for n := range commands {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(w, "  %-10s %s\n", n, commands[n].summary)
	}
}
