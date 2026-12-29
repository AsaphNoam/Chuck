package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/contextref"
	"github.com/AsaphNoam/Chuck/internal/followups"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// FS-24.A1. This spends real quota and uses only synthetic conversation data.
// CHUCK_LIVE_SIDECAR=1 CHUCK_LIVE_SIDECAR_ROOT=<runtime root> go test ./internal/server -run TestLiveWarmSidecar -v
func TestLiveWarmSidecar(t *testing.T) {
	if os.Getenv("CHUCK_LIVE_SIDECAR") != "1" {
		t.Skip("set CHUCK_LIVE_SIDECAR=1 to run credentialed acceptance")
	}
	root := os.Getenv("CHUCK_LIVE_SIDECAR_ROOT")
	if root == "" {
		t.Fatal("CHUCK_LIVE_SIDECAR_ROOT must name the packaged runtime root")
	}
	if _, ok := os.LookupEnv("CLAUDE_CONFIG_DIR"); ok {
		t.Fatal("unset CLAUDE_CONFIG_DIR to use the native Claude profile")
	}
	t.Setenv(providerexec.RuntimeRootEnv, root)
	for _, provider := range []string{"claude", "codex"} {
		t.Run(provider, func(t *testing.T) { liveWarmSidecar(t, provider) })
	}
}

func liveWarmSidecar(t *testing.T, provider string) {
	t.Helper()
	srv := testServer(t, true)
	log, err := os.CreateTemp(t.TempDir(), "sidecar-*.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	srv.log = slog.New(slog.NewJSONHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	defer func() {
		data, _ := os.ReadFile(log.Name())
		for line := range strings.SplitSeq(string(data), "\n") {
			if strings.Contains(line, "follow-ups: sidecar finished") {
				t.Log(line)
			}
		}
	}()
	h := srv.routes()
	old, corrected, detail := liveSidecarNonce(t), liveSidecarNonce(t), liveSidecarNonce(t)
	var retrievedDetail atomic.Bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mcp/sidecar" && r.Method == http.MethodPost {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, "read receipt request", http.StatusBadRequest)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			var call struct {
				Method string
				Params struct{ Name string }
			}
			if json.Unmarshal(body, &call) == nil && call.Method == "tools/call" && call.Params.Name == sidecarSearchTool {
				reply := &liveSidecarResponse{ResponseWriter: w}
				h.ServeHTTP(reply, r)
				if liveSidecarSearchReturned(reply.body.String(), detail) {
					retrievedDetail.Store(true)
				}
				return
			}
		}
		h.ServeHTTP(w, r)
	}))
	defer ts.Close()
	srv.cfg.Port = ts.Listener.Addr().(*net.TCPAddr).Port
	defer srv.registry.Shutdown(context.Background())

	backends := config.DefaultBackends()
	be := backends.Backends[provider]
	if model := os.Getenv("CHUCK_LIVE_SIDECAR_" + strings.ToUpper(provider) + "_MODEL"); model != "" {
		be.Models[model] = config.Model{Name: model, Model: model}
		be.DefaultModel = model
	}
	backends.Backends[provider] = be
	if err := srv.configStore.WriteBackends(backends); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	if err := srv.configStore.WriteProject("livesidecar", config.Project{Title: "Live sidecar acceptance", Cwd: cwd}); err != nil {
		t.Fatal(err)
	}
	if err := srv.configStore.WriteRole("livesidecar", config.Role{Title: "Live sidecar acceptance"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, "warm-marker.txt"), []byte("warmingfixture"), 0600); err != nil {
		t.Fatal(err)
	}
	code, body := sendJSON(t, h, http.MethodPost, "/api/sessions", map[string]string{
		"role": "livesidecar", "project": "livesidecar", "backend": provider, "model": be.DefaultModel, "interface": "chat",
	})
	if code != http.StatusCreated {
		t.Fatalf("launch %d: %s", code, body)
	}
	var started sessionResponse
	if err := json.Unmarshal(body, &started); err != nil {
		t.Fatal(err)
	}
	id := started.Agent.AgentID
	waitLiveStatus(t, srv, h, id, "idle")
	prompt := func(requestID, text string) {
		t.Helper()
		code, body := sendJSON(t, h, http.MethodPost, "/api/sessions/"+id+"/prompt", map[string]string{"request_id": requestID, "text": text})
		if code != http.StatusAccepted {
			t.Fatalf("prompt %s: %d %s", requestID, code, body)
		}
		waitLiveStatus(t, srv, h, id, "idle")
	}
	prompt("warm", "Use a tool to read warm-marker.txt and reply with its contents.")
	if !strings.Contains(liveAssistantText(readEvents(t, srv, id)), "warmingfixture") {
		t.Fatal("warming turn did not read the workspace fixture")
	}
	prompt("detail", "The historical archive checksum is "+detail+". Acknowledge with OK only.")
	detailEvent, _ := lastRootPrompt(t, readEvents(t, srv, id))
	// Move the checksum beyond both excerpt windows before compaction.
	for i := 0; ; i++ {
		events := readEvents(t, srv, id)
		if events[len(events)-1].Seq >= detailEvent.Seq+40 {
			break
		}
		if i == 20 {
			t.Fatal("could not move the checksum outside the recent excerpt")
		}
		prompt(fmt.Sprintf("padding-%d", i), "This is a spacing turn. Reply OK only.")
	}
	pin := "The current deployment decision is " + old + "."
	prompt("pin", pin+" Acknowledge with OK only.")
	prompt("correction", "Correction: the current deployment decision is "+corrected+". The earlier deployment decision is obsolete. Reply OK only.")
	prompt("compact", "/compact")
	events := readEvents(t, srv, id)
	var pinSeq int64
	for _, event := range events {
		if event.Type == runtime.EvUserPrompt && strings.Contains(string(event.Data), pin) {
			pinSeq = event.Seq
		}
	}
	if pinSeq == 0 {
		t.Fatal("parent transcript has no pin locator")
	}
	verifyLiveSidecarCompaction(t, provider, srv, events)
	headBefore, err := transcript.CompletePrefix(srv.configStore.Home(), id)
	if err != nil {
		t.Fatal(err)
	}
	runningBefore, err := srv.stateStore.ReadRunning(id)
	if err != nil {
		t.Fatal(err)
	}
	agentsBefore, err := srv.stateStore.ListAgents()
	if err != nil {
		t.Fatal(err)
	}
	heldBefore, heldVersion, _, heldErr := srv.registry.Chat().HeldSnapshot(id)
	queuedBefore, err := srv.stateStore.QueuedAssignmentInput(id)
	if err != nil {
		t.Fatal(err)
	}
	nativeBefore := liveSidecarNativeHistory(t, provider, srv, cwd)
	if len(nativeBefore) == 0 {
		t.Fatal("parent provider history was not saved")
	}
	code, body = sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{
		"request_id": "warm-follow-up", "origin_agent_id": id, "selection": pin,
		"input":   "Verify the latest deployment decision and historical archive checksum by searching the retained conversation for 'deployment decision' and 'historical archive checksum'. Include the exact corrected word and checksum in the description, with their sequence locators. Use the search tool even if you already see the answer.",
		"sources": []map[string]any{{"label": "Old decision", "kind": "passage", "excerpt": pin, "agent_id": id, "seq_from": pinSeq, "seq_to": pinSeq}},
	})
	if code != http.StatusCreated {
		t.Fatalf("capture %d: %s", code, body)
	}
	captured := decodeFollowUp(t, body)
	if captured.Generation.State != "pending" {
		t.Fatalf("capture did not return before provider work: %s", captured.Generation.State)
	}
	input, err := followups.BuildInput(t.Context(), srv.sidecarRetrieval.refs, captured, headBefore)
	if err != nil || strings.Contains(input, detail) || !strings.Contains(input, corrected) {
		t.Fatalf("bounded formulation input must contain the correction and withhold the checksum: %v", err)
	}
	var settled state.FollowUp
	for deadline := time.Now().Add(4 * time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		srv.dispatchFollowUpGenerations(t.Context())
		settled, err = srv.stateStore.ReadFollowUp(captured.ItemID)
		if err == nil && (settled.Generation.State == "failed" || settled.Generation.State == "completed") {
			break
		}
	}
	t.Logf("model=%s route=%s generation=%s search_returned_checksum=%t description=%q", be.DefaultModel, settled.Generation.Route, settled.Generation.State, retrievedDetail.Load(), settled.Description)
	if settled.Generation.State != "completed" || !strings.Contains(settled.Description, corrected) || !strings.Contains(settled.Description, detail) || !retrievedDetail.Load() {
		t.Errorf("formulation did not recover the correction and the withheld checksum returned by MCP search: %+v", settled.Generation)
	}
	headAfter, headErr := transcript.CompletePrefix(srv.configStore.Home(), id)
	runningAfter, runErr := srv.stateStore.ReadRunning(id)
	agentsAfter, agentsErr := srv.stateStore.ListAgents()
	heldAfter, heldVersionAfter, _, heldErrAfter := srv.registry.Chat().HeldSnapshot(id)
	queuedAfter, queuedErr := srv.stateStore.QueuedAssignmentInput(id)
	nativeAfter := liveSidecarNativeHistory(t, provider, srv, cwd)
	if headErr != nil || runErr != nil || agentsErr != nil || headBefore != headAfter ||
		!reflect.DeepEqual(events, readEvents(t, srv, id)) || !reflect.DeepEqual(runningBefore, runningAfter) ||
		!reflect.DeepEqual(agentsBefore, agentsAfter) || !reflect.DeepEqual(heldBefore, heldAfter) ||
		heldVersion != heldVersionAfter || !reflect.DeepEqual(heldErr, heldErrAfter) ||
		queuedErr != nil || !reflect.DeepEqual(queuedBefore, queuedAfter) || !reflect.DeepEqual(nativeBefore, nativeAfter) {
		t.Fatal("parent transcript, runtime, prompt queue, visible agents or native history changed")
	}
	t.Log("parent transcript, runtime, prompt queue, visible agents and native history unchanged")
}

func liveSidecarNonce(t *testing.T) string {
	t.Helper()
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	return "w" + hex.EncodeToString(b[:])
}

type liveSidecarResponse struct {
	http.ResponseWriter
	body bytes.Buffer
}

func (r *liveSidecarResponse) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (r *liveSidecarResponse) Write(p []byte) (int, error) {
	return io.MultiWriter(r.ResponseWriter, &r.body).Write(p)
}

func liveSidecarSearchReturned(body, checksum string) bool {
	// Streamable HTTP sends one JSON-RPC message per SSE data line or a
	// plain JSON response. Require an actual successful hit containing the fact.
	for line := range strings.SplitSeq(body, "\n") {
		var response struct {
			Result *struct {
				IsError bool `json:"isError"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "data:")), &response) != nil || response.Result == nil || response.Result.IsError {
			continue
		}
		for _, content := range response.Result.Content {
			var result struct {
				OK   bool                    `json:"ok"`
				Hits []contextref.SidecarHit `json:"hits"`
			}
			if content.Type != "text" || json.Unmarshal([]byte(content.Text), &result) != nil || !result.OK {
				continue
			}
			for _, hit := range result.Hits {
				if hit.SeqFrom > 0 && strings.Contains(hit.Snippet, checksum) {
					return true
				}
			}
		}
	}
	return false
}

func liveSidecarNativeHistory(t *testing.T, provider string, srv *Server, cwd string) map[string][32]byte {
	t.Helper()
	profile := config.CodexProfileDir(srv.configStore.Home())
	roots := []string{filepath.Join(profile, "sessions"), filepath.Join(profile, "archived_sessions"), filepath.Join(profile, "session_index.jsonl")}
	if provider == "claude" {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		real, err := filepath.EvalSymlinks(cwd)
		if err != nil {
			t.Fatal(err)
		}
		slug := strings.NewReplacer("/", "-", ".", "-", "_", "-").Replace(real)
		roots = []string{filepath.Join(home, ".claude", "projects", slug)}
	}
	digests := make(map[string][32]byte)
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() || filepath.Ext(path) != ".jsonl" {
				return err
			}
			data, err := os.ReadFile(path)
			if err == nil {
				digests[path] = sha256.Sum256(data)
			}
			return err
		})
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	return digests
}

func verifyLiveSidecarCompaction(t *testing.T, provider string, srv *Server, events []runtime.Event) {
	t.Helper()
	if provider == "codex" {
		// The ACP adapter announces compaction on its own update type. Codex
		// also durably records it in the isolated parent's native rollout.
		compacted := false
		err := filepath.WalkDir(filepath.Join(config.CodexProfileDir(srv.configStore.Home()), "sessions"),
			func(path string, entry os.DirEntry, err error) error {
				if err != nil || entry.IsDir() || filepath.Ext(path) != ".jsonl" {
					return err
				}
				data, err := os.ReadFile(path)
				if err == nil && bytes.Contains(data, []byte(`"type":"compacted"`)) {
					compacted = true
				}
				return err
			})
		if err != nil || !compacted {
			t.Fatalf("Codex parent rollout has no completed compaction: %v", err)
		}
		t.Log("Codex recorded a compacted item in the parent's native rollout")
		return
	}
	var toolID string
	for _, event := range events {
		switch event.Type {
		case runtime.EvToolCall:
			var call runtime.ToolCallData
			if json.Unmarshal(event.Data, &call) == nil && call.Title == "Compact conversation" {
				toolID = call.ToolCallID
			}
		case runtime.EvToolResult:
			var result runtime.ToolResultData
			if json.Unmarshal(event.Data, &result) == nil && toolID != "" && result.ToolCallID == toolID && result.Status == "completed" {
				t.Logf("Claude compaction completed at transcript sequence %d", event.Seq)
				return
			}
		}
	}
	t.Fatal("Claude did not report successful compaction")
}
