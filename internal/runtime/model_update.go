package runtime

import "encoding/json"

// ModelObservation is a model the provider reports a live root session moved
// to during a turn without Chuck requesting it: Claude's accepted
// refusal-fallback offer, or a model command the provider ran itself
// (FS-03.R124, TS-04.R118). Value is the provider's own model option value.
type ModelObservation struct {
	AgentID    string
	Generation string
	Value      string
}

// SetModelSink wires the owner that records a provider-confirmed model change
// into the agent's identity, session snapshot and header.
func (c *ChatRuntime) SetModelSink(sink func(ModelObservation)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.modelSink = sink
}

// SetModelSink wires the provider-confirmed model owner (TS-04.R118).
func (r *Registry) SetModelSink(sink func(ModelObservation)) {
	if r == nil || r.chat == nil {
		return
	}
	r.chat.SetModelSink(sink)
}

// observeConfigUpdate folds a root config_option_update's full option list
// into the live advertisement and reports a changed model to the sink. Only an
// executing turn reports: launch and resume configuration is Chuck's own
// request, already recorded, and replay is history (INV §7).
func (c *ChatRuntime) observeConfigUpdate(as *agentState, params json.RawMessage) {
	if as.adapter == nil {
		return
	}
	modelID, _, _ := as.adapter.SessionConfigIDs()
	var su struct {
		Update json.RawMessage `json:"update"`
	}
	if json.Unmarshal(params, &su) != nil {
		return
	}
	rebuilt, fresh := decodeSessionConfigOptionsWithPresence(su.Update)
	if !fresh {
		return
	}
	as.mu.Lock()
	if as.configOptions == nil {
		// Startup still owns its private advertisement.
		as.mu.Unlock()
		return
	}
	before := as.configOptions[modelID]
	as.configOptions.replace(rebuilt)
	after := as.configOptions[modelID]
	attachmentChanged := modelID != "" && as.updateAttachmentModelLocked(after)
	report := modelID != "" && after != "" && after != before && !as.loadReplay && as.turn.turnActive
	if report {
		// The provider now serves this model, so quota attribution follows it.
		as.quotaSelection.ModelID = after
	}
	obs := ModelObservation{AgentID: as.agentID, Generation: as.generation, Value: after}
	as.mu.Unlock()
	if attachmentChanged {
		c.persistHistoryCapabilities(as)
	}
	if !report {
		return
	}
	c.mu.Lock()
	sink := c.modelSink
	c.mu.Unlock()
	if sink != nil {
		// The read loop never waits on the owner's lifecycle claim or writes.
		go sink(obs)
	}
}
