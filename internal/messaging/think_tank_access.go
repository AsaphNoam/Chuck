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

type ThinkTankMessage struct {
	RequestID string                   `json:"request_id"`
	RoomID    string                   `json:"room_id"`
	Body      string                   `json:"body"`
	Mentions  []state.ThinkTankMention `json:"mentions,omitempty"`
}

type ThinkTankControl struct {
	RequestID        string           `json:"request_id"`
	RoomID           string           `json:"room_id"`
	ExpectedRevision int64            `json:"expected_revision"`
	Action           string           `json:"action"`
	Target           string           `json:"target,omitempty"`
	AttemptID        string           `json:"attempt_id,omitempty"`
	Judge            *ThinkTankLaunch `json:"judge,omitempty"`
	AgentID          string           `json:"agent_id,omitempty"`
	ExpectedLimit    *int             `json:"expected_limit,omitempty"`
	Limit            *int             `json:"limit,omitempty"`
	ConfirmRoomID    string           `json:"confirm_room_id,omitempty"`
}

type ThinkTankAnnotationAnchor struct {
	Anchor      string `json:"anchor"`
	Seq         int64  `json:"seq,omitempty"`
	SourceID    string `json:"source_id,omitempty"`
	Path        string `json:"path,omitempty"`
	Side        string `json:"side,omitempty"`
	StartLine   int    `json:"start_line,omitempty"`
	EndLine     int    `json:"end_line,omitempty"`
	Excerpt     string `json:"excerpt"`
	Instruction string `json:"instruction"`
}

type ThinkTankAnnotationTarget struct {
	Kind    string           `json:"kind"`
	AgentID string           `json:"agent_id,omitempty"`
	New     *ThinkTankLaunch `json:"new,omitempty"`
}

type ThinkTankAnnotation struct {
	RequestID          string                      `json:"request_id"`
	RoomID             string                      `json:"room_id"`
	Annotations        []ThinkTankAnnotationAnchor `json:"annotations"`
	OverallInstruction string                      `json:"overall_instruction,omitempty"`
	Target             ThinkTankAnnotationTarget   `json:"target"`
}

// ThinkTankAccess owns catalog, projections and admitted room writes. The
// transport supplies a claim that must wrap only the durable mutation.
type ThinkTankAccess interface {
	ReadThinkTankAccess(caller SessionIdentity, query any) (map[string]any, error)
	CreateAgentThinkTank(caller SessionIdentity, in ThinkTankCreate, claim func(func() error) error) (map[string]any, error)
	SaveAgentThinkTankTemplate(caller SessionIdentity, in ThinkTankSaveTemplate, claim func(func() error) error) (map[string]any, error)
	SendAgentThinkTankMessage(caller SessionIdentity, in ThinkTankMessage, claim func(func() error) error) (map[string]any, error)
	ControlAgentThinkTank(caller SessionIdentity, in ThinkTankControl, claim func(func() error) error) (map[string]any, error)
	AnnotateAgentThinkTank(ctx context.Context, caller SessionIdentity, in ThinkTankAnnotation, claim func(func() error) error) (map[string]any, error)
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
	addThinkTankContextWrite(s, name, description, func(access ThinkTankAccess, _ context.Context, identity SessionIdentity, in In, claim func(func() error) error) (map[string]any, error) {
		return write(access, identity, in, claim)
	})
}

func addThinkTankContextWrite[In any](s *Server, name, description string,
	write func(ThinkTankAccess, context.Context, SessionIdentity, In, func(func() error) error) (map[string]any, error),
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
		return s.thinkTankAccessResult(write(access, ctx, identity, in, claim))
	})
}

func (s *Server) thinkTankAccessResult(out map[string]any, err error) (*mcp.CallToolResult, any, error) {
	if err == nil {
		out["ok"] = true
		out[toolresult.PrivateThinkTankResult] = true
		return jsonResult(out)
	}
	code, message := "internal", "Could not complete the Think Tank action."
	var field string
	var api *runtime.APIError
	var staleLimit *state.ThinkTankStaleLimitError
	switch {
	case errors.Is(err, ErrThinkTankSession):
		return sessionUnknown()
	case errors.Is(err, state.ErrThinkTankCursor):
		code, message = "invalid_cursor", "Start the read again without a cursor."
	case errors.Is(err, state.ErrThinkTankGone):
		code, message = "room_not_found", "This request created a room that has since been deleted."
	case errors.Is(err, state.ErrNotFound):
		code, message = "room_not_found", "No Think Tank room or template matches that ID."
	case errors.Is(err, state.ErrThinkTankMemberIntervention):
		code, message = "room_forbidden", "Use the room turn tools to contribute to this Think Tank."
	case errors.Is(err, state.ErrThinkTankControlRevision):
		code, field = "validation_failed", "expected_revision"
		message = strings.TrimPrefix(err.Error(), state.ErrThinkTankControlRevision.Error()+": ") + ". Inspect the room again and use its current revision."
	case errors.As(err, &staleLimit):
		code, field = "validation_failed", "expected_limit"
		message = strings.TrimPrefix(err.Error(), state.ErrThinkTankConflict.Error()+": ") + ". Inspect the room again and use the participant's current limit."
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
	refusal := map[string]any{"ok": false, "error": code, "message": message, toolresult.PrivateThinkTankResult: true}
	if field != "" {
		refusal["field"] = field
	}
	return errResult(refusal)
}

func (s *Server) registerThinkTankAccess() {
	addThinkTankRead[ListThinkTankOptions](s, "list_think_tank_options", "Discover eligible projects, chats, personas and model choices for Think Tank setup. Continue with next_cursor.")
	addThinkTankRead[ListThinkTanks](s, "list_think_tanks", "List active and retained Think Tanks across projects, optionally by origin project.")
	addThinkTankRead[ThinkTankTemplatePage](s, "list_think_tank_templates", "List saved Think Tank templates across projects.")
	addThinkTankRead[ThinkTankTemplateRead](s, "get_think_tank_template", "Read a portable Think Tank setup and its instructions by exact template ID.")
	addThinkTankRead[ThinkTankInspect](s, "inspect_think_tank", "Inspect a room's setup, published discussion, retained activity, or final synthesis without joining. Continue with next_cursor.")
	addThinkTankWrite(s, "create_think_tank", "Commit a room setup for independent scheduling. Supply a setup, a template_id, or a template ID with a complete edited setup. Reuse request_id to recover the same room.", ThinkTankAccess.CreateAgentThinkTank)
	addThinkTankWrite(s, "save_think_tank_template", "Save a portable template from a setup or a retained room_id. Reuse request_id to recover the same save.", ThinkTankAccess.SaveAgentThinkTankTemplate)
	addThinkTankWrite(s, "send_think_tank_message", "Send attributed shared input to a room you do not belong to. It may queue until the next boundary. Mention ranges use UTF-8 bytes. Reuse request_id for the same message.", ThinkTankAccess.SendAgentThinkTankMessage)
	addThinkTankWrite(s, "control_think_tank", "Pause, resume, end, retry, increase or delete at expected_revision. Retry takes target setup, turn or judge, with attempt_id for a failed opening or judge launch settings for judge repair. Increase takes agent_id, expected_limit and limit. Delete takes confirm_room_id after inspecting pending work and synthesis.", ThinkTankAccess.ControlAgentThinkTank)
	addThinkTankContextWrite(s, "annotate_think_tank", "Record an anchored batch in the room and optionally deliver to a running agent or reserve a new chat. Use target.kind room, agent with agent_id, or new with launch settings. Reuse request_id to recover the original input or target.", ThinkTankAccess.AnnotateAgentThinkTank)
}
