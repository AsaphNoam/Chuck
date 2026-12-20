package runtime

import (
	"encoding/json"
	"errors"
	"os/exec"
	"slices"

	"github.com/AsaphNoam/Chuck/internal/attachment"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func (as *agentState) registerAntigravityMessaging(spec *LaunchSpec, init json.RawMessage) error {
	if spec.RegisterAntigravityMessaging == nil {
		return nil
	}
	strict := as.chatQualification.Reports && as.antigravityChatOffer(init).Reports
	server, err := spec.RegisterAntigravityMessaging(strict)
	if err != nil {
		return err
	}
	spec.MCPServers = append(spec.MCPServers, server)
	as.strictReports = strict
	return nil
}

var ErrTaskReportTurn = errors.New("the report's originating execution turn is no longer active")

func (c *ChatRuntime) AntigravityTaskReportMode(agentID, generation string) (antigravity, strict bool) {
	as, err := c.lookup(agentID)
	if err != nil || as.generation != generation || as.adapter.Type() != antigravityBackendType {
		return false, false
	}
	return true, as.strictReports
}

// WithTaskReportTurn holds the same fence as cancellation and turn transfer
// while the durable owner accepts the result.
func (c *ChatRuntime) WithTaskReportTurn(agentID, generation, turn string, accept func() error) error {
	as, err := c.lookup(agentID)
	if err != nil {
		return ErrTaskReportTurn
	}
	as.mu.Lock()
	defer as.mu.Unlock()
	if !as.strictReports || generation == "" || as.generation != generation || turn == "" || as.turn.execTurnID != turn ||
		as.turn.begunTurnID != turn || as.turnUnavailableLocked() || !as.turn.turnActive ||
		as.turn.promptSettlement != nil || as.turn.cancelledTurnSeq == as.turn.turnSeq {
		return ErrTaskReportTurn
	}
	return accept()
}

// AntigravityChatQualification names the verified contract and independent
// operation receipts for one selected executable. Production has no qualifier.
type AntigravityChatQualification struct {
	Contract                           string
	Steer, Stop, Images, Files         bool
	InlineSkills, Reports, FileReports bool
}

func (c *ChatRuntime) SetAntigravityChatQualifier(fn func(path string, args, env []string) AntigravityChatQualification) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.antigravityChatQualifier = fn
}

func (c *ChatRuntime) qualifyAntigravityChat(cmd *exec.Cmd) (AntigravityChatQualification, string) {
	c.mu.Lock()
	qualify := c.antigravityChatQualifier
	c.mu.Unlock()
	if qualify != nil {
		identity := sidecarExecutableIdentity(cmd.Path)
		if identity != "" {
			q := qualify(cmd.Path, cmd.Args[1:], cmd.Env)
			if q.Contract != "" && len(q.Contract) <= 128 {
				return q, identity
			}
		}
	}
	return AntigravityChatQualification{}, ""
}

type antigravityChatOffer struct {
	Contract     string             `json:"contract"`
	StopMethod   string             `json:"stopMethod"`
	StopAddress  string             `json:"stopAddress"`
	StopTerminal string             `json:"stopTerminal"`
	InlineSkills bool               `json:"inlineSkills"`
	Reports      bool               `json:"ordinaryReports"`
	FileReports  bool               `json:"fileReports"`
	Attachments  agyAttachmentOffer `json:"attachments"`
}

type agyAttachmentOffer struct {
	ModelID   string   `json:"modelId"`
	MIMETypes []string `json:"mimeTypes"`
	MaxBytes  int64    `json:"maxBytes"`
	Files     bool     `json:"resourceLinks"`
}

func (as *agentState) antigravityChatOffer(raw json.RawMessage) antigravityChatOffer {
	var response struct {
		Meta struct {
			Chat antigravityChatOffer `json:"chuckChat"`
		} `json:"_meta"`
	}
	if as.chatQualification.Contract == "" || json.Unmarshal(raw, &response) != nil ||
		response.Meta.Chat.Contract != as.chatQualification.Contract {
		return antigravityChatOffer{}
	}
	return response.Meta.Chat
}

// applyAntigravityChatOffer replaces outbound controls under the same lock
// used to admit their effects. The inbound AIR advertisement has its own gate.
func (as *agentState) applyAntigravityChatOffer(raw json.RawMessage, caps SessionCapabilities) {
	q := as.chatQualification
	offer := as.antigravityChatOffer(raw)
	qualified := offer.Contract != ""
	as.steering = qualified && q.Steer && decodeSteeringSupport(raw)
	as.inlineSkills = qualified && q.InlineSkills && offer.InlineSkills
	as.requestFileReports = qualified && q.FileReports && offer.FileReports && caps.FileChangeReports
	as.caps.BackgroundTaskStop = qualified && q.Stop && as.caps.BackgroundTasks && caps.BackgroundTasks &&
		offer.StopMethod == asyncTaskStopMethod && offer.StopAddress == "rootSession" &&
		offer.StopTerminal == "async_task_state_update"
	input := offer.Attachments
	bounded := qualified && input.ModelID != "" && input.ModelID == as.chatModel &&
		input.MaxBytes > 0 && input.MaxBytes <= attachment.MaxFileBytes &&
		len(input.MIMETypes) > 0 && len(input.MIMETypes) <= 32 &&
		!slices.ContainsFunc(input.MIMETypes, func(value string) bool { return len(value) == 0 || len(value) > 127 })
	image := bounded && q.Images && caps.ImageInput != nil && *caps.ImageInput
	files := bounded && q.Files && input.Files
	as.caps.ImageInput = &image
	as.caps.FileInput = &files
	as.caps.AttachmentInput = nil
	if image || files {
		as.caps.AttachmentInput = &state.AttachmentInput{ModelID: input.ModelID, MIMETypes: input.MIMETypes, MaxBytes: input.MaxBytes}
	}
}

func (as *agentState) updateAttachmentModelLocked(model string) bool {
	if as.adapter.Type() != antigravityBackendType || model == as.chatModel {
		return false
	}
	as.chatModel = model
	if as.caps.AttachmentInput == nil {
		return false
	}
	no := false
	as.caps.ImageInput, as.caps.FileInput, as.caps.AttachmentInput = &no, &no, nil
	return true
}

func (as *agentState) checkAttachmentInputLocked(files []attachment.Descriptor) error {
	caps := as.caps
	for _, file := range files {
		if caps.AttachmentInput == nil || !slices.Contains(caps.AttachmentInput.MIMETypes, file.MIMEType) ||
			(file.Kind == "image" && (caps.ImageInput == nil || !*caps.ImageInput)) ||
			(file.Kind != "image" && (caps.FileInput == nil || !*caps.FileInput)) {
			return NewAPIError(CodeAttachmentCapability, "This session does not support that attachment type")
		}
		if file.Size > caps.AttachmentInput.MaxBytes {
			return NewAPIError(CodeAttachmentLimit, "Attachment exceeds this session's file size limit")
		}
	}
	return nil
}

func attachmentInputRefused(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && (apiErr.Code == CodeAttachmentCapability || apiErr.Code == CodeAttachmentLimit)
}
