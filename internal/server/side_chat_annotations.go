package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func prepareSideChatCreationAnnotation(raw json.RawMessage, commandID string) (string, *runtime.APIError) {
	var batch struct {
		Annotations        []runtime.Annotation `json:"annotations"`
		OverallInstruction string               `json:"overall_instruction"`
		OmitSourceRecord   json.RawMessage      `json:"omit_source_record"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&batch); err != nil {
		return "", apiError(runtime.CodeValidation, "invalid annotation batch")
	}
	body := runtime.AnnotationData{Annotations: batch.Annotations, OverallInstruction: batch.OverallInstruction,
		CommandID: commandID, Target: runtime.AnnotationTarget{Kind: "agent", CreationCommandID: commandID}}
	switch string(batch.OmitSourceRecord) {
	case "", "true":
		body.OmitSourceRecord = true
	case "false":
	default:
		return "", apiError(runtime.CodeValidation, "omit_source_record must be a boolean")
	}
	if err := validateAnnotations(&body); err != nil {
		return "", apiError(runtime.CodeValidation, err.Error())
	}
	if _, err := annotationMailBody(body); err != nil {
		return "", apiError(runtime.CodeValidation, err.Error())
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return "", apiError(runtime.CodeInternal, "cannot retain annotation batch")
	}
	return string(encoded), nil
}

func (s *Server) deliverSideChatCreationAnnotation(ctx context.Context, parentID, childID, storedInput string) *runtime.APIError {
	if ctx.Err() != nil {
		return apiError(runtime.CodeConflict, "Annotation delivery remains pending on this Side Chat.")
	}
	var body runtime.AnnotationData
	if err := json.Unmarshal([]byte(storedInput), &body); err != nil {
		return apiError(runtime.CodeInternal, "cannot read retained annotation batch")
	}
	body.Target.AgentID = childID
	_, ae := s.deliverLinkedAnnotation(parentID, body, true)
	return ae
}

func (s *Server) deliverLinkedAnnotation(sourceID string, body runtime.AnnotationData, creationAccepted bool) (state.AnnotationReceipt, *runtime.APIError) {
	var empty state.AnnotationReceipt
	command := strings.TrimSpace(body.CommandID)
	target := body.Target.AgentID
	version := body.Target.LinkVersion
	if !validRequestID(command) || body.Target.Kind != "agent" || body.Target.Steer ||
		target == "" || target == sourceID || (!creationAccepted && (version == nil || *version <= 0 || body.Target.CreationCommandID != "")) ||
		(creationAccepted && (body.Target.CreationCommandID != command || version != nil)) {
		return empty, apiError(runtime.CodeValidation, "a Side Chat annotation requires an exact recipient and command")
	}
	if creationAccepted {
		// Creation and ordinary annotation IDs are separate public namespaces.
		// This internal key cannot collide with a caller-supplied annotation ID.
		command = "side-chat:" + command
	}
	body.CommandID = command
	mailBody, err := annotationMailBody(body)
	if err != nil {
		return empty, apiError(runtime.CodeValidation, err.Error())
	}
	if !s.claimAttachmentUpload(sourceID) {
		return empty, apiError(runtime.CodeConflict, "another annotation is being prepared; retry shortly")
	}
	defer s.releaseAttachmentUpload(sourceID)
	hash := annotationPayloadHash(sourceID, body)
	receipt, err := s.stateStore.AnnotationReceipt(sourceID, command)
	newReceipt := errors.Is(err, state.ErrNotFound)
	if err == nil {
		if receipt.PayloadHash != hash || receipt.TargetKind != "agent" || receipt.TargetAgentID != target {
			return empty, apiError(runtime.CodeConflict, "command id already belongs to different annotation content")
		}
		if receipt.State == "accepted" {
			return receipt, nil
		}
	} else if !newReceipt {
		return empty, apiError(runtime.CodeInternal, "cannot read annotation receipt")
	}

	release, ok := s.claimSideChatLifecycle([]string{sourceID, target})
	if !ok {
		return empty, apiError(runtime.CodeConflict, "a lifecycle transition is already in progress")
	}
	defer release()
	link, err := s.stateStore.ReadSideChatLink(target)
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		return empty, apiError(runtime.CodeInternal, "cannot check Side Chat membership")
	}
	if link.ParentAgentID != sourceID || (newReceipt && !creationAccepted && (!link.Active || link.LinkVersion != *version)) {
		return empty, apiError(runtime.CodeConflict, "Side Chat selection changed. Select the recipient again.")
	}
	if ae := s.acquireProjectStart(link.Project); ae != nil {
		return empty, ae
	}
	defer s.releaseProjectStart(link.Project)
	if ae := s.projectArchiveGate(link.Project, "project is archived"); ae != nil {
		return empty, ae
	}
	running, err := s.stateStore.ReadRunning(target)
	if errors.Is(err, state.ErrNotFound) {
		return empty, apiError(runtime.CodeConflict, "Start the Side Chat before retrying annotation delivery.")
	}
	if err != nil {
		return empty, apiError(runtime.CodeInternal, "cannot check Side Chat execution")
	}
	agent, err := s.stateStore.ReadAgent(target)
	if err != nil {
		return empty, apiError(runtime.CodeInternal, "cannot read Side Chat recipient")
	}
	if agent.Project != link.Project || agent.Archived || agent.Interface != "chat" {
		return empty, apiError(runtime.CodeConflict, "The recipient must be a running chat in this project.")
	}
	if newReceipt {
		receipt = state.AnnotationReceipt{SourceAgentID: sourceID, CommandID: command, PayloadHash: hash,
			TargetKind: "agent", TargetAgentID: target, State: "prepared"}
		if err := s.stateStore.CreateAnnotationReceipt(receipt); err != nil {
			return empty, apiError(runtime.CodeInternal, "cannot retain annotation receipt")
		}
	}
	if !body.OmitSourceRecord {
		if _, ae := s.recordAnnotationReceipt(receipt, body); ae != nil {
			return empty, ae
		}
	}
	receipt, err = s.stateStore.CommitSideChatAnnotationMail(sourceID, command, state.Message{
		FromAgent: "user", FromAddress: "user@dashboard", FromName: "Dashboard user",
		ToAgent: target, Subject: "Annotations", Body: mailBody,
	}, running)
	if errors.Is(err, state.ErrSideChatConflict) {
		return empty, apiError(runtime.CodeConflict, "Side Chat execution changed. Retry delivery to the same recipient.")
	}
	if err != nil {
		return empty, apiError(runtime.CodeInternal, "annotation mail delivery remains retryable")
	}
	select {
	case s.activationCh <- target:
	default:
	}
	_, _ = s.stateMgr.Touch(target)
	return receipt, nil
}
