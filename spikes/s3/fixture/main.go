// Command greet prints a greeting.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("greet", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("name", "world", "who to greet")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	fmt.Fprintln(stdout, greeting(*name))
	return 0
}

func greeting(name string) string {
	return fmt.Sprintf("Hello, %s!", name)
}
