package credcheck

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/AsaphNoam/Chuck/internal/backend/providerauth"
	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
	"github.com/AsaphNoam/Chuck/internal/config"
)

// nativeOutcome is the bounded result of a provider-native readiness probe.
// There is deliberately no "raw output" member: the provider's status text can
// name the signed-in account, so only these categories cross back out
// (TS-04.R15).
type nativeOutcome int

const (
	// nativeReady means the provider reports a working native sign-in.
	nativeReady nativeOutcome = iota
	// nativeNotLoggedIn means the provider ran and reported no sign-in.
	nativeNotLoggedIn
	// nativeUnavailable means the probe could not be interrogated at all —
	// missing CLI, no status verb, timeout, or unparseable result. INV §12: an
	// unaskable tool is never reported as a failure, because a wrongly failed
	// gate blocks the user harder than no gate.
	nativeUnavailable
)

// nativeOutputCap bounds what one status probe keeps. Status answers are short,
// so anything longer is not one.
const nativeOutputCap = 64 << 10

// selectedExecutable is the provider executable the shared resolver selects
// for this backend/model — the same one launch and terminal use (TS-04.R71).
// An unusable selection is a bounded skipped result naming installation or
// configuration, never a credential verdict (FS-09.R74).
func selectedExecutable(p providerauth.Provider, be config.Backend, model config.Model) (string, *CredResult) {
	be.Type = p.BackendType
	sel, _ := providerexec.ForBackend(be, model)
	switch sel.State {
	case providerexec.StateAvailable:
		return sel.Path, nil
	case providerexec.StateMissing:
		if sel.Source == providerexec.SourceDetected {
			return "", &CredResult{Status: "skipped", Detail: "cli_not_installed"}
		}
		return "", &CredResult{Status: "skipped", Detail: "cli_invalid"}
	default:
		return "", &CredResult{Status: "skipped", Detail: "cli_invalid"}
	}
}

// probeNativeLogin asks the selected provider executable whether it is signed
// in, using the argv owned by providerauth (TS-04.R15). The child gets no
// stdin, inherits the merged provider environment, and is bounded by the
// caller's context deadline (TS-04.R16).
//
// extraArgs is appended to the shared status argv for provider-specific
// compatibility flags; it never replaces the fixed command or its base args.
func probeNativeLogin(ctx context.Context, path string, p providerauth.Provider, env []string, extraArgs ...string) (nativeOutcome, []byte, error) {
	if len(p.StatusArgs) == 0 {
		return nativeUnavailable, nil, nil
	}
	args := append(append([]string{}, p.StatusArgs...), extraArgs...)
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = env
	cmd.Stdin = nil
	// The deadline kills only the CLI itself; WaitDelay bounds a grandchild
	// holding the output pipes open.
	cmd.WaitDelay = 250 * time.Millisecond
	capture := &providerexec.CappedBuffer{Limit: nativeOutputCap}
	cmd.Stdout, cmd.Stderr = capture, capture
	runErr := cmd.Run()
	out := capture.Buf
	if ctx.Err() != nil {
		return nativeUnavailable, out, ctx.Err()
	}
	if errors.Is(runErr, exec.ErrWaitDelay) {
		// The CLI exited zero and only a leftover child held its output, so
		// this is not a status failure (INV §12).
		runErr = nil
	}
	if capture.Truncated {
		// A kept prefix proves nothing about the answer it was cut from.
		return nativeUnavailable, nil, runErr
	}
	outcome := nativeUnavailable
	trimmed := strings.TrimSpace(string(out))
	if p.ID == "claude" && (json.Valid(out) || strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")) {
		var status struct {
			LoggedIn     *bool  `json:"loggedIn"`
			APIProvider  string `json:"apiProvider"`
			APIKeySource string `json:"apiKeySource"`
		}
		if json.Unmarshal(out, &status) == nil && status.LoggedIn != nil {
			if *status.LoggedIn || status.APIKeySource != "" || (status.APIProvider != "" && status.APIProvider != "firstParty") {
				if runErr == nil {
					outcome = nativeReady
				}
			} else {
				outcome = nativeNotLoggedIn
			}
		}
	} else {
		outcome = classifyNativeOutput(out, runErr == nil)
	}
	return outcome, out, runErr
}

// classifyNativeOutput reads a provider's status text with a small vocabulary
// rather than an exact format, so a wording or layout change degrades to
// unavailable instead of a false verdict (INV §12). Only a command that
// succeeded and states the sign-in establishes readiness: help and diagnostics
// also mention being "logged in". Provider CLIs report signed-out with a
// failing exit, so there the phrase alone is enough.
func classifyNativeOutput(out []byte, succeeded bool) nativeOutcome {
	text := strings.ToLower(string(out))
	if !succeeded {
		if !rejectsArgument(out) && slices.ContainsFunc(signedOutPhrases, func(phrase string) bool { return strings.Contains(text, phrase) }) {
			return nativeNotLoggedIn
		}
		return nativeUnavailable
	}
	if strings.Contains(text, "usage:") {
		return nativeUnavailable
	}
	outcome := nativeUnavailable
	for line := range strings.Lines(text) {
		line = strings.TrimLeftFunc(line, func(r rune) bool { return !unicode.IsLetter(r) })
		line = strings.TrimPrefix(line, "you are ")
		states := func(phrase string) bool { return strings.HasPrefix(line, phrase) }
		if slices.ContainsFunc(signedOutPhrases, states) {
			return nativeNotLoggedIn
		}
		if slices.ContainsFunc(signedInPhrases, states) {
			outcome = nativeReady
		}
	}
	return outcome
}

var (
	signedOutPhrases = []string{"not logged in", "not authenticated", "unauthenticated", "not signed in", "no credentials"}
	signedInPhrases  = []string{"logged in", "authenticated", "signed in"}
)
