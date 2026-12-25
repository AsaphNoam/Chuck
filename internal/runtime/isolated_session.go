package runtime

import "encoding/json"

// isolatedSessionProfile describes the setup and disposal that checks and
// sidecars share. Sidecars still own their separate fork and retrieval proof.
type isolatedSessionProfile struct {
	disposal      string
	explicitTitle bool
	claudeOptions bool
}

func isolatedSessionProfileFor(backendType string) isolatedSessionProfile {
	switch backendType {
	case "claude-acp":
		return isolatedSessionProfile{disposal: "close", claudeOptions: true}
	case "codex-acp":
		return isolatedSessionProfile{disposal: "delete", explicitTitle: true}
	default:
		return isolatedSessionProfile{}
	}
}

func (p isolatedSessionProfile) advertisesDisposal(initRes json.RawMessage) bool {
	var body struct {
		AgentCapabilities struct {
			SessionCapabilities map[string]json.RawMessage `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
	}
	if p.disposal == "" || json.Unmarshal(initRes, &body) != nil {
		return false
	}
	_, ok := body.AgentCapabilities.SessionCapabilities[p.disposal]
	return ok
}

// Claude's isolated session starts with no work settings or built-in tools.
// The frozen routing carries only the account and model selection (TS-04.R97).
func claudeIsolatedSessionOptions(routingValue, modelID string) (map[string]any, bool) {
	if routingValue == quotaRoutingUnsupported {
		return nil, false
	}
	options := map[string]any{"persistSession": false, "tools": []any{}, "strictMcpConfig": true, "settingSources": []any{}}
	if routingValue != "" {
		var routing map[string]any
		if json.Unmarshal([]byte(routingValue), &routing) != nil {
			return nil, false
		}
		options["settings"] = routing
	}
	if modelID != "" {
		options["model"] = modelID
	}
	return options, true
}
