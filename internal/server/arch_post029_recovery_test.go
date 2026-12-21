package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

func seedRecoveryChat(t *testing.T, s *Server, id string) {
	t.Helper()
	if err := s.stateStore.WriteAgent(state.Agent{
		AgentID: id, Name: id, Project: "my-app", Interface: "chat",
		Backend: "claude", Model: "sonnet-4-6", CreatedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
}

func seedWithdrawalLease(t *testing.T, s *Server, agent, request, token, deadline string) {
	t.Helper()
	if _, err := s.stateStore.DB().Exec(`INSERT INTO attachment_receipts
		(agent_id,request_id,payload_hash,message_json,action,delivery,updated_at,handoff_token,handoff_expires_at)
		VALUES (?,?,?,?,'prompt','withdrawing',?,?,?)`, agent, request, "hash",
		fmt.Sprintf(`{"text":"withdrawn text","request_id":%q}`, request), deadline, token, deadline); err != nil {
		t.Fatal(err)
	}
}

// FS-03.A103: the attached phone sees the expiry even if a different chat
// polls before the timer. Only one offer survives a late acknowledgement.
func TestChatQueueExpiryPublishesToAttachedPeer(t *testing.T) {
	s := testServer(t, true)
	const origin, other = "a_origin", "a_other"
	seedRecoveryChat(t, s, origin)
	seedRecoveryChat(t, s, other)
	url := "/api/sessions/" + origin + "/prompt"
	h := s.routes()
	token := pairTestDevice(t, s, "d-expiry", "node-phone")
	phone := s.remoteRoutes(testDomain, testWhoIs(map[string]string{"100.64.0.2:5000": "node-phone"}))
	ctx, cancel := context.WithCancel(context.Background())
	writer := &stallingWriter{header: http.Header{}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		phone.ServeHTTP(writer, phoneRequest(http.MethodGet, "/api/events", "", token).WithContext(ctx))
	}()
	defer func() { cancel(); <-done }()
	waitWire := func(want string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for !strings.Contains(writer.String(), want) {
			if time.Now().After(deadline) {
				t.Fatalf("missing %q on attached phone stream: %s", want, writer.String())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	waitWire(`"hydrated":true`)
	seedWithdrawalLease(t, s, origin, "expire-me", "hand_late", "2020-01-01T00:00:00Z")
	seedWithdrawalLease(t, s, origin, "still-active", "hand_active", "2099-01-01T00:00:00Z")
	if rec := doGET(t, h, "/api/sessions/"+other+"/prompt"); rec.Code != http.StatusOK {
		t.Fatalf("other chat read: %d %s", rec.Code, rec.Body)
	}
	waitWire(`"request_id":"expire-me"`)
	if wire := writer.String(); !strings.Contains(wire, "event: input_recovery_changed") || !strings.Contains(wire, `"agent_id":"a_origin"`) {
		t.Fatalf("expiry was not addressed to its conversation: %s", wire)
	}
	ack := httptest.NewRecorder()
	h.ServeHTTP(ack, newLocalRequest(http.MethodDelete, url+"?recovery_request_id=expire-me&handoff_token=hand_late", nil))
	if ack.Code != http.StatusConflict || errorCode(t, ack) != "handoff_expired" {
		t.Fatalf("late acknowledgement: %d %s", ack.Code, ack.Body)
	}
	peer := httptest.NewRecorder()
	phone.ServeHTTP(peer, phoneRequest(http.MethodGet, url+"?recovery_request_id=expire-me", "", token))
	var projection struct {
		Status     string                   `json:"recovery_status"`
		Recoveries []runtime.UserPromptData `json:"recoveries"`
	}
	if peer.Code != http.StatusOK || json.Unmarshal(peer.Body.Bytes(), &projection) != nil || projection.Status != "offered" ||
		len(projection.Recoveries) != 1 || projection.Recoveries[0].RequestID != "expire-me" || projection.Recoveries[0].Text != "withdrawn text" {
		t.Fatalf("peer recovery: %d %s", peer.Code, peer.Body)
	}
	if rec := doGET(t, h, url+"?recovery_request_id=still-active"); !strings.Contains(rec.Body.String(), `"recovery_status":"pending"`) {
		t.Fatalf("unexpired lease escaped fence: %s", rec.Body)
	}
	if err := s.publishExpiredChatHandoffs(); err != nil {
		t.Fatal(err)
	}
	s.eventBus.Publish("task_update", nil, map[string]bool{"expiry_check_complete": true})
	waitWire(`"expiry_check_complete":true`)
	if wire := writer.String(); strings.Count(wire, "event: input_recovery_changed") != 1 {
		t.Fatalf("expected one expiry notification: %s", wire)
	}
}

func TestChatQueueRecoveryMutationsPublishDueHandoffs(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			s, h, id, _ := busyAttachmentTestServer(t)
			const other = "a_other"
			seedRecoveryChat(t, s, other)
			seedWithdrawalLease(t, s, id, "source", "hand_source", "2020-01-01T00:00:00Z")
			seedWithdrawalLease(t, s, other, "other-source", "hand_other", "2020-01-01T00:00:00Z")
			events, unsubscribe := s.eventBus.Subscribe()
			defer unsubscribe()
			path := "/api/sessions/" + id + "/prompt"
			if method == http.MethodPost {
				res, body := postJSONHandler(t, h, path, map[string]string{
					"request_id": "successor", "recovery_request_id": "source", "text": "withdrawn text",
				})
				if res.StatusCode != http.StatusAccepted {
					t.Fatalf("claim after expiry: %d %s", res.StatusCode, body)
				}
			} else {
				rec := serveLocal(t, h, method, path+"?recovery_request_id=source", nil)
				if rec.Code != http.StatusOK {
					t.Fatalf("dismiss after expiry: %d %s", rec.Code, rec.Body)
				}
			}
			count := 0
			for len(events) > 0 {
				ev := <-events
				if ev.Type == "input_recovery_changed" && ev.AgentID != nil && *ev.AgentID == other &&
					ev.Data.(map[string]any)["request_id"] == "other-source" {
					count++
				}
			}
			if count != 1 {
				t.Fatalf("unrelated due lease produced %d notifications, want one", count)
			}
			if status, err := s.stateStore.AttachmentRecoveryStatus(id, "source"); err != nil || status != "settled" {
				t.Fatalf("source recovery = %q, want settled: %v", status, err)
			}
		})
	}
}

// TS-01.R54/TS-02.R73: a single startup repairs later conversations even
// when an earlier transcript cannot be repaired.
func TestChatQueueStartupRepairsPastFirstPendingPage(t *testing.T) {
	for _, tt := range []struct {
		name          string
		failEarly     bool
		badQueueOrder bool
	}{
		{name: "healthy first page"},
		{name: "first transcript cannot be repaired", failEarly: true},
		{name: "invalid queue order on first page", badQueueOrder: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := testServer(t, true)
			const early, later = "a_early", "a_later"
			seedRecoveryChat(t, s, early)
			seedRecoveryChat(t, s, later)
			meta := runtime.SessionMetaData{Project: "my-app", Interface: "chat", Backend: "claude", Name: early}
			earlyLog := transcriptEvent(t, early, 1, runtime.EvSessionMeta, meta)
			if tt.failEarly {
				earlyLog += transcriptEvent(t, early, 2, runtime.EvPromptWritten, "invalid marker")
			}
			writeSessionTranscript(t, s, early, earlyLog)
			meta.Name = later
			writeSessionTranscript(t, s, later,
				transcriptEvent(t, later, 1, runtime.EvSessionMeta, meta)+
					transcriptEvent(t, later, 2, runtime.EvUserPrompt, runtime.UserPromptData{Text: "unsentmarkerword", RequestID: "unsent", Delivery: "pending_write"})+
					transcriptEvent(t, later, 3, runtime.EvPromptWritten, runtime.PromptReceiptData{RequestID: "unsent"})+
					transcriptEvent(t, later, 4, runtime.EvUserPrompt, runtime.UserPromptData{Text: "writtenmarkerword", RequestID: "written", Delivery: "pending_write"})+
					transcriptEvent(t, later, 5, runtime.EvPromptWritten, runtime.PromptReceiptData{RequestID: "written"}))
			db := s.stateStore.DB()
			if _, err := db.Exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<1000)
				INSERT INTO attachment_receipts(agent_id,request_id,payload_hash,message_json,action,delivery,updated_at,index_pending,release_reason)
				SELECT ?,printf('early-%d',i),'hash','{}','prompt','released','2020-01-01T00:00:00Z',1,'unsent' FROM n`, early); err != nil {
				t.Fatal(err)
			}
			if tt.badQueueOrder {
				if _, err := db.Exec(`UPDATE attachment_receipts SET queue_order='invalid integer'
					WHERE agent_id=? AND request_id='early-1'`, early); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := db.Exec(`INSERT INTO attachment_receipts
				(agent_id,request_id,payload_hash,message_json,action,delivery,updated_at,index_pending,release_reason)
				VALUES (?,'unsent','hash','{}','prompt','claimed','2020-01-01T00:00:00Z',1,''),
				(?,'written','hash','{}','prompt','writing','2020-01-01T00:00:00Z',1,'')`, later, later); err != nil {
				t.Fatal(err)
			}
			restarted := New(s.configStore, s.stateStore, runtime.NewRegistry(s.stateStore), s.cfg, s.log)
			if restarted.attachmentStartupErr != nil {
				t.Fatal(restarted.attachmentStartupErr)
			}
			for _, id := range []string{"unsent", "written"} {
				rec, err := s.stateStore.AttachmentReceipt(later, id)
				if err != nil || rec.IndexPending {
					t.Fatalf("startup did not repair %s beyond first page: %+v, %v", id, rec, err)
				}
			}
			var remaining int
			want := 0
			if tt.failEarly {
				want = 1000
			}
			if err := db.QueryRow(`SELECT count(*) FROM attachment_receipts WHERE index_pending=1`).Scan(&remaining); err != nil || remaining != want {
				t.Fatalf("pending receipts = %d, want %d: %v", remaining, want, err)
			}
			checkStartupRepairProjection(t, restarted, later)
			if tt.failEarly {
				writeSessionTranscript(t, s, early, transcriptEvent(t, early, 1, runtime.EvSessionMeta, meta))
				New(s.configStore, s.stateStore, runtime.NewRegistry(s.stateStore), s.cfg, s.log)
				if err := db.QueryRow(`SELECT count(*) FROM attachment_receipts WHERE index_pending=1`).Scan(&remaining); err != nil || remaining != 0 {
					t.Fatalf("next startup retained %d pending receipts after restoring the transcript: %v", remaining, err)
				}
			}
		})
	}
}

func checkStartupRepairProjection(t *testing.T, s *Server, id string) {
	t.Helper()
	var markers int
	if err := transcript.ForEachFile(s.configStore.Home(), id, transcript.ReadOptions{Raw: true}, func(ev runtime.Event) error {
		if ev.Type == runtime.EvPromptUnsent && strings.Contains(string(ev.Data), `"request_id":"unsent"`) {
			markers++
		}
		return nil
	}); err != nil || markers != 1 {
		t.Fatalf("unsent markers = %d, want one: %v", markers, err)
	}
	db := s.stateStore.DB()
	mode, err := state.DetectSessionsFTS(db)
	if err != nil {
		t.Fatal(err)
	}
	if mode == state.SessionsFTSFallback {
		// The untagged build writes transcript documents but its search API
		// can match only metadata. Verify the rebuilt document directly.
		var written, unsent int
		if err := db.QueryRow(`SELECT count(CASE WHEN instr(content,'writtenmarkerword')>0 THEN 1 END),
			count(CASE WHEN instr(content,'unsentmarkerword')>0 THEN 1 END)
			FROM sessions_fts WHERE agent_id=?`, id).Scan(&written, &unsent); err != nil || written != 1 || unsent != 0 {
			t.Fatalf("indexed documents containing written and unsent prompts = %d, %d, want 1, 0: %v", written, unsent, err)
		}
		return
	}
	routes := s.routes()
	const search = "/api/archive/projects/my-app?view=project_search&q="
	if rec := doGET(t, routes, search+"writtenmarkerword"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"agent_id":"a_later"`) {
		t.Fatalf("written prompt not searchable: %d %s", rec.Code, rec.Body)
	}
	if rec := doGET(t, routes, search+"unsentmarkerword"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"results":[]`) {
		t.Fatalf("unsent prompt in search: %d %s", rec.Code, rec.Body)
	}
}
