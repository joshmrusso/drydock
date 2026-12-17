package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/joshmrusso/drydock/internal/check/report"
	"github.com/joshmrusso/drydock/internal/check/runner"
)

// userCacheDir is os.UserCacheDir, replaceable in tests.
var userCacheDir = os.UserCacheDir

func init() {
	register("check", command{summary: "run the repo's fixes and checks (drydock.yaml)", run: runCheck})
}

func runCheck(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("check", flag.ContinueOnError)
	flags.SetOutput(stderr)
	tier := flags.String("tier", string(runner.TierAll), "checks to run: fast or all")
	repo := flags.String("repo", ".", "repository root holding drydock.yaml")
	out := flags.String("out", "", "report directory (default: a per-repo directory in the user cache dir)")
	if err := flags.Parse(args); err != nil {
		return exitUsage
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: drydock check [--tier fast|all] [--repo dir] [--out dir]")
		return exitUsage
	}
	t := runner.Tier(*tier)
	if t != runner.TierFast && t != runner.TierAll {
		fmt.Fprintf(stderr, "drydock check: --tier must be %q or %q, got %q\n", runner.TierFast, runner.TierAll, *tier)
		return exitUsage
	}
	root, err := filepath.Abs(*repo)
	if err != nil {
		fmt.Fprintf(stderr, "drydock check: %v\n", err)
		return exitUsage
	}
	outDir := *out
	if outDir == "" {
		if outDir, err = defaultOutDir(root); err != nil {
			fmt.Fprintf(stderr, "drydock check: %v\n", err)
			return exitUsage
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	res, err := runner.Run(ctx, runner.Options{RepoRoot: root, Tier: t})
	if err != nil {
		fmt.Fprintf(stderr, "drydock check: %v\n", err)
		return exitUsage
	}

	if res.Report.OK() {
		if err := removeStaleReports(outDir); err != nil {
			fmt.Fprintf(stderr, "drydock check: %v\n", err)
			return exitUsage
		}
		fmt.Fprintf(stdout, "ok: %d %s in %.1fs\n", res.Checks, plural(res.Checks, "check"), res.Duration.Seconds())
		return exitOK
	}
	if err := report.WriteMarkdown(stdout, res.Report); err != nil {
		fmt.Fprintf(stderr, "drydock check: %v\n", err)
		return exitUsage
	}
	if err := report.WriteFiles(outDir, res.Report); err != nil {
		fmt.Fprintf(stderr, "drydock check: %v\n", err)
		return exitUsage
	}
	fmt.Fprintf(stdout, "report: %s\n", filepath.Join(outDir, report.MarkdownFile))
	return exitFail
}

// removeStaleReports deletes report files left by an earlier failing run, so nobody reads a stale
// failure report after a pass.
func removeStaleReports(dir string) error {
	for _, name := range []string{report.JSONFile, report.MarkdownFile} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove stale report: %w", err)
		}
	}
	return nil
}

// defaultOutDir is <user cache>/drydock/check/<basename>-<first 8 hex of sha256(abs repo)>, so
// reports never land inside the repo and different clones don't collide.
func defaultOutDir(absRepo string) (string, error) {
	cache, err := userCacheDir()
	if err != nil {
		return "", fmt.Errorf("find user cache dir (use --out): %w", err)
	}
	sum := sha256.Sum256([]byte(absRepo))
	name := filepath.Base(absRepo) + "-" + hex.EncodeToString(sum[:])[:8]
	return filepath.Join(cache, "drydock", "check", name), nil
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}
