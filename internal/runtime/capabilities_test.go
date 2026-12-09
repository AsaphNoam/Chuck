package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// codex211Init is the reviewed codex-acp 2.1.1 initialize advertisement to an AIR client.
const codex211Init = `{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"mcpCapabilities":{"acp":false,"http":true,"sse":false},"sessionCapabilities":{"resume":{},"list":{},"close":{},"delete":{},"fork":{},"additionalDirectories":{},"subagents":{}}},"_meta":{"steering":{"supported":true},"jetbrains":{"air":{"version":1,"goal":{"version":1,"controlMethod":"_session/goal","actions":["set","pause","resume","clear"]},"capabilities":["sessionFailure","diffPatch","agentFileChangeReport","nativeSubagentSessions","asyncTasks","recommendedValue","rawInputRendering","planContentDelta"]}}}}`

func TestNegotiateCapabilitiesIsBilateral(t *testing.T) {
	all := clientOffer{Subagents: true, AsyncTasks: true, FileChangeReports: true, SessionFailure: true}
	full := SessionCapabilities{Fork: new(true), Subagents: true, BackgroundTasks: true, BackgroundTaskStop: true, FileChangeReports: true, SessionFailure: true}
	cases := []struct {
		name  string
		init  string
		offer clientOffer
		want  SessionCapabilities
	}{
		{"full advertisement and offer", codex211Init, all, full},
		// Fork needs no client offer; everything else is off until Chuck offers it.
		{"no client offer", codex211Init, clientOffer{}, SessionCapabilities{Fork: new(true)}},
		{"absent advertisement", `{"protocolVersion":1,"agentCapabilities":{}}`, all, SessionCapabilities{}},
		{"malformed response", `not json`, all, SessionCapabilities{}},
		{"wrong-typed fork", `{"agentCapabilities":{"sessionCapabilities":{"fork":true}}}`, all, SessionCapabilities{}},
		{"old AIR version", `{"_meta":{"jetbrains":{"air":{"version":0,"capabilities":["asyncTasks"]}}}}`, all, SessionCapabilities{}},
		{"malformed AIR list", `{"_meta":{"jetbrains":{"air":{"version":1,"capabilities":"asyncTasks"}}}}`, all, SessionCapabilities{}},
		{"async only", `{"_meta":{"jetbrains":{"air":{"version":1,"capabilities":["asyncTasks"]}}}}`, all,
			SessionCapabilities{BackgroundTasks: true, BackgroundTaskStop: true}},
		// TS-04.R119: standard subagents alone do not name the legacy child route.
		{"subagents without the AIR route", `{"agentCapabilities":{"sessionCapabilities":{"subagents":{}}},"_meta":{"jetbrains":{"air":{"version":1,"capabilities":["asyncTasks"]}}}}`, all,
			SessionCapabilities{BackgroundTasks: true, BackgroundTaskStop: true}},
		{"session failure requires offer", `{"_meta":{"jetbrains":{"air":{"version":1,"capabilities":["sessionFailure"]}}}}`, clientOffer{}, SessionCapabilities{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.want.ImageInput = new(bool) // a fresh peer always gives an explicit refusal or support
			if tc.want.Fork == nil {
				tc.want.Fork = new(false) // and an explicit fork report, never unknown
			}
			if got := negotiateCapabilities(json.RawMessage(tc.init), tc.offer); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestClientCapabilitiesOfferOnlyImplementedSurfaces(t *testing.T) {
	if got, _ := json.Marshal(clientCapabilitiesFor(clientOffer{})); string(got) != `{"session":{"notices":{}}}` {
		t.Fatalf("empty offer = %s", got)
	}
	got, _ := json.Marshal(clientCapabilitiesFor(clientOffer{Subagents: true, AsyncTasks: true, FileChangeReports: true, SessionFailure: true}))
	want := `{"_meta":{"jetbrains":{"air":{"capabilities":["nativeSubagentSessions","asyncTasks","agentFileChangeReport","sessionFailure"],"version":1}}},"session":{"notices":{}},"subagents":{}}`
	if string(got) != want {
		t.Fatalf("full offer = %s, want %s", got, want)
	}
}

// The live handshake sends this build's offer and keeps the negotiated value on
// the session, from the peer's advertisement alone.
func TestStartNegotiatesCapabilitiesFromInitialize(t *testing.T) {
	c, spec := newChatTest(t, "")
	dump := filepath.Join(t.TempDir(), "init.json")
	spec.Env = append(spec.Env, "FAKEACP_CAPS=1", "FAKEACP_INIT_DUMP="+dump)
	ctx := context.Background()
	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = c.Stop(ctx, h.AgentID) })

	raw, err := os.ReadFile(dump)
	if err != nil {
		t.Fatalf("init dump: %v", err)
	}
	var params struct {
		ClientCapabilities json.RawMessage `json:"clientCapabilities"`
	}
	_ = json.Unmarshal(raw, &params)
	wantOffer, _ := json.Marshal(clientCapabilitiesFor(offered))
	if string(params.ClientCapabilities) != string(wantOffer) {
		t.Fatalf("clientCapabilities = %s, want %s", params.ClientCapabilities, wantOffer)
	}
	as, err := c.lookup(h.AgentID)
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if got, want := as.capabilities(), negotiateCapabilities(json.RawMessage(codex211Init), offered); !reflect.DeepEqual(got, want) || !got.CanFork() {
		t.Fatalf("session capabilities = %+v, want %+v", got, want)
	}
}

// TS-04.R119–R122, TS-06.R37 — the initialize responses of the staged managed
// adapters (captured 2026-12-09 from the assembled darwin-arm64 runtime with
// Chuck's own offer) enable every surface the runtime relies on, through the
// same decoders a live handshake uses.
func TestRefreshedManagedAdaptersNegotiateExistingSurfaces(t *testing.T) {
	for _, file := range []string{"claude-agent-acp-0.115.1.json", "codex-acp-2.13.0.json"} {
		t.Run(file, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("testdata", "acp-init", file))
			if err != nil {
				t.Fatal(err)
			}
			init := json.RawMessage(raw)
			if err := checkACPVersion(init); err != nil {
				t.Fatalf("protocol: %v", err)
			}
			caps := negotiateCapabilities(init, offered)
			if !caps.Subagents || !caps.BackgroundTasks || !caps.FileChangeReports || !caps.SessionFailure || !caps.CompleteTurnFork || caps.Fork == nil || !*caps.Fork {
				t.Fatalf("negotiated %+v", caps)
			}
			if !decodeSteeringSupport(init) || !decodeQuotaReadSupport(init) || !decodeInitialOptionsSupport(init) || !advertisesSystemPrompt(init) {
				t.Fatal("steering, quota read, initial options or system prompt not advertised")
			}
			id := decodeAdapterIdentity(init)
			if !ForkPointAdapterVerified(id.Name, id.Version) {
				t.Fatalf("adapter %s %s is not a verified fork-point identity", id.Name, id.Version)
			}
		})
	}
}
