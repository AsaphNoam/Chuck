package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// failingReader stands in for a browser that cannot read an attached file's
// bytes after the request has started.
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("read /Users/secret/define-feature: is a directory") }

func refusalLines(buf *bytes.Buffer) []string {
	var lines []string
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.Contains(line, `"msg":"message refused"`) {
			lines = append(lines, line)
		}
	}
	return lines
}

// MISC-FOLDER-2 / INV §22: an unreadable multipart attachment is refused with
// one bounded, typed and request-correlated record. File names, text, bytes
// and reader error text never reach the log.
func TestUnreadableMultipartAttachmentLeavesTypedRefusalRecord(t *testing.T) {
	srv, h, id := attachmentTestServer(t, nil)
	var buf bytes.Buffer
	srv.log = slog.New(slog.NewJSONHandler(&buf, nil))

	var head bytes.Buffer
	mw := multipart.NewWriter(&head)
	file := uploadPart{field: "file_0", name: "define-feature", data: nil}
	if err := mw.WriteField("message", messageMetadata(t, "req-unreadable-1", "Add this skill to this project", file)); err != nil {
		t.Fatal(err)
	}
	part, err := mw.CreateFormFile(file.field, file.name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte("partial secret bytes")); err != nil {
		t.Fatal(err)
	}
	req := newLocalRequest(http.MethodPost, "/api/sessions/"+id+"/prompt", io.MultiReader(&head, failingReader{}))
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code < 400 || rec.Code >= 500 {
		t.Fatalf("unreadable upload = %d %s, want a 4xx refusal", rec.Code, rec.Body.String())
	}
	if got := len(attachmentFiles(t, srv, id)); got != 0 {
		t.Fatalf("unreadable upload retained %d blobs", got)
	}
	lines := refusalLines(&buf)
	if len(lines) != 1 {
		t.Fatalf("refusal records = %d, want 1: %s", len(lines), buf.String())
	}
	for _, want := range []string{`"level":"WARN"`, `"agent_id":"` + id + `"`, `"operation":"prompt"`, `"stage":"file_bytes"`, `"request_id":"req-unreadable-1"`, `"code":"`} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("record missing %s: %s", want, lines[0])
		}
	}
	for _, secret := range []string{"define-feature", "Add this skill", "partial secret bytes", "/Users/secret", "is a directory"} {
		if strings.Contains(buf.String(), secret) {
			t.Fatalf("log carries %q: %s", secret, buf.String())
		}
	}
}

// A refusal before the request ID is readable stays typed by stage, and a
// malformed ID is never echoed into the log.
func TestMalformedMultipartRefusalNamesStageWithoutRequestID(t *testing.T) {
	srv, h, id := attachmentTestServer(t, nil)
	var buf bytes.Buffer
	srv.log = slog.New(slog.NewJSONHandler(&buf, nil))
	valid := uploadPart{field: "f1", name: "ok.txt", data: []byte("valid")}

	resp, body := postAttachmentMessage(t, h, "/api/sessions/"+id+"/prompt", `{`, valid)
	if resp.StatusCode < 400 || resp.StatusCode >= 500 {
		t.Fatalf("malformed metadata = %d %s", resp.StatusCode, body)
	}
	resp, body = postAttachmentMessage(t, h, "/api/sessions/"+id+"/prompt", messageMetadata(t, "missing-part", "", valid))
	if resp.StatusCode < 400 || resp.StatusCode >= 500 {
		t.Fatalf("missing part = %d %s", resp.StatusCode, body)
	}
	lines := refusalLines(&buf)
	if len(lines) != 2 {
		t.Fatalf("refusal records = %d, want 2: %s", len(lines), buf.String())
	}
	if !strings.Contains(lines[0], `"stage":"metadata"`) || strings.Contains(lines[0], `"request_id"`) {
		t.Errorf("metadata refusal record = %s", lines[0])
	}
	if !strings.Contains(lines[1], `"stage":"file_part"`) || !strings.Contains(lines[1], `"request_id":"missing-part"`) {
		t.Errorf("missing-part refusal record = %s", lines[1])
	}
	if strings.Contains(buf.String(), "ok.txt") {
		t.Fatalf("file name reached the log: %s", buf.String())
	}
}

// A later declaration's refusal is not reported as the previous part's bytes.
func TestDuplicateDeclarationRefusalNamesFilePartStage(t *testing.T) {
	srv, h, id := attachmentTestServer(t, nil)
	var buf bytes.Buffer
	srv.log = slog.New(slog.NewJSONHandler(&buf, nil))
	valid := uploadPart{field: "f1", name: "ok.txt", data: []byte("valid")}
	resp, body := postAttachmentMessage(t, h, "/api/sessions/"+id+"/prompt",
		`{"request_id":"dup-1","files":[{"part":"f1","name":"a"},{"part":"f1","name":"b"}]}`, valid)
	if resp.StatusCode < 400 || resp.StatusCode >= 500 {
		t.Fatalf("duplicate declaration = %d %s", resp.StatusCode, body)
	}
	lines := refusalLines(&buf)
	if len(lines) != 1 || !strings.Contains(lines[0], `"stage":"file_part"`) || !strings.Contains(lines[0], `"request_id":"dup-1"`) {
		t.Fatalf("duplicate declaration refusal records = %v", lines)
	}
}

// A tracked oversize refusal is logged once with its request ID; an oversize
// replay of an already accepted Send answers with that acceptance and logs no
// refusal.
func TestTrackedOversizeRefusalLogsOnlyRealRefusals(t *testing.T) {
	srv, ts, id, _ := busyChatServer(t, nil)
	var buf bytes.Buffer
	srv.log = slog.New(slog.NewJSONHandler(&buf, nil))
	url := ts.URL + "/api/sessions/" + id + "/prompt"
	post := func(requestID, text string) int {
		body, _ := json.Marshal(map[string]any{"request_id": requestID, "track_draft_admission": true, "text": text})
		req, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Chuck-Draft-Send-ID", requestID)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	big := strings.Repeat("x", 1<<20)
	if code := post("over-1", big); code < 400 {
		t.Fatalf("oversize = %d", code)
	}
	if code := post("ok-1", "short"); code != http.StatusAccepted {
		t.Fatalf("accepted Send = %d", code)
	}
	if code := post("ok-1", big); code != http.StatusAccepted {
		t.Fatalf("oversize replay of accepted Send = %d, want its acceptance", code)
	}
	lines := refusalLines(&buf)
	if len(lines) != 1 || !strings.Contains(lines[0], `"request_id":"over-1"`) || !strings.Contains(lines[0], `"code":"attachment_limit"`) {
		t.Fatalf("refusal records = %v", lines)
	}
}
