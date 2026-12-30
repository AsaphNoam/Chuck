package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/bus"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// Desktop and phone streams carry the same conversation recency (FS-02.R45,
// TS-08.R118); only the remote-control state stays desktop-only.
func TestSSERecencyKeepsHydrationAndLiveDeliveryIndependentOfHistory(t *testing.T) {
	for _, phone := range []bool{false, true} {
		name := "desktop"
		if phone {
			name = "phone"
		}
		t.Run(name, func(t *testing.T) { testSSERecency(t, phone) })
	}
}

func testSSERecency(t *testing.T, phone bool) {
	s := testServer(t, false)
	id := "a_recent"
	s.eventBus.SetSnapshot(state.AgentStateUpdate{AgentState: state.AgentState{AgentID: id, Interface: "chat"}})
	log, err := transcript.Open(s.configStore.Home(), id, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	prompt := runtime.Event{AgentID: id, Seq: 1, Type: runtime.EvUserPrompt,
		Ts: "2026-01-01T00:00:00Z", Data: json.RawMessage(`{"text":"Hello"}`)}
	tool := runtime.Event{AgentID: id, Seq: 2, Type: runtime.EvToolCall,
		Ts: "2026-01-01T00:01:00Z", Data: json.RawMessage(`{}`)}
	for _, ev := range []runtime.Event{prompt, tool} {
		if err := log.Append(ev); err != nil {
			t.Fatal(err)
		}
	}
	// Hold the history reader across hydration. The stream must publish its
	// hydration marker and drain live events while the read is unavailable.
	s.recencyScan <- struct{}{}

	w := &stallingWriter{header: http.Header{}}
	base := context.Background()
	if phone {
		base = context.WithValue(base, remoteCtxKey{}, &remoteRequest{})
	}
	ctx, cancel := context.WithCancel(base)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.handleEvents(w, httptest.NewRequest(http.MethodGet, "/api/events", nil).WithContext(ctx))
	}()
	defer func() { cancel(); <-done }()
	waitForWire := func(want string) string {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			body := w.String()
			if strings.Contains(body, want) {
				return body
			}
			if time.Now().After(deadline) {
				t.Fatalf("missing %s in stream:\n%s", want, body)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	waitForWire(`"hydrated":true`)
	s.publishHistory(tool)
	body := waitForWire(`"type":"tool_call"`)
	if strings.Contains(body, `"last_message_at"`) {
		t.Fatalf("tool traffic changed recency:\n%s", body)
	}
	<-s.recencyScan
	if seed := waitForWire(`"last_message_at":1767225600000,"last_user_message":"Hello"`); !strings.Contains(seed, "event: message_recency") {
		t.Fatalf("stream did not seed from the recorded prompt:\n%s", seed)
	}

	s.publishHistory(runtime.Event{AgentID: id, Seq: 3, Type: runtime.EvAssistantText,
		Ts: "2026-01-01T00:02:00.000Z", Data: json.RawMessage(`{"delta":"Hi"}`)})
	waitForWire(`"last_message_at":1767225720000`)
	// A later message in the same second keeps its millisecond (TS-08.R118).
	s.publishHistory(runtime.Event{AgentID: id, Seq: 4, Type: runtime.EvAssistantText,
		Ts: runtime.EventTime(time.UnixMilli(1767225720250)), Data: json.RawMessage(`{"delta":" there"}`)})
	waitForWire(`"last_message_at":1767225720250`)

	s.recencyScan <- struct{}{}
	revision := runtime.Event{AgentID: id, Seq: 5, Type: runtime.EvConversationRevision,
		Ts: "2026-01-01T00:03:00Z", Data: json.RawMessage(`{"revision":1,"replaces_from_seq":1,"replaces_through_seq":3}`)}
	if err := log.Append(revision); err != nil {
		t.Fatal(err)
	}
	s.publishHistory(revision)
	waitForWire(`"type":"conversation_revision"`)
	<-s.recencyScan
	waitForWire(`"last_message_at":0`)

	s.eventBus.Publish("remote_update", nil, map[string]any{})
	s.eventBus.Publish("notification", nil, map[string]any{})
	body = waitForWire("event: notification")
	if got := strings.Contains(body, "event: remote_update"); got == phone {
		t.Fatalf("remote_update delivered=%v on phone=%v stream", got, phone)
	}
}

// stallingWriter passes the hydration burst through, then blocks its first
// later write until released — a browser that stopped draining its stream.
type stallingWriter struct {
	header  http.Header
	mu      sync.Mutex
	body    strings.Builder
	stall   bool
	stalled chan struct{}
	release chan struct{}
}

func (w *stallingWriter) Header() http.Header { return w.header }
func (w *stallingWriter) WriteHeader(int)     {}
func (w *stallingWriter) Flush()              {}

func (w *stallingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	stall := w.stall
	w.stall = false
	w.mu.Unlock()
	if stall {
		close(w.stalled)
		<-w.release
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.body.Write(p)
}

func (w *stallingWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.body.String()
}

// TS-03.R9 (CR-A7-1): a subscriber that loses an event must not keep a healthy
// stream whose pings hide the loss. The overflowed stream ends, and the
// browser's reconnect receives the state it missed in the fresh snapshot.
func TestSSEOverflowEndsStreamAndReconnectCarriesLostState(t *testing.T) {
	s := testServer(t, false)
	w := &stallingWriter{header: http.Header{}, stalled: make(chan struct{}), release: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.handleEvents(w, httptest.NewRequest(http.MethodGet, "/api/events", nil).WithContext(ctx))
	}()
	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(w.String(), `"hydrated":true`) {
		if time.Now().After(deadline) {
			t.Fatal("stream never hydrated")
		}
		time.Sleep(5 * time.Millisecond)
	}

	w.mu.Lock()
	w.stall = true
	w.mu.Unlock()
	agent := "a_lost"
	s.eventBus.Publish("notification", nil, map[string]any{})
	<-w.stalled
	s.eventBus.PublishStateUpdate(state.AgentStateUpdate{AgentState: state.AgentState{AgentID: agent, State: "done"}})
	for i := 0; i < bus.BufferSize+1; i++ {
		s.eventBus.Publish("notification", nil, map[string]any{})
	}
	close(w.release)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("overflowed stream stayed open, so the lost state is never resnapshotted")
	}

	reconnect := httptest.NewRecorder()
	rctx, rcancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer rcancel()
	s.handleEvents(reconnect, httptest.NewRequest(http.MethodGet, "/api/events", nil).WithContext(rctx))
	body := reconnect.Body.String()
	if !strings.Contains(body, `"agent_id":"a_lost"`) || !strings.Contains(body, `"state":"done"`) {
		t.Fatalf("reconnect snapshot lacks the lost terminal state:\n%s", body)
	}
}
