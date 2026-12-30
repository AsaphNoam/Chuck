package bus

import (
	"encoding/json"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

const BufferSize = 256

type Event struct {
	Type    string  `json:"type"`
	Seq     uint64  `json:"seq"`
	TS      int64   `json:"ts"`
	AgentID *string `json:"agent_id"`
	Data    any     `json:"data"`
	// Conversation message time for desktop and phone ordering (FS-02.R45). Zero
	// clears recency when the active history changes.
	LastMessageAt *int64 `json:"last_message_at,omitempty"`
	// LastUserMessage is the person's newest accepted text (TS-03.R101).
	LastUserMessage string `json:"last_user_message,omitempty"`
}

type client struct {
	ch      chan Event
	dropped atomic.Uint64
	// overflow is closed at the first dropped event: the subscriber's view is
	// no longer complete, so a stream consumer must end and resnapshot (TS-03.R9).
	overflow     chan struct{}
	overflowOnce sync.Once
}

func newClient() *client {
	return &client{ch: make(chan Event, BufferSize), overflow: make(chan struct{})}
}

type Bus struct {
	mu       sync.RWMutex
	nextID   int
	clients  map[int]*client
	snapshot map[string]state.AgentStateUpdate
	seq      atomic.Uint64
	now      func() time.Time
}

func New() *Bus {
	return &Bus{
		clients:  map[int]*client{},
		snapshot: map[string]state.AgentStateUpdate{},
		now:      func() time.Time { return time.Now().UTC() },
	}
}

func (b *Bus) Subscribe() (<-chan Event, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	id := b.nextID
	b.nextID++
	c := newClient()
	b.clients[id] = c
	return c.ch, func() { b.unsubscribe(id) }
}

// SubscribeWithSnapshot atomically captures the current snapshot AND registers a
// subscriber under a single write lock. A separate Snapshot()-then-Subscribe()
// leaves a gap: a state_update published between the two calls is in neither (not
// in the already-taken snapshot, and the client isn't registered yet), so the
// connecting client shows stale state until the next update. Holding the write
// lock for both closes that gap — a concurrent Publish (which needs the read lock)
// either completes fully before, and is reflected in the snapshot, or fully after,
// and is delivered to the now-registered channel. The returned overflow channel
// closes once this subscriber has lost an event; the snapshot it was built from
// can then only be repaired by ending the subscription and taking a new one.
func (b *Bus) SubscribeWithSnapshot() ([]state.AgentStateUpdate, <-chan Event, <-chan struct{}, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]state.AgentStateUpdate, 0, len(b.snapshot))
	for _, update := range b.snapshot {
		out = append(out, update)
	}
	id := b.nextID
	b.nextID++
	c := newClient()
	b.clients[id] = c
	return out, c.ch, c.overflow, func() { b.unsubscribe(id) }
}

func (b *Bus) unsubscribe(id int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if c, ok := b.clients[id]; ok {
		delete(b.clients, id)
		close(c.ch)
	}
}

func (b *Bus) Publish(typ string, agentID *string, data any) Event {
	ev := b.NewEvent(typ, agentID, data)
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, c := range b.clients {
		select {
		case c.ch <- ev:
		default:
			select {
			case <-c.ch:
			default:
			}
			select {
			case c.ch <- ev:
			default:
			}
			n := c.dropped.Add(1)
			c.overflowOnce.Do(func() { close(c.overflow) })
			slog.Warn("bus: slow consumer, event dropped", "total_dropped", n)
		}
	}
	return ev
}

func (b *Bus) NewEvent(typ string, agentID *string, data any) Event {
	return Event{
		Type:    typ,
		Seq:     b.seq.Add(1),
		TS:      b.now().UnixMilli(),
		AgentID: agentID,
		Data:    data,
	}
}

func (b *Bus) PingEvent() Event {
	return b.NewEvent("ping", nil, map[string]any{})
}

func (b *Bus) PublishStateUpdate(update state.AgentStateUpdate) {
	var previous *state.AgentStateUpdate
	if update.AgentID != "" && !update.Removed {
		b.mu.RLock()
		if p, ok := b.snapshot[update.AgentID]; ok {
			cp := p
			previous = &cp
		}
		b.mu.RUnlock()
	}
	if update.AgentID != "" {
		b.SetSnapshot(update)
	}
	agentID := update.AgentID
	b.Publish("state_update", &agentID, update)
	if previous != nil && previous.State != update.State {
		switch update.State {
		case "waiting_input":
			// A held permission or question raises its own notification under
			// its own mute key; a generic one here would bypass that mute
			// (TS-03.R97, ARCH-POST027-2).
			if !runtime.IsGateTrace(update.LastTrace) {
				b.Publish("notification", &agentID, notificationPayload(update, update.State, nil))
			}
		case "done":
			// The stopped card also projects a done status. Only a live
			// conversation's completion is a finished-work notification.
			if update.Running && !update.Archived {
				b.Publish("notification", &agentID, notificationPayload(update, update.State, nil))
			}
		}
	}
}

func (b *Bus) PublishRuntimeEvent(ev runtime.Event) {
	agentID := ev.AgentID
	b.Publish("new_message", &agentID, ev)
	b.PublishPermissionNotification(ev)
}

// PublishPermissionNotification raises the permission_required notification
// for a permission request. It is separate from history so an approval stays
// reachable even when the request's transcript record failed (FS-03.R99).
func (b *Bus) PublishPermissionNotification(ev runtime.Event) {
	if ev.Type == runtime.EvQuestionRequest {
		b.publishQuestionNotification(ev)
		return
	}
	if ev.Type != runtime.EvPermissionRequest {
		return
	}
	agentID := ev.AgentID
	var detail map[string]any
	_ = json.Unmarshal(ev.Data, &detail)
	// skip_permissions settled it already: nothing waits on the person.
	if auto, _ := detail["auto_approved"].(bool); auto {
		return
	}
	var update state.AgentStateUpdate
	b.mu.RLock()
	update = b.snapshot[agentID]
	b.mu.RUnlock()
	if update.AgentID == "" {
		update.AgentID = agentID
		update.Name = agentID
	}
	b.Publish("notification", &agentID, notificationPayload(update, "permission_required", detail))
}

// publishQuestionNotification raises question_required with the agent and
// opaque card identity. Form contents stay in the conversation
// (FS-03.R128, TS-03.R97).
func (b *Bus) publishQuestionNotification(ev runtime.Event) {
	var request struct {
		QuestionID string `json:"question_id"`
		Delivery   string `json:"delivery"`
	}
	if json.Unmarshal(ev.Data, &request) != nil || request.QuestionID == "" {
		return
	}
	agentID := ev.AgentID
	b.mu.RLock()
	update := b.snapshot[agentID]
	b.mu.RUnlock()
	if update.AgentID == "" {
		update.AgentID = agentID
		update.Name = agentID
	}
	update.Detail = ""
	payload := notificationPayload(update, "question_required", nil)
	payload["question_id"] = request.QuestionID
	if request.Delivery == "async" {
		payload["delivery"] = request.Delivery
	}
	b.Publish("notification", &agentID, payload)
}

// PublishBudgetExceeded emits a budget_exceeded notification, naming the agent
// from its current snapshot (falling back to the agent_id) so the toast carries
// agent_name/address like every other notification type.
func (b *Bus) PublishBudgetExceeded(agentID, turnID string, used int) {
	b.mu.RLock()
	update := b.snapshot[agentID]
	b.mu.RUnlock()
	if update.AgentID == "" {
		update.AgentID = agentID
		update.Name = agentID
	}
	payload := notificationPayload(update, "budget_exceeded", map[string]any{"turn_id": turnID, "used": used})
	b.Publish("notification", &agentID, payload)
}

// PublishPipelineNotification routes pipeline attention/completion through the
// same bounded notification payload builder as agent lifecycle notifications.
func (b *Bus) PublishPipelineNotification(runID, displayName, agentID, kind, reason, finalOutcome string) {
	name := displayName
	if name == "" {
		name = "Pipeline " + runID
	}
	body := reason
	if kind == "completed" {
		body = finalOutcome
	}
	update := state.AgentStateUpdate{AgentState: state.AgentState{AgentID: agentID, Name: name, Detail: body}}
	typ := "pipeline_needs_attention"
	if kind == "completed" {
		typ = "pipeline_completed"
	}
	payload := notificationPayload(update, typ, map[string]any{"run_id": runID, "reason": reason, "outcome": finalOutcome})
	b.Publish("notification", nil, payload)
}

func notificationPayload(update state.AgentStateUpdate, typ string, detail map[string]any) map[string]any {
	name := update.Name
	if name == "" {
		name = update.AgentID
	}
	title := name + " needs attention"
	switch typ {
	case "done":
		title = name + " finished"
	case "waiting_input":
		title = name + " needs input"
	case "permission_required":
		title = name + " requests permission"
	case "question_required":
		title = name + " has a question"
	case "budget_exceeded":
		title = name + " hit its message budget"
	case "pipeline_needs_attention":
		title = name + " needs attention"
	case "pipeline_completed":
		title = name + " completed"
	}
	body := update.Detail
	if body == "" && typ == "permission_required" && detail != nil {
		if reason, ok := detail["reason"].(string); ok {
			body = reason
		}
	}
	if detail == nil {
		detail = map[string]any{}
	}
	return map[string]any{
		"type":              "notification",
		"notification_type": typ,
		"agent_id":          update.AgentID,
		"agent_name":        name,
		"address":           update.Role + "@" + update.Project,
		"title":             title,
		"body":              body,
		"detail":            detail,
		"ts":                btime(),
	}
}

func btime() string {
	return time.Now().UTC().Format(time.RFC3339)
}

func (b *Bus) SetSnapshot(update state.AgentStateUpdate) {
	if update.AgentID == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if update.Removed {
		delete(b.snapshot, update.AgentID)
		return
	}
	b.snapshot[update.AgentID] = update
}

func (b *Bus) Snapshot() []state.AgentStateUpdate {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]state.AgentStateUpdate, 0, len(b.snapshot))
	for _, update := range b.snapshot {
		out = append(out, update)
	}
	return out
}

func (b *Bus) HydratedMarker() Event {
	agentID := "__hydrated__"
	return b.NewEvent("state_update", &agentID, map[string]bool{"hydrated": true})
}
