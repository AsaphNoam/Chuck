package runtime

import (
	"context"
	"errors"
)

// SideChatPrompt identifies the exact child turn receiving parent evidence.
type SideChatPrompt struct {
	Child, Generation, Session, Turn, RequestID string
	StatusCheck                                 bool
	PrimaryBytes                                int
}

type SideChatEvidence struct {
	Text       string
	ObservedAt string
	Claim      func() error
}

type SideChatPreparer func(context.Context, SideChatPrompt) (SideChatEvidence, error)

var ErrSideChatStatusReused = errors.New("side chat: existing Status answer reused")

func (r *Registry) SetSideChatPreparer(prepare SideChatPreparer) {
	if r == nil || r.chat == nil {
		return
	}
	r.chat.mu.Lock()
	r.chat.sideChatPrepare = prepare
	r.chat.mu.Unlock()
}

// IsAdvertisedChatCommand checks the live adapter's command vocabulary.
func (r *Registry) IsAdvertisedChatCommand(child, text string) bool {
	if r == nil || r.chat == nil {
		return false
	}
	as, err := r.chat.lookup(child)
	return err == nil && as.invokesAdvertisedCommand(text)
}

func (c *ChatRuntime) prepareSideChat(as *agentState, turn, request string, status bool, content []map[string]any) (SideChatEvidence, error) {
	c.mu.Lock()
	prepare := c.sideChatPrepare
	c.mu.Unlock()
	if prepare == nil {
		return SideChatEvidence{}, nil
	}
	as.mu.Lock()
	session := as.sessionID
	as.mu.Unlock()
	var primaryBytes int
	for _, block := range content {
		if text, ok := block["text"].(string); ok {
			primaryBytes += len(text)
		}
	}
	return prepare(as.ctx, SideChatPrompt{Child: as.agentID, Generation: as.generation,
		Session: session, Turn: turn, RequestID: request, StatusCheck: status, PrimaryBytes: primaryBytes})
}
