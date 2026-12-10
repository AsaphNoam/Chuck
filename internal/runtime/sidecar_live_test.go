package runtime

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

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
	as, err := c.startIsolatedProcess(ad, sel, cwd, func(env []string) ([]string, error) { return env, nil },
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
