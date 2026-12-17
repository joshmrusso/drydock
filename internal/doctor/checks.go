package doctor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Checks returns the v1 checks in the order doctor runs them.
func Checks() []Check {
	return []Check{
		{Name: "container runtime", Severity: Required, Run: checkContainerRuntime},
		{Name: "devcontainer", Severity: Required, Run: checkDevcontainer},
		{Name: "git", Severity: Required, Run: checkGit},
		{Name: "bd", Severity: Required, Run: checkBd},
		{Name: "beads isolation", Severity: Required, Run: checkBeadsIsolation},
		{Name: "github app", Severity: Required, Run: checkGitHubApp},
		{Name: "endpoints", Severity: Required, Run: checkEndpoints},
		{Name: "opencode", Severity: Optional, Run: checkOpencode},
		{Name: "litellm", Severity: Optional, Run: checkLiteLLM},
		{Name: "claude in image", Severity: Required, Run: checkClaudeInImage},
	}
}

// problem is one thing wrong within a check, with its fix.
type problem struct{ detail, fix string }

// failAll turns problems into one failing Result, joining details and distinct fixes.
func failAll(ps []problem) Result {
	details := make([]string, 0, len(ps))
	var fixes []string
	seen := map[string]bool{}
	for _, p := range ps {
		details = append(details, p.detail)
		if p.fix != "" && !seen[p.fix] {
			seen[p.fix] = true
			fixes = append(fixes, p.fix)
		}
	}
	return fail(strings.Join(details, "; "), strings.Join(fixes, "; "))
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

// cmdError describes why a command did not succeed, for a check's detail.
func cmdError(stderr string, code int, err error) string {
	if err != nil {
		return err.Error()
	}
	if l := firstLine(stderr); l != "" {
		return fmt.Sprintf("exit %d: %s", code, l)
	}
	return fmt.Sprintf("exit %d", code)
}

// runTool looks name up on PATH and runs it. found is false when it is not on PATH.
func runTool(ctx context.Context, env Env, name string, extraEnv []string, args ...string) (stdout string, found bool, errDetail string) {
	path, err := env.LookPath(name)
	if err != nil {
		return "", false, "not found on PATH"
	}
	out, errOut, code, err := env.Runner.Run(ctx, Cmd{Name: path, Args: args, Env: extraEnv})
	if err != nil || code != 0 {
		return out, true, cmdError(errOut, code, err)
	}
	return out, true, ""
}

// --- container runtime ---

const containerFix = "install Docker or Podman and make sure `docker version` (or `podman version`) reaches the engine"

func checkContainerRuntime(ctx context.Context, env Env) Result {
	var ps []problem
	out, found, errDetail := runTool(ctx, env, "docker", nil, "version", "--format", "{{.Server.Version}}")
	if found && errDetail == "" {
		if v := firstLine(out); v != "" {
			return ok("docker " + v)
		}
		errDetail = "no server version reported"
	}
	if found {
		ps = append(ps, problem{"docker not responding: " + errDetail, containerFix})
	}
	out, found, errDetail = runTool(ctx, env, "podman", nil, "version")
	if found && errDetail == "" {
		if v := podmanVersion(out); v != "" {
			return ok("podman " + v)
		}
		errDetail = "no version reported"
	}
	if found {
		ps = append(ps, problem{"podman not responding: " + errDetail, containerFix})
	}
	if len(ps) == 0 {
		return fail("neither docker nor podman found on PATH", containerFix)
	}
	return failAll(ps)
}

// podmanVersion returns the first "Version:" value in `podman version` output.
func podmanVersion(out string) string {
	for line := range strings.Lines(out) {
		if v, found := strings.CutPrefix(strings.TrimSpace(line), "Version:"); found {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// --- devcontainer CLI ---

func checkDevcontainer(ctx context.Context, env Env) Result {
	const fix = "npm install -g @devcontainers/cli"
	out, found, errDetail := runTool(ctx, env, "devcontainer", nil, "--version")
	switch {
	case !found:
		return fail("devcontainer CLI not found on PATH", fix)
	case errDetail != "":
		return fail("devcontainer --version failed: "+errDetail, fix)
	case firstLine(out) == "":
		return fail("devcontainer --version printed nothing", fix)
	}
	return ok(firstLine(out))
}

// --- git ---

var gitVersionRE = regexp.MustCompile(`^git version (\d+)\.(\d+)(?:\.(\d+))?(\S*)`)

// parseGitVersion parses `git --version` output such as "git version 2.43.0",
// "git version 2.43.0.windows.1" or "git version 2.39.3 (Apple Git-146)".
func parseGitVersion(out string) (major, minor int, display string, ok bool) {
	m := gitVersionRE.FindStringSubmatch(firstLine(out))
	if m == nil {
		return 0, 0, "", false
	}
	major, err1 := strconv.Atoi(m[1])
	minor, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil {
		return 0, 0, "", false
	}
	return major, minor, strings.TrimPrefix(m[0], "git version "), true
}

const minGitMajor, minGitMinor = 2, 40

func checkGit(ctx context.Context, env Env) Result {
	fix := fmt.Sprintf("install git %d.%d or newer", minGitMajor, minGitMinor)
	out, found, errDetail := runTool(ctx, env, "git", nil, "--version")
	switch {
	case !found:
		return fail("git not found on PATH", fix)
	case errDetail != "":
		return fail("git --version failed: "+errDetail, fix)
	}
	major, minor, v, parsed := parseGitVersion(out)
	if !parsed {
		return fail(fmt.Sprintf("cannot parse git version from %q", firstLine(out)), fix)
	}
	if major < minGitMajor || (major == minGitMajor && minor < minGitMinor) {
		return fail(fmt.Sprintf("%s is older than %d.%d", v, minGitMajor, minGitMinor), fix)
	}
	return ok(v)
}

// --- bd ---

// bdEnv is set on every bd call (spec C4.1).
var bdEnv = []string{"DO_NOT_TRACK=1", "BD_NO_REMOTE_ADOPT=1"}

var bdVersionRE = regexp.MustCompile(`^bd version (\S+)`)

// parseBdVersion parses `bd version` output such as "bd version 1.4.0 (98652e20e: HEAD@98652e20e06d)".
func parseBdVersion(out string) (string, bool) {
	m := bdVersionRE.FindStringSubmatch(firstLine(out))
	if m == nil {
		return "", false
	}
	return m[1], true
}

func checkBd(ctx context.Context, env Env) Result {
	fix := fmt.Sprintf("install bd %s from the pinned release (tarball sha256 %s…)", BdVersion, BdTarballSHA256[:12])
	path, err := env.LookPath("bd")
	if err != nil {
		return fail("bd not found on PATH", fix)
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	out, errOut, code, err := env.Runner.Run(ctx, Cmd{Name: path, Args: []string{"version"}, Env: bdEnv})
	if err != nil || code != 0 {
		return fail("bd version failed: "+cmdError(errOut, code, err), fix)
	}
	v, parsed := parseBdVersion(out)
	if !parsed {
		return fail(fmt.Sprintf("cannot parse bd version from %q", firstLine(out)), fix)
	}
	if v != BdVersion {
		return fail(fmt.Sprintf("bd %s at %s, want %s", v, path, BdVersion), fix)
	}
	want, pinned := BdBinarySHA256[env.Platform]
	if !pinned {
		return fail(fmt.Sprintf("bd %s at %s, but no pinned binary sha256 for %s", v, path, env.Platform),
			"verify the bd binary from the pinned release and add its sha256 to internal/doctor/pins.go")
	}
	got, err := fileSHA256(env.FS, path)
	if err != nil {
		return fail(fmt.Sprintf("cannot hash %s: %v", path, err), fix)
	}
	if got != want {
		return fail(fmt.Sprintf("sha256 of %s is %s…, not the pinned bd %s binary", path, got[:12], BdVersion), fix)
	}
	return ok(fmt.Sprintf("%s at %s (sha256 verified)", v, path))
}

func fileSHA256(fsys fs.FS, path string) (string, error) {
	f, err := fsys.Open(fsPath(path))
	if err != nil {
		return "", fmt.Errorf("open: %w", err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("read: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// --- GitHub App credentials ---

func checkGitHubApp(_ context.Context, env Env) Result {
	keyFix := "put the App private key at ~/.config/drydock/github-app.pem (or set " + EnvGitHubAppKey +
		" to its absolute path), outside every repo"
	var ps []problem
	keyPath := env.Getenv(EnvGitHubAppKey)
	switch {
	case keyPath == "" && env.Home == "":
		ps = append(ps, problem{"cannot find the home directory for the default key path", keyFix})
	case keyPath == "":
		keyPath = filepath.Join(env.Home, ".config", "drydock", "github-app.pem")
	case !filepath.IsAbs(keyPath):
		ps = append(ps, problem{EnvGitHubAppKey + " must be an absolute path", keyFix})
		keyPath = ""
	}
	if keyPath != "" {
		ps = append(ps, keyFileProblems(env, keyPath, keyFix)...)
	}
	for _, name := range []string{EnvGitHubAppID, EnvGitHubInstallation} {
		v := env.Getenv(name)
		fix := "set " + name + " to the numeric ID from the GitHub App settings"
		if v == "" {
			ps = append(ps, problem{name + " not set", fix})
		} else if n, err := strconv.ParseUint(v, 10, 64); err != nil || n == 0 {
			ps = append(ps, problem{name + " is not a positive number", fix})
		}
	}
	if len(ps) > 0 {
		return failAll(ps)
	}
	return ok(fmt.Sprintf("key %s (0600), app %s, installation %s",
		keyPath, env.Getenv(EnvGitHubAppID), env.Getenv(EnvGitHubInstallation)))
}

// keyFileProblems checks the key file's type, mode, size and location. It never reads the key.
func keyFileProblems(env Env, keyPath, keyFix string) []problem {
	var ps []problem
	fi, err := fs.Stat(env.FS, fsPath(keyPath))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		ps = append(ps, problem{"key file " + keyPath + " not found", keyFix})
	case err != nil:
		ps = append(ps, problem{fmt.Sprintf("cannot stat key file %s: %v", keyPath, err), keyFix})
	case !fi.Mode().IsRegular():
		ps = append(ps, problem{"key file " + keyPath + " is not a regular file", keyFix})
	default:
		if perm := fi.Mode().Perm(); perm != 0o600 {
			ps = append(ps, problem{fmt.Sprintf("key file %s has mode %04o, want 0600", keyPath, perm),
				"chmod 600 " + keyPath})
		}
		if fi.Size() == 0 {
			ps = append(ps, problem{"key file " + keyPath + " is empty", keyFix})
		}
	}
	for _, repo := range env.Repos {
		if within(repo, keyPath) {
			ps = append(ps, problem{"key file " + keyPath + " is inside repo " + repo,
				"move the key outside every repo (containers mount repos)"})
		}
	}
	return ps
}

// within reports whether path is dir or below it.
func within(dir, path string) bool {
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// --- model endpoints ---

func checkEndpoints(ctx context.Context, env Env) Result {
	var bases []string
	for b := range strings.SplitSeq(env.Getenv(EnvEndpoints), ",") {
		if b = strings.TrimSpace(b); b != "" {
			bases = append(bases, b)
		}
	}
	if len(bases) == 0 {
		return skip("no endpoints configured (" + EnvEndpoints + ")")
	}
	fix := "check the endpoint is up and its base URL in " + EnvEndpoints + " is right"
	var ps []problem
	for _, b := range bases {
		if err := probe(ctx, env, b, "/models"); err != nil {
			ps = append(ps, problem{err.Error(), fix})
		}
	}
	if len(ps) > 0 {
		return failAll(ps)
	}
	return ok(fmt.Sprintf("%d %s answered GET /models", len(bases), pluralize(len(bases), "endpoint")))
}

// probe GETs base+suffix and returns an error unless it answers 2xx within env.EndpointTimeout.
// Errors name the URL without userinfo.
func probe(ctx context.Context, env Env, base, suffix string) error {
	u, err := url.Parse(strings.TrimRight(base, "/") + suffix)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("invalid endpoint URL %q", redact(base))
	}
	shown := u.Redacted()
	ctx, cancel := context.WithTimeout(ctx, env.EndpointTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return fmt.Errorf("GET %s: %w", shown, err)
	}
	resp, err := env.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("GET %s: no answer within %s", shown, env.EndpointTimeout)
		}
		return fmt.Errorf("GET %s: %s", shown, firstLine(redactErr(err, u)))
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("GET %s: HTTP %d", shown, resp.StatusCode)
	}
	return nil
}

// redact hides userinfo in a URL that may not parse.
func redact(raw string) string {
	if u, err := url.Parse(raw); err == nil {
		return u.Redacted()
	}
	if i := strings.LastIndex(raw, "@"); i >= 0 {
		return "…" + raw[i:]
	}
	return raw
}

// redactErr returns err's text with the full URL (which may hold a password) replaced by its
// redacted form.
func redactErr(err error, u *url.URL) string {
	return strings.ReplaceAll(err.Error(), u.String(), u.Redacted())
}

// --- optional: opencode, LiteLLM ---

func checkOpencode(ctx context.Context, env Env) Result {
	const fix = "install opencode if you want the opencode agent backend"
	out, found, errDetail := runTool(ctx, env, "opencode", nil, "--version")
	switch {
	case !found:
		return warnf("opencode not found on PATH", fix)
	case errDetail != "":
		return fail("opencode --version failed: "+errDetail, fix)
	}
	return ok(firstLine(out))
}

func checkLiteLLM(ctx context.Context, env Env) Result {
	base := strings.TrimSpace(env.Getenv(EnvLiteLLMURL))
	if base == "" {
		return warnf("no LiteLLM proxy configured ("+EnvLiteLLMURL+")",
			"set "+EnvLiteLLMURL+" to the LiteLLM proxy base URL if you use one")
	}
	err := probe(ctx, env, base, "/health/liveliness")
	if err == nil {
		return ok(redact(base) + " is live")
	}
	if err2 := probe(ctx, env, base, "/models"); err2 == nil {
		return ok(redact(base) + " answered GET /models")
	}
	return fail(err.Error(), "start the LiteLLM proxy or fix "+EnvLiteLLMURL)
}

// --- claude in the container image ---

func checkClaudeInImage(context.Context, Env) Result {
	return skip("available from M2")
}
