package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// FS-09.R87–R88 / TS-04.R115–R117 — the installed Antigravity CLI through the
// shared chat start, resume and permission paths. fakeacp stands in for `agy`:
// like the real 1.5.20 CLI it resets the model to its default on every load.

func newAntigravityTest(t *testing.T, extraEnv ...string) (*ChatRuntime, LaunchSpec, string) {
	t.Helper()
	c, spec := newChatTest(t, "stream_text")
	configLog := filepath.Join(t.TempDir(), "config.ndjson")
	spec.BackendType = antigravityBackendType
	spec.ModelID = "gemini-3.8-flash"
	spec.Env = append(spec.Env, append([]string{"FAKEACP_ANTIGRAVITY=1", "FAKEACP_CONFIG_LOG=" + configLog}, extraEnv...)...)
	return c, spec, configLog
}

func modelCalls(t *testing.T, configLog string) []string {
	t.Helper()
	raw, err := os.ReadFile(configLog)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var call struct {
			ConfigID string `json:"configId"`
			Value    string `json:"value"`
		}
		if json.Unmarshal([]byte(line), &call) == nil && call.ConfigID == "model" {
			out = append(out, call.Value)
		}
	}
	return out
}

func TestAntigravitySessionParamsAppendPromptWithoutTopLevelFields(t *testing.T) {
	spec := LaunchSpec{
		Cwd: "/work", AddDirs: []string{"/extra"}, SystemPrompt: "be helpful",
		BackendType: antigravityBackendType, ModelID: "gemini-3.8-flash",
	}
	for name, params := range map[string]map[string]any{
		"new":  sessionNewParams(spec),
		"load": sessionLoadParams(spec, "sess-1"),
	} {
		raw, _ := json.Marshal(params)
		var got struct {
			SessionID string          `json:"sessionId"`
			Cwd       string          `json:"cwd"`
			Model     json.RawMessage `json:"model"`
			System    json.RawMessage `json:"systemPrompt"`
			Meta      struct {
				Antigravity struct {
					SystemPrompt struct {
						Append string `json:"append"`
					} `json:"systemPrompt"`
				} `json:"antigravity"`
			} `json:"_meta"`
		}
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got.Cwd != "/work" || !strings.Contains(got.Meta.Antigravity.SystemPrompt.Append, "be helpful") {
			t.Errorf("%s params = %s, want cwd and appended prompt", name, raw)
		}
		if got.Model != nil || got.System != nil {
			t.Errorf("%s params = %s, want model applied afterwards and no replacing systemPrompt", name, raw)
		}
		if (name == "load") != (got.SessionID == "sess-1") {
			t.Errorf("%s sessionId = %q", name, got.SessionID)
		}
	}
}

func TestAntigravitySplitModelReadback(t *testing.T) {
	// Trimmed session/set_config_option reply captured from agy 1.5.20
	// and 1.6.6 for the exact ID returned by agy models.
	const requested = "gemini-4-hydrogen-medium"
	const family = `{"id":"model","currentValue":"gemini-4-hydrogen"}`
	const level = `{"id":"thought_level","currentValue":"medium"}`
	for _, tc := range []struct {
		options string
		want    bool
	}{
		{family + "," + level, true},
		{family, false},
		{level, false},
		{family + `,{"id":"thought_level","currentValue":"high"}`, false},
		{`{"id":"model","currentValue":"gemini-4-neon"},` + level, false},
		{family + `,{"id":"thought_level","currentValue":"high"},` + level, false},
		{family + "," + family + "," + level, false},
	} {
		ad := antigravityModelReply(json.RawMessage(`{"configOptions":[` + tc.options + `]}`))
		if antigravityModelMatches(ad, requested) != tc.want {
			t.Errorf("options %s: want confirmation %t", tc.options, tc.want)
		}
	}
}

func TestAntigravityRefusesAmbiguousModelReadback(t *testing.T) {
	const selected = `[{"id":"model","currentValue":"gemini-4-neon"},%s]`
	const medium = `{"id":"thought_level","currentValue":"medium"}`
	for _, tc := range []struct{ name, reply string }{
		{"duplicate list", `{"configOptions":[],"configOptions":` + fmt.Sprintf(selected, medium) + `}`},
		{"duplicate current value", fmt.Sprintf(`{"configOptions":`+selected+`}`, `{"id":"thought_level","currentValue":"high","CurrentValue":"medium"}`)},
		{"conflicting identifiers", fmt.Sprintf(`{"configOptions":`+selected+`}`, `{"id":"other","configId":"thought_level","currentValue":"high"},`+medium)},
		{"duplicate identifier", fmt.Sprintf(`{"configOptions":`+selected+`}`, `{"id":"thought_level","id":"other","currentValue":"high"},`+medium)},
		{"conflicting wrapped value", fmt.Sprintf(`{"configOptions":`+selected+`}`, `{"id":"thought_level","currentValue":{"id":"medium","value":"high"}}`)},
		{"duplicate wrapped identifier", fmt.Sprintf(`{"configOptions":`+selected+`}`, `{"id":"thought_level","currentValue":{"id":"high","id":"medium"}}`)},
	} {
		for _, path := range []string{"start", "resume"} {
			t.Run(tc.name+"/"+path, func(t *testing.T) {
				prompts := filepath.Join(t.TempDir(), "prompts")
				c, spec, configLog := newAntigravityTest(t, "FAKEACP_MODEL_RAW_REPLY="+tc.reply, "FAKEACP_PROMPT_LOG="+prompts)
				spec.ModelID = "gemini-4-neon-medium"
				ctx := context.Background()
				var handle *Handle
				var err error
				if path == "start" {
					handle, err = c.Start(ctx, spec)
				} else {
					handle, err = c.Resume(ctx, spec, "prior-session")
				}
				if handle != nil {
					c.Stop(ctx, handle.AgentID)
				}
				if got := modelCalls(t, configLog); len(got) != 1 || got[0] != spec.ModelID {
					t.Fatalf("model calls = %v, want one request for %q", got, spec.ModelID)
				}
				if !errors.Is(err, ErrSettingUnconfirmed) {
					t.Errorf("model confirmation error = %v, want ErrSettingUnconfirmed", err)
				}
				if _, err := os.Stat(prompts); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("prompt log stat = %v, want no prompts sent", err)
				}
			})
		}
	}
}

func TestAntigravityStartPassesAddDirsAndConfirmsModel(t *testing.T) {
	argsDump := filepath.Join(t.TempDir(), "args")
	c, spec, configLog := newAntigravityTest(t, "FAKEACP_ARGS_DUMP="+argsDump)
	spec.AddDirs = []string{"/extra/one", "/extra/two"}
	ctx := context.Background()
	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { c.Stop(ctx, h.AgentID) })

	raw, err := os.ReadFile(argsDump)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(raw); !strings.Contains(got, "--add-dir\n/extra/one\n--add-dir\n/extra/two") {
		t.Errorf("argv = %q, want one --add-dir per directory", got)
	}
	if got := modelCalls(t, configLog); len(got) != 1 || got[0] != "gemini-3.8-flash" {
		t.Fatalf("model calls = %v, want the selected model once", got)
	}
}

func TestAntigravityUsesPermissionModesFromConfirmedModel(t *testing.T) {
	ctx := context.Background()
	for _, path := range []string{"start", "resume"} {
		t.Run(path, func(t *testing.T) {
			c, spec, _ := newAntigravityTest(t, "FAKEACP_MODE_OPTIONS=default,plan",
				"FAKEACP_MODEL_DROPS=mode", "FAKEACP_MODEL_MODE_BEFORE_REPLY=default")
			var h *Handle
			var err error
			if path == "start" {
				h, err = c.Start(ctx, spec)
			} else {
				h, err = c.Resume(ctx, spec, "prior-session")
			}
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { c.Stop(ctx, h.AgentID) })
			modes, err := c.SessionModes(h.AgentID)
			if err != nil || modes.Current != "" || len(modes.Options) != 0 {
				t.Fatalf("permission mode absent from the selected model's rebuilt list: %+v, %v", modes, err)
			}
			if _, err := c.SetSessionMode(ctx, h.AgentID, "plan"); !errors.Is(err, ErrSettingUnsupported) {
				t.Fatalf("stale permission mode request = %v", err)
			}
		})
	}
}

func TestAntigravityModelModesFollowLaterUpdates(t *testing.T) {
	c, spec, _ := newAntigravityTest(t, "FAKEACP_MODE_OPTIONS=default,plan",
		"FAKEACP_MODEL_DROPS=mode", "FAKEACP_MODEL_MODES_AFTER_REPLY=1")
	ctx := context.Background()
	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Stop(ctx, h.AgentID) })

	deadline := time.Now().Add(time.Second)
	for {
		modes, err := c.SessionModes(h.AgentID)
		if err != nil {
			t.Fatal(err)
		}
		if modes.Current == "plan" && len(modes.Options) == 2 && modes.Options[0].ID == "review" && modes.Options[1].ID == "plan" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("want later advertised review and plan modes with plan current, got %+v", modes)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestAntigravityLaterFullAdvertisementWithdrawsMode(t *testing.T) {
	c, spec, _ := newAntigravityTest(t, "FAKEACP_MODE_OPTIONS=default,plan", "FAKEACP_MODEL_MODE_WITHDRAWAL=1")
	ctx := context.Background()
	h, err := c.Resume(ctx, spec, "prior-session")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Stop(ctx, h.AgentID) })
	deadline := time.Now().Add(time.Second)
	for {
		modes, err := c.SessionModes(h.AgentID)
		if err != nil {
			t.Fatal(err)
		}
		if modes.Current == "" && len(modes.Options) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("want mode withdrawn by later full advertisement, got %+v", modes)
		}
		time.Sleep(time.Millisecond)
	}
}

// A load reverts to the provider default; the saved model must be reapplied
// and read back before the runtime opens for turns (TS-04.R116).
func TestAntigravityResumeReappliesModelAfterLoadReset(t *testing.T) {
	c, spec, configLog := newAntigravityTest(t, "FAKEACP_LOAD_EMPTY=1")
	ctx := context.Background()
	h, err := c.Resume(ctx, spec, "prior-session")
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}
	t.Cleanup(func() { c.Stop(ctx, h.AgentID) })
	if h.SessionID != "prior-session" {
		t.Fatalf("session = %q, want the loaded native id", h.SessionID)
	}
	if got := modelCalls(t, configLog); len(got) != 1 || got[0] != "gemini-3.8-flash" {
		t.Fatalf("model calls = %v, want the saved model reapplied after load", got)
	}
	as, err := c.lookup(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	as.mu.Lock()
	current := as.configOptions["model"]
	as.mu.Unlock()
	if current != "gemini-3.8-flash" {
		t.Fatalf("advertised model = %q after resume", current)
	}
}

// Missing, wrong and silent readback, a refusal and a lost transport each fail
// the start, deliver no prompt and leave no registered runtime.
func TestAntigravityUnconfirmedModelFailsStart(t *testing.T) {
	cases := map[string]struct {
		env  []string
		want error
	}{
		"missing option": {[]string{"FAKEACP_MISSING_OPTION=model"}, ErrSettingUnavailable},
		"ignored":        {[]string{"FAKEACP_IGNORE_OPTION=model"}, ErrSettingIgnored},
		"unreported":     {[]string{"FAKEACP_UNREPORTED_OPTION=model"}, ErrSettingUnconfirmed},
		"empty reply":    {[]string{"FAKEACP_MODEL_EMPTY_REPLY=1"}, ErrSettingUnconfirmed},
		"refused":        {[]string{`FAKEACP_MODEL_REJECT_DATA={"details":"Unknown model ID"}`}, ErrSettingRejected},
		"transport lost": {[]string{"FAKEACP_MODEL_EXIT=1"}, ErrSettingUnconfirmed},
	}
	for name, tc := range cases {
		for _, path := range []string{"start", "resume"} {
			t.Run(name+"/"+path, func(t *testing.T) {
				c, spec, _ := newAntigravityTest(t, tc.env...)
				ctx := context.Background()
				var err error
				if path == "start" {
					_, err = c.Start(ctx, spec)
				} else {
					_, err = c.Resume(ctx, spec, "prior-session")
				}
				if !errors.Is(err, tc.want) {
					t.Fatalf("err = %v, want %v", err, tc.want)
				}
				if !strings.Contains(err.Error(), "gemini-3.8-flash") {
					t.Errorf("err = %q, want the selected model named", err)
				}
				if _, lookupErr := c.lookup(spec.Agent.AgentID); !errors.Is(lookupErr, ErrNoHandle) {
					t.Fatalf("lookup after failed start = %v, want ErrNoHandle", lookupErr)
				}
				// An automated first prompt has no runtime to reach.
				if sendErr := c.SendPrompt(ctx, spec.Agent.AgentID, "automated first prompt"); !errors.Is(sendErr, ErrNoHandle) {
					t.Fatalf("SendPrompt after failed start = %v, want ErrNoHandle", sendErr)
				}
			})
		}
	}
}

// ANTIGRAVITY-START-1 (TS-04.R116/R22): a peer that answers the handshake
// and then never answers the model call cannot hold the start open. New and
// resumed starts time out naming the model and stage, leave no runtime, and a
// retry of the resume still loads the saved native conversation.
func TestAntigravityModelCallIsBounded(t *testing.T) {
	for _, path := range []string{"start", "resume"} {
		t.Run(path, func(t *testing.T) {
			c, spec, configLog := newAntigravityTest(t)
			retry := spec
			spec.Env = append(append([]string{}, spec.Env...), "FAKEACP_MODEL_HANG=1")
			// The per-RPC startup deadline also bounds initialize and session
			// setup, which must succeed before the hanging model call. Leave
			// them headroom on a loaded host (ANTIGRAVITY-TIMEOUT-TEST-1); the
			// 5s total bound below still fails an unbounded model call.
			c.startupCallTimeout = time.Second
			ctx := context.Background()
			started := time.Now()
			var err error
			if path == "start" {
				_, err = c.Start(ctx, spec)
			} else {
				_, err = c.Resume(ctx, spec, "prior-session")
			}
			if elapsed := time.Since(started); elapsed > 5*time.Second {
				t.Fatalf("%s returned after %s, want the startup bound", path, elapsed)
			}
			if !errors.Is(err, ErrSettingUnconfirmed) || !strings.Contains(err.Error(), "gemini-3.8-flash") ||
				!strings.Contains(err.Error(), "session/set_config_option timed out") {
				t.Fatalf("err = %v, want a bounded timeout naming the model and stage", err)
			}
			if got := modelCalls(t, configLog); len(got) != 1 {
				t.Fatalf("model calls = %v, want the one unanswered call", got)
			}
			if _, lookupErr := c.lookup(spec.Agent.AgentID); !errors.Is(lookupErr, ErrNoHandle) {
				t.Fatalf("lookup after timeout = %v, want ErrNoHandle", lookupErr)
			}
			if sendErr := c.SendPrompt(ctx, spec.Agent.AgentID, "automated first prompt"); !errors.Is(sendErr, ErrNoHandle) {
				t.Fatalf("SendPrompt after timeout = %v, want ErrNoHandle", sendErr)
			}
			if path == "resume" {
				h, err := c.Resume(ctx, retry, "prior-session")
				if err != nil {
					t.Fatalf("retry Resume: %v", err)
				}
				t.Cleanup(func() { c.Stop(ctx, h.AgentID) })
				if h.SessionID != "fake-sess-loaded" {
					t.Fatalf("retry session = %q, want the loaded native conversation", h.SessionID)
				}
			}
		})
	}
}

// ANTIGRAVITY-ERROR-1 (TS-04.R12/R116): neither a model refusal nor a startup
// refusal returns the peer's message or data. The error keeps the stage (and
// the model), and one diagnostic records the code and data key names only.
func TestAntigravityStartupRefusalsAreRedacted(t *testing.T) {
	const marker = "private_marker_7f3"
	cases := map[string]struct {
		env   []string
		path  string
		want  []string
		stage string
	}{
		"model refused on start": {[]string{`FAKEACP_MODEL_REJECT_DATA={"details":"` + marker + `"}`}, "start",
			[]string{"gemini-3.8-flash", "session/set_config_option"}, "session/set_config_option"},
		"model refused on resume": {[]string{`FAKEACP_MODEL_REJECT_DATA={"details":"` + marker + `"}`}, "resume",
			[]string{"gemini-3.8-flash", "session/set_config_option"}, "session/set_config_option"},
		"load refused": {[]string{`FAKEACP_LOAD_REJECT_DATA={"details":"` + marker + `"}`}, "resume",
			[]string{"Antigravity refused session/load"}, "session/load"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			prev := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
			t.Cleanup(func() { slog.SetDefault(prev) })

			c, spec, _ := newAntigravityTest(t, append(tc.env, "FAKEACP_REJECT_MESSAGE=Internal error: "+marker)...)
			var err error
			if tc.path == "start" {
				_, err = c.Start(context.Background(), spec)
			} else {
				_, err = c.Resume(context.Background(), spec, "prior-session")
			}
			if err == nil || strings.Contains(err.Error(), marker) || strings.Contains(err.Error(), "Internal error") {
				t.Fatalf("err = %v, want bounded guidance without the peer's text", err)
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("err = %q, want %q", err, want)
				}
			}
			line := logs.String()
			if strings.Contains(line, marker) {
				t.Fatalf("diagnostic leaked the peer text: %s", line)
			}
			for _, want := range []string{"provider refused startup", "agent=" + spec.Agent.AgentID, "stage=" + tc.stage, "rpc_code=-32603", "data_keys=[details]"} {
				if !strings.Contains(line, want) {
					t.Errorf("diagnostic = %q, want %q", line, want)
				}
			}
		})
	}
}

func TestAntigravityStartRequiresAppendCapability(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	spec.BackendType = antigravityBackendType
	spec.ModelID = "gemini-3.8-flash"
	newDump := filepath.Join(t.TempDir(), "new")
	spec.Env = append(spec.Env, "FAKEACP_NEW_DUMP="+newDump)
	_, err := c.Start(context.Background(), spec)
	if err == nil || !strings.Contains(err.Error(), "appended instructions") {
		t.Fatalf("err = %v, want missing-capability refusal", err)
	}
	if _, statErr := os.Stat(newDump); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal("session/new ran without the required capability")
	}
}

func TestAntigravityAuthRefusalGuidance(t *testing.T) {
	for _, tc := range []struct {
		stage, refusal string
		resume         bool
	}{
		{"session/new", "FAKEACP_NEW_AUTH_REQUIRED=1", false},
		{"session/load", `FAKEACP_LOAD_REJECT_DATA={"details":"private_fixture"}`, true},
		{"session/set_config_option", `FAKEACP_MODEL_REJECT_DATA={"details":"private_fixture"}`, false},
	} {
		t.Run(tc.stage, func(t *testing.T) {
			c, spec, _ := newAntigravityTest(t, tc.refusal, "FAKEACP_REJECT_MESSAGE=Authentication required: private_fixture")
			spec.Agent.Backend, spec.Agent.Model = "google-work", "flash-alias"
			var err error
			if tc.resume {
				_, err = c.Resume(context.Background(), spec, "prior-session")
			} else {
				_, err = c.Start(context.Background(), spec)
			}
			const command = "chuck auth antigravity --backend='google-work' --model='flash-alias'"
			if err == nil || !strings.Contains(err.Error(), tc.stage) || !strings.Contains(err.Error(), command) ||
				strings.Contains(err.Error(), "Authentication required") || strings.Contains(err.Error(), "private_fixture") {
				t.Fatalf("err = %v, want scoped and redacted sign-in guidance", err)
			}
		})
	}
}

// A display title equal to a Chuck action cannot prove origin, so Antigravity
// keeps Chuck actions on the ordinary approval path (TS-04.R117).
func TestAntigravityChuckToolTitleStaysOnOrdinaryApproval(t *testing.T) {
	const identity = "mcp__chuck-messaging__send_message"
	t.Setenv("TEST_BACKEND_TYPE", antigravityBackendType)
	t.Setenv("FAKEACP_PERMISSION_TITLE", identity)
	t.Setenv("TEST_AUTO_APPROVE_TOOL", identity)
	c, h, sentinel, ch := startPermAgent(t, false, "")
	if err := c.SendPrompt(context.Background(), h.AgentID, "send"); err != nil {
		t.Fatal(err)
	}
	pr := waitForEvent(t, ch, EvPermissionRequest)
	var data PermissionRequestData
	_ = json.Unmarshal(pr.Data, &data)
	if data.AutoApproved || fileExists(sentinel) {
		t.Fatal("an Antigravity title bypassed ordinary approval")
	}
	if err := c.Permission(context.Background(), h.AgentID, data.ToolCallID, "approve"); err != nil {
		t.Fatal(err)
	}
	waitForEvent(t, ch, EvTurnEnd)
	if !fileExists(sentinel) {
		t.Fatal("approved tool did not run")
	}
}
