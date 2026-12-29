package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/submission"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// The HTTP retry boundary must retain one canonical input even if the first
// success reply was lost. Changed content under the same ID is never delivered.
func TestTextReceiptReplayAndConflict(t *testing.T) {
	srv, handler, id := attachmentTestServer(t, nil)
	path := "/api/sessions/" + id + "/prompt"
	input := map[string]string{"text": "exact input", "request_id": "text-replay"}
	for i := 0; i < 2; i++ {
		res, body := postJSONHandler(t, handler, path, input)
		if res.StatusCode != http.StatusAccepted {
			t.Fatalf("attempt %d: %d %s", i, res.StatusCode, body)
		}
		if i == 0 {
			// A later task admission gate cannot reinterpret an accepted
			// command as a fresh prompt after its response was lost.
			taskID, err := srv.stateStore.NewTaskID()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := srv.stateStore.CreateTaskWithAttachments(state.Task{TaskID: taskID, Project: "attachproj",
				DisplayName: "waiting assignment", Instruction: "continue later", TargetKind: state.TargetLaunch,
				Role: "attachrole", CreatedByKind: "person"}, nil, ""); err != nil {
				t.Fatal(err)
			}
			if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state='waiting', assigned_agent_id=? WHERE task_id=?`, id, taskID); err != nil {
				t.Fatal(err)
			}
		}
	}
	input["text"] = "changed input"
	res, body := postJSONHandler(t, handler, path, input)
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("changed payload: %d %s", res.StatusCode, body)
	}
	waitTurnReleased(t, srv, id)
	events, err := transcript.ReadFile(srv.configStore.Home(), id, transcript.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, event := range events {
		if event.Type == runtime.EvUserPrompt {
			var prompt runtime.UserPromptData
			if err := json.Unmarshal(event.Data, &prompt); err != nil {
				t.Fatal(err)
			}
			if prompt.RequestID == "text-replay" {
				count++
			}
		}
	}
	if count != 1 {
		t.Fatalf("canonical input count = %d; want 1", count)
	}
}

func TestRecoveredSendAndDismissSettleOneReceipt(t *testing.T) {
	srv, handler, id, _ := busyAttachmentTestServer(t)
	path := "/api/sessions/" + id + "/prompt"
	input := map[string]string{"request_id": "released-source", "text": "recoverable input"}
	if res, body := postJSONHandler(t, handler, path, input); res.StatusCode != http.StatusAccepted {
		t.Fatalf("hold source: %d %s", res.StatusCode, body)
	}
	if withdraw := serveLocal(t, handler, http.MethodDelete, path, nil); withdraw.Code != http.StatusOK {
		t.Fatalf("release source: %d %s", withdraw.Code, withdraw.Body)
	}
	// The ordinary same-text Send has no claim on the released receipt.
	input["request_id"] = "ordinary-send"
	if res, body := postJSONHandler(t, handler, path, input); res.StatusCode != http.StatusAccepted {
		t.Fatalf("ordinary send: %d %s", res.StatusCode, body)
	}
	exactPath := path + "?recovery_request_id=released-source"
	if exact := serveLocal(t, handler, http.MethodGet, exactPath, nil); exact.Code != http.StatusOK || fieldOf(t, exact.Body.Bytes(), "recovery_status") != "offered" {
		t.Fatalf("ordinary Send affected recovery: %d %s", exact.Code, exact.Body)
	}
	send := newLocalRequest(http.MethodPost, path, strings.NewReader(`{"request_id":"recovered-send","recovery_request_id":"released-source","text":"recoverable input"}`))
	send.Header.Set("Content-Type", "application/json")
	dismiss := newLocalRequest(http.MethodDelete, exactPath, nil)
	updates, unsubscribe := srv.eventBus.Subscribe()
	defer unsubscribe()
	start, done := make(chan struct{}), make(chan struct{}, 2)
	responses := []*httptest.ResponseRecorder{httptest.NewRecorder(), httptest.NewRecorder()}
	for i, request := range []*http.Request{send, dismiss} {
		go func() {
			<-start
			handler.ServeHTTP(responses[i], request)
			done <- struct{}{}
		}()
	}
	close(start)
	<-done
	<-done
	if responses[0].Code == http.StatusAccepted {
		if responses[1].Code != http.StatusConflict || !strings.Contains(responses[1].Body.String(), `"code":"recovery_changed"`) {
			t.Fatalf("losing dismiss: %d %s", responses[1].Code, responses[1].Body)
		}
	} else {
		if responses[1].Code != http.StatusOK || responses[0].Code != http.StatusConflict || !strings.Contains(responses[0].Body.String(), `"code":"recovery_changed"`) {
			t.Fatalf("send: %d %s, dismiss: %d %s", responses[0].Code, responses[0].Body, responses[1].Code, responses[1].Body)
		}
		if _, err := srv.stateStore.AttachmentReceipt(id, "recovered-send"); !errors.Is(err, state.ErrNotFound) {
			t.Fatalf("losing send reached receipt admission: %v", err)
		}
	}
	if exact := serveLocal(t, handler, http.MethodGet, exactPath, nil); exact.Code != http.StatusOK || fieldOf(t, exact.Body.Bytes(), "recovery_status") != "settled" {
		t.Fatalf("settled source status: %d %s", exact.Code, exact.Body)
	}
	count := 0
	for len(updates) > 0 {
		update := <-updates
		if update.Type == "input_recovery_changed" && update.AgentID != nil && *update.AgentID == id && update.Data.(map[string]any)["request_id"] == "released-source" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("peer settlement notifications = %d; want one", count)
	}
}

// Unknown consumption must stay a non-success on HTTP/CLI replay while the
// exact text remains available to the existing explicit recovery flow.
func TestUnknownTextReceiptIsConflictAndRecoverable(t *testing.T) {
	srv, handler, id := attachmentTestServer(t, nil)
	msg := runtime.Message{Text: "possibly consumed", RequestID: "uncertain-text"}
	data, _ := json.Marshal(msg)
	if err := srv.stateStore.CreateAttachmentReceipt(state.AttachmentReceipt{
		AgentID: id, RequestID: msg.RequestID, Action: "steer", MessageJSON: string(data),
		PayloadHash: submission.MessagePayloadHash("steer", msg),
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.SetAttachmentDelivery(id, msg.RequestID, "unknown"); err != nil {
		t.Fatal(err)
	}
	res, body := postJSONHandler(t, handler, "/api/sessions/"+id+"/steer", msg)
	if res.StatusCode != http.StatusConflict || !json.Valid(body) {
		t.Fatalf("uncertainty response: %d %s", res.StatusCode, body)
	}
	var envelope struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &envelope)
	if envelope.Error.Code != runtime.CodeDeliveryUncertain {
		t.Fatalf("uncertainty code: %s", body)
	}
	recovery, err := srv.stateStore.AttachmentRecovery(id)
	if err != nil || recovery.MessageJSON != string(data) {
		t.Fatalf("recovery = %+v %v", recovery, err)
	}
	read := serveLocal(t, handler, http.MethodGet, "/api/sessions/"+id+"/prompt", nil)
	var snapshot struct {
		Recovery struct {
			Text        string            `json:"text"`
			Delivery    string            `json:"delivery"`
			Attachments []json.RawMessage `json:"attachments"`
		} `json:"recovery"`
	}
	if err := json.Unmarshal(read.Body.Bytes(), &snapshot); err != nil || read.Code != http.StatusOK ||
		snapshot.Recovery.Text != msg.Text || snapshot.Recovery.Delivery != "unknown" || snapshot.Recovery.Attachments == nil {
		t.Fatalf("text recovery wire: %d %s: %v", read.Code, read.Body.String(), err)
	}
	res, body = postJSONHandler(t, handler, "/api/sessions/"+id+"/prompt", map[string]string{
		"text": "independent later input", "request_id": "independent-send",
	})
	if res.StatusCode != http.StatusAccepted {
		t.Fatalf("independent send: %d %s", res.StatusCode, body)
	}
	if recovery, err = srv.stateStore.AttachmentRecovery(id); err != nil || recovery.RequestID != msg.RequestID {
		t.Fatalf("unrelated send dismissed uncertain input: %+v %v", recovery, err)
	}
}

// A definite prompt refusal remains a non-success on replay; a failed receipt
// must never be reported as an accepted Send.
func TestFailedTextReceiptReplayIsNotAccepted(t *testing.T) {
	srv, handler, id := attachmentTestServer(t, nil)
	msg := runtime.Message{Text: "refused input", RequestID: "failed-text"}
	data, _ := json.Marshal(msg)
	if err := srv.stateStore.CreateAttachmentReceipt(state.AttachmentReceipt{
		AgentID: id, RequestID: msg.RequestID, Action: "prompt", MessageJSON: string(data),
		PayloadHash: submission.MessagePayloadHash("prompt", msg),
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.SetAttachmentDelivery(id, msg.RequestID, "failed"); err != nil {
		t.Fatal(err)
	}
	res, body := postJSONHandler(t, handler, "/api/sessions/"+id+"/prompt", msg)
	if res.StatusCode == http.StatusAccepted || res.StatusCode != http.StatusConflict || !json.Valid(body) {
		t.Fatalf("failed prompt replay: %d %s", res.StatusCode, body)
	}
}

// Successful draft restoration acknowledges only its withdrawn receipt. An
// unrelated uncertain input must survive the next authoritative snapshot.
func TestWithdrawnTextRecoveryAcknowledgementPreservesUnrelatedReceipt(t *testing.T) {
	srv, handler, id, _ := busyAttachmentTestServer(t)
	path := "/api/sessions/" + id + "/prompt"
	older := runtime.Message{Text: "older uncertain input", RequestID: "older-unknown"}
	data, _ := json.Marshal(older)
	if err := srv.stateStore.CreateAttachmentReceipt(state.AttachmentReceipt{AgentID: id,
		RequestID: older.RequestID, Action: "prompt", MessageJSON: string(data), PayloadHash: "older"}); err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.SetAttachmentDelivery(id, older.RequestID, "unknown"); err != nil {
		t.Fatal(err)
	}
	input := runtime.Message{Text: "restore this draft", RequestID: "withdrawn-text"}
	res, body := postJSONHandler(t, handler, path, input)
	if res.StatusCode != http.StatusAccepted {
		t.Fatalf("hold: %d %s", res.StatusCode, body)
	}
	withdraw := serveLocal(t, handler, http.MethodDelete, path, nil)
	if withdraw.Code != http.StatusOK {
		t.Fatalf("withdraw: %d %s", withdraw.Code, withdraw.Body)
	}
	var restored struct {
		Message runtime.Message `json:"message"`
	}
	if err := json.Unmarshal(withdraw.Body.Bytes(), &restored); err != nil || restored.Message.Text != input.Text || restored.Message.RequestID != input.RequestID {
		t.Fatalf("draft handoff: %s %v", withdraw.Body, err)
	}
	if recovery, err := srv.stateStore.AttachmentRecovery(id); err != nil || recovery.RequestID != input.RequestID || recovery.Delivery != "released" {
		t.Fatalf("withdrawal must remain recoverable until acknowledged: %+v %v", recovery, err)
	}
	ack := serveLocal(t, handler, http.MethodDelete, path+"?recovery_request_id="+restored.Message.RequestID, nil)
	if ack.Code != http.StatusOK {
		t.Fatalf("acknowledge draft: %d %s", ack.Code, ack.Body)
	}
	read := serveLocal(t, handler, http.MethodGet, path, nil)
	var snapshot struct {
		Recovery runtime.Message `json:"recovery"`
	}
	if err := json.Unmarshal(read.Body.Bytes(), &snapshot); err != nil || read.Code != http.StatusOK || snapshot.Recovery.RequestID != older.RequestID || snapshot.Recovery.Text != older.Text {
		t.Fatalf("acknowledgement erased unrelated recovery: %d %s %v", read.Code, read.Body, err)
	}
}
