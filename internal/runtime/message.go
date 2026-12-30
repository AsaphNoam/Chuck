package runtime

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/AsaphNoam/Chuck/internal/attachment"
	"github.com/AsaphNoam/Chuck/internal/state"
	"io"
	"log/slog"
	"net/url"
	"strings"
)

// Message carries the exact user input; host instructions are assembled separately.
type Message struct {
	Text        string                  `json:"text"`
	Attachments []attachment.Descriptor `json:"attachments,omitempty"`
	RequestID   string                  `json:"request_id,omitempty"`
	HeldID      string                  `json:"held_id,omitempty"`
	Recovery    bool                    `json:"-"`
	StatusCheck bool                    `json:"-"`
	// ExpectedRevision is the caller's selector for empty Steer.
	ExpectedRevision int64 `json:"-"`
	// claimTurn is the exact receipt claim this message runs under; empty for
	// input on the legacy transition path (TS-01.R54).
	claimTurn string
	// supplemental is set when queued input accompanies an assignment.
	supplemental bool
	// A question answer is plain provider input without inline Chuck context.
	questionAnswer *asyncAnswerDispatch
	// steerFallback carries an adapter's explicit no-consumption response.
	steerFallback bool
	// revision and afterSeq describe a queue entry (TS-02.R73).
	revision, afterSeq int64
}

func (m Message) empty() bool { return m.Text == "" && len(m.Attachments) == 0 }
func (m Message) copy() Message {
	m.Attachments = append([]attachment.Descriptor{}, m.Attachments...)
	return m
}
func (m Message) promptData() UserPromptData {
	return UserPromptData{Text: m.Text, Attachments: m.Attachments, RequestID: m.RequestID, Supplemental: m.supplemental, StatusCheck: m.StatusCheck}
}

func hold(m Message, seq int64) heldMessage {
	id := "hold_" + rand.Text()
	return heldMessage{HeldID: id, Text: m.Text, Attachments: m.Attachments, RequestID: m.RequestID, AfterSeq: seq}
}
func (h heldMessage) message() Message {
	return Message{Text: h.Text, Attachments: h.Attachments, RequestID: h.RequestID, HeldID: h.HeldID}
}
func (h heldMessage) fallbackMessage() Message {
	m := h.message()
	m.steerFallback = true
	return m
}
func (c *ChatRuntime) messageTransition(agentID, requestID, outcome string) error {
	return c.messageTransitionReason(agentID, requestID, outcome, "delivery", "runtime_transition")
}

// Keep diagnostics to receipt identity and fixed vocabulary. Provider errors,
// message bodies and attachment descriptors can contain private input.
func (c *ChatRuntime) messageTransitionReason(agentID, requestID, outcome, operation, reason string) error {
	if requestID == "" {
		return nil
	}
	c.messageMu.RLock()
	fn := c.messageOutcome
	c.messageMu.RUnlock()
	if fn != nil {
		if err := fn(agentID, requestID, outcome); err != nil {
			return err
		}
	}
	slog.Info("runtime: message delivery transition", "agent", boundedMessageIdentity(agentID),
		"request_id", boundedMessageIdentity(requestID), "operation", operation, "delivery", outcome, "reason", reason)
	return nil
}

func boundedMessageIdentity(id string) string {
	const limit = 128
	if len(id) > limit {
		return id[:limit]
	}
	return id
}
func (c *ChatRuntime) SetMessageOutcomeHandler(fn func(string, string, string) error) {
	c.messageMu.Lock()
	c.messageOutcome = fn
	c.messageMu.Unlock()
}

// recordClaimedPrompt keeps both events hidden until the transport commits writing.
func (c *ChatRuntime) recordClaimedPrompt(as *agentState, message Message) (Event, error) {
	data := message.promptData()
	if message.questionAnswer != nil {
		data.QuestionID = message.questionAnswer.question.data.QuestionID
	}
	data.Delivery = PromptPendingWrite
	recorded, ok := c.emitDeferred(as, EvUserPrompt, data)
	if !ok {
		return Event{}, errors.New("runtime: could not retain the accepted message")
	}
	as.addPendingWrite(message.RequestID, recorded)
	marker, ok := c.emitDeferred(as, EvPromptWritten, PromptReceiptData{RequestID: message.RequestID})
	if !ok {
		return Event{}, errors.New("runtime: could not record the accepted message for delivery")
	}
	as.addPendingWrite(message.RequestID, marker)
	return recorded, nil
}

// queuedInputPreamble introduces a person's queued input inside the
// assignment continuation that carries it (TS-09.R69, FS-14.R100).
const queuedInputPreamble = "The person sent this message for your assignment while it was waiting. Treat it as an instruction or correction; it does not approve a permission request or a pipeline checkpoint:"

// The last result is false when the turn could no longer reach the provider
// after the claim; the claimed input is then released for recovery before any
// history row is written (FS-03.R48, INV §19).
//
// Adapters recognize a provider command only as the first text block of a
// prompt (FS-03.R33, TS-04.R24). Queued input that invokes an advertised
// command is therefore returned as lead: its own prompt, written before the
// unchanged continuation in the same assignment turn (COMPACT-WAIT-1).
func (c *ChatRuntime) appendQueuedAssignmentInput(as *agentState, turnID string, prompt []map[string]any) (_ []map[string]any, lead []map[string]any, _ Message, _ bool) {
	message, content, question, ok := c.takeQueuedAssignmentInput(as)
	if !ok {
		return prompt, nil, Message{}, true
	}
	if !as.canStartTurn(turnID) {
		_ = c.messageTransitionReason(as.agentID, message.RequestID, "released", "prompt", "stopped_before_send")
		return prompt, nil, Message{}, false
	}
	if ok, err := as.store.ClaimDirectChatInput(as.agentID, message.RequestID, turnID); err != nil || !ok {
		_ = c.messageTransition(as.agentID, message.RequestID, "released")
		return prompt, nil, Message{}, true
	}
	message.supplemental = true
	if _, err := c.recordClaimedPrompt(as, message); err != nil {
		c.settleUnwrittenClaim(as, turnID, message.RequestID, turnID, "journal_failed")
		return prompt, nil, Message{}, true
	}
	if as.invokesAdvertisedCommand(message.Text) {
		return prompt, content, message, true
	}
	preamble := queuedInputPreamble
	if question != "" {
		preamble = "The pipeline owner asked: " + question + "\n\n" + preamble
	}
	prompt = append(prompt, map[string]any{"type": "text", "text": preamble})
	return append(prompt, content...), nil, message, true
}

// invokesAdvertisedCommand reports whether text is an exact composer
// invocation of a command in the live session's latest advertisement: `/`
// immediately followed by an advertised name, alone or before any
// whitespace (FS-03.R33).
func (as *agentState) invokesAdvertisedCommand(text string) bool {
	rest, ok := strings.CutPrefix(strings.TrimSpace(text), "/")
	fields := strings.Fields(rest)
	if !ok || len(fields) == 0 || rest[0] != fields[0][0] {
		return false
	}
	name := fields[0]
	as.mu.Lock()
	defer as.mu.Unlock()
	for _, cmd := range as.commands {
		if strings.EqualFold(cmd.Name, name) {
			return true
		}
	}
	return false
}

// takeQueuedAssignmentInput claims the oldest input a person queued for the
// assignment this activation continues. Input that cannot be composed (its
// bytes vanished or the runtime cannot read images) is refused for explicit
// recovery rather than silently dropped or retried forever.
func (c *ChatRuntime) takeQueuedAssignmentInput(as *agentState) (Message, []map[string]any, string, bool) {
	if c.store == nil {
		return Message{}, nil, "", false
	}
	rec, ok, err := c.store.TakeQueuedAssignmentInput(as.agentID)
	if err != nil || !ok {
		return Message{}, nil, "", false
	}
	var m Message
	if err := json.Unmarshal([]byte(rec.MessageJSON), &m); err != nil {
		_ = c.messageTransition(as.agentID, rec.RequestID, "failed")
		return Message{}, nil, "", false
	}
	m.RequestID = rec.RequestID
	if err := c.cloneQueuedAttachments(rec, m); err != nil {
		_ = c.messageTransition(as.agentID, rec.RequestID, "failed")
		return Message{}, nil, "", false
	}
	content, err := c.messageContent(as, m)
	if err != nil || len(content) == 0 {
		_ = c.messageTransition(as.agentID, rec.RequestID, "failed")
		return Message{}, nil, "", false
	}
	return m, content, rec.OriginQuestion, true
}

// cloneQueuedAttachments gives an assignment's new owner its own copy of the
// attachments a person sent the previous owner (TS-09.R69).
func (c *ChatRuntime) cloneQueuedAttachments(rec state.AttachmentReceipt, m Message) error {
	if rec.SourceAgentID == "" || len(m.Attachments) == 0 {
		return nil
	}
	c.mu.Lock()
	home := c.transcriptHome
	c.mu.Unlock()
	return CloneQueuedAttachments(home, rec, m)
}

// CloneQueuedAttachments copies a moved receipt's attachments from the
// conversation that accepted them into the one that will carry them.
func CloneQueuedAttachments(home string, rec state.AttachmentReceipt, m Message) error {
	if rec.SourceAgentID == "" || len(m.Attachments) == 0 {
		return nil
	}
	ids := make([]string, 0, len(m.Attachments))
	for _, d := range m.Attachments {
		ids = append(ids, d.ID)
	}
	return attachment.New(home).Clone(rec.SourceAgentID, rec.AgentID, ids)
}

func (c *ChatRuntime) messageContent(as *agentState, m Message) ([]map[string]any, error) {
	blocks := make([]map[string]any, 0, 1+len(m.Attachments)*2)
	if m.Text != "" {
		blocks = append(blocks, map[string]any{"type": "text", "text": m.Text})
	}
	if len(m.Attachments) > 10 {
		return nil, NewAPIError(CodeAttachmentLimit, "Too many attachments")
	}
	caps := as.capabilities()
	if as.adapter.Type() == antigravityBackendType {
		if err := checkAntigravityAttachmentInput(caps, m.Attachments); err != nil {
			return nil, err
		}
	}
	c.mu.Lock()
	home := c.transcriptHome
	c.mu.Unlock()
	var total int64
	for _, d := range m.Attachments {
		f, actual, err := attachment.New(home).Open(as.agentID, d.ID)
		if err != nil {
			return nil, NewAPIError(CodeAttachmentStorage, "Uploaded attachment is unavailable")
		}
		if actual != d {
			f.Close()
			return nil, NewAPIError(CodeAttachmentStorage, "Uploaded attachment identity changed")
		}
		total += actual.Size
		if actual.Size > 10*1024*1024 || total > 25*1024*1024 {
			f.Close()
			return nil, NewAPIError(CodeAttachmentLimit, "Attachment bytes exceed limits")
		}
		if actual.Kind == "image" {
			if imageInput := caps.ImageInput; imageInput == nil || !*imageInput {
				f.Close()
				return nil, ErrAttachmentCapability
			}
			b, err := io.ReadAll(io.LimitReader(f, 10*1024*1024+1))
			f.Close()
			if err != nil {
				return nil, NewAPIError(CodeAttachmentStorage, "Uploaded attachment could not be read")
			}
			blocks = append(blocks, map[string]any{"type": "image", "data": base64.StdEncoding.EncodeToString(b), "mimeType": actual.MIMEType})
		} else {
			f.Close()
			path, err := attachment.New(home).Path(as.agentID, d.ID)
			if err != nil {
				return nil, NewAPIError(CodeAttachmentStorage, "Uploaded attachment is unavailable")
			}
			uri := (&url.URL{Scheme: "file", Path: path}).String()
			blocks = append(blocks, map[string]any{"type": "resource_link", "uri": uri, "name": actual.Name, "mimeType": actual.MIMEType, "size": actual.Size}, map[string]any{"type": "text", "text": "Read the uploaded copy at " + uri + " through your ordinary file tools. File permissions still apply."})
		}
	}
	return blocks, nil
}
