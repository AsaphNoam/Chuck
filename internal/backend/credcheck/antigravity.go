package credcheck

import (
	"context"

	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
	"github.com/AsaphNoam/Chuck/internal/config"
)

// antigravityProber checks only what Chuck can establish without a model turn
// or a login: that the shared resolver finds the same `agy` launch will run
// (TS-04.R115). The CLI's initialize reply lists sign-in methods whether or not
// the person is signed in, so it proves protocol compatibility, never a
// credential; sign-in stays the bounded unavailable outcome (R9/R112), and an
// explicit refusal at launch directs the person to `agy`.
type antigravityProber struct{}

func (antigravityProber) Check(_ context.Context, be config.Backend, model config.Model, _ map[string]string) CredResult {
	sel, _ := providerexec.AdapterForBackend(be, model)
	if !sel.Available() {
		return CredResult{Status: "skipped", Detail: "cli_not_installed"}
	}
	return CredResult{Status: "skipped", Detail: "status_check_unavailable"}
}
