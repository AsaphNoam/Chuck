package providerexec

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/AsaphNoam/Chuck/internal/release"
)

const antigravityUpdaterEnv = "AGY_CLI_DISABLE_AUTO_UPDATE"

func (s Selection) Overlay() map[string]string {
	if s.Provider.ID == "antigravity" {
		if s.Source == SourceBundled {
			return map[string]string{antigravityUpdaterEnv: "true"}
		}
		return nil
	}
	return map[string]string{s.Provider.EnvKey: s.Path}
}

// AntigravityChild is the final command admission after all environment
// layers, including terminal-driver overlays. A missing protection policy
// refuses execution even when the selected path still exists.
func AntigravityChild(argv, env []string, digest string) ([]string, []string, error) {
	env = Env(env)
	if digest == "" {
		return argv, env, nil
	}
	// A terminal bootstrap starts with the launch record's environment, not
	// the dashboard's. Derive the root from the admitted physical payload.
	if len(argv) == 0 {
		return nil, nil, fmt.Errorf("Bundled Antigravity command is missing")
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(argv[0])))
	if release.BundledPath(root, "antigravity") != argv[0] {
		return nil, nil, fmt.Errorf("Bundled Antigravity executable changed after preflight. Repair the Chuck installation or choose Installed.")
	}
	_, protection, err := release.SelectedAntigravity(root, digest)
	if err != nil {
		return nil, nil, err
	}
	return append(protection, argv...), Env(env, map[string]string{antigravityUpdaterEnv: "true"}), nil
}

// AntigravityExecutionIdentity is persisted without an executable path. The
// switch restore check requires the same source, resolved path and bytes.
func (s Selection) AntigravityExecutionIdentity() string {
	if s.Provider.ID != "antigravity" || !s.Available() {
		return ""
	}
	return antigravityIdentity(s.Source, s.Path, s.Digest)
}

// AntigravityInstalledIdentity computes the identity an Installed selection
// with this source and launcher would record now.
func AntigravityInstalledIdentity(source, launcher string) string {
	return antigravityIdentity(source, launcher, "")
}

func antigravityIdentity(source, launcher, digest string) string {
	identity, _ := antigravityPhysicalIdentity(source, launcher, digest)
	return identity
}

// antigravityPhysicalIdentity resolves the launcher once and hashes that
// physical path, returning both so a caller can execute exactly the file it
// verified rather than resolving the launcher again.
func antigravityPhysicalIdentity(source, launcher, digest string) (string, string) {
	path, err := filepath.EvalSymlinks(launcher)
	if err != nil {
		return "", ""
	}
	if digest == "" {
		digest, err = release.ChecksumFile(path)
		if err != nil {
			return "", ""
		}
	}
	sum := sha256.Sum256([]byte(source + "\x00" + launcher + "\x00" + path + "\x00" + digest))
	return hex.EncodeToString(sum[:]), path
}

// AntigravityIdentityUnverifiable is recorded for an available Installed
// selection whose bytes could not be read at preflight. It never matches a
// computed identity, so the final admission refuses the start.
const AntigravityIdentityUnverifiable = "unverifiable"

// ErrAntigravityExecutableChanged refuses an Installed child whose launcher
// no longer resolves to the admitted physical file and bytes.
var ErrAntigravityExecutableChanged = errors.New("The admitted Installed Antigravity executable changed after preflight. Retry, or repair the selected source in Settings.")

// AdmitAntigravityInstalled rechecks the frozen Installed identity at the
// final child or terminal permit boundary (TS-04.R137). launcher is the
// selection's path the identity was recorded for; execPath is the path the
// caller intended to execute, which may be the launcher's resolved target.
// It returns the physical file whose bytes were just verified; the caller
// executes that path, so a launcher retargeted after the check cannot
// substitute another file. Installed keeps its own updater, so the check runs
// at each handoff rather than protecting the file. Bundled identity is checked
// by AntigravityChild. An empty identity means the caller has no frozen
// Installed selection to enforce and returns execPath unchanged.
func AdmitAntigravityInstalled(source, launcher, execPath, identity string) (string, error) {
	if identity == "" || source == SourceBundled {
		return execPath, nil
	}
	got, physical := antigravityPhysicalIdentity(source, launcher, "")
	if got == "" || got != identity {
		return "", ErrAntigravityExecutableChanged
	}
	if execPath != launcher && execPath != physical {
		// The intended path only names the file; the verified physical path
		// is what runs, so resolving it here cannot redirect execution.
		if resolved, err := filepath.EvalSymlinks(execPath); err != nil || resolved != physical {
			return "", ErrAntigravityExecutableChanged
		}
	}
	return physical, nil
}

// RunAntigravityCommand applies the same final admission to probes, sign-in
// and ACP. Keep the original command identity for lifecycle evidence.
func RunAntigravityCommand(cmd *exec.Cmd, digest string, run func() error) error {
	path, args := cmd.Path, cmd.Args
	argv := []string{path}
	if len(args) > 1 {
		argv = append(argv, args[1:]...)
	}
	argv, env, err := AntigravityChild(argv, cmd.Environ(), digest)
	if err != nil {
		return err
	}
	cmd.Path, cmd.Args, cmd.Env = argv[0], argv, env
	defer func() { cmd.Path, cmd.Args = path, args }()
	return run()
}

// Antigravity's top-level help advertises subcommands as a standalone token
// followed by a description. An unknown subcommand can return top-level help
// with exit zero, so neither exit zero nor a substring is enough.
func agyHelpOffers(ctx context.Context, sel Selection, env []string, token string, args ...string) bool {
	out, code := agyRead(ctx, sel, env, probeOutputCap, args...)
	if code != 0 {
		return false
	}
	for line := range strings.SplitSeq(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && strings.TrimRight(fields[0], ",") == token {
			return true
		}
	}
	return false
}

// AntigravityLoginArgs chooses standalone login only when the installed CLI
// advertises it. The returned command is reserved for the operator's terminal.
func AntigravityLoginArgs(ctx context.Context, sel Selection, env []string) []string {
	if agyHelpOffers(ctx, sel, env, "login", "--help") {
		return []string{"login"}
	}
	return []string{"acp", "--login"}
}

// AntigravitySignIn does not prompt. The advertised status flag's documented
// exit codes are 0 (signed in) and 1 (signed out).
func AntigravitySignIn(ctx context.Context, sel Selection, env []string) (signedIn, known bool) {
	if !agyHelpOffers(ctx, sel, env, "login", "--help") ||
		!agyHelpOffers(ctx, sel, env, "--status", "login", "--help") {
		return false, false
	}
	_, code := agyRead(ctx, sel, env, probeOutputCap, "login", "--status")
	return code == 0, code == 0 || code == 1
}

var agyModelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./:+-]{0,127}$`)

// AntigravityModels reads a structured model catalog only. Human-readable
// output can contain display names, examples and diagnostics and is never
// interpreted as a list of provider IDs.
func AntigravityModels(ctx context.Context, sel Selection, env []string) ([]string, bool) {
	if !agyHelpOffers(ctx, sel, env, "models", "--help") ||
		!agyHelpOffers(ctx, sel, env, "--json", "models", "--help") {
		return nil, false
	}
	out, code := agyRead(ctx, sel, env, 64<<10, "models", "--json")
	if code != 0 {
		return nil, false
	}
	type model struct {
		ID string `json:"id"`
	}
	var catalog struct {
		Models []model `json:"models"`
	}
	if err := json.Unmarshal(out, &catalog); err != nil || catalog.Models == nil || len(catalog.Models) > 256 {
		return nil, false
	}
	ids := make([]string, 0, len(catalog.Models))
	for _, item := range catalog.Models {
		if !agyModelID.MatchString(item.ID) {
			return nil, false
		}
		ids = append(ids, item.ID)
	}
	slices.Sort(ids)
	return slices.Compact(ids), true
}

func agyRead(ctx context.Context, sel Selection, env []string, limit int, args ...string) ([]byte, int) {
	if !sel.Available() {
		return nil, -1
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	select {
	case probeSlots <- struct{}{}:
		defer func() { <-probeSlots }()
	case <-ctx.Done():
		return nil, -1
	}
	cmd := exec.CommandContext(ctx, sel.Path, args...)
	cmd.Env = env
	cmd.WaitDelay = 250 * time.Millisecond
	out := &cappedBuffer{limit: limit}
	cmd.Stdout = out
	// agy can print help on stderr. Keep streams separate so partial lines
	// cannot form a token, and keep diagnostics out of structured results.
	help := &cappedBuffer{limit: limit}
	if len(args) > 0 && args[len(args)-1] == "--help" {
		cmd.Stderr = help
	}
	err := RunAntigravityCommand(cmd, sel.Digest, cmd.Run)
	if ctx.Err() != nil || out.truncated || help.truncated || len(out.buf)+len(help.buf) > limit {
		return nil, -1
	}
	if err == nil {
		if len(help.buf) > 0 {
			out.buf = append(append(out.buf, '\n'), help.buf...)
		}
		return out.buf, 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return nil, exit.ExitCode()
	}
	return nil, -1
}
