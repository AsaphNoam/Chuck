package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

func sidecarTranscript(t *testing.T, srv *Server, agentID string, texts ...string) {
	t.Helper()
	w, err := transcript.Open(srv.configStore.Home(), agentID, &runtime.SessionMetaData{Name: agentID, Backend: "claude-acp"})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	for _, text := range texts {
		raw, _ := json.Marshal(runtime.UserPromptData{Text: text})
		if err := w.Append(runtime.Event{Type: runtime.EvUserPrompt, Data: raw, Ts: "2026-12-11T10:00:00Z"}); err != nil {
			t.Fatal(err)
		}
	}
}

func sidecarClient(t *testing.T, url, token string) (*mcp.ClientSession, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	transport := &mcp.StreamableClientTransport{Endpoint: url,
		HTTPClient: &http.Client{Transport: tokenRoundTripper{token: token, base: http.DefaultTransport}}}
	return mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v0.0.1"}, nil).Connect(ctx, transport, nil)
}

func sidecarCall(t *testing.T, cs *mcp.ClientSession, tool string, args map[string]any) (bool, string) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("call %s: %v", tool, err)
	}
	return res.IsError, res.Content[0].(*mcp.TextContent).Text
}

// TS-15.R4/R5: the retrieval surface admits only a live attempt token, offers
// exactly the two read-only tools over the frozen prefix, and stops at its call
// budget and when the attempt releases it.
func TestSidecarRetrievalGrantBoundsAndRevocation(t *testing.T) {
	srv := testServer(t, true)
	ts := httptest.NewServer(srv.routes())
	defer ts.Close()
	url := ts.URL + "/mcp/sidecar"
	sidecarTranscript(t, srv, "a_origin", "Which retry policy?", "Exponential backoff, settled.")
	head, err := srv.sidecarRetrieval.refs.TranscriptHead("a_origin")
	if err != nil {
		t.Fatal(err)
	}
	sidecarTranscript(t, srv, "a_origin", "Later: the retry policy became linear.")

	if _, err := sidecarClient(t, url, "unknown"); err == nil {
		t.Fatal("an unknown token connected")
	}
	if resp, err := http.Post(url, "application/json", strings.NewReader(`{}`)); err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("tokenless POST = %v %v", resp, err)
	}

	spec, release, err := srv.sidecarRetrieval.grant(srv.cfg.Port, "a_origin", head, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if spec.Server.Name != "chuck-sidecar" || !strings.HasSuffix(spec.Server.URL, "/mcp/sidecar") || len(spec.Tools) != 2 {
		t.Fatalf("grant = %+v", spec)
	}
	token := spec.Server.Headers[messaging.TokenHeader]
	cs, err := sidecarClient(t, url, token)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil || len(tools.Tools) != 2 {
		t.Fatalf("tools = %+v %v", tools, err)
	}
	for _, tool := range tools.Tools {
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Fatalf("tool %s is not read-only", tool.Name)
		}
	}
	if isErr, text := sidecarCall(t, cs, sidecarSearchTool, map[string]any{"query": "retry policy"}); isErr ||
		!strings.Contains(text, "Which retry policy") || strings.Contains(text, "linear") {
		t.Fatalf("search = %v %s", isErr, text)
	}
	if isErr, text := sidecarCall(t, cs, sidecarReadTool, map[string]any{"from_seq": 1, "to_seq": 50}); isErr ||
		!strings.Contains(text, "Exponential backoff") || strings.Contains(text, "linear") {
		t.Fatalf("read = %v %s", isErr, text)
	}
	for i := 2; i < sidecarRetrievalCalls; i++ {
		sidecarCall(t, cs, sidecarSearchTool, map[string]any{"query": "retry"})
	}
	if isErr, text := sidecarCall(t, cs, sidecarSearchTool, map[string]any{"query": "retry"}); !isErr || !strings.Contains(text, "grant_unavailable") {
		t.Fatalf("over budget = %v %s", isErr, text)
	}

	release()
	if _, err := sidecarClient(t, url, token); err == nil {
		t.Fatal("a released token connected")
	}
	expired, releaseExpired, err := srv.sidecarRetrieval.grant(srv.cfg.Port, "a_origin", head, -time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseExpired()
	if _, err := sidecarClient(t, url, expired.Server.Headers[messaging.TokenHeader]); err == nil {
		t.Fatal("an expired token connected")
	}
}
