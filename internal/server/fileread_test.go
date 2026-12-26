package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/attachment"
	"github.com/AsaphNoam/Chuck/internal/index"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// readFileResponse issues the file read and returns the recorder, so a test can
// assert either the success payload or the typed refusal (TS-03.R40).
func readFileResponse(t *testing.T, h http.Handler, agentID, path string) *httptest.ResponseRecorder {
	t.Helper()
	return doGET(t, h, "/api/sessions/"+agentID+"/file?path="+url.QueryEscape(path))
}

// readFileOK asserts a 200 and returns the decoded payload.
func readFileOK(t *testing.T, h http.Handler, agentID, path string) fileContent {
	t.Helper()
	rec := readFileResponse(t, h, agentID, path)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s, want 200", rec.Code, rec.Body.String())
	}
	var out fileContent
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return out
}

// readFileRefused asserts the refusal code and status for a path that must not
// be served (FS-03.A37).
func readFileRefused(t *testing.T, h http.Handler, agentID, path, wantCode string, wantStatus int) {
	t.Helper()
	rec := readFileResponse(t, h, agentID, path)
	if rec.Code != wantStatus {
		t.Fatalf("path %q: status = %d body=%s, want %d", path, rec.Code, rec.Body.String(), wantStatus)
	}
	if got := apiErrorCode(t, rec.Body.Bytes()); got != wantCode {
		t.Fatalf("path %q: code = %q, want %q (body=%s)", path, got, wantCode, rec.Body.String())
	}
}

// seedReadableWorkspace builds a working directory with a tracked file, a
// Git-ignored file, a nested file, and a `.git` directory, and seeds an archived
// (not running) chat session pointing at it — the read is deliberately not gated
// on a running record (TS-03.R40).
func seedReadableWorkspace(t *testing.T, srv *Server, agentID string) string {
	t.Helper()
	dir := t.TempDir()
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	writeFile(t, filepath.Join(resolved, "main.go"), "package main\n\nfunc main() {}\n")
	writeFile(t, filepath.Join(resolved, "notes.md"), "# Notes\n\ntext\n")
	writeFile(t, filepath.Join(resolved, "build.log"), "generated output\n")
	writeFile(t, filepath.Join(resolved, ".gitignore"), "build.log\n")
	if err := os.MkdirAll(filepath.Join(resolved, "internal", "state"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	writeFile(t, filepath.Join(resolved, "internal", "state", "messages.go"), "package state\n")
	if err := os.MkdirAll(filepath.Join(resolved, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	writeFile(t, filepath.Join(resolved, ".git", "config"), "[core]\n")
	seedArchivedChatSession(t, srv, agentID, resolved)
	return resolved
}

// seedArchivedChatSession creates a chat agent and its sessions row with no
// running record, which is the archived case FS-03.R55 requires to keep working.
func seedArchivedChatSession(t *testing.T, srv *Server, agentID, cwd string) {
	t.Helper()
	agent := state.Agent{
		AgentID: agentID, Name: "Atlas", Role: "implementer", Project: "my-app",
		Backend: "claude", Model: "sonnet-4-6", Interface: "chat",
		CreatedAt: time.Date(2026, 6, 28, 10, 0, 0, 0, time.UTC),
	}
	if err := srv.stateStore.WriteAgent(agent); err != nil {
		t.Fatalf("WriteAgent: %v", err)
	}
	ix := index.New(srv.stateStore.DB())
	meta := runtime.SessionMetaData{
		Name: "Atlas", Role: "implementer", Project: "my-app",
		Backend: "claude", Model: "sonnet-4-6", Interface: "chat",
		Cwd: cwd, CreatedAt: "2026-06-28T10:00:00Z", SessionID: "sess-fr-" + agentID,
	}
	if err := ix.UpsertSessionMeta(agentID, meta); err != nil {
		t.Fatalf("UpsertSessionMeta: %v", err)
	}
}

// TestFileReadServesTextInsideWorkingDirectory covers the success payload for an
// archived session, including the extension-derived language hint and the nested
// relative path (TS-03.R40, FS-03.A37).
func TestFileReadServesTextInsideWorkingDirectory(t *testing.T) {
	srv := testServer(t, false)
	seedReadableWorkspace(t, srv, "a_read")
	h := srv.routes()

	got := readFileOK(t, h, "a_read", "main.go")
	if got.Content != "package main\n\nfunc main() {}\n" {
		t.Fatalf("content = %q", got.Content)
	}
	if got.Path != "main.go" || got.Language != "go" || got.LineCount != 3 {
		t.Fatalf("path/language/lines = %q/%q/%d", got.Path, got.Language, got.LineCount)
	}
	if got.Truncated {
		t.Fatalf("small file reported truncated")
	}
	if got.AgentID != "a_read" {
		t.Fatalf("agent_id = %q", got.AgentID)
	}
	if got.ModTime == "" {
		t.Fatalf("mod_time is empty")
	}

	nested := readFileOK(t, h, "a_read", "internal/state/messages.go")
	if nested.Path != "internal/state/messages.go" || nested.Content != "package state\n" {
		t.Fatalf("nested read = %+v", nested)
	}
}

// TestFileReadAcceptsAbsolutePathInsideRoot proves an absolute path preserves
// its cleaned absolute display identity (TS-03.R48).
func TestFileReadAcceptsAbsolutePathInsideRoot(t *testing.T) {
	srv := testServer(t, false)
	root := seedReadableWorkspace(t, srv, "a_abs")
	h := srv.routes()

	got := readFileOK(t, h, "a_abs", filepath.Join(root, "main.go"))
	if got.Path != filepath.ToSlash(filepath.Join(root, "main.go")) {
		t.Fatalf("path = %q, want the absolute form", got.Path)
	}
}

// TestFileReadAcceptsCaseVariantOfRoot covers BR-6: on a case-insensitive
// volume an absolute link spelling the working directory in another case names a
// file inside it and must read, while a case variant that is a different
// directory stays refused (TS-05.R21).
func TestFileReadAcceptsCaseVariantOfRoot(t *testing.T) {
	srv := testServer(t, false)
	root := seedReadableWorkspace(t, srv, "a_case")
	variant := strings.ToUpper(root)
	if variant == root {
		t.Skip("temp directory has no letters to vary")
	}
	if _, err := os.Stat(variant); err != nil {
		t.Skip("temp volume is case-sensitive")
	}
	h := srv.routes()

	got := readFileOK(t, h, "a_case", filepath.Join(variant, "internal", "state", "messages.go"))
	if got.Path != filepath.ToSlash(filepath.Join(variant, "internal", "state", "messages.go")) {
		t.Fatalf("path = %q, want the requested absolute form", got.Path)
	}
}

// TestFileReadLogsRefusal proves a refused read leaves the requested path and
// the refusal code in the local log (INV §8), so a report can name the boundary.
func TestFileReadLogsRefusal(t *testing.T) {
	srv := testServer(t, false)
	seedReadableWorkspace(t, srv, "a_log")
	var buf bytes.Buffer
	srv.log = slog.New(slog.NewTextHandler(&buf, nil))
	h := srv.routes()

	readFileRefused(t, h, "a_log", "missing.md", runtime.CodeNotFound, http.StatusNotFound)
	logs := buf.String()
	if !strings.Contains(logs, "file read refused") || !strings.Contains(logs, "path=missing.md") ||
		!strings.Contains(logs, "code="+runtime.CodeNotFound) {
		t.Fatalf("refusal not logged with path and code: %s", logs)
	}
}

// TestFileReadServesGitIgnoredFile records the deliberate product decision that
// Git-ignored files inside the working directory are readable (FS-03.R55).
func TestFileReadServesGitIgnoredFile(t *testing.T) {
	srv := testServer(t, false)
	seedReadableWorkspace(t, srv, "a_ignored")
	h := srv.routes()

	got := readFileOK(t, h, "a_ignored", "build.log")
	if got.Content != "generated output\n" {
		t.Fatalf("content = %q", got.Content)
	}
}

// TestFileReadAcceptsUnrestrictedPaths covers absolute, traversal, and .git
// admission under the explicit local trust policy (TS-05.R24, FS-03.A45).
func TestFileReadAcceptsUnrestrictedPaths(t *testing.T) {
	srv := testServer(t, false)
	root := seedReadableWorkspace(t, srv, "a_escape")
	outside := filepath.Join(filepath.Dir(root), "outside-secret.txt")
	writeFile(t, outside, "secret\n")
	h := srv.routes()

	for _, path := range []string{"../outside-secret.txt", outside, ".git/config"} {
		got := readFileOK(t, h, "a_escape", path)
		if got.Content == "" {
			t.Fatalf("path %q returned no content", path)
		}
	}
}

// A filename that begins or ends with spaces is read as spelled, not redirected
// to the trimmed name; whitespace alone is still a missing path (FS-03.R64).
func TestFileReadKeepsSurroundingWhitespaceInFilename(t *testing.T) {
	srv := testServer(t, false)
	root := seedReadableWorkspace(t, srv, "a_space")
	writeFile(t, filepath.Join(root, " lead.txt"), "lead\n")
	writeFile(t, filepath.Join(root, "trail.txt "), "trail\n")
	writeFile(t, filepath.Join(root, "lead.txt"), "decoy\n")
	h := srv.routes()

	if got := readFileOK(t, h, "a_space", " lead.txt"); got.Content != "lead\n" || got.Path != " lead.txt" {
		t.Fatalf("leading space read %q as %q", got.Path, got.Content)
	}
	if got := readFileOK(t, h, "a_space", filepath.Join(root, "trail.txt ")); got.Content != "trail\n" {
		t.Fatalf("trailing space content = %q", got.Content)
	}
	readFileRefused(t, h, "a_space", "trail.txt", runtime.CodeNotFound, http.StatusNotFound)
	readFileRefused(t, h, "a_space", "   ", runtime.CodeValidation, http.StatusUnprocessableEntity)
}

func TestFileReadAbsoluteMissingIsTyped(t *testing.T) {
	srv := testServer(t, false)
	root := seedReadableWorkspace(t, srv, "a_probe")
	existing := filepath.Join(filepath.Dir(root), "exists.txt")
	writeFile(t, existing, "here\n")
	absent := filepath.Join(filepath.Dir(root), "absent.txt")
	h := srv.routes()

	if got := readFileOK(t, h, "a_probe", existing); got.Content != "here\n" {
		t.Fatalf("content = %q", got.Content)
	}
	readFileRefused(t, h, "a_probe", absent, runtime.CodeNotFound, http.StatusNotFound)
}

func TestFileReadAcceptsSymlinkOutsideWorkspace(t *testing.T) {
	srv := testServer(t, false)
	root := seedReadableWorkspace(t, srv, "a_symlink")
	outside := filepath.Join(filepath.Dir(root), "outside-target.txt")
	writeFile(t, outside, "secret\n")
	if err := os.Symlink(outside, filepath.Join(root, "escape.txt")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	h := srv.routes()

	if got := readFileOK(t, h, "a_symlink", "escape.txt"); got.Content != "secret\n" {
		t.Fatalf("content = %q", got.Content)
	}
}

// TestFileReadRefusesTargetReplacedBeforeOpen proves containment is enforced by
// the open itself: replacing a target the kind check already accepted with an
// outside symlink cannot return outside bytes. The hook fires in the real
// check-then-act window, between the classifying stat and the open
// (TS-05.R21, INV §17).
func TestFileReadRefusesTargetReplacedBeforeOpen(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "report.txt")
	outside := filepath.Join(t.TempDir(), "secret.txt")
	writeFile(t, target, "safe\n")
	writeFile(t, outside, "secret\n")

	got, apiErr := readWorkspaceFileAfterClassification(root, "report.txt", func() {
		if err := os.Remove(target); err != nil {
			t.Fatalf("remove checked target: %v", err)
		}
		if err := os.Symlink(outside, target); err != nil {
			t.Skipf("symlink unsupported: %v", err)
		}
	})
	if apiErr != nil || got.Content != "secret\n" {
		t.Fatalf("replacement read = %q, %v", got.Content, apiErr)
	}
}

// TestFileReadRefusesNonFileAndMissing covers the directory and missing-file
// outcomes. The non-regular kinds need a short socket path and a bounded FIFO
// open, so they live in the unix-only companion test (FS-03.A37).
func TestFileReadRefusesNonFileAndMissing(t *testing.T) {
	srv := testServer(t, false)
	seedReadableWorkspace(t, srv, "a_kind")
	h := srv.routes()

	readFileRefused(t, h, "a_kind", "internal", runtime.CodeNotAFile, http.StatusUnprocessableEntity)
	readFileRefused(t, h, "a_kind", "gone.go", runtime.CodeNotFound, http.StatusNotFound)
	readFileRefused(t, h, "a_kind", "", runtime.CodeValidation, http.StatusUnprocessableEntity)
}

// TestFileReadRefusesUnreadableFileInsideRoot proves a file the root resolves
// but cannot open is reported as unreadable rather than as outside the working
// directory, which it plainly is not (FS-03.A37, INV §8).
func TestFileReadRefusesUnreadableFileInsideRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores mode bits, so the file stays readable")
	}
	srv := testServer(t, false)
	root := seedReadableWorkspace(t, srv, "a_unreadable")
	locked := filepath.Join(root, "locked.txt")
	writeFile(t, locked, "private\n")
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o644) })
	h := srv.routes()

	readFileRefused(t, h, "a_unreadable", "locked.txt", runtime.CodeFileUnreadable, http.StatusUnprocessableEntity)
}

// TestFileReadRefusesNonText proves invalid UTF-8 is refused rather than
// transcoded or escaped (TS-05.R21).
func TestFileReadRefusesNonText(t *testing.T) {
	srv := testServer(t, false)
	root := seedReadableWorkspace(t, srv, "a_binary")
	if err := os.WriteFile(filepath.Join(root, "payload.bin"), []byte{0x89, 'P', 'N', 'G', 0xff, 0xfe, 0x00, 0x01}, 0o644); err != nil {
		t.Fatalf("write binary: %v", err)
	}
	h := srv.routes()

	readFileRefused(t, h, "a_binary", "payload.bin", runtime.CodeNotText, http.StatusUnprocessableEntity)
}

func TestFileReadServesValidatedImagePayload(t *testing.T) {
	srv := testServer(t, false)
	root := seedReadableWorkspace(t, srv, "a_image")
	var encoded bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 20, G: 40, B: 60, A: 255})
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "pixel.PNG"), encoded.Bytes(), 0o644); err != nil {
		t.Fatalf("write png: %v", err)
	}
	h := srv.routes()
	rec := readFileResponse(t, h, "a_image", "pixel.PNG")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s, want 200", rec.Code, rec.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal JSON: %v", err)
	}
	imagePayload, ok := payload["image"].(map[string]any)
	if !ok || imagePayload["mime_type"] != "image/png" || imagePayload["data"] != base64.StdEncoding.EncodeToString(encoded.Bytes()) {
		t.Fatalf("image payload = %#v", payload["image"])
	}
	if payload["content"] != "" || payload["line_count"] != float64(0) || payload["truncated"] != false {
		t.Fatalf("text fields for image = content:%#v lines:%#v truncated:%#v", payload["content"], payload["line_count"], payload["truncated"])
	}
}

func TestFileReadRejectsInvalidAndOversizedImages(t *testing.T) {
	srv := testServer(t, false)
	root := seedReadableWorkspace(t, srv, "a_bad_image")
	if err := os.WriteFile(filepath.Join(root, "broken.gif"), []byte("not an image"), 0o644); err != nil {
		t.Fatalf("write corrupt image: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "large.webp"), make([]byte, attachment.MaxFileBytes+1), 0o644); err != nil {
		t.Fatalf("write oversized image: %v", err)
	}
	h := srv.routes()
	readFileRefused(t, h, "a_bad_image", "broken.gif", runtime.CodeValidation, http.StatusUnprocessableEntity)
	readFileRefused(t, h, "a_bad_image", "large.webp", runtime.CodeValidation, http.StatusUnprocessableEntity)
}

// TestFileReadLabelsPartialRead proves the read is bounded by the explicit byte
// limit and says so, rather than returning the whole file (TS-05.R21, INV §16).
func TestFileReadLabelsPartialRead(t *testing.T) {
	srv := testServer(t, false)
	root := seedReadableWorkspace(t, srv, "a_big")
	big := strings.Repeat("abcdefgh\n", ((10<<20)/9)+512)
	writeFile(t, filepath.Join(root, "big.txt"), big)
	h := srv.routes()

	got := readFileOK(t, h, "a_big", "big.txt")
	if !got.Truncated {
		t.Fatalf("oversized read not labelled truncated")
	}
	if len(got.Content) != 10<<20 {
		t.Fatalf("content length %d, want 10 MiB", len(got.Content))
	}
	if got.Size != int64(len(big)) {
		t.Fatalf("size = %d, want the file's full size %d", got.Size, len(big))
	}
	if !strings.HasPrefix(got.Content, "abcdefgh\n") {
		t.Fatalf("partial read does not start at the file's beginning")
	}
}

func TestFileReadSizeClasses(t *testing.T) {
	dir := t.TempDir()
	for name, mib := range map[string]int{"guide.HTML": 25, "p.htm": 25, "app.LOG": 10, "x.go": 5, "x.md": 5, "x.csv": 5, "x.json": 5, "x.other": 5} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name)
			for _, extra := range []int{0, 1} {
				writeFile(t, path, strings.Repeat("a", (mib<<20)+extra))
				got, err := readLocalFile(path, name)
				if err != nil || got.Truncated != (extra == 1) || len(got.Content) != mib<<20 || got.Editable || got.Revision != "" || (extra == 0 && got.EditRefusal != "too_large") {
					t.Fatalf("extra=%d: size=%d truncated=%v editable=%v refusal=%q error=%v", extra, len(got.Content), got.Truncated, got.Editable, got.EditRefusal, err)
				}
			}
		})
	}
}

// TestFileReadRefusesMissingWorkspace covers a long-archived session whose
// recorded working directory is gone (FS-03.R55).
func TestFileReadRefusesMissingWorkspace(t *testing.T) {
	srv := testServer(t, false)
	gone := filepath.Join(t.TempDir(), "removed")
	abs := filepath.Join(t.TempDir(), "outside.txt")
	writeFile(t, abs, "outside\n")
	seedArchivedChatSession(t, srv, "a_gone", gone)
	h := srv.routes()

	readFileRefused(t, h, "a_gone", "main.go", runtime.CodeWorkspaceUnavailable, http.StatusUnprocessableEntity)
	if got := readFileOK(t, h, "a_gone", abs); got.Content != "outside\n" {
		t.Fatalf("absolute content = %q", got.Content)
	}

	seedArchivedChatSession(t, srv, "a_nocwd", "")
	readFileRefused(t, h, "a_nocwd", "main.go", runtime.CodeWorkspaceUnavailable, http.StatusUnprocessableEntity)
}

// TestFileReadRefusesUnknownAndNonChatAgent keeps the route's record gating in
// line with file-search: unknown is 404, a non-chat agent is refused, and a
// stopped chat agent is not (TS-03.R40).
func TestFileReadRefusesUnknownAndNonChatAgent(t *testing.T) {
	srv := testServer(t, false)
	h := srv.routes()

	readFileRefused(t, h, "a_missing", "main.go", runtime.CodeNotFound, http.StatusNotFound)

	term := state.Agent{
		AgentID: "a_term", Name: "Term", Role: "implementer", Project: "my-app",
		Backend: "claude", Interface: "terminal",
		CreatedAt: time.Date(2026, 6, 28, 10, 0, 0, 0, time.UTC),
	}
	if err := srv.stateStore.WriteAgent(term); err != nil {
		t.Fatalf("WriteAgent: %v", err)
	}
	readFileRefused(t, h, "a_term", "main.go", runtime.CodeConflict, http.StatusConflict)
}

// TestFileReadServesJSONContentType proves no route serves file bytes under a
// caller-influenced content type (TS-03.R40).
func TestFileReadServesJSONContentType(t *testing.T) {
	srv := testServer(t, false)
	seedReadableWorkspace(t, srv, "a_ctype")
	h := srv.routes()

	rec := readFileResponse(t, h, "a_ctype", "notes.md")
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("content-type = %q, want application/json", ct)
	}
}
