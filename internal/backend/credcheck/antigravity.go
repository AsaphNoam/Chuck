package credcheck

import (
	"context"
	"os"

	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
	"github.com/AsaphNoam/Chuck/internal/config"
)

type antigravityProber struct{}

func (antigravityProber) Check(ctx context.Context, be config.Backend, model config.Model, _ map[string]string) CredResult {
	sel, _ := providerexec.ForBackend(be, model)
	return AntigravityStatus(ctx, sel, providerexec.Env(os.Environ(), be.Env, model.Env))
}

// AntigravityStatus checks account sign-in independently of model access.
func AntigravityStatus(ctx context.Context, sel providerexec.Selection, env []string) CredResult {
	if !sel.Available() {
		if sel.Source == providerexec.SourceBundled {
			return CredResult{Status: "skipped", Detail: "bundle_unavailable"}
		}
		return CredResult{Status: "skipped", Detail: "cli_not_installed"}
	}
	if signedIn, known := providerexec.AntigravitySignIn(ctx, sel, env); known {
		if signedIn {
			return CredResult{Status: "ok"}
		}
		return CredResult{Status: "failed", Detail: "not_logged_in"}
	}
	return CredResult{Status: "skipped", Detail: "status_check_unavailable"}
}
