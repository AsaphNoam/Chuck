package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/attachment"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// TS-01.R83 and TS-08.R188 use the independently reviewed examples shared with
// the UI. Compare decoded JSON without projecting onto a Go response type:
// absent keys, empty strings, null and empty arrays are distinct on the wire.
type submissionExample struct {
	Name   string
	Status int
	Body   json.RawMessage
}

func readSubmissionExamples(t *testing.T) map[string]submissionExample {
	t.Helper()
	data, err := os.ReadFile("testdata/submission_replies.json")
	if err != nil {
		t.Fatal(err)
	}
	var examples []submissionExample
	if err := json.Unmarshal(data, &examples); err != nil {
		t.Fatal(err)
	}
	byName := make(map[string]submissionExample, len(examples))
	for _, example := range examples {
		if _, duplicate := byName[example.Name]; duplicate {
			t.Fatalf("duplicate submission example %q", example.Name)
		}
		byName[example.Name] = example
	}
	return byName
}

func (e submissionExample) check(t *testing.T, status int, body []byte) {
	t.Helper()
	if e.Name == "" {
		t.Fatal("missing reviewed submission example")
	}
	var got, want any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("%s: invalid response JSON %q: %v", e.Name, body, err)
	}
	if err := json.Unmarshal(e.Body, &want); err != nil {
		t.Fatal(err)
	}
	if status != e.Status || !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: got %d %s, want %d %s", e.Name, status, body, e.Status, e.Body)
	}
}

func TestSubmissionReceiptRepliesMatchReviewedExamples(t *testing.T) {
	examples := readSubmissionExamples(t)
	// Seed writer inputs from the prior delivery states. Reading delivery,
	// outcome or descriptor fields from the example would make those
	// comparisons circular. No process is needed to serialize a receipt.
	cases := []struct {
		name, delivery, outcome string
		revision                int64
		files, assignment       bool
		quota, steer, replay    bool
	}{
		{name: "send-claimed", delivery: "claimed"},
		{name: "send-replay-writing", delivery: "writing", replay: true},
		{name: "send-replay-submitted", delivery: "submitted", revision: 1, replay: true},
		{name: "send-held", delivery: "held", revision: 1},
		{name: "send-queued", delivery: "prepared", assignment: true},
		{name: "send-quota-pending", delivery: "unknown", quota: true, replay: true},
		{name: "send-replay-released", delivery: "released", replay: true},
		{name: "send-replay-withdrawing", delivery: "withdrawing", revision: 1, replay: true},
		{name: "send-uncertain", delivery: "unknown"},
		{name: "send-replay-refused", delivery: "failed", replay: true},
		{name: "send-files-claimed", delivery: "claimed", files: true},
		{name: "send-files-held", delivery: "held", revision: 1, files: true},
		{name: "send-files-queued", delivery: "prepared", files: true, assignment: true},
		{name: "send-files-quota-pending", delivery: "unknown", files: true, quota: true, replay: true},
		{name: "send-files-released", delivery: "released", files: true},
		{name: "send-files-uncertain", delivery: "unknown", files: true},
		{name: "steer-running-turn", delivery: "submitted", outcome: "steered", steer: true},
		{name: "steer-new-turn", delivery: "submitted", outcome: "new_turn", steer: true},
		{name: "steer-replay-without-outcome", delivery: "submitted", steer: true, replay: true},
		{name: "steer-files-running-turn", delivery: "submitted", outcome: "steered", steer: true, files: true},
		{name: "steer-uncertain", delivery: "unknown", steer: true},
		{name: "steer-refused", delivery: "failed", steer: true, replay: true},
		{name: "steer-files-refused", delivery: "failed", steer: true, files: true, replay: true},
		{name: "promote-running-turn", delivery: "submitted", outcome: "steered", steer: true, revision: 1},
		{name: "promote-new-turn", delivery: "submitted", outcome: "new_turn", steer: true, revision: 1},
		{name: "promote-still-held", delivery: "held", revision: 1},
		{name: "promote-uncertain", delivery: "unknown", steer: true, revision: 1},
		{name: "send-now-claimed", delivery: "claimed", revision: 1},
		{name: "send-now-waiting", delivery: "held", revision: 1},
		{name: "send-now-quota-pending", delivery: "unknown", quota: true, revision: 1, replay: true},
		{name: "send-now-released", delivery: "released", revision: 1, replay: true},
		{name: "send-now-uncertain", delivery: "unknown", revision: 1},
		{name: "recovery-claimed", delivery: "claimed"},
		{name: "recovery-quota-pending", delivery: "unknown", quota: true, replay: true},
		{name: "recovery-released", delivery: "released", replay: true},
		{name: "recovery-uncertain", delivery: "unknown"},
	}
	srv := &Server{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msg := runtime.Message{Text: "review these notes", RequestID: "req-1"}
			if tc.files {
				msg.Attachments = []attachment.Descriptor{{
					ID: "asset-1", Name: "notes.txt", MIMEType: "text/plain", Size: 5,
					// SHA-256 of the five bytes "notes".
					SHA256: "ab5aa97074c454a0632057e704220d9a6678fbf773a0a5806fc09b8173b07309",
					Kind:   attachment.KindFile,
				}}
			}
			messageJSON, err := json.Marshal(msg)
			if err != nil {
				t.Fatal(err)
			}
			receipt := state.AttachmentReceipt{
				AgentID: "agent-1", RequestID: msg.RequestID, MessageJSON: string(messageJSON),
				Action: "prompt", Delivery: tc.delivery, Outcome: tc.outcome,
				Revision: tc.revision, QuotaPending: tc.quota,
			}
			if tc.revision > 0 {
				// A consumed or withdrawn head retains its prior queue identity
				// in storage. Only a held reply may expose it and its sequence.
				receipt.AfterSeq, receipt.QueueEntryID = 12, "held-1"
			}
			if tc.steer {
				receipt.Action = "steer"
			}
			if tc.assignment {
				receipt.AssignmentTaskID = "task-1"
			}
			rec := httptest.NewRecorder()
			if tc.replay {
				srv.writeAttachmentReplay(rec, receipt)
			} else {
				srv.writeAttachmentAcceptance(rec, receipt)
			}
			examples[tc.name].check(t, rec.Code, rec.Body.Bytes())
		})
	}
}

func TestSubmissionRouteRepliesMatchReviewedExamples(t *testing.T) {
	examples := readSubmissionExamples(t)
	t.Setenv("FAKEACP_STEERING", "1")
	t.Setenv("FAKEACP_STEER_OUTCOME", "reject")
	t.Setenv("FAKEACP_IMAGE_INPUT", "")
	srv, handler, id, _ := busyAttachmentTestServer(t)
	base := "/api/sessions/" + id
	post := func(path string, body any) (int, []byte) {
		resp, wire := postJSONHandler(t, handler, base+path, body)
		return resp.StatusCode, wire
	}
	check := func(name, path string, command any) {
		t.Helper()
		status, body := post(path, command)
		examples[name].check(t, status, body)
	}
	check("promote-stale-hold", "/steer", map[string]string{"held_id": "stale-head"})
	check("send-now-stale-hold", "/prompt", map[string]any{
		"request_id": "now-stale", "held_id": "stale-head", "admit": "head", "expected_revision": 1,
	})
	check("recovery-changed", "/prompt", map[string]string{
		"request_id": "recover-missing", "recovery_request_id": "missing", "text": "recover",
	})

	// Lose the receipt between creation and the runtime's first use. The
	// subsequent verification read must report ambiguity, not a refusal.
	if _, err := srv.stateStore.DB().Exec(`CREATE TRIGGER test_lose_submission_receipt AFTER INSERT ON attachment_receipts
		WHEN NEW.request_id = 'lost-receipt' BEGIN
		  DELETE FROM attachment_receipts WHERE agent_id = NEW.agent_id AND request_id = NEW.request_id;
		END`); err != nil {
		t.Fatal(err)
	}
	check("send-acceptance-unverified", "/prompt", map[string]string{"request_id": "lost-receipt", "text": "lost"})

	var imageBytes bytes.Buffer
	if err := png.Encode(&imageBytes, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	imagePart := uploadPart{field: "file", name: "image.png", data: imageBytes.Bytes()}
	resp, body := postAttachmentMessage(t, handler, base+"/prompt", messageMetadata(t, "image", "see image", imagePart), imagePart)
	examples["send-files-unsupported"].check(t, resp.StatusCode, body)
	if files := attachmentFiles(t, srv, id); len(files) != 0 {
		t.Fatalf("refused image left %d files", len(files))
	}

	part := uploadPart{field: "file", name: "notes.txt", data: []byte("notes")}
	meta := messageMetadata(t, "steer-refused", "steer", part)
	resp, body = postAttachmentMessage(t, handler, base+"/steer", meta, part)
	if resp.StatusCode != http.StatusInternalServerError || !strings.Contains(string(body), "The agent refused this steered message; nothing was delivered.") {
		t.Fatalf("first Steer refusal = %d %s", resp.StatusCode, body)
	}
	files := attachmentFiles(t, srv, id)
	if len(files) != 1 {
		t.Fatalf("first refusal owns %d files, want 1", len(files))
	}
	resp, body = postAttachmentMessage(t, handler, base+"/steer", meta, part)
	examples["steer-files-refused"].check(t, resp.StatusCode, body)
	if replayFiles := attachmentFiles(t, srv, id); len(replayFiles) != 1 || replayFiles[0].Name() != files[0].Name() {
		t.Fatalf("refusal replay changed file ownership: %v", replayFiles)
	}

	// Repeating a legacy ID-less request creates a fresh entry. Use the first
	// hold as the exact Send now target.
	status, body := post("/prompt", map[string]string{"text": "legacy"})
	headID, requestID := fieldOf(t, body, "held_id"), fieldOf(t, body, "request_id")
	if status != http.StatusAccepted || headID == "" || requestID == "" {
		t.Fatalf("legacy Send = %d %s", status, body)
	}
	status, body = post("/prompt", map[string]string{"text": "legacy"})
	secondHeadID, secondRequestID := fieldOf(t, body, "held_id"), fieldOf(t, body, "request_id")
	if status != http.StatusAccepted || secondHeadID == "" || secondHeadID == headID || secondRequestID == "" || secondRequestID == requestID {
		t.Fatalf("second legacy Send reused an identity: %d %s", status, body)
	}
	check("send-now-turn-active", "/prompt", map[string]any{
		"request_id": "now-busy", "held_id": headID, "admit": "head", "expected_revision": 1,
	})
	for _, reqID := range []string{"third", "fourth", "fifth"} {
		status, body := post("/prompt", map[string]string{"request_id": reqID, "text": "queued"})
		if status != http.StatusAccepted {
			t.Fatalf("fill queue with %s = %d %s", reqID, status, body)
		}
	}
	check("send-id-conflict", "/prompt", map[string]string{"request_id": requestID, "text": "changed legacy"})
	check("send-queue-full", "/prompt", map[string]string{"request_id": "sixth", "text": "queue full"})
	resp, body = postAttachmentMessage(t, handler, base+"/prompt", messageMetadata(t, "sixth-file", "queue full", part), part)
	examples["send-queue-full"].check(t, resp.StatusCode, body)
	if after := attachmentFiles(t, srv, id); len(after) != 1 || after[0].Name() != files[0].Name() {
		t.Fatalf("full queue changed file ownership: %v", after)
	}
}
