package followups

import (
	"errors"
	"github.com/AsaphNoam/Chuck/internal/state"
	"strings"
)

const MaxSelection = 60000
const maxCaptureText = 16000

// Commands owns capture and update decisions after the transport identifies the caller.
type Commands struct {
	Generation       *Generation
	Store            *state.Store
	ActiveCollection func(string) (state.FollowUpCollection, error)
	AgentCollection  func(string) (state.FollowUpCollection, error)
	Scope            func(Caller, string, string) (state.FollowUpCollection, error)
	ReadItem         func(Caller, string) (state.FollowUp, state.FollowUpCollection, error)
	QualifySources   func(state.FollowUpCollection, []SourceInput) ([]state.FollowUpSource, error)
}

// Caller is a server-derived caller: the local operator, or an agent
// whose identity came from its MCP session (TS-16.R4).
type Caller struct {
	AgentID string // empty for the operator
}

func (c Caller) key() string {
	if c.AgentID == "" {
		return "operator"
	}
	return "agent:" + c.AgentID
}

type SourceInput struct {
	Label    string `json:"label"`
	Kind     string `json:"kind"`
	Excerpt  string `json:"excerpt"`
	AgentID  string `json:"agent_id,omitempty"`
	SeqFrom  int64  `json:"seq_from,omitempty"`
	SeqTo    int64  `json:"seq_to,omitempty"`
	Path     string `json:"path,omitempty"`
	LineFrom int    `json:"line_from,omitempty"`
	LineTo   int    `json:"line_to,omitempty"`
}

type CreateInput struct {
	RequestID     string `json:"request_id"`
	OriginAgentID string `json:"origin_agent_id"`
	// Project names the active project for an operator project-wide item,
	// which has no origin and carries finished prose (FS-23.R2, TS-16.R5).
	Project     string        `json:"project,omitempty"`
	Selection   string        `json:"selection,omitempty"`
	Instruction string        `json:"instruction,omitempty"`
	Input       string        `json:"input,omitempty"`
	Sources     []SourceInput `json:"sources,omitempty"`
	// Title and Description are supplied by agents, which create finished
	// items without generation (TS-16.R5).
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
}

type UpdateInput struct {
	RequestID        string        `json:"request_id"`
	ExpectedRevision int64         `json:"expected_revision"`
	Title            *string       `json:"title,omitempty"`
	Description      *string       `json:"description,omitempty"`
	Status           string        `json:"status,omitempty"`
	AddSources       []SourceInput `json:"add_sources,omitempty"`
	Retry            bool          `json:"retry,omitempty"`
}

// CreateFollowUp captures an item. An operator capture keeps its exact input
// and queues formulation; an agent supplies finished prose and needs no
// provider (TS-16.R5/R6).
func (s Commands) CreateFollowUp(caller Caller, in CreateInput) (state.FollowUp, bool, error) {
	in.RequestID = strings.TrimSpace(in.RequestID)
	if in.RequestID == "" || len(in.RequestID) > 128 {
		return state.FollowUp{}, false, Invalid("request_id is required (at most 128 bytes).")
	}
	if caller.AgentID != "" && in.OriginAgentID == "" {
		in.OriginAgentID = caller.AgentID
	}
	if in.OriginAgentID == "" && in.Project == "" {
		return state.FollowUp{}, false, Invalid("Choose the originating chat; Chuck never guesses it.")
	}
	// The project view names its project with the chosen chat, so the chat
	// must be running in that project's current incarnation (FS-23.R2,
	// TS-16.R9). Direct chat capture names only the origin.
	projectForm := caller.AgentID == "" && in.OriginAgentID != "" && in.Project != ""
	if in.OriginAgentID != "" && in.Project != "" && !projectForm {
		return state.FollowUp{}, false, Invalid("Name an originating chat or the project, not both.")
	}
	if len(in.Selection) > MaxSelection || len(in.Instruction) > maxCaptureText || len(in.Input) > maxCaptureText {
		return state.FollowUp{}, false, Invalid("The capture is too large; nothing was saved.")
	}
	agentCreate := caller.AgentID != ""
	projectWide := !agentCreate && in.OriginAgentID == ""
	if projectForm {
		in.Project = strings.TrimSpace(in.Project)
	}
	if projectWide {
		in.Title, in.Description = strings.TrimSpace(in.Title), strings.TrimSpace(in.Description)
		if in.Title == "" {
			return state.FollowUp{}, false, Invalid("A project follow-up needs a title.")
		}
	} else if !agentCreate && (in.Title != "" || in.Description != "") {
		// Operators capture raw material from a chat; formulation writes the prose.
		return state.FollowUp{}, false, Invalid("Capture sends the selection and note; edit the prose after saving.")
	} else if agentCreate {
		in.Title, in.Description = strings.TrimSpace(in.Title), strings.TrimSpace(in.Description)
		if in.Title == "" || in.Description == "" {
			return state.FollowUp{}, false, Invalid("An agent supplies a finished title and description.")
		}
	} else if strings.TrimSpace(in.Selection) == "" && strings.TrimSpace(in.Input) == "" && len(in.Sources) == 0 {
		return state.FollowUp{}, false, Invalid("Select a passage or write a thought to follow up on.")
	}
	if len(in.Title) > MaxTitle || len(in.Description) > MaxDescription {
		return state.FollowUp{}, false, Invalid("The title or description is too long.")
	}
	c, err := s.Scope(caller, "", "")
	if projectWide || projectForm {
		c, err = s.ActiveCollection(in.Project)
	} else if caller.AgentID == "" {
		c, err = s.AgentCollection(in.OriginAgentID)
	} else if err == nil {
		oc, oerr := s.AgentCollection(in.OriginAgentID)
		if oerr != nil || oc.CollectionID != c.CollectionID {
			return state.FollowUp{}, false, Invalid("The originating chat is not in your project.")
		}
	}
	if err != nil {
		return state.FollowUp{}, false, err
	}
	req := state.FollowUpRequest{Caller: caller.key(), CollectionID: c.CollectionID, Op: "create", RequestID: in.RequestID, PayloadHash: PayloadHash(in)}
	if projectForm {
		// A committed request replays before eligibility is rechecked.
		if f, replay, err := s.Store.FollowUpCreateReplay(req); err != nil || replay {
			return f, replay, err
		}
		if err := s.projectFormOrigin(c, in.OriginAgentID); err != nil {
			return state.FollowUp{}, false, err
		}
	}
	var origin state.Agent
	if !projectWide {
		if origin, err = s.Store.ReadAgent(in.OriginAgentID); err != nil {
			return state.FollowUp{}, false, err
		}
	}
	sources, err := s.QualifySources(c, in.Sources)
	if err != nil {
		return state.FollowUp{}, false, err
	}
	item := state.FollowUp{OriginAgentID: origin.AgentID, OriginName: origin.Name, CaptureSelection: in.Selection,
		CaptureInstruction: in.Instruction, CaptureInput: in.Input, Title: in.Title, Description: in.Description}
	return s.Generation.Capture(req, item, sources, !agentCreate && !projectWide)
}

// projectFormOrigin admits a chat chosen in the project view: a running,
// unarchived chat bound to the project's current collection. A chat retained
// from a removed definition with the same slug is not eligible (TS-16.R1/R9).
func (s Commands) projectFormOrigin(c state.FollowUpCollection, agentID string) error {
	agent, err := s.Store.ReadAgent(agentID)
	if errors.Is(err, state.ErrNotFound) || err == nil && (agent.Interface != "chat" || agent.Archived) {
		return Invalid("Choose a running chat in this project or Entire project.")
	}
	if err != nil {
		return err
	}
	if ac, err := s.AgentCollection(agentID); err != nil || ac.CollectionID != c.CollectionID {
		return Invalid("%s is not in this project. Choose a running chat in this project or Entire project.", agent.Name)
	}
	if _, err := s.Store.ReadRunning(agentID); err != nil {
		if errors.Is(err, state.ErrNotFound) {
			return Invalid("%s is no longer running. Choose a running chat or Entire project.", agent.Name)
		}
		return err
	}
	return nil
}

// UpdateFollowUp applies one versioned edit, source addition, status change
// or retry. A superseded running formulation is cancelled (TS-16.R8).
func (s Commands) UpdateFollowUp(caller Caller, itemID string, in UpdateInput) (state.FollowUp, bool, error) {
	in.RequestID = strings.TrimSpace(in.RequestID)
	if in.RequestID == "" || len(in.RequestID) > 128 {
		return state.FollowUp{}, false, Invalid("request_id is required (at most 128 bytes).")
	}
	if in.ExpectedRevision <= 0 {
		return state.FollowUp{}, false, Invalid("expected_revision is required.")
	}
	if in.Title != nil && len(*in.Title) > MaxTitle || in.Description != nil && len(*in.Description) > MaxDescription {
		return state.FollowUp{}, false, Invalid("The title or description is too long.")
	}
	if in.Status != "" && in.Status != "open" && in.Status != "resolved" {
		return state.FollowUp{}, false, Invalid("status must be open or resolved.")
	}
	cur, c, err := s.ReadItem(caller, itemID)
	if err != nil {
		return state.FollowUp{}, false, err
	}
	if in.Retry && cur.OriginAgentID == "" {
		return state.FollowUp{}, false, Invalid("A project follow-up has no chat to formulate from; edit it instead.")
	}
	sources, err := s.QualifySources(c, in.AddSources)
	if err != nil {
		return state.FollowUp{}, false, err
	}
	op := "edit"
	switch {
	case in.Retry:
		op = "retry"
	case in.Status == "resolved":
		op = "resolve"
	case in.Status == "open":
		op = "reopen"
	case len(sources) > 0 && in.Title == nil && in.Description == nil:
		op = "add_source"
	}
	req := state.FollowUpRequest{Caller: caller.key(), CollectionID: c.CollectionID, Op: op, RequestID: in.RequestID,
		PayloadHash: PayloadHash(struct {
			Item string
			In   UpdateInput
		}{itemID, in})}
	return s.Generation.Mutate(req, itemID, in.ExpectedRevision,
		state.FollowUpMutation{Title: in.Title, Description: in.Description, AddSources: sources, Status: in.Status, Retry: in.Retry})
}
