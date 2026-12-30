package credcheck

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/AsaphNoam/Chuck/internal/backend/providerauth"
	"github.com/AsaphNoam/Chuck/internal/config"
)

// codexProber validates codex-acp readiness. Native sign-in and a configured
// API key are independent acceptable paths (FS-09.R34), so it asks the pinned
// Codex CLI for `login status` first and only then falls back to the OpenAI
// /v1/models auth ping. The ping costs no tokens and directly tests whether the
// key is accepted.
//
// The order matters: a person who signed in with ChatGPT has no OPENAI_API_KEY
// at all, and reporting them as unready was the behavior that made onboarding
// look broken for a correctly configured Codex.
type codexProber struct{}

func (codexProber) Check(ctx context.Context, backend config.Backend, model config.Model, mergedEnv map[string]string) CredResult {
	native, incompatible := nativeUnavailable, false
	if p, ok := providerauth.ForBackendType("codex-acp"); ok {
		if path, unusable := selectedExecutable(p, backend, model); unusable == nil {
			// Reserve a bounded portion of the overall deadline for the native
			// probe so a hung CLI cannot exhaust the fallback API-key path
			// (TS-04.R15, INV §12).
			nativeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			var out []byte
			var err error
			native, out, err = probeNativeLogin(nativeCtx, path, p, buildEnv(personalCodexEnv(mergedEnv)))
			cancel()
			incompatible = native == nativeUnavailable && incompatibleStatusCommand(out, err)
		}
	}
	if native == nativeReady {
		return CredResult{Status: "ok"}
	}

	apiKey := mergedEnv["OPENAI_API_KEY"]
	if apiKey == "" {
		// Distinguish "the CLI told us nobody is signed in" from "we could not
		// ask": the first is actionable sign-in guidance, the second is not a
		// verdict about the user's credentials (INV §12).
		if native == nativeNotLoggedIn {
			return CredResult{Status: "failed", Detail: "not_logged_in"}
		}
		if incompatible {
			return CredResult{Status: "skipped", Detail: "cli_incompatible"}
		}
		return CredResult{Status: "skipped", Detail: "no_api_key"}
	}

	baseURL := mergedEnv["OPENAI_BASE_URL"]
	if baseURL == "" {
		baseURL = "https://api.openai.com"
	}
	// Strip trailing slash for clean concatenation.
	for len(baseURL) > 0 && baseURL[len(baseURL)-1] == '/' {
		baseURL = baseURL[:len(baseURL)-1]
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/v1/models", nil)
	if err != nil {
		return CredResult{Status: "skipped", Detail: fmt.Sprintf("request_build: %v", err)}
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return CredResult{Status: "skipped", Detail: "timeout"}
		}
		return CredResult{Status: "skipped", Detail: fmt.Sprintf("network_error: %v", err)}
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
		return CredResult{Status: "ok"}
	case http.StatusUnauthorized, http.StatusForbidden:
		return CredResult{Status: "failed", Detail: "invalid_api_key"}
	default:
		return CredResult{Status: "skipped", Detail: fmt.Sprintf("unexpected_status: %d", resp.StatusCode)}
	}
}

// personalCodexEnv points the readiness probe at the same personal Codex home
// launch refreshes its private profile from, overriding a scoped backend/model
// CODEX_HOME exactly as launch does (TS-04.R71). It never probes the private
// session store.
func personalCodexEnv(mergedEnv map[string]string) map[string]string {
	home, err := config.PersonalCodexHome()
	if err != nil {
		return mergedEnv
	}
	out := make(map[string]string, len(mergedEnv)+1)
	for k, v := range mergedEnv {
		out[k] = v
	}
	out["CODEX_HOME"] = home
	return out
}
