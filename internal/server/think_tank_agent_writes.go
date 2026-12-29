package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/AsaphNoam/Chuck/internal/attachment"
	"github.com/AsaphNoam/Chuck/internal/backend"
	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func invalidThinkTank(message string) error {
	return fmt.Errorf("%w: %s", state.ErrThinkTankInvalid, message)
}

func (s *Server) admitThinkTankWrite(caller messaging.SessionIdentity, claim func(func() error) error, commit func() error) error {
	err := s.registry.WithLiveGeneration(caller.AgentID, caller.Generation, func() error { return claim(commit) })
	if errors.Is(err, runtime.ErrNoHandle) {
		return messaging.ErrThinkTankSession
	}
	return err
}

func (s *Server) thinkTankAgentActor(caller messaging.SessionIdentity) (state.ThinkTankActor, error) {
	agent, err := s.stateStore.ReadAgent(caller.AgentID)
	if errors.Is(err, state.ErrNotFound) || (err == nil && agent.Archived) {
		return state.ThinkTankActor{}, messaging.ErrThinkTankSession
	}
	if err != nil {
		return state.ThinkTankActor{}, err
	}
	return state.ThinkTankActor{Kind: state.ThinkTankActorAgent, ID: agent.AgentID, Name: agent.Name}, nil
}

func agentThinkTankLaunch(in *messaging.ThinkTankLaunch, origin string) *launchRequest {
	if in == nil {
		return nil
	}
	role, project := in.Role, in.Project
	if project == "" {
		project = origin
	}
	effort, fast := "", false
	if in.Effort != nil {
		effort = *in.Effort
	}
	if in.Fast != nil {
		fast = *in.Fast
	}
	return &launchRequest{Role: role, Project: project, Backend: in.Backend, Model: in.Model,
		Effort: effort, RoomExplicitEffort: in.Effort, Fast: fast, Name: strings.TrimSpace(in.Name), Interface: "chat"}
}

func normalizeAgentThinkTankSetup(setup *messaging.ThinkTankSetup) {
	if setup == nil {
		return
	}
	setup.JudgeInstructions = strings.TrimSpace(setup.JudgeInstructions)
	if setup.Judge != nil {
		setup.Judge.Name = strings.TrimSpace(setup.Judge.Name)
	}
	for i := range setup.Participants {
		r := &setup.Participants[i]
		r.Instructions = strings.TrimSpace(r.Instructions)
		if r.New != nil {
			r.New.Name = strings.TrimSpace(r.New.Name)
		}
	}
}

func checkAgentThinkTankLaunch(catalog config.BackendsConfig, roles map[string]config.Role, launch *launchRequest, label string) error {
	refuse := func(reason string) error {
		return fmt.Errorf("%w: %s: %s", state.ErrThinkTankLaunchChoice, label, reason)
	}
	if launch.Role == "" {
		role, exists := roles["default"]
		if !exists || role.SystemPrompt != "" || role.SkipPermissions != nil || !role.IsChuckAware() {
			return refuse("No persona is unavailable")
		}
		launch.Role = "default"
	}
	if _, ok := roles[launch.Role]; !ok {
		return refuse("the selected persona is unavailable")
	}
	target, ae := selectLaunchTarget(catalog, launch.Backend, launch.Model)
	if ae != nil {
		return refuse(ae.Message)
	}
	if !backend.Support(target.Backend.Type, "chat").Available {
		return refuse("the selected backend does not support chat")
	}
	if selection, ok := providerexec.ForBackend(target.Backend, target.Model); ok && !selection.Available() {
		return refuse("the selected provider executable is unavailable; repair it in Settings or choose another model")
	}
	if launch.RoomExplicitEffort == nil {
		_, ae := resolveTargetEffort(target, launch.Effort, nil)
		if ae != nil {
			return refuse(ae.Message)
		}
	} else if err := config.ValidateModelEffort(target.Backend, target.Model, launch.Effort); err != nil {
		return refuse(err.Error())
	}
	if err := config.ValidateModelFast(target.Backend, target.Model, launch.Fast); err != nil {
		return refuse(err.Error())
	}
	if _, ae := normalizeAgentName(launch.Name, true); ae != nil {
		return refuse("name: " + ae.Message)
	}
	// Freeze the concrete choices checked here. A later catalog default
	// change must not substitute a different model for this reservation.
	launch.Backend, launch.Model = target.BackendID, target.ModelID
	return nil
}

func thinkTankSetupFromTemplate(t state.ThinkTankTemplate) *messaging.ThinkTankSetup {
	launchOf := func(c state.ThinkTankLaunchChoice) *messaging.ThinkTankLaunch {
		return &messaging.ThinkTankLaunch{Role: c.Role, Backend: c.Backend, Model: c.Model, Effort: c.RequestedEffort(), Fast: &c.Fast, Name: c.Name}
	}
	out := &messaging.ThinkTankSetup{Openings: t.Setup.Openings, JudgeInstructions: t.Setup.JudgeInstructions}
	for i, p := range t.Setup.Participants {
		out.Participants = append(out.Participants, messaging.ThinkTankParticipant{
			New: launchOf(p.Launch), Limit: p.Limit,
			MayLeave: &p.MayLeave, Instructions: p.Instructions,
			BriefSource: &state.ThinkTankBriefRef{TemplateID: t.ID, Row: &i},
		})
	}
	if t.Setup.Judge != nil {
		out.Judge = launchOf(*t.Setup.Judge)
		out.JudgeBriefSource = &state.ThinkTankBriefRef{TemplateID: t.ID, Judge: true}
	}
	return out
}

type thinkTankFileIntent struct {
	Name string
	Hash [32]byte
}

func decodeAgentThinkTankFiles(files []messaging.ThinkTankGoalFile) ([][]byte, []thinkTankFileIntent, error) {
	if len(files) > attachment.MaxFiles {
		return nil, nil, invalidThinkTank(attachment.ErrTooManyFiles.Error())
	}
	data := make([][]byte, 0, len(files))
	intents := make([]thinkTankFileIntent, 0, len(files))
	total := 0
	for _, file := range files {
		remaining := min(attachment.MaxFileBytes, attachment.MaxTotalBytes-total)
		if len(file.Base64) > base64.StdEncoding.EncodedLen(remaining) {
			return nil, nil, invalidThinkTank("a goal file exceeds the remaining attachment limit")
		}
		body, err := base64.StdEncoding.Strict().DecodeString(file.Base64)
		if err != nil || len(body) > remaining {
			return nil, nil, invalidThinkTank("a goal file has invalid base64 or exceeds the remaining attachment limit")
		}
		data = append(data, body)
		intents = append(intents, thinkTankFileIntent{Name: file.Name, Hash: sha256.Sum256(body)})
		total += len(body)
	}
	return data, intents, nil
}

func (s *Server) CreateAgentThinkTank(caller messaging.SessionIdentity, in messaging.ThinkTankCreate, claim func(func() error) error) (map[string]any, error) {
	if !validRequestID(in.RequestID) || in.Setup == nil && in.TemplateID == "" {
		return nil, invalidThinkTank("a valid request_id and either setup or template_id are required")
	}
	actor, err := s.thinkTankAgentActor(caller)
	if err != nil {
		return nil, err
	}
	normalizeAgentThinkTankSetup(in.Setup)
	in.Title = strings.Join(strings.Fields(in.Title), " ")
	files := in.Files
	in.Files = nil
	encoded, err := json.Marshal(in)
	if err != nil || len(encoded) > thinkTankRequestLimit {
		return nil, invalidThinkTank("Think Tank setup exceeds the request budget")
	}
	data, fileIntents, err := decodeAgentThinkTankFiles(files)
	if err != nil {
		return nil, err
	}
	intent, err := json.Marshal(struct {
		Setup json.RawMessage
		Files []thinkTankFileIntent
	}{encoded, fileIntents})
	if err != nil {
		return nil, err
	}
	replayed, err := s.stateStore.ReplayAgentThinkTankCreate(actor, in.RequestID, intent)
	if err == nil {
		return s.agentThinkTankCreated(replayed), nil
	}
	if !errors.Is(err, state.ErrNotFound) {
		return nil, err
	}
	setup := in.Setup
	if in.TemplateID != "" {
		tpl, err := s.stateStore.ReadThinkTankTemplate(in.TemplateID)
		if err != nil {
			return nil, err
		}
		if setup == nil {
			setup = thinkTankSetupFromTemplate(tpl)
		}
	}
	req, err := s.agentThinkTankSetup(in, setup)
	if err != nil {
		return nil, err
	}
	create, ae := s.resolveThinkTankCreate(req, actor, nil)
	if ae != nil {
		return nil, ae
	}
	create.CallerIntent = intent
	key, err := state.NewThinkTankStorageCommandID()
	if err != nil {
		return nil, err
	}
	create.StorageCommandID = key
	inserted := false
	defer func() {
		if !inserted {
			s.removeThinkTankFiles(key, create.Attachments)
		}
	}()
	store := attachment.New(s.configStore.Home())
	for i, f := range files {
		d, err := store.Put(state.ThinkTankAttachmentKey(key), f.Name, bytes.NewReader(data[i]))
		if err != nil {
			return nil, attachmentAdmissionError(err)
		}
		create.Attachments = append(create.Attachments, d)
	}
	var d state.ThinkTankDetail
	err = s.withThinkTankSetupLeases(create, req, func() error {
		return s.admitThinkTankWrite(caller, claim, func() error {
			var err error
			d, inserted, err = s.stateStore.CommitThinkTankCreate(create)
			return err
		})
	})
	if err != nil {
		return nil, err
	}
	if inserted {
		s.retainThinkTankFiles(d.Room)
		s.publishThinkTankUpdate(d)
		s.kickThinkTanks()
	}
	return s.agentThinkTankCreated(d), nil
}

// Hold the ordinary archive gates only across final validation and admission.
// Setup progression acquires its own launch claims later.
func (s *Server) withThinkTankSetupLeases(create state.ThinkTankCreate, req thinkTankCreateRequest, commit func() error) error {
	projects := map[string]string{create.OriginProject: "origin"}
	if req.Judge != nil && req.Judge.Project != create.OriginProject {
		projects[req.Judge.Project] = "judge"
	}
	for i, m := range create.Members {
		label := fmt.Sprintf("participant %d", i+1)
		if m.SetupConfig == "" {
			if ae := s.execution.AcquireAgentStart(m.Project, m.AgentID); ae != nil {
				return fmt.Errorf("%w: %s: %s", state.ErrThinkTankLaunchChoice, label, ae.Message)
			}
			defer s.execution.ReleaseAgentStart(m.Project, m.AgentID)
		}
		if _, seen := projects[m.Project]; !seen {
			projects[m.Project] = label
		}
	}
	for project, label := range projects {
		if ae := s.execution.AcquireProjectStart(project); ae != nil {
			return fmt.Errorf("%w: %s: %s", state.ErrThinkTankLaunchChoice, label, ae.Message)
		}
		defer s.execution.ReleaseProjectStart(project)
		if ae := s.requireLiveProject(project, label); ae != nil {
			return fmt.Errorf("%w: %s", state.ErrThinkTankLaunchChoice, ae.Message)
		}
	}
	catalog, err := s.readBackendsOrDefault()
	if err != nil {
		return err
	}
	roles, err := s.configStore.ListRoles()
	if err != nil {
		return err
	}
	if req.Judge != nil {
		if err := checkAgentThinkTankLaunch(catalog, roles, req.Judge, "judge"); err != nil {
			return err
		}
	}
	for i, p := range req.Participants {
		if p.New != nil {
			if err := checkAgentThinkTankLaunch(catalog, roles, p.New, fmt.Sprintf("participant %d", i+1)); err != nil {
				return err
			}
		}
	}
	return commit()
}

func (s *Server) agentThinkTankSetup(in messaging.ThinkTankCreate, setup *messaging.ThinkTankSetup) (thinkTankCreateRequest, error) {
	req := thinkTankCreateRequest{CommandID: in.RequestID, Title: in.Title, Goal: in.Goal, OriginProject: in.OriginProject,
		Openings: setup.Openings, Judge: agentThinkTankLaunch(setup.Judge, in.OriginProject),
		JudgeInstructions: setup.JudgeInstructions, JudgeBriefSource: setup.JudgeBriefSource}
	if len(setup.Participants) < state.ThinkTankMinParticipants || len(setup.Participants) > state.ThinkTankMaxParticipants {
		return req, invalidThinkTank("a Think Tank needs 2 to 32 participants")
	}
	catalog, err := s.readBackendsOrDefault()
	if err != nil {
		return req, err
	}
	roles, err := s.configStore.ListRoles()
	if err != nil {
		return req, err
	}
	if req.Judge != nil {
		if err := checkAgentThinkTankLaunch(catalog, roles, req.Judge, "judge"); err != nil {
			return req, err
		}
	}
	for i, p := range setup.Participants {
		launch := agentThinkTankLaunch(p.New, in.OriginProject)
		if launch != nil {
			if err := checkAgentThinkTankLaunch(catalog, roles, launch, fmt.Sprintf("participant %d", i+1)); err != nil {
				return req, err
			}
		}
		req.Participants = append(req.Participants, thinkTankParticipantRequest{AgentID: p.AgentID, New: launch,
			Limit: p.Limit, MayLeave: p.MayLeave, Instructions: p.Instructions, BriefSource: p.BriefSource})
	}
	return req, nil
}

func (s *Server) agentThinkTankCreated(d state.ThinkTankDetail) map[string]any {
	wire := s.thinkTankDetailWire(d)
	return map[string]any{"room_id": d.Room.RoomID, "accepted": true,
		"current": map[string]any{"phase": wire.Phase, "revision": wire.Revision, "members": wire.Members,
			"judge_status": wire.Judge.Status}}
}

func (s *Server) SaveAgentThinkTankTemplate(caller messaging.SessionIdentity, in messaging.ThinkTankSaveTemplate, claim func(func() error) error) (map[string]any, error) {
	if !validRequestID(in.RequestID) {
		return nil, invalidThinkTank("a valid request_id is required")
	}
	actor, err := s.thinkTankAgentActor(caller)
	if err != nil {
		return nil, err
	}
	normalizeAgentThinkTankSetup(in.Setup)
	raw, err := json.Marshal(in)
	if err != nil || len(raw) > thinkTankRequestLimit {
		return nil, invalidThinkTank("Think Tank setup exceeds the request budget")
	}
	req := thinkTankTemplateSaveRequest{CommandID: in.RequestID, Name: in.Name, RoomID: in.RoomID}
	if in.Setup != nil {
		draft := &thinkTankTemplateSetupRequest{Openings: in.Setup.Openings, Judge: agentThinkTankLaunch(in.Setup.Judge, ""),
			JudgeInstructions: in.Setup.JudgeInstructions, JudgeBriefSource: in.Setup.JudgeBriefSource}
		for _, p := range in.Setup.Participants {
			draft.Participants = append(draft.Participants, thinkTankParticipantRequest{AgentID: p.AgentID, New: agentThinkTankLaunch(p.New, ""),
				Limit: p.Limit, MayLeave: p.MayLeave, Instructions: p.Instructions, BriefSource: p.BriefSource})
		}
		req.Setup = draft
	}
	var saved state.ThinkTankTemplateSummary
	err = s.admitThinkTankWrite(caller, claim, func() error {
		var err error
		saved, err = s.stateStore.SaveThinkTankTemplate(thinkTankTemplateSave(req, actor))
		return err
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"template_id": saved.ID, "saved": true, "template": saved}, nil
}
