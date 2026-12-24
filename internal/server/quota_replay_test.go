package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// QUOTA-PROGRESS-1, FS-01.R42/R43, TS-03.R99: provider output before a quota
// refusal proves the input was consumed, so its receipt reads as sent. A client
// that lost the response repeats the request; that must leave the continuation
// alone on every input route, while a new manual Send still supersedes it.
func TestReplayOfDeliveredInputKeepsQuotaSchedule(t *testing.T) {
	type request struct {
		path string
		body map[string]any
	}
	const source = "uncertain-source"
	for _, tc := range []struct {
		name string
		// prepare returns the request whose response is lost.
		prepare     func(t *testing.T, s *Server, id, url string, reject, release func()) request
		olderReplay bool
	}{
		{"send", func(t *testing.T, s *Server, id, url string, reject, release func()) request {
			release()
			waitStatus(t, s, id, "idle")
			reject()
			return request{"/prompt", map[string]any{"text": "keep investigating", "request_id": "lost"}}
		}, true},
		{"recovery send", func(t *testing.T, s *Server, id, url string, reject, release func()) request {
			release()
			waitStatus(t, s, id, "idle")
			if err := s.stateStore.CreateAttachmentReceipt(state.AttachmentReceipt{
				AgentID: id, RequestID: source, PayloadHash: "source", Action: "prompt",
				MessageJSON: `{"text":"other","request_id":"` + source + `","attachments":[]}`,
			}); err != nil {
				t.Fatal(err)
			}
			if err := s.stateStore.SetAttachmentDelivery(id, source, "unknown"); err != nil {
				t.Fatal(err)
			}
			reject()
			return request{"/prompt", map[string]any{"text": "other", "request_id": "lost", "recovery_request_id": source}}
		}, false},
		{"steer", func(t *testing.T, s *Server, id, url string, reject, release func()) request {
			release()
			waitStatus(t, s, id, "idle")
			reject()
			return request{"/steer", map[string]any{"text": "redirect", "request_id": "lost"}}
		}, false},
		{"send now", func(t *testing.T, s *Server, id, url string, reject, release func()) request {
			// The first queued message runs into quota, leaving the second held.
			if resp, body := queueRequest(t, http.MethodPost, url+"/prompt", map[string]any{"text": "next", "request_id": "next"}); resp.StatusCode != http.StatusAccepted {
				t.Fatalf("queue next: %d %v", resp.StatusCode, body)
			}
			resp, body := queueRequest(t, http.MethodPost, url+"/prompt", map[string]any{"text": "waiting", "request_id": "waiting"})
			if resp.StatusCode != http.StatusAccepted || body["held_id"] == "" {
				t.Fatalf("queue waiting: %d %v", resp.StatusCode, body)
			}
			reject()
			release()
			waitQuota(t, s, id, func(q state.QuotaIntent) bool { return q.State == state.QuotaScheduled })
			waitStatus(t, s, id, "error")
			return request{"/prompt", map[string]any{"request_id": "lost", "held_id": body["held_id"], "expected_revision": 1, "admit": "head"}}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			gate, promptLog := filepath.Join(dir, "reject"), filepath.Join(dir, "prompts")
			s, ts, id, release := busyChatServer(t, map[string]string{
				"FAKEACP_PROMPT_LOG":                 promptLog,
				"FAKEACP_PROMPT_REJECT_GATE":         gate,
				"FAKEACP_PROMPT_REJECT_AFTER_OUTPUT": "1",
				"FAKEACP_PROMPT_REJECT_DATA":         "{}",
				"FAKEACP_PROMPT_REJECT_MESSAGE":      "Internal error: You've hit your monthly spend limit · your session limit resets 10pm (Asia/Jerusalem)",
				"FAKEACP_STEERING":                   "1",
				"FAKEACP_STEER_OUTCOME":              "promptRequired",
			})
			url := ts.URL + "/api/sessions/" + id
			sendOlder := func(padding string) {
				t.Helper()
				body := `{"text":"older","request_id":"older","track_draft_admission":true}` + padding
				req, err := http.NewRequest(http.MethodPost, url+"/prompt", strings.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set(draftSendHeader, "older")
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode != http.StatusAccepted {
					t.Fatalf("older Send = %d", resp.StatusCode)
				}
			}
			reject := func() {
				if err := os.WriteFile(gate, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.olderReplay {
				release()
				waitStatus(t, s, id, "idle")
				sendOlder("")
				waitPrompts(t, promptLog, 2)
				waitTurnReleased(t, s, id)
			}
			lost := tc.prepare(t, s, id, url, reject, release)
			var previous string
			if q, err := s.stateStore.GetQuota(id); err == nil {
				previous = q.EpisodeID
			}
			// A quota refusal is recorded just before its turn is released; until
			// then Send now is refused with turn_active and records nothing.
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				resp, body := queueRequest(t, http.MethodPost, url+lost.path, lost.body)
				if resp.StatusCode == http.StatusAccepted {
					break
				}
				if queueErrorCode(body) != "turn_active" || time.Now().After(deadline) {
					t.Fatalf("original request = %d %v", resp.StatusCode, body)
				}
			}
			before := waitQuota(t, s, id, func(q state.QuotaIntent) bool {
				return q.State == state.QuotaScheduled && q.EpisodeID != previous
			})
			waitTurnReleased(t, s, id)
			prompts := promptCount(t, promptLog)
			unchanged := func(what string) {
				t.Helper()
				after, err := s.stateStore.GetQuota(id)
				if err != nil || after.State != before.State || after.EpisodeID != before.EpisodeID || after.Revision != before.Revision {
					t.Fatalf("%s: quota %s/%s/%d -> %s/%s/%d, err=%v", what, before.State, before.EpisodeID, before.Revision,
						after.State, after.EpisodeID, after.Revision, err)
				}
				if n := promptCount(t, promptLog); n != prompts {
					t.Fatalf("%s: provider prompts %d -> %d", what, prompts, n)
				}
			}
			resp, body := queueRequest(t, http.MethodPost, url+lost.path, lost.body)
			if resp.StatusCode != http.StatusAccepted || body["delivery"] != "sent" {
				t.Fatalf("replay = %d %v", resp.StatusCode, body)
			}
			unchanged("replay")

			if tc.olderReplay {
				sendOlder("")
				unchanged("older replay")
				// The body is refused unread; the accepted Send still answers.
				sendOlder(strings.Repeat(" ", remoteBodyLimit))
				unchanged("oversized older replay")
			}

			if err := os.Remove(gate); err != nil {
				t.Fatal(err)
			}
			if resp, body := queueRequest(t, http.MethodPost, url+"/prompt", map[string]any{"text": "do this instead", "request_id": "fresh"}); resp.StatusCode != http.StatusAccepted {
				t.Fatalf("fresh Send = %d %v", resp.StatusCode, body)
			}
			if after, err := s.stateStore.GetQuota(id); err != nil || after.EpisodeID != before.EpisodeID || after.State != state.QuotaCancelled {
				t.Fatalf("fresh Send left quota %s, err=%v", after.State, err)
			}
		})
	}
}
