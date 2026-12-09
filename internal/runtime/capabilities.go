package runtime

import "encoding/json"

// Capability negotiation is bilateral and extension-scoped (TS-04.R62): the
// client offers only what Chuck implements, and a capability is on only
// when the peer's initialize response advertises its matching surface. Nothing
// here reads the backend type or an adapter version (INV §11/§12).

// AIR is the `_meta.jetbrains.air` extension the Codex adapter uses for
// optional surfaces.
const (
	airVersion           = 1
	airAsyncTasks        = "asyncTasks"
	airFileChangeReports = "agentFileChangeReport"
	airSessionFailure    = "sessionFailure"
	airNativeSubagents   = "nativeSubagentSessions"
	airSessionRewind     = "sessionRewind"
	maxAirCapabilities   = 32
)

// clientOffer is the set of optional surfaces Chuck advertises. Each flag
// turns on only together with the runtime handling for the events it unlocks,
// so an adapter never switches away from a form Chuck already renders.
type clientOffer struct {
	Subagents         bool
	AsyncTasks        bool
	FileChangeReports bool
	SessionFailure    bool
	// Questions offers form elicitation only, never URL mode (TS-04.R118).
	Questions bool
	// Cursors offers standard session cursors and the AIR in-place rewind
	// that consumes them (TS-04.R126).
	Cursors bool
}

// offered is what this build implements for a chat session. The isolated
// quota check builds its own narrower offer.
var offered = clientOffer{Subagents: true, AsyncTasks: true, FileChangeReports: true, SessionFailure: true, Questions: true, Cursors: true}

// clientCapabilitiesFor builds the initialize `clientCapabilities` object.
func clientCapabilitiesFor(o clientOffer) map[string]any {
	// Notices are offered unconditionally: Chuck always renders them, and an
	// adapter without the capability keeps its message-text fallback (TS-04.R80).
	session := map[string]any{"notices": map[string]any{}}
	if o.Cursors {
		session["cursors"] = map[string]any{}
	}
	caps := map[string]any{"session": session}
	if o.Subagents {
		caps["subagents"] = map[string]any{}
	}
	if o.Questions {
		caps["elicitation"] = map[string]any{"form": map[string]any{}}
	}
	var air []string
	if o.Subagents {
		air = append(air, airNativeSubagents)
	}
	if o.AsyncTasks {
		air = append(air, airAsyncTasks)
	}
	if o.FileChangeReports {
		air = append(air, airFileChangeReports)
	}
	if o.SessionFailure {
		air = append(air, airSessionFailure)
	}
	if o.Cursors {
		air = append(air, airSessionRewind)
	}
	if len(air) > 0 {
		caps["_meta"] = map[string]any{"jetbrains": map[string]any{"air": map[string]any{
			"version": airVersion, "capabilities": air,
		}}}
	}
	return caps
}

// negotiateCapabilities maps an initialize response into the normalized value.
// Absent, malformed, or wrongly-typed advertisements read as unsupported.
func negotiateCapabilities(initRes json.RawMessage, o clientOffer) SessionCapabilities {
	imageInput := false
	var body struct {
		AgentCapabilities struct {
			PromptCapabilities struct {
				Image bool `json:"image"`
			} `json:"promptCapabilities"`
			SessionCapabilities map[string]json.RawMessage `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
		Meta struct {
			JetBrains struct {
				Air struct {
					Version      json.RawMessage `json:"version"`
					Capabilities json.RawMessage `json:"capabilities"`
				} `json:"air"`
			} `json:"jetbrains"`
			Chuck struct {
				CompleteTurnForkVersion int `json:"completeTurnForkVersion"`
			} `json:"chuck"`
		} `json:"_meta"`
	}
	// A live handshake is a report: fork is explicit, never unknown (INV §20).
	fork := false
	if json.Unmarshal(initRes, &body) != nil {
		return SessionCapabilities{ImageInput: &imageInput, Fork: &fork}
	}
	session := body.AgentCapabilities.SessionCapabilities
	air := decodeAir(body.Meta.JetBrains.Air.Version, body.Meta.JetBrains.Air.Capabilities)
	asyncTasks := o.AsyncTasks && air[airAsyncTasks]
	imageInput = body.AgentCapabilities.PromptCapabilities.Image
	fork = isObject(session["fork"])
	// Native children keep the legacy subagent_spawned/subagent_state_update
	// route the runtime renders; both sides must name it (TS-04.R63/R119).
	subagents := o.Subagents && isObject(session["subagents"]) && air[airNativeSubagents]
	return SessionCapabilities{
		ImageInput:         &imageInput,
		Fork:               &fork,
		Subagents:          subagents,
		BackgroundTasks:    asyncTasks,
		BackgroundTaskStop: asyncTasks,
		FileChangeReports:  o.FileChangeReports && air[airFileChangeReports],
		SessionFailure:     o.SessionFailure && air[airSessionFailure],
		// The packaged adapter's private complete-turn proof (TS-04.R113).
		CompleteTurnFork: isObject(session["fork"]) && body.Meta.Chuck.CompleteTurnForkVersion == completeTurnVersion,
		// Only the peer's own advertisement, never backend or version (INV §11/§12).
		SessionRewind: o.Cursors && air[airSessionRewind],
	}
}

func decodeAir(version, capabilities json.RawMessage) map[string]bool {
	var v int
	if json.Unmarshal(version, &v) != nil || v < airVersion {
		return nil
	}
	var list []string
	if json.Unmarshal(capabilities, &list) != nil || len(list) > maxAirCapabilities {
		return nil
	}
	out := make(map[string]bool, len(list))
	for _, name := range list {
		out[name] = true
	}
	return out
}

func isObject(raw json.RawMessage) bool {
	var obj map[string]json.RawMessage
	return len(raw) > 0 && json.Unmarshal(raw, &obj) == nil && obj != nil
}
