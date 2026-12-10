package messaging

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Follow-up tools (FS-23.R6/R7, TS-16.R4): deliberate discovery and
// management of the caller's project follow-ups. The project comes from the
// token-bound identity, never an argument. No tool wakes an agent, writes a
// chat event or asks anyone to generate follow-ups.

// FollowUpSourceArg is one labeled source reference.
type FollowUpSourceArg struct {
	Label    string `json:"label" jsonschema:"short label for this source"`
	Kind     string `json:"kind" jsonschema:"passage, file, annotation or conversation"`
	Excerpt  string `json:"excerpt,omitempty" jsonschema:"exact saved excerpt"`
	AgentID  string `json:"agent_id,omitempty" jsonschema:"chat the passage came from"`
	SeqFrom  int64  `json:"seq_from,omitempty" jsonschema:"first transcript event of the passage"`
	SeqTo    int64  `json:"seq_to,omitempty" jsonschema:"last transcript event of the passage"`
	Path     string `json:"path,omitempty" jsonschema:"project file path"`
	LineFrom int    `json:"line_from,omitempty" jsonschema:"first line of a file range"`
	LineTo   int    `json:"line_to,omitempty" jsonschema:"last line of a file range"`
}

// FollowUpError is a typed refusal from the follow-up plane.
type FollowUpError struct {
	Code    string
	Message string
	Current any // the current item on a revision conflict
}

func (e *FollowUpError) Error() string { return e.Message }

// FollowUpControl is the follow-up service, scoped to the calling agent.
type FollowUpControl interface {
	AgentListFollowUps(agentID, status, after string, limit int) (any, error)
	AgentReadFollowUp(agentID, itemID string) (any, error)
	AgentCreateFollowUp(agentID string, in AgentFollowUpCreate) (any, bool, error)
	AgentUpdateFollowUp(agentID, itemID string, in AgentFollowUpUpdate) (any, bool, error)
}

// SetFollowUpControl wires the follow-up tools to the service.
func (s *Server) SetFollowUpControl(control FollowUpControl) {
	s.mu.Lock()
	s.followUps = control
	s.mu.Unlock()
}

func (s *Server) followUpCaller(req *mcp.CallToolRequest) (string, FollowUpControl, *mcp.CallToolResult, any, error) {
	identity, ok := s.caller(req)
	if !ok {
		result, extra, err := sessionUnknown()
		return "", nil, result, extra, err
	}
	s.mu.RLock()
	control := s.followUps
	s.mu.RUnlock()
	if control == nil {
		result, extra, err := errResult(map[string]any{"ok": false, "error": "follow_ups_unavailable", "message": "Follow-ups are unavailable."})
		return "", nil, result, extra, err
	}
	return identity.AgentID, control, nil, nil, nil
}

func followUpToolError(err error) (*mcp.CallToolResult, any, error) {
	if fe, ok := err.(*FollowUpError); ok {
		out := map[string]any{"ok": false, "error": fe.Code, "message": fe.Message}
		if fe.Current != nil {
			out["current"] = fe.Current
		}
		return errResult(out)
	}
	return errResult(map[string]any{"ok": false, "error": "follow_ups_unavailable", "message": "The follow-up operation could not be completed."})
}

type listFollowUpsArgs struct {
	Status string `json:"status,omitempty" jsonschema:"open or resolved; omit for both"`
	After  string `json:"after,omitempty" jsonschema:"next_after from the previous page"`
	Limit  int    `json:"limit,omitempty" jsonschema:"page size, at most 200"`
}

func (s *Server) handleListFollowUps(ctx context.Context, req *mcp.CallToolRequest, in listFollowUpsArgs) (*mcp.CallToolResult, any, error) {
	agentID, control, result, extra, err := s.followUpCaller(req)
	if control == nil {
		return result, extra, err
	}
	page, ferr := control.AgentListFollowUps(agentID, in.Status, in.After, in.Limit)
	if ferr != nil {
		return followUpToolError(ferr)
	}
	return jsonResult(map[string]any{"ok": true, "page": page})
}

type readFollowUpArgs struct {
	ItemID string `json:"item_id" jsonschema:"follow-up item_id"`
}

func (s *Server) handleReadFollowUp(ctx context.Context, req *mcp.CallToolRequest, in readFollowUpArgs) (*mcp.CallToolResult, any, error) {
	agentID, control, result, extra, err := s.followUpCaller(req)
	if control == nil {
		return result, extra, err
	}
	item, ferr := control.AgentReadFollowUp(agentID, in.ItemID)
	if ferr != nil {
		return followUpToolError(ferr)
	}
	return jsonResult(map[string]any{"ok": true, "follow_up": item})
}

// AgentFollowUpCreate is an agent-authored, finished follow-up.
type AgentFollowUpCreate struct {
	RequestID     string              `json:"request_id" jsonschema:"your idempotency key; reuse it to retry the same create"`
	Title         string              `json:"title" jsonschema:"finished self-contained title, at most 200 characters"`
	Description   string              `json:"description" jsonschema:"finished description of what to revisit and why"`
	OriginAgentID string              `json:"origin_agent_id,omitempty" jsonschema:"originating chat in your project; defaults to you"`
	Sources       []FollowUpSourceArg `json:"sources,omitempty" jsonschema:"labeled source references"`
}

func (s *Server) handleCreateFollowUp(ctx context.Context, req *mcp.CallToolRequest, in AgentFollowUpCreate) (*mcp.CallToolResult, any, error) {
	agentID, control, result, extra, err := s.followUpCaller(req)
	if control == nil {
		return result, extra, err
	}
	item, replay, ferr := control.AgentCreateFollowUp(agentID, in)
	if ferr != nil {
		return followUpToolError(ferr)
	}
	return jsonResult(map[string]any{"ok": true, "replayed": replay, "follow_up": item})
}

// AgentFollowUpUpdate is one versioned change.
type AgentFollowUpUpdate struct {
	RequestID        string              `json:"request_id" jsonschema:"your idempotency key; reuse it to retry the same change"`
	ExpectedRevision int64               `json:"expected_revision" jsonschema:"revision you read; a newer one returns a conflict with the current item"`
	Title            *string             `json:"title,omitempty" jsonschema:"new title"`
	Description      *string             `json:"description,omitempty" jsonschema:"new description"`
	Status           string              `json:"status,omitempty" jsonschema:"resolved or open"`
	AddSources       []FollowUpSourceArg `json:"add_sources,omitempty" jsonschema:"sources to append"`
}

type updateFollowUpArgs struct {
	ItemID string `json:"item_id" jsonschema:"follow-up item_id"`
	AgentFollowUpUpdate
}

func (s *Server) handleUpdateFollowUp(ctx context.Context, req *mcp.CallToolRequest, in updateFollowUpArgs) (*mcp.CallToolResult, any, error) {
	agentID, control, result, extra, err := s.followUpCaller(req)
	if control == nil {
		return result, extra, err
	}
	item, replay, ferr := control.AgentUpdateFollowUp(agentID, in.ItemID, in.AgentFollowUpUpdate)
	if ferr != nil {
		return followUpToolError(ferr)
	}
	return jsonResult(map[string]any{"ok": true, "replayed": replay, "follow_up": item})
}
