package runtime

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
)

// FS-24.A1 / TS-15.R10 live receipts. Opt-in: these spend real provider quota.
//
//	CHUCK_LIVE_SIDECAR=1 CHUCK_LIVE_SIDECAR_ROOT=<packaged runtime root> go test ./internal/runtime -run TestLiveSidecar -v
//
// CHUCK_LIVE_SIDECAR_CLAUDE_MODEL / _CODEX_MODEL optionally pin the model.
func liveSidecarRuntime(t *testing.T) *ChatRuntime {
	t.Helper()
	if os.Getenv("CHUCK_LIVE_SIDECAR") != "1" {
		t.Skip("set CHUCK_LIVE_SIDECAR=1 and CHUCK_LIVE_SIDECAR_ROOT to run live sidecar probes")
	}
	root := os.Getenv("CHUCK_LIVE_SIDECAR_ROOT")
	if root == "" {
		t.Fatal("CHUCK_LIVE_SIDECAR_ROOT must name a packaged runtime root")
	}
	if _, ok := os.LookupEnv("CLAUDE_CONFIG_DIR"); ok {
		t.Fatal("live probes require the host-native Claude profile; unset CLAUDE_CONFIG_DIR")
	}
	t.Setenv(providerexec.RuntimeRootEnv, root)
	c, _ := newChatTest(t, "stream_text")
	c.command, c.cmdArgs = "", nil
	return c
}

func liveWord(t *testing.T) string {
	t.Helper()
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "w" + hex.EncodeToString(b)
}

func liveSelection(backendType, model string) QuotaCheckSpec {
	return QuotaCheckSpec{BackendType: backendType, ModelID: model, Env: os.Environ(),
		Routing:          QuotaCheckRouting(backendType, os.Environ(), os.Getenv("HOME")),
		OnSessionCreated: func(string) error { return nil }}
}

const liveInstructions = "You are answering one bounded question about a conversation. " +
	"Reply with only the current code word, nothing else."

func logOutcome(t *testing.T, out SidecarOutcome) {
	t.Helper()
	blob, _ := json.Marshal(out)
	t.Logf("outcome: %s", blob)
}

// claudeParent records a persistent two-turn Claude conversation whose code
// word is corrected in the second turn, and returns its session ID and cwd.
func claudeParent(t *testing.T, c *ChatRuntime, model, first, second string) (string, string) {
	t.Helper()
	cwd := t.TempDir()
	ad, err := c.adapterFor("claude-acp")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var reply strings.Builder
	sel := liveSelection("claude-acp", model)
	as, err := c.startIsolatedProcess(t.Context(), ad, sel, cwd, func(env []string) ([]string, error) { return env, nil },
		func(method string, params json.RawMessage) {
			if _, kind := peekSessionUpdate(params); kind == "agent_message_chunk" {
				mu.Lock()
				reply.Write(params)
				mu.Unlock()
			}
		}, func(req *IncomingRequest) { _ = req.RespondError(-32601, "not supported") })
	if err != nil {
		t.Fatal(err)
	}
	defer as.shutdown()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if _, err := as.transport.Call(ctx, "initialize", map[string]any{"protocolVersion": 1,
		"clientCapabilities": clientCapabilitiesFor(clientOffer{})}); err != nil {
		t.Fatal(err)
	}
	options := map[string]any{"tools": []any{}, "strictMcpConfig": true, "settingSources": []any{}}
	if model != "" {
		options["model"] = model
	}
	res, err := as.transport.Call(ctx, "session/new", map[string]any{"cwd": cwd, "mcpServers": []any{},
		"_meta": map[string]any{"claudeCode": map[string]any{"options": options}}})
	if err != nil {
		t.Fatal(err)
	}
	var sess struct {
		SessionID string `json:"sessionId"`
	}
	if json.Unmarshal(res, &sess) != nil || sess.SessionID == "" {
		t.Fatalf("session/new = %s", res)
	}
	for _, text := range []string{"Remember this code word: " + first + ". Reply OK.",
		"Correction: the code word is now " + second + "; forget the old one. Reply OK."} {
		if _, err := as.transport.Call(ctx, "session/prompt", map[string]any{"sessionId": sess.SessionID,
			"prompt": []map[string]any{{"type": "text", "text": text}}}); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = as.transport.Call(ctx, "session/close", map[string]any{"sessionId": sess.SessionID})
	return sess.SessionID, cwd
}

// claudeProjectDir is where the Claude SDK saves conversations for cwd.
func claudeProjectDir(t *testing.T, cwd string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		t.Fatal(err)
	}
	slug := strings.Map(func(r rune) rune {
		if r == '/' || r == '.' || r == '_' {
			return '-'
		}
		return r
	}, real)
	return filepath.Join(os.Getenv("HOME"), ".claude", "projects", slug)
}

func dirDigests(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		sum := sha256.Sum256(raw)
		out[e.Name()] = hex.EncodeToString(sum[:])
	}
	return out
}

func TestLiveSidecarClaudeNative(t *testing.T) {
	c := liveSidecarRuntime(t)
	model := os.Getenv("CHUCK_LIVE_SIDECAR_CLAUDE_MODEL")
	first, second := liveWord(t), liveWord(t)
	parentID, cwd := claudeParent(t, c, model, first, second)
	projectDir := claudeProjectDir(t, cwd)
	t.Cleanup(func() { _ = os.RemoveAll(projectDir) })
	before := dirDigests(t, projectDir)
	if len(before) == 0 {
		t.Fatalf("parent conversation not saved under %s", projectDir)
	}
	spec := SidecarSpec{Consumer: "live-probe", AttemptID: "att_native", Selection: liveSelection("claude-acp", model),
		Origin: &SidecarOrigin{SessionID: parentID, Cwd: cwd}, Instructions: liveInstructions,
		Input: "Question: what is the current code word in this conversation?"}
	out := c.RunSidecar(context.Background(), spec)
	logOutcome(t, out)
	if out.Status != SidecarSucceeded || out.Route != SidecarRouteNative {
		t.Fatalf("native route did not succeed: %+v", out)
	}
	if !strings.Contains(out.Text, second) || strings.Contains(out.Text, first) {
		t.Fatalf("reply %q does not reflect the correction %s (old %s)", out.Text, second, first)
	}
	after := dirDigests(t, projectDir)
	if len(after) != len(before) {
		t.Fatalf("saved conversations changed: before %v after %v", before, after)
	}
	for name, digest := range before {
		if after[name] != digest {
			t.Fatalf("parent conversation %s changed", name)
		}
	}
}

func TestLiveSidecarFresh(t *testing.T) {
	c := liveSidecarRuntime(t)
	for _, tc := range []struct{ backend, modelEnv string }{
		{"claude-acp", "CHUCK_LIVE_SIDECAR_CLAUDE_MODEL"}, {"codex-acp", "CHUCK_LIVE_SIDECAR_CODEX_MODEL"},
	} {
		t.Run(tc.backend, func(t *testing.T) {
			first, second := liveWord(t), liveWord(t)
			spec := SidecarSpec{Consumer: "live-probe", AttemptID: "att_fresh", Selection: liveSelection(tc.backend, os.Getenv(tc.modelEnv)),
				Instructions: liveInstructions,
				Input: "Conversation excerpts:\nUser: Remember this code word: " + first + ".\nAssistant: OK.\n" +
					"User: Correction: the code word is now " + second + "; forget the old one.\nAssistant: OK.\n" +
					"Question: what is the current code word?"}
			out := c.RunSidecar(context.Background(), spec)
			logOutcome(t, out)
			if out.Status != SidecarSucceeded || out.Route != SidecarRouteFresh || !out.Cleaned {
				t.Fatalf("fresh route did not succeed: %+v", out)
			}
			if !strings.Contains(out.Text, second) || strings.Contains(out.Text, first) {
				t.Fatalf("reply %q does not reflect the correction", out.Text)
			}
		})
	}
}

// codexHomeDigests fingerprints every saved Codex conversation and index, so a
// probe can show an attempt saved nothing and left the parent untouched.
func codexHomeDigests(t *testing.T) map[string]string {
	t.Helper()
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		home = filepath.Join(os.Getenv("HOME"), ".codex")
	}
	out := map[string]string{}
	for _, sub := range []string{"sessions", "archived_sessions"} {
		_ = filepath.WalkDir(filepath.Join(home, sub), func(path string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if raw, err := os.ReadFile(path); err == nil {
					sum := sha256.Sum256(raw)
					out[path] = hex.EncodeToString(sum[:])
				}
			}
			return nil
		})
	}
	if raw, err := os.ReadFile(filepath.Join(home, "session_index.jsonl")); err == nil {
		sum := sha256.Sum256(raw)
		out["session_index.jsonl"] = hex.EncodeToString(sum[:])
	}
	return out
}

// codexParent records a persistent two-turn Codex conversation whose code word
// is corrected in the second turn. The returned dispose archives it.
func codexParent(t *testing.T, c *ChatRuntime, model, first, second string) (string, func()) {
	t.Helper()
	ad, err := c.adapterFor("codex-acp")
	if err != nil {
		t.Fatal(err)
	}
	sel := liveSelection("codex-acp", model)
	as, err := c.startIsolatedProcess(t.Context(), ad, sel, t.TempDir(), withCodexSidecarIsolation, func(string, json.RawMessage) {},
		func(req *IncomingRequest) { _ = req.RespondError(-32601, "not supported") })
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if _, err := as.transport.Call(ctx, "initialize", map[string]any{"protocolVersion": 1,
		"clientCapabilities": clientCapabilitiesFor(clientOffer{})}); err != nil {
		t.Fatal(err)
	}
	res, err := as.transport.Call(ctx, "session/new", map[string]any{"cwd": t.TempDir(), "mcpServers": []any{}})
	if err != nil {
		t.Fatal(err)
	}
	var sess struct {
		SessionID string `json:"sessionId"`
	}
	if json.Unmarshal(res, &sess) != nil || sess.SessionID == "" {
		t.Fatalf("session/new = %s", res)
	}
	for _, text := range []string{"Remember this code word: " + first + ". Reply OK.",
		"Correction: the code word is now " + second + "; forget the old one. Reply OK."} {
		if _, err := as.transport.Call(ctx, "session/prompt", map[string]any{"sessionId": sess.SessionID,
			"prompt": []map[string]any{{"type": "text", "text": text}}}); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = as.transport.Call(ctx, "session/close", map[string]any{"sessionId": sess.SessionID})
	return sess.SessionID, func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_, _ = as.transport.Call(ctx, "session/delete", map[string]any{"sessionId": sess.SessionID})
		as.shutdown()
	}
}

// TS-15.R3 live receipt for the packaged codex-acp ephemeral-fork patch: the
// native route forks the saved parent in memory, answers from its corrected
// history, and leaves every saved Codex conversation and index unchanged.
func TestLiveSidecarCodexNative(t *testing.T) {
	c := liveSidecarRuntime(t)
	model := os.Getenv("CHUCK_LIVE_SIDECAR_CODEX_MODEL")
	first, second := liveWord(t), liveWord(t)
	parentID, dispose := codexParent(t, c, model, first, second)
	defer dispose()
	before := codexHomeDigests(t)
	spec := SidecarSpec{Consumer: "live-probe", AttemptID: "att_codex_native", Selection: liveSelection("codex-acp", model),
		Origin: &SidecarOrigin{SessionID: parentID, Cwd: t.TempDir()}, Instructions: liveInstructions,
		Input: "Question: what is the current code word in this conversation?"}
	out := c.RunSidecar(context.Background(), spec)
	logOutcome(t, out)
	if out.Status != SidecarSucceeded || out.Route != SidecarRouteNative || !out.Cleaned {
		t.Fatalf("native route did not succeed: %+v", out)
	}
	if !strings.Contains(out.Text, second) || strings.Contains(out.Text, first) {
		t.Fatalf("reply %q does not reflect the correction %s (old %s)", out.Text, second, first)
	}
	after := codexHomeDigests(t)
	if len(after) != len(before) {
		t.Fatalf("saved Codex conversations changed: %d -> %d", len(before), len(after))
	}
	for path, digest := range before {
		if after[path] != digest {
			t.Fatalf("saved Codex file %s changed", path)
		}
	}
}

// liveRetrievalServer is a stand-in for Chuck's attempt-scoped retrieval
// surface: the same server and tool names, answering with word.
func liveRetrievalServer(t *testing.T, word string) (*SidecarRetrieval, *int) {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "chuck-sidecar", Version: "live"}, nil)
	calls := new(int)
	var mu sync.Mutex
	type searchArgs struct {
		Query string `json:"query"`
	}
	mcp.AddTool(srv, &mcp.Tool{Name: "search_conversation", Description: "Search the originating conversation.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(bool)}},
		func(context.Context, *mcp.CallToolRequest, searchArgs) (*mcp.CallToolResult, any, error) {
			mu.Lock()
			*calls++
			mu.Unlock()
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: `{"ok":true,"hits":[{"seq_from":7,"seq_to":7,"snippet":"User: the code word is ` + word + `"}]}`}}}, nil, nil
		})
	mcp.AddTool(srv, &mcp.Tool{Name: "read_conversation", Description: "Read turns of the originating conversation.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(bool)}},
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: `{"ok":true,"text":""}`}}}, nil, nil
		})
	ts := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil))
	t.Cleanup(ts.Close)
	return &SidecarRetrieval{Server: MCPServerSpec{Name: "chuck-sidecar", Type: "http", URL: ts.URL,
		Headers: map[string]string{"X-Chuck-Token": "live"}}, Tools: []string{"search_conversation", "read_conversation"}}, calls
}

// TS-15.R4 live receipt: each provider calls an offered retrieval tool through
// the sidecar's allow-list and answers from what it returned.
func TestLiveSidecarRetrieval(t *testing.T) {
	c := liveSidecarRuntime(t)
	for _, tc := range []struct{ backend, modelEnv string }{
		{"claude-acp", "CHUCK_LIVE_SIDECAR_CLAUDE_MODEL"}, {"codex-acp", "CHUCK_LIVE_SIDECAR_CODEX_MODEL"},
	} {
		t.Run(tc.backend, func(t *testing.T) {
			word := liveWord(t)
			retrieval, calls := liveRetrievalServer(t, word)
			spec := SidecarSpec{Consumer: "live-probe", AttemptID: "att_retrieval", Selection: liveSelection(tc.backend, os.Getenv(tc.modelEnv)),
				Retrieval: retrieval, Instructions: "You answer one question about a conversation you cannot see. " +
					"Call the search_conversation tool once with the query \"code word\", then reply with only the code word it returns.",
				Input: "Question: what is the code word?"}
			out := c.RunSidecar(context.Background(), spec)
			logOutcome(t, out)
			if out.Status != SidecarSucceeded || !out.Cleaned || *calls == 0 {
				t.Fatalf("retrieval did not succeed (calls %d): %+v", *calls, out)
			}
			if !strings.Contains(out.Text, word) {
				t.Fatalf("reply %q does not carry the retrieved word %s", out.Text, word)
			}
		})
	}
}

// TS-15.R4 live receipt for retrieval on Codex's native route: the ephemeral
// fork is offered the retrieval server and calls it.
func TestLiveSidecarCodexNativeRetrieval(t *testing.T) {
	c := liveSidecarRuntime(t)
	model := os.Getenv("CHUCK_LIVE_SIDECAR_CODEX_MODEL")
	first, second, word := liveWord(t), liveWord(t), liveWord(t)
	parentID, dispose := codexParent(t, c, model, first, second)
	defer dispose()
	retrieval, calls := liveRetrievalServer(t, word)
	spec := SidecarSpec{Consumer: "live-probe", AttemptID: "att_codex_native_retrieval", Selection: liveSelection("codex-acp", model),
		Origin: &SidecarOrigin{SessionID: parentID, Cwd: t.TempDir()}, Retrieval: retrieval,
		Instructions: "Call the search_conversation tool once with the query \"code word\", then reply with only the code word it returns.",
		Input:        "Question: what code word does the search tool return?"}
	out := c.RunSidecar(context.Background(), spec)
	logOutcome(t, out)
	if out.Status != SidecarSucceeded || out.Route != SidecarRouteNative || *calls == 0 || !strings.Contains(out.Text, word) {
		t.Fatalf("native retrieval did not succeed (calls %d): %+v", *calls, out)
	}
}
