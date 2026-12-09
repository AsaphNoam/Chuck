package runtime

import (
	"encoding/json"

	"github.com/AsaphNoam/Chuck/internal/backend"
)

// Initial session settings (TS-04.R121): a peer advertising
// `sessionCapabilities.options` receives the launch's model, post-session
// effort and Fast choices as `configOptions` on session/new, load and fork, in
// that order. The peer may skip any entry, so its setup response stays the
// evidence: a value it reports as current skips the matching post-session
// call, and anything else takes the existing bounded configure/readback path.
// `session/options` is never called; Claude's preview can start a query and
// run hooks.

// decodeInitialOptionsSupport reads agentCapabilities.sessionCapabilities.options.
func decodeInitialOptionsSupport(initRes json.RawMessage) bool {
	var body struct {
		AgentCapabilities struct {
			SessionCapabilities map[string]json.RawMessage `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
	}
	return json.Unmarshal(initRes, &body) == nil && isObject(body.AgentCapabilities.SessionCapabilities["options"])
}

// initialConfigEntries is the ordered ACP v1 entry list for spec, or nil when
// the peer did not advertise initial options. It sends exactly the settings
// applySessionConfig would otherwise set after setup, as string selections.
func initialConfigEntries(as *agentState, spec LaunchSpec) []map[string]string {
	if !as.initialOptions || as.adapter == nil {
		return nil
	}
	modelID, effortID, fastID := as.adapter.SessionConfigIDs()
	var entries []map[string]string
	add := func(id, value string) {
		if id != "" && value != "" {
			entries = append(entries, map[string]string{"configId": id, "value": value})
		}
	}
	if spec.BackendType == "codex-acp" || spec.BackendType == "claude-acp" {
		add(modelID, spec.ModelID)
	}
	if spec.Effort != "" {
		if mode, _ := as.adapter.EffortDelivery(spec.Agent.Interface); mode == backend.EffortPostSession {
			add(effortID, spec.Effort)
		}
	}
	if spec.Fast {
		add(fastID, "on")
	}
	return entries
}

// withInitialConfig adds the entries to one setup request's params.
func withInitialConfig(params map[string]any, entries []map[string]string) map[string]any {
	if len(entries) > 0 {
		params["configOptions"] = entries
	}
	return params
}

// initialConfirmed reports whether an entry sent at setup is the value the
// setup response reports as current. Only that skips the post-session call.
func initialConfirmed(entries []map[string]string, advertised sessionConfigAdvertisement, id, value string) bool {
	for _, e := range entries {
		if e["configId"] == id && e["value"] == value {
			current, ok := advertised[id]
			return ok && current == value
		}
	}
	return false
}
