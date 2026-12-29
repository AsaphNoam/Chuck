package messaging

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/toolresult"
)

type ThinkTankProjectPage struct {
	Project string `json:"project,omitempty"`
	Cursor  string `json:"cursor,omitempty"`
}

type ThinkTankTemplatePage struct {
	Cursor string `json:"cursor,omitempty"`
}

type ThinkTankTemplateRead struct {
	TemplateID string `json:"template_id"`
	Cursor     string `json:"cursor,omitempty"`
}

type ThinkTankInspect struct {
	RoomID string `json:"room_id"`
	View   string `json:"view,omitempty" jsonschema:"detail, entries, activity, files, commands, or synthesis; defaults to detail"`
	Cursor string `json:"cursor,omitempty"`
}

type ThinkTankLaunch struct {
	Project string  `json:"project,omitempty"`
	Role    string  `json:"role,omitempty"`
	Backend string  `json:"backend,omitempty"`
	Model   string  `json:"model,omitempty"`
	Effort  *string `json:"effort,omitempty"`
	Fast    *bool   `json:"fast,omitempty"`
	Name    string  `json:"name,omitempty"`
}

type ThinkTankParticipant struct {
	AgentID      string                   `json:"agent_id,omitempty"`
	New          *ThinkTankLaunch         `json:"new,omitempty"`
	Limit        int                      `json:"limit"`
	MayLeave     *bool                    `json:"may_leave,omitempty"`
	Instructions string                   `json:"instructions,omitempty"`
	BriefSource  *state.ThinkTankBriefRef `json:"brief_source,omitempty"`
}

type ThinkTankSetup struct {
	Participants      []ThinkTankParticipant   `json:"participants"`
	Openings          bool                     `json:"openings,omitempty"`
	Judge             *ThinkTankLaunch         `json:"judge,omitempty"`
	JudgeInstructions string                   `json:"judge_instructions,omitempty"`
	JudgeBriefSource  *state.ThinkTankBriefRef `json:"judge_brief_source,omitempty"`
}

type ThinkTankGoalFile struct {
	Name   string `json:"name"`
	Base64 string `json:"base64" jsonschema:"standard base64 of the goal file bytes"`
}

type ThinkTankCreate struct {
	RequestID     string              `json:"request_id"`
	OriginProject string              `json:"origin_project"`
	Title         string              `json:"title,omitempty"`
	Goal          string              `json:"goal"`
	TemplateID    string              `json:"template_id,omitempty"`
	Setup         *ThinkTankSetup     `json:"setup,omitempty"`
	Files         []ThinkTankGoalFile `json:"files,omitempty"`
}

type ThinkTankSaveTemplate struct {
	RequestID string          `json:"request_id"`
	Name      string          `json:"name"`
	RoomID    string          `json:"room_id,omitempty"`
	Setup     *ThinkTankSetup `json:"setup,omitempty"`
}

// ThinkTankAccess owns catalog, projections and admitted room writes. The
// transport supplies a claim that must wrap only the durable mutation.
type ThinkTankAccess interface {
	ReadThinkTankAccess(caller SessionIdentity, query any) (map[string]any, error)
	CreateAgentThinkTank(caller SessionIdentity, in ThinkTankCreate, claim func(func() error) error) (map[string]any, error)
	SaveAgentThinkTankTemplate(caller SessionIdentity, in ThinkTankSaveTemplate, claim func(func() error) error) (map[string]any, error)
}

type ListThinkTanks ThinkTankProjectPage
type ListThinkTankOptions ThinkTankProjectPage

var ErrThinkTankSession = errors.New("Think Tank caller session is no longer current")

func (s *Server) SetThinkTankAccess(access ThinkTankAccess) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.thinkTankAccess = access
}

func addThinkTankRead[In any](s *Server, name, description string) {
	addTool(s, &mcp.Tool{Name: name, Description: description}, func(_ context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		identity, ok := s.caller(req)
		if !ok {
			return sessionUnknown()
		}
		s.mu.RLock()
		access := s.thinkTankAccess
		s.mu.RUnlock()
		if access == nil {
			return s.thinkTankAccessResult(nil, errors.New("Think Tank supervision is unavailable"))
		}
		return s.thinkTankAccessResult(access.ReadThinkTankAccess(identity, in))
	})
}

func addThinkTankWrite[In any](s *Server, name, description string,
	write func(ThinkTankAccess, SessionIdentity, In, func(func() error) error) (map[string]any, error),
) {
	addTool(s, &mcp.Tool{Name: name, Description: description}, func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		identity, ok := s.caller(req)
		if !ok || identity.Generation == "" {
			return sessionUnknown()
		}
		token := req.Extra.Header.Get(TokenHeader)
		s.mu.RLock()
		access := s.thinkTankAccess
		s.mu.RUnlock()
		if access == nil {
			return s.thinkTankAccessResult(nil, errors.New("Think Tank supervision is unavailable"))
		}
		claim := func(commit func() error) error {
			// Revoke and RegisterIdentity take the write lock. Holding this
			// read lock only through SQLite admission orders the commit against
			// both without holding it during staging, publication or dispatch.
			s.mu.RLock()
			defer s.mu.RUnlock()
			if ctx.Err() != nil || s.sessions[token] != identity {
				return ErrThinkTankSession
			}
			return commit()
		}
		return s.thinkTankAccessResult(write(access, identity, in, claim))
	})
}

func (s *Server) thinkTankAccessResult(out map[string]any, err error) (*mcp.CallToolResult, any, error) {
	if err == nil {
		out["ok"] = true
		out[toolresult.PrivateThinkTankResult] = true
		return jsonResult(out)
	}
	code, message := "internal", "Could not complete the Think Tank action."
	var api *runtime.APIError
	switch {
	case errors.Is(err, ErrThinkTankSession):
		return sessionUnknown()
	case errors.Is(err, state.ErrThinkTankCursor):
		code, message = "invalid_cursor", "Start the read again without a cursor."
	case errors.Is(err, state.ErrThinkTankGone):
		code, message = "room_not_found", "This request created a room that has since been deleted."
	case errors.Is(err, state.ErrNotFound):
		code, message = "room_not_found", "No Think Tank room or template matches that ID."
	case errors.Is(err, state.ErrThinkTankConflict):
		code, message = "room_command_conflict", strings.TrimPrefix(err.Error(), state.ErrThinkTankConflict.Error()+": ")
	case errors.Is(err, state.ErrThinkTankLaunchChoice):
		reason := strings.TrimPrefix(err.Error(), state.ErrThinkTankLaunchChoice.Error()+": ")
		code, message = "validation_failed", strings.TrimSuffix(reason, ".")+". Use list_think_tank_options to choose available settings."
	case errors.Is(err, state.ErrThinkTankInvalid):
		code, message = "validation", strings.TrimPrefix(err.Error(), state.ErrThinkTankInvalid.Error()+": ")
	case errors.As(err, &api):
		switch api.Code {
		case runtime.CodeProjectArchived, runtime.CodeProjectArchiving, runtime.CodeAgentArchiving, runtime.CodeInvalidField:
			code, message = "validation_failed", strings.TrimSuffix(api.Message, ".")+". Use list_think_tank_options to choose available settings."
		case runtime.CodeValidation:
			code, message = "validation", api.Message
		default:
			s.log.Warn("Think Tank supervision failed", "code", api.Code)
		}
	default:
		s.log.Warn("Think Tank supervision failed", "err", err)
	}
	return errResult(map[string]any{"ok": false, "error": code, "message": message, toolresult.PrivateThinkTankResult: true})
}

func (s *Server) registerThinkTankAccess() {
	addThinkTankRead[ListThinkTankOptions](s, "list_think_tank_options", "Discover eligible projects, chats, personas and model choices for Think Tank setup. Continue with next_cursor.")
	addThinkTankRead[ListThinkTanks](s, "list_think_tanks", "List active and retained Think Tanks across projects, optionally by origin project.")
	addThinkTankRead[ThinkTankTemplatePage](s, "list_think_tank_templates", "List saved Think Tank templates across projects.")
	addThinkTankRead[ThinkTankTemplateRead](s, "get_think_tank_template", "Read a portable Think Tank setup and its instructions by exact template ID.")
	addThinkTankRead[ThinkTankInspect](s, "inspect_think_tank", "Inspect a room's setup, published discussion, retained activity, or final synthesis without joining. Continue with next_cursor.")
	addThinkTankWrite(s, "create_think_tank", "Commit a room setup for independent scheduling. Supply a setup, a template_id, or a template ID with a complete edited setup. Reuse request_id to recover the same room.", ThinkTankAccess.CreateAgentThinkTank)
	addThinkTankWrite(s, "save_think_tank_template", "Save a portable template from a setup or a retained room_id. Reuse request_id to recover the same save.", ThinkTankAccess.SaveAgentThinkTankTemplate)
}
