package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/AsaphNoam/Chuck/internal/bus"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

const sseKeepalive = 10 * time.Second

// handleEvents implements GET /api/events — the multiplexed Phase 2 SSE stream.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeHookError(w, http.StatusInternalServerError, "internal", "streaming unsupported")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, "retry: 2000\n\n")

	// A stopped executable can change outside Chuck without a state event.
	// Refresh previously bound Antigravity chats before taking the atomic
	// snapshot so the hydrated dashboard agrees with direct admission.
	for _, update := range s.eventBus.Snapshot() {
		routes := update.RuntimeCapabilities.AntigravityHistory
		if !update.Running && routes != nil && (routes.Binding != "" || routes.ResumeRequired) {
			s.touchState(update.AgentID)
		}
	}

	// Atomically snapshot + subscribe so a state_update published in between is
	// not lost (it would otherwise be in neither the snapshot nor this client).
	// The channel is buffered, so events published while we write the snapshot
	// below queue until the select loop drains them.
	snapshot, ch, overflow, unsub := s.eventBus.SubscribeWithSnapshot()
	defer unsub()

	ctx := r.Context()
	// The desktop-only remote state (including the sign-in URL) never reaches a
	// phone's stream (TS-03.R46, TS-13.R3).
	phone := remoteFrom(ctx) != nil
	visibleChats := make(map[string]*recencyJob)
	pending := make(map[string]*recencyJob)
	queueRecency := func(id string) {
		job := &recencyJob{agentID: id}
		visibleChats[id] = job
		pending[id] = job
	}
	for _, update := range snapshot {
		select {
		case <-ctx.Done():
			return
		case <-overflow:
			return
		default:
		}
		agentID := update.AgentID
		ev := s.eventBus.NewEvent("state_update", &agentID, update)
		if update.Interface == "chat" && !update.Archived {
			queueRecency(agentID)
		}
		writeBusSSE(w, ev)
	}
	writeBusSSE(w, s.eventBus.HydratedMarker())
	flusher.Flush()

	// Desktop and phone order stopped conversations by the same message time
	// (FS-02.R45), so both streams carry it (TS-08.R118).
	scanCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan *recencyJob)
	results := make(chan recencyResult)
	go s.readRecency(scanCtx, jobs, results)
	ticker := time.NewTicker(sseKeepalive)
	defer ticker.Stop()

	for {
		var next *recencyJob
		var send chan<- *recencyJob
		for _, next = range pending {
			send = jobs
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-overflow:
			// This stream lost an event, so the client's state can no longer be
			// trusted to converge; healthy pings would hide that. Ending it makes
			// the browser reconnect into a fresh snapshot and refetch (TS-03.R9).
			return
		case send <- next:
			delete(pending, next.agentID)
		case result := <-results:
			id := result.job.agentID
			if visibleChats[id] != result.job {
				continue
			}
			visibleChats[id] = nil
			if result.at != nil {
				at := max(*result.at, result.job.latestLive)
				text := result.text
				if result.job.latestText != "" {
					text = result.job.latestText
				}
				ev := s.eventBus.NewEvent("message_recency", &id, nil)
				ev.LastMessageAt, ev.LastUserMessage = &at, text
				writeBusSSE(w, ev)
				flusher.Flush()
			}
		case ev, open := <-ch:
			if !open {
				return
			}
			if phone && ev.Type == "remote_update" {
				continue
			}
			switch data := ev.Data.(type) {
			case state.AgentStateUpdate:
				id := data.AgentID
				if data.Removed || data.Archived || data.Interface != "chat" {
					delete(visibleChats, id)
					delete(pending, id)
				} else if _, visible := visibleChats[id]; !visible {
					queueRecency(id)
				}
			case runtime.Event:
				if job, visible := visibleChats[data.AgentID]; visible {
					if data.Type == runtime.EvConversationRevision {
						queueRecency(data.AgentID)
					} else if at := conversationMessageTime(data); at != 0 {
						if job != nil {
							job.latestLive = max(job.latestLive, at)
						}
						ev.LastMessageAt = &at
						if text := lastUserMessage(data); text != "" {
							if job != nil {
								job.latestText = text
							}
							ev.LastUserMessage = text
						}
					}
				}
			}
			writeBusSSE(w, ev)
			flusher.Flush()
		case <-ticker.C:
			writeBusSSE(w, s.eventBus.PingEvent())
			flusher.Flush()
		}
	}
}

func writeBusSSE(w http.ResponseWriter, ev bus.Event) {
	payload, err := json.Marshal(ev)
	if err != nil {
		return
	}
	writeSSE(w, fmt.Sprintf("%d", ev.Seq), ev.Type, payload)
}

func writeSSE(w http.ResponseWriter, id, event string, data []byte) {
	if id != "" {
		fmt.Fprintf(w, "id: %s\n", id)
	}
	fmt.Fprintf(w, "event: %s\n", event)
	fmt.Fprintf(w, "data: %s\n\n", data)
}
