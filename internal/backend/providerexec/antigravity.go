package providerexec

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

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
	err := cmd.Run()
	if ctx.Err() != nil || out.truncated {
		return nil, -1
	}
	if err == nil {
		return out.buf, 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return nil, exit.ExitCode()
	}
	return nil, -1
}
