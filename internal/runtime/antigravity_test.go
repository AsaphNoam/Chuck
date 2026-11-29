package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	c, spec, _ := newAntigravityTest(t, "FAKEACP_NEW_AUTH_REQUIRED=1")
	_, err := c.Start(context.Background(), spec)
	if err == nil || !strings.Contains(err.Error(), "sign-in is required; run `agy`") || strings.Contains(err.Error(), "Authentication required") {
		t.Fatalf("err = %v, want bounded agy sign-in guidance", err)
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
