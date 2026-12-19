package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func queueRequest(t *testing.T, method, url string, body any) (*http.Response, map[string]any) {
	t.Helper()
	data, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, url, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return resp, out
}

func queueErrorCode(body map[string]any) string {
	if e, ok := body["error"].(map[string]any); ok {
		code, _ := e["code"].(string)
		return code
	}
	return ""
}

// FS-03.A102/A103, FS-22.A12 at the HTTP boundary (TS-03.R99): five entries
// wait in order, a sixth is refused, replay is exact, an edit is saved in place,
// a handoff withdrawal is acknowledged once, Send now refuses during a turn,
// and the remaining entries reach the provider in order.
func TestChatQueueHTTPJourney(t *testing.T) {
	promptLog := filepath.Join(t.TempDir(), "prompts.log")
	_, ts, id, release := busyChatServer(t, map[string]string{"FAKEACP_PROMPT_LOG": promptLog})
	url := ts.URL + "/api/sessions/" + id + "/prompt"
	held := map[string]string{}
	for _, n := range []string{"1", "2", "3", "4", "5"} {
		resp, body := queueRequest(t, http.MethodPost, url, map[string]any{"request_id": "r" + n, "text": "m" + n})
		if resp.StatusCode != http.StatusAccepted || body["delivery"] != "held" || body["held_id"] == "" || body["revision"] != float64(1) {
			t.Fatalf("queue r%s: %d %v", n, resp.StatusCode, body)
		}
		held["r"+n] = body["held_id"].(string)
	}
	if resp, body := queueRequest(t, http.MethodPost, url, map[string]any{"request_id": "r6", "text": "m6"}); resp.StatusCode != http.StatusConflict || queueErrorCode(body) != "queue_full" {
		t.Fatalf("sixth: %d %v", resp.StatusCode, body)
	}
	// Retrying an accepted Send never creates another entry; other content conflicts.
	if resp, body := queueRequest(t, http.MethodPost, url, map[string]any{"request_id": "r2", "text": "m2"}); resp.StatusCode != http.StatusAccepted || body["held_id"] != held["r2"] {
		t.Fatalf("replay r2: %d %v", resp.StatusCode, body)
	}
	if resp, _ := queueRequest(t, http.MethodPost, url, map[string]any{"request_id": "r2", "text": "other"}); resp.StatusCode != http.StatusConflict {
		t.Fatalf("changed replay: %d", resp.StatusCode)
	}
	resp, body := queueRequest(t, http.MethodGet, url, nil)
	queue, _ := body["chat_queue"].([]any)
	if resp.StatusCode != http.StatusOK || len(queue) != 5 || queue[0].(map[string]any)["request_id"] != "r1" || queue[4].(map[string]any)["request_id"] != "r5" {
		t.Fatalf("GET queue: %d %v", resp.StatusCode, body["chat_queue"])
	}
	if body["held_id"] != held["r1"] {
		t.Fatalf("legacy head projection = %v", body["held_id"])
	}

	// Edit the middle entry in place.
	edit := map[string]any{"held_id": held["r3"], "expected_revision": 1, "request_id": "e1", "text": "m3 edited"}
	if resp, body := queueRequest(t, http.MethodPatch, url, edit); resp.StatusCode != http.StatusOK || body["revision"] != float64(2) {
		t.Fatalf("edit: %d %v", resp.StatusCode, body)
	}
	if resp, body := queueRequest(t, http.MethodPatch, url, edit); resp.StatusCode != http.StatusOK || body["revision"] != float64(2) {
		t.Fatalf("edit retry: %d %v", resp.StatusCode, body)
	}
	stale := map[string]any{"held_id": held["r3"], "expected_revision": 1, "request_id": "e2", "text": "stale"}
	if resp, body := queueRequest(t, http.MethodPatch, url, stale); resp.StatusCode != http.StatusConflict || queueErrorCode(body) != "held_changed" {
		t.Fatalf("stale edit: %d %v", resp.StatusCode, body)
	}
	// The original Send still replays after its edit; a changed payload conflicts.
	if resp, body := queueRequest(t, http.MethodPost, url, map[string]any{"request_id": "r3", "text": "m3"}); resp.StatusCode != http.StatusAccepted || body["accepted"] != true {
		t.Fatalf("original replay after edit: %d %v", resp.StatusCode, body)
	}

	// Withdraw r4 with draft handoff; another device sees it pending.
	resp, body = queueRequest(t, http.MethodDelete, url+"?held_id="+held["r4"]+"&revision=1&handoff=draft", nil)
	token, _ := body["handoff_token"].(string)
	if resp.StatusCode != http.StatusOK || token == "" || body["handoff_expires_at"] == nil {
		t.Fatalf("handoff withdraw: %d %v", resp.StatusCode, body)
	}
	if _, body := queueRequest(t, http.MethodGet, url+"?recovery_request_id=r4", nil); body["recovery_status"] != "pending" {
		t.Fatalf("withdrawing status = %v", body["recovery_status"])
	}
	if resp, body := queueRequest(t, http.MethodDelete, url+"?recovery_request_id=r4", nil); resp.StatusCode != http.StatusConflict || queueErrorCode(body) != "recovery_changed" {
		t.Fatalf("dismissal without token: %d %v", resp.StatusCode, body)
	}
	for i := 0; i < 2; i++ {
		if resp, body := queueRequest(t, http.MethodDelete, url+"?recovery_request_id=r4&handoff_token="+token, nil); resp.StatusCode != http.StatusOK {
			t.Fatalf("acknowledge %d: %d %v", i, resp.StatusCode, body)
		}
	}
	if resp, body := queueRequest(t, http.MethodDelete, url+"?recovery_request_id=r4&handoff_token=hand_WRONG", nil); resp.StatusCode != http.StatusConflict || queueErrorCode(body) != "handoff_expired" {
		t.Fatalf("wrong token: %d %v", resp.StatusCode, body)
	}

	// Send now during an ordinary turn is refused with turn_active.
	sendNow := map[string]any{"request_id": "now1", "held_id": held["r1"], "expected_revision": 1, "admit": "head"}
	if resp, body := queueRequest(t, http.MethodPost, url, sendNow); resp.StatusCode != http.StatusConflict || queueErrorCode(body) != "turn_active" {
		t.Fatalf("send now during turn: %d %v", resp.StatusCode, body)
	}
	if resp, _ := queueRequest(t, http.MethodPost, url, map[string]any{"request_id": "now2", "held_id": held["r1"], "expected_revision": 1, "admit": "head", "text": "x"}); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("send now with text: %d", resp.StatusCode)
	}

	release()
	want := []string{"first", "m1", "m2", "m3 edited", "m5"}
	deadline := time.Now().Add(10 * time.Second)
	for {
		raw, _ := os.ReadFile(promptLog)
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(lines) >= len(want) {
			for i, w := range want {
				if !strings.Contains(lines[i], w) {
					t.Fatalf("provider prompts = %q, want order %v", lines, want)
				}
			}
			if strings.Contains(string(raw), "m4") || len(lines) != len(want) {
				t.Fatalf("withdrawn or extra prompt reached the provider: %q", lines)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("provider prompts = %q", lines)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// After delivery the original replay reports sent, never a new entry.
	deadline = time.Now().Add(5 * time.Second)
	for {
		resp, body := queueRequest(t, http.MethodPost, url, map[string]any{"request_id": "r5", "text": "m5"})
		if resp.StatusCode == http.StatusAccepted && body["delivery"] == "sent" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("delivered replay: %d %v", resp.StatusCode, body)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TS-03.R99/TS-08.R186: a tracked Send proven oversize before decoding records
// an exact refusal; exact status finds it, the same ID stays refused and a
// mismatched header refuses without settling either ID.
func TestDraftTrackedOversizeRefusalIsDurable(t *testing.T) {
	_, ts, id, _ := busyChatServer(t, nil)
	url := ts.URL + "/api/sessions/" + id + "/prompt"
	post := func(body []byte, header string) (*http.Response, map[string]any) {
		req, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if header != "" {
			req.Header.Set("X-Chuck-Draft-Send-ID", header)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		out := map[string]any{}
		_ = json.Unmarshal(raw, &out)
		return resp, out
	}
	big, _ := json.Marshal(map[string]any{"request_id": "d1", "track_draft_admission": true, "text": strings.Repeat("x", 1<<20)})
	if resp, body := post(big, "d1"); resp.StatusCode < 400 || queueErrorCode(body) != "attachment_limit" {
		t.Fatalf("oversize: %d %v", resp.StatusCode, body)
	}
	if _, body := queueRequest(t, http.MethodGet, url+"?recovery_request_id=d1", nil); body["draft_admission"] != "refused" {
		t.Fatalf("draft admission = %v", body["draft_admission"])
	}
	small, _ := json.Marshal(map[string]any{"request_id": "d1", "track_draft_admission": true, "text": "short"})
	if resp, body := post(small, "d1"); resp.StatusCode != http.StatusConflict {
		t.Fatalf("refused ID retried: %d %v", resp.StatusCode, body)
	}
	if resp, _ := post(small, "d2"); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("mismatched header: %d", resp.StatusCode)
	}
	if _, body := queueRequest(t, http.MethodGet, url+"?recovery_request_id=d2", nil); body["draft_admission"] != "unresolved" {
		t.Fatalf("mismatch settled d2: %v", body["draft_admission"])
	}
	fresh, _ := json.Marshal(map[string]any{"request_id": "d3", "track_draft_admission": true, "text": "corrected"})
	if resp, body := post(fresh, "d3"); resp.StatusCode != http.StatusAccepted || body["delivery"] != "held" {
		t.Fatalf("corrected Send: %d %v", resp.StatusCode, body)
	}
	if _, body := queueRequest(t, http.MethodGet, url+"?recovery_request_id=d3", nil); body["draft_admission"] != "accepted" {
		t.Fatalf("accepted decision = %v", body["draft_admission"])
	}
}
