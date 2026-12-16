package main

import (
	"flag"
	"fmt"
	"io"
	"runtime/debug"
)

// version is set at build time: go build -ldflags "-X main.version=v0.1.0".
var version = "dev"

func init() {
	register("version", command{summary: "print version and build information", run: runVersion})
}

func runVersion(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: drydock version")
		return exitUsage
	}
	fmt.Fprintln(stdout, versionString())
	return exitOK
}

// versionString returns "drydock <version> (<vcs revision>[-dirty])", omitting the
// revision when build info has none (e.g. `go run`, tests).
func versionString() string {
	s := "drydock " + version
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return s
	}
	var rev, dirty string
	for _, kv := range info.Settings {
		switch kv.Key {
		case "vcs.revision":
			rev = kv.Value
			if len(rev) > 12 {
				rev = rev[:12]
			}
		case "vcs.modified":
			if kv.Value == "true" {
				dirty = "-dirty"
			}
		}
	}
	if rev != "" {
		s += " (" + rev + dirty + ")"
	}
	return s
}
