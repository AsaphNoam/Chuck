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

	"github.com/AsaphNoam/Chuck/internal/followups"
	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// TS-15.R5: saved evidence is labeled after a revision, while active excerpts
// and both MCP tools see only the replacement inside the same frozen prefix.
func TestSidecarRevisionFoldsExcerptsAndRetrieval(t *testing.T) {
	srv := testServer(t, true)
	const id = "a_origin"
	w, err := transcript.Open(srv.configStore.Home(), id, &runtime.SessionMetaData{Name: id})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	appendEvent := func(seq int64, kind string, data any) {
		t.Helper()
		raw, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Append(runtime.Event{Seq: seq, Type: kind, Data: raw}); err != nil {
			t.Fatal(err)
		}
	}
	appendEvent(1, runtime.EvUserPrompt, runtime.UserPromptData{Text: "Retry policy is infinite."})
	appendEvent(2, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "Infinite retries accepted."})
	appendEvent(3, runtime.EvAnnotation, runtime.AnnotationData{
		Annotations: []runtime.Annotation{{Seq: 1, Excerpt: "Captured infinite policy", Instruction: "Check this policy."}},
	})
	appendEvent(4, runtime.EvAnnotation, runtime.AnnotationData{
		Annotations: []runtime.Annotation{{AnchorKind: "file", Path: "policy.md", Excerpt: "File policy fixture"}},
	})
	appendEvent(5, runtime.EvConversationRevision, runtime.ConversationRevisionData{Revision: 1, ReplacesFromSeq: 1, ReplacesThroughSeq: 4})
	appendEvent(6, runtime.EvUserPrompt, runtime.UserPromptData{Text: "Retry policy is three attempts."})
	refs := srv.sidecarRetrieval.refs
	head, err := refs.TranscriptHead(id)
	if err != nil {
		t.Fatal(err)
	}
	appendEvent(7, runtime.EvUserPrompt, runtime.UserPromptData{Text: "Retry policy is twenty attempts."})
	input, err := followups.BuildInput(t.Context(), refs, state.FollowUp{OriginAgentID: id,
		CaptureSelection: "Retry policy is infinite.",
		Sources: []state.FollowUpSource{
			{AgentID: id, Label: "Old pin", SeqFrom: 1, SeqTo: 2},
			{AgentID: id, Kind: "annotation", Label: "Quoted pin", SeqFrom: 3, SeqTo: 3},
			{AgentID: id, Kind: "annotation", Label: "File pin", SeqFrom: 4, SeqTo: 4},
		}},
		head)
	if err != nil || strings.Count(input, "superseded by an Edit") != 3 ||
		!strings.Contains(input, `SOURCE "Quoted pin" (annotation in chat a_origin, events 3-3; superseded by an Edit`) ||
		!strings.Contains(input, `SOURCE "File pin" (annotation in chat a_origin, events 4-4)`) ||
		!strings.Contains(input, "historical evidence only.]\n\nannotation:\nexcerpt: Captured infinite policy") ||
		strings.Count(input, "Retry policy is infinite.") != 1 || strings.Contains(input, "Infinite retries accepted") ||
		!strings.Contains(input, "three attempts") || strings.Contains(input, "twenty attempts") {
		t.Fatalf("formulation input = %q (%v)", input, err)
	}
	ts := httptest.NewServer(srv.routes())
	defer ts.Close()
	spec, release, err := srv.sidecarRetrieval.grant(t.Context(), srv.cfg.Port, id, head, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	cs, err := sidecarClient(t, ts.URL+"/mcp/sidecar", spec.Server.Headers[messaging.TokenHeader])
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	for tool, args := range map[string]map[string]any{
		sidecarSearchTool: {"query": "retry policy"},
		sidecarReadTool:   {"from_seq": 5, "to_seq": 7},
	} {
		if failed, reply := sidecarCall(t, cs, tool, args); failed || !strings.Contains(reply, "three attempts") ||
			strings.Contains(reply, "infinite") || strings.Contains(reply, "twenty attempts") {
			t.Errorf("%s = %q", tool, reply)
		}
	}
	for _, tc := range []struct {
		tool       string
		args       map[string]any
		want       string
		historical bool
	}{
		{sidecarSearchTool, map[string]any{"query": "infinite"}, "Captured infinite policy", true},
		{sidecarReadTool, map[string]any{"from_seq": 1, "to_seq": 3}, "Captured infinite policy", true},
		{sidecarSearchTool, map[string]any{"query": "file policy fixture"}, "File policy fixture", false},
		{sidecarReadTool, map[string]any{"from_seq": 4, "to_seq": 4}, "File policy fixture", false},
	} {
		failed, reply := sidecarCall(t, cs, tc.tool, tc.args)
		if failed || !strings.Contains(reply, tc.want) || strings.Contains(reply, "superseded by an Edit") != tc.historical ||
			strings.Contains(reply, "Infinite retries accepted") || strings.Contains(reply, "Retry policy is infinite.") {
			t.Errorf("%s %v = %q", tc.tool, tc.args, reply)
		}
	}
}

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

	spec, release, err := srv.sidecarRetrieval.grant(t.Context(), srv.cfg.Port, "a_origin", head, time.Minute)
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
	expired, releaseExpired, err := srv.sidecarRetrieval.grant(t.Context(), srv.cfg.Port, "a_origin", head, -time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseExpired()
	if _, err := sidecarClient(t, url, expired.Server.Headers[messaging.TokenHeader]); err == nil {
		t.Fatal("an expired token connected")
	}
}

// TS-15.R5, INV §§8/20: a read wider than one interval is shortened and says
// so, naming where to continue, even when the shorter page fits.
func TestSidecarReadReportsSequenceClipping(t *testing.T) {
	srv := testServer(t, true)
	ts := httptest.NewServer(srv.routes())
	defer ts.Close()
	entries := make([]string, sidecarRetrievalMaxSeq+5)
	for i := range entries {
		entries[i] = "small record"
	}
	entries[sidecarRetrievalMaxSeq+3] = "tail evidence"
	sidecarTranscript(t, srv, "a_origin", entries...)
	head, err := srv.sidecarRetrieval.refs.TranscriptHead("a_origin")
	if err != nil {
		t.Fatal(err)
	}
	spec, release, err := srv.sidecarRetrieval.grant(t.Context(), srv.cfg.Port, "a_origin", head, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	cs, err := sidecarClient(t, ts.URL+"/mcp/sidecar", spec.Server.Headers[messaging.TokenHeader])
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	isErr, text := sidecarCall(t, cs, sidecarReadTool, map[string]any{"from_seq": 1, "to_seq": sidecarRetrievalMaxSeq + 5})
	var page struct {
		ToSeq     int64 `json:"to_seq"`
		Clipped   bool  `json:"clipped"`
		Requested int64 `json:"requested_to_seq"`
		Next      int64 `json:"next_from_seq"`
	}
	if isErr || json.Unmarshal([]byte(text), &page) != nil || !page.Clipped || page.ToSeq != sidecarRetrievalMaxSeq ||
		page.Requested != sidecarRetrievalMaxSeq+5 || page.Next != sidecarRetrievalMaxSeq+1 {
		t.Fatalf("oversized read = %v %.200s", isErr, text)
	}
	isErr, text = sidecarCall(t, cs, sidecarReadTool, map[string]any{"from_seq": page.Next, "to_seq": page.Requested})
	if isErr || !strings.Contains(text, "tail evidence") || !strings.Contains(text, `"clipped":false`) {
		t.Fatalf("continuation = %v %.200s", isErr, text)
	}
}

// TS-15.R8/R9, INV §§4/16: revoking a grant reclaims every MCP session opened
// under it, including ones whose client exited without an MCP DELETE.
func TestSidecarRevocationReclaimsAbandonedSessions(t *testing.T) {
	srv := testServer(t, true)
	r := srv.sidecarRetrieval
	ts := httptest.NewServer(srv.routes())
	defer ts.Close()
	initialize := func(token string) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/mcp/sidecar",
			strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"abandon","version":"1"}}}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(messaging.TokenHeader, token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res
	}
	sessions := func(g *sidecarGrant) int {
		n := 0
		for range g.server.Sessions() {
			n++
		}
		return n
	}
	for cycle := range 3 {
		spec, release, err := r.grant(t.Context(), srv.cfg.Port, "a_origin", 1, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		token := spec.Server.Headers[messaging.TokenHeader]
		g := r.lookup(token)
		for range 2 {
			if res := initialize(token); res.StatusCode != http.StatusOK || res.Header.Get("Mcp-Session-Id") == "" {
				t.Fatalf("cycle %d initialize = %d", cycle, res.StatusCode)
			}
		}
		if n := sessions(g); n != 2 {
			t.Fatalf("cycle %d: %d sessions before release", cycle, n)
		}
		release()
		if n := sessions(g); n != 0 {
			t.Fatalf("cycle %d: %d sessions survived release", cycle, n)
		}
		if res := initialize(token); res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("cycle %d: released token initialize = %d", cycle, res.StatusCode)
		}
	}
	r.mu.Lock()
	left := len(r.grants)
	r.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d grants retained", left)
	}
}

// TS-15.R9, INV §§4/23: cancelling the attempt revokes its grant at once. A
// read already in flight loses its context and publishes nothing, and no new
// request is admitted, without waiting for the attempt's release.
func TestSidecarAttemptCancellationRevokesInFlightRead(t *testing.T) {
	srv := testServer(t, true)
	r := srv.sidecarRetrieval
	sidecarTranscript(t, srv, "a_origin", "frozen evidence")
	head, err := r.refs.TranscriptHead("a_origin")
	if err != nil {
		t.Fatal(err)
	}
	attempt, cancel := context.WithCancel(t.Context())
	spec, release, err := r.grant(attempt, srv.cfg.Port, "a_origin", head, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	token := spec.Server.Headers[messaging.TokenHeader]
	req := &mcp.CallToolRequest{Extra: &mcp.RequestExtra{Header: http.Header{messaging.TokenHeader: []string{token}}}}
	g, err := r.admit(req)
	if err != nil {
		t.Fatal(err)
	}
	inflight, stop := g.bound(t.Context())
	defer stop()

	cancel() // the follow-up was resolved; cleanup has not returned
	select {
	case <-inflight.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("an in-flight read kept its context after the attempt was cancelled")
	}
	if _, err := r.refs.SearchTranscriptWithin(inflight, g.agentID, g.prefix, "frozen", 0); err == nil {
		t.Fatal("an in-flight search completed after revocation")
	}
	res, _, _ := r.result(inflight, g, map[string]any{"ok": true, "text": "frozen evidence"})
	if !res.IsError || strings.Contains(res.Content[0].(*mcp.TextContent).Text, "frozen evidence") {
		t.Fatalf("revoked answer published: %+v", res.Content[0])
	}
	if _, err := r.admit(req); err == nil {
		t.Fatal("a cancelled attempt admitted a new call")
	}
	if r.lookup(token) != nil {
		t.Fatal("a cancelled attempt's token still serves requests")
	}
}
