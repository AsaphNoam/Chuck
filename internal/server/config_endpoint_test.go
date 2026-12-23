package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/backend/credcheck"
	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// testServerWithOkCreds builds a server that returns "ok" for all cred checks.
func testServerWithOkCreds(t *testing.T) *Server {
	t.Helper()
	srv := testServer(t, false)
	srv.credCheck = func(_ context.Context, _ config.Backend, _ config.Model, _ map[string]string) credcheck.CredResult {
		return credcheck.CredResult{Status: "ok"}
	}
	return srv
}

func TestGetBackendsFallsBackForIncompleteDocument(t *testing.T) {
	srv := testServer(t, false)
	if err := os.WriteFile(filepath.Join(srv.configStore.Home(), "backends.json"), []byte(`{"version":2}`), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := doGET(t, srv.routes(), "/api/backends")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/backends status = %d body=%s, want 200", rec.Code, rec.Body)
	}
	var got config.BackendsConfig
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Version != 2 || len(got.Backends) == 0 {
		t.Fatalf("GET /api/backends = %+v, want default catalog", got)
	}
}

// TS-03.R52: the deprecated global field stays parseable for old clients but
// never reports a bundled/default path or version.
func TestGetBackendsKeepsDeprecatedCodexRuntimeUnverified(t *testing.T) {
	t.Setenv("CODEX_PATH", "/private/runtime/codex")
	t.Setenv("CHUCK_CODEX_VERSION", "0.144.0")
	srv := testServer(t, false)
	rec := doGET(t, srv.routes(), "/api/backends")
	var got map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if string(got["codex_runtime"]) != `{"catalog_status":"unverified"}` {
		t.Fatalf("codex runtime = %s", got["codex_runtime"])
	}
}

func TestGetConfigEmptyStoreNotSatisfied(t *testing.T) {
	srv := testServerWithOkCreds(t)
	h := srv.routes()
	rec := doGET(t, h, "/api/config")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/config status = %d, want 200", rec.Code)
	}
	var resp configResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("body: %v", err)
	}
	if resp.Onboarding.Satisfied {
		t.Error("empty store: satisfied should be false")
	}
	if resp.Onboarding.Steps.Backend.Done {
		t.Error("empty store: backend step should not be done")
	}
	if resp.Onboarding.Steps.Project.Done {
		t.Error("empty store: project step should not be done")
	}
	// Roles may be seeded — but we used testServer(false) so store is empty.
	if resp.Onboarding.Steps.Role.Done {
		t.Error("empty store: role step should not be done")
	}
	if resp.AppearanceSkin != "" || resp.AppearanceSkinWarning != "" {
		t.Fatalf("empty store appearance = skin %q warning %q, want Core without warning", resp.AppearanceSkin, resp.AppearanceSkinWarning)
	}
}

func TestGetConfigSatisfiedWhenAllStepsDone(t *testing.T) {
	srv := testServerWithOkCreds(t)

	// Seed backend: write a valid backends.json with a default backend.
	backends := config.BackendsConfig{
		Version: 2,
		Backends: map[string]config.Backend{
			"claude": {
				Name:         "Claude",
				Type:         "claude-acp",
				Default:      true,
				DefaultModel: "default",
				Models: map[string]config.Model{
					"default": {Name: "D", Model: "claude-sonnet-4-6"},
				},
			},
		},
	}
	if err := srv.configStore.WriteBackends(backends); err != nil {
		t.Fatalf("WriteBackends: %v", err)
	}

	// Seed a project.
	if err := srv.configStore.WriteProject("my-app", config.Project{Title: "My App", Cwd: "/tmp"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}

	// Seed a role.
	if err := srv.configStore.WriteRole("implementer", config.Role{Title: "Implementer", SystemPrompt: ""}); err != nil {
		t.Fatalf("WriteRole: %v", err)
	}

	h := srv.routes()
	rec := doGET(t, h, "/api/config")
	var resp configResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)

	if !resp.Onboarding.Steps.Backend.Done {
		t.Errorf("backend step done = false, want true. detail=%s", resp.Onboarding.Steps.Backend.Detail)
	}
	if !resp.Onboarding.Steps.Project.Done {
		t.Error("project step done = false, want true")
	}
	if !resp.Onboarding.Steps.Role.Done {
		t.Error("role step done = false, want true")
	}
	if !resp.Onboarding.Satisfied {
		t.Error("satisfied = false, want true")
	}
}

func TestGetConfigBadCredsMakesBackendNotDone(t *testing.T) {
	srv := testServer(t, false)
	srv.credCheck = func(_ context.Context, _ config.Backend, _ config.Model, _ map[string]string) credcheck.CredResult {
		return credcheck.CredResult{Status: "failed", Detail: "invalid_api_key"}
	}

	backends := config.BackendsConfig{
		Version: 2,
		Backends: map[string]config.Backend{
			"codex": {
				Type:         "codex-acp",
				Default:      true,
				DefaultModel: "gpt-4",
				Models:       map[string]config.Model{"gpt-4": {Model: "gpt-4"}},
			},
		},
	}
	srv.configStore.WriteBackends(backends)
	srv.configStore.WriteProject("p", config.Project{Title: "P", Cwd: "/tmp"})
	srv.configStore.WriteRole("r", config.Role{Title: "R"})

	h := srv.routes()
	rec := doGET(t, h, "/api/config")
	var resp configResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)

	if resp.Onboarding.Steps.Backend.Done {
		t.Error("failed creds: backend step should not be done")
	}
	if resp.Onboarding.Satisfied {
		t.Error("failed creds: satisfied should be false")
	}
}

func TestGetConfigOnboardingCompleteOverridesGate(t *testing.T) {
	// Once onboarding_complete=true is set, satisfied=true even if backend creds fail.
	srv := testServer(t, false)
	srv.credCheck = func(_ context.Context, _ config.Backend, _ config.Model, _ map[string]string) credcheck.CredResult {
		return credcheck.CredResult{Status: "failed", Detail: "bad"}
	}

	cfg := config.DefaultConfig()
	cfg.OnboardingComplete = true
	srv.configStore.WriteConfig(cfg)

	h := srv.routes()
	rec := doGET(t, h, "/api/config")
	var resp configResponse
	json.Unmarshal(rec.Body.Bytes(), &resp)

	if !resp.Onboarding.Satisfied {
		t.Error("onboarding_complete=true: satisfied should be true regardless of cred state")
	}
	if !resp.OnboardingComplete {
		t.Error("onboarding_complete field should be true")
	}
}

// FS-04.R67/A46: a home used before the onboarding_complete-only gate (an
// archived agent is enough evidence) is marked complete once, preserving every
// other saved field; a home with no agents stays incomplete and gated.
func TestBackfillOnboardingCompletionForUsedHome(t *testing.T) {
	srv := testServer(t, true)
	cfg, err := srv.configStore.ReadConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.DefaultProject = "my-app"
	cfg.TaskConcurrency = 3
	cfg.FirstChatEligible = false
	if err := srv.configStore.WriteConfig(cfg); err != nil {
		t.Fatal(err)
	}

	if err := srv.backfillOnboardingCompletion(); err != nil {
		t.Fatalf("backfill without agents: %v", err)
	}
	if got, _ := srv.configStore.ReadConfig(); got.OnboardingComplete {
		t.Fatal("a home with no agents must stay incomplete")
	}

	if err := srv.stateStore.WriteAgent(state.Agent{AgentID: "a_used", Name: "Atlas", Role: "implementer", Project: "my-app", Backend: "claude", Model: "sonnet", Interface: "chat", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.SetAgentsArchived([]string{"a_used"}, true); err != nil {
		t.Fatal(err)
	}
	writes := 0
	write := srv.writeConfig
	srv.writeConfig = func(c config.Config) error { writes++; return write(c) }
	for range 2 {
		if err := srv.backfillOnboardingCompletion(); err != nil {
			t.Fatalf("backfill: %v", err)
		}
	}
	if writes != 1 {
		t.Fatalf("config writes = %d, want exactly one", writes)
	}
	want := cfg
	want.OnboardingComplete = true
	if got, err := srv.configStore.ReadConfig(); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("config after backfill = %+v, %v; want %+v", got, err, want)
	}
	rec := doGET(t, srv.routes(), "/api/config")
	var resp configResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || !resp.OnboardingComplete {
		t.Fatalf("GET /api/config onboarding_complete = %v, %v; want true", resp.OnboardingComplete, err)
	}
}

func TestPutConfigMergesFields(t *testing.T) {
	srv := testServerWithOkCreds(t)
	h := srv.routes()

	trueVal := true
	project := "my-app"
	if err := srv.configStore.WriteProject(project, config.Project{Title: "My App", Cwd: "/tmp"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	rec := doRequest(t, h, http.MethodPut, "/api/config", map[string]any{
		"onboarding_complete": true,
		"default_project":     project,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/config status = %d body=%s, want 200", rec.Code, rec.Body)
	}

	_ = trueVal
	cfg, err := srv.configStore.ReadConfig()
	if err != nil {
		t.Fatalf("ReadConfig: %v", err)
	}
	if !cfg.OnboardingComplete {
		t.Error("onboarding_complete not persisted")
	}
	if cfg.DefaultProject != "my-app" {
		t.Errorf("default_project = %q, want my-app", cfg.DefaultProject)
	}
}

func TestPutConfigSkipPermissionsRoundTripsAndPreservesOmission(t *testing.T) {
	for _, tc := range []struct {
		name string
		want bool
	}{
		{name: "true to false", want: false},
		{name: "false to true", want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, _, _ := federationServer(t)
			h := srv.routes()
			initial := config.DefaultConfig()
			initial.SkipPermissions = !tc.want
			srv.cfg.SkipPermissions = !tc.want // emulate the server's startup snapshot
			if err := srv.configStore.WriteConfig(initial); err != nil {
				t.Fatalf("WriteConfig: %v", err)
			}

			rec := doRequest(t, h, http.MethodPut, "/api/config", map[string]any{"skip_permissions": tc.want})
			if rec.Code != http.StatusOK {
				t.Fatalf("PUT /api/config status = %d body=%s", rec.Code, rec.Body)
			}
			var response config.Config
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatalf("decode PUT response: %v", err)
			}
			if response.SkipPermissions != tc.want {
				t.Errorf("response skip_permissions = %v, want %v", response.SkipPermissions, tc.want)
			}

			saved, err := srv.configStore.ReadConfig()
			if err != nil {
				t.Fatalf("ReadConfig: %v", err)
			}
			if saved.SkipPermissions != tc.want {
				t.Errorf("disk skip_permissions = %v, want %v", saved.SkipPermissions, tc.want)
			}
			spec, _, apiErr := srv.composeLaunch(t.Context(), launchRequest{Role: "implementer", Project: "fed"})
			if apiErr != nil {
				t.Fatalf("compose next launch: %s", apiErr.Message)
			}
			if spec.SkipPerms != tc.want {
				t.Errorf("next-launch SkipPerms = %v, want %v", spec.SkipPerms, tc.want)
			}

			rec = doRequest(t, h, http.MethodPut, "/api/config", map[string]any{"default_role": ""})
			if rec.Code != http.StatusOK {
				t.Fatalf("PUT omission status = %d body=%s", rec.Code, rec.Body)
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatalf("decode omission response: %v", err)
			}
			if response.SkipPermissions != tc.want {
				t.Errorf("omission response skip_permissions = %v, want preserved %v", response.SkipPermissions, tc.want)
			}
			saved, err = srv.configStore.ReadConfig()
			if err != nil || saved.SkipPermissions != tc.want {
				t.Errorf("omission disk skip_permissions = %v, %v; want preserved %v", saved.SkipPermissions, err, tc.want)
			}
		})
	}
}

// FS-04.A23 — the dependent-work runtime budget round-trips and invalid values
// cannot replace the durable setting.
func TestTaskConcurrencySettingRoundTripsAndRejectsNonPositive(t *testing.T) {
	srv := testServerWithOkCreds(t)
	h := srv.routes()

	rec := doGET(t, h, "/api/config")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/config status = %d", rec.Code)
	}
	var initial configResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &initial); err != nil {
		t.Fatal(err)
	}
	if initial.TaskConcurrency != 10 {
		t.Fatalf("default task_concurrency = %d, want 10", initial.TaskConcurrency)
	}

	rec = doRequest(t, h, http.MethodPut, "/api/config", map[string]any{"task_concurrency": 4})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT task_concurrency status = %d body=%s", rec.Code, rec.Body)
	}
	got, err := srv.configStore.ReadConfig()
	if err != nil || got.TaskConcurrency != 4 {
		t.Fatalf("saved task_concurrency = %d, %v; want 4", got.TaskConcurrency, err)
	}

	rec = doRequest(t, h, http.MethodPut, "/api/config", map[string]any{"task_concurrency": 0})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT zero task_concurrency status = %d, want 400", rec.Code)
	}
	got, err = srv.configStore.ReadConfig()
	if err != nil || got.TaskConcurrency != 4 {
		t.Fatalf("task_concurrency after rejection = %d, %v; want 4", got.TaskConcurrency, err)
	}
}

// FS-04.A26 — the messaging budget is an additive effective config value.
func TestMessageBudgetSettingRoundTripsAndRejectsNonPositive(t *testing.T) {
	srv := testServerWithOkCreds(t)
	h := srv.routes()
	rec := doGET(t, h, "/api/config")
	var initial configResponse
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &initial) != nil {
		t.Fatalf("GET /api/config = %d %s", rec.Code, rec.Body.String())
	}
	if initial.MessageBudgetPerTurn != 50 {
		t.Fatalf("default message budget = %d, want 50", initial.MessageBudgetPerTurn)
	}
	rec = doRequest(t, h, http.MethodPut, "/api/config", map[string]any{"message_budget_per_turn": 7})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT message budget = %d %s", rec.Code, rec.Body.String())
	}
	got, err := srv.configStore.ReadConfig()
	if err != nil || got.MessageBudgetPerTurn != 7 {
		t.Fatalf("saved message budget = %d, %v", got.MessageBudgetPerTurn, err)
	}
	rec = doRequest(t, h, http.MethodPut, "/api/config", map[string]any{"message_budget_per_turn": 0})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT zero message budget = %d, want 400", rec.Code)
	}
}

// FS-04.A26: an invalid hand-edited additive budget defaults independently;
// the rest of config remains authoritative through GET and a later partial PUT.
func TestInvalidOnDiskMessageBudgetPreservesOtherConfig(t *testing.T) {
	for _, invalid := range []string{`"bad"`, `0`, `-1`} {
		t.Run(invalid, func(t *testing.T) {
			srv := testServerWithOkCreds(t)
			path := filepath.Join(srv.configStore.Home(), "config.json")
			doc := `{"version":1,"port":4317,"default_project":"my-app","default_role":"reviewer","skip_permissions":true,"onboarding_complete":true,"notifications":{"desktop_enabled":false,"muted":{}},"switch":{"primer_token_budget":123},"task_concurrency":7,"message_budget_per_turn":` + invalid + `}`
			if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
				t.Fatal(err)
			}
			h := srv.routes()
			rec := doGET(t, h, "/api/config")
			var got configResponse
			if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
				t.Fatalf("GET = %d %s", rec.Code, rec.Body.String())
			}
			if got.MessageBudgetPerTurn != 50 || got.DefaultRole != "reviewer" || got.TaskConcurrency != 7 {
				t.Fatalf("normalized config = %+v", got)
			}
			rec = doRequest(t, h, http.MethodPut, "/api/config", map[string]any{"onboarding_complete": false})
			if rec.Code != http.StatusOK {
				t.Fatalf("partial PUT = %d %s", rec.Code, rec.Body.String())
			}
			stored, err := srv.configStore.ReadConfig()
			if err != nil || stored.DefaultRole != "reviewer" || stored.TaskConcurrency != 7 || stored.MessageBudgetPerTurn != 50 {
				t.Fatalf("stored config = %+v err=%v", stored, err)
			}
		})
	}
}

func TestPutConfigRejectsImmutableFields(t *testing.T) {
	srv := testServerWithOkCreds(t)
	h := srv.routes()

	// Reject version change.
	rec := doRequest(t, h, http.MethodPut, "/api/config", map[string]any{"version": 2})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("version change status = %d, want 400", rec.Code)
	}

	// Reject port change.
	rec = doRequest(t, h, http.MethodPut, "/api/config", map[string]any{"port": 9000})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("port change status = %d, want 400", rec.Code)
	}
}

func TestPutConfigPersistsNotificationSettings(t *testing.T) {
	srv := testServer(t, true)
	h := srv.routes()
	rec := doRequest(t, h, http.MethodPut, "/api/config", map[string]any{
		"notifications": map[string]any{
			"desktop_enabled": false,
			"muted": map[string]bool{
				"done": true, "waiting_input": false, "permission_required": false, "budget_exceeded": true,
			},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/config status = %d body=%s, want 200", rec.Code, rec.Body)
	}
	rec = doRequest(t, h, http.MethodPut, "/api/config", map[string]any{
		"notifications": map[string]any{"muted": map[string]bool{"permission_required": true}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("notification patch status = %d body=%s, want 200", rec.Code, rec.Body)
	}
	cfg, err := srv.configStore.ReadConfig()
	if err != nil {
		t.Fatalf("ReadConfig: %v", err)
	}
	if cfg.Notifications.DesktopEnabled || !cfg.Notifications.Muted["done"] || !cfg.Notifications.Muted["budget_exceeded"] || !cfg.Notifications.Muted["permission_required"] {
		t.Fatalf("notifications = %+v", cfg.Notifications)
	}
}

func TestConfigAppearanceSkinRoundTripAndCoreOmission(t *testing.T) {
	srv := testServer(t, true)
	h := srv.routes()

	rec := doRequest(t, h, http.MethodPut, "/api/config", map[string]any{
		"appearance_skin": config.AppearanceSkinSkyGrove,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT Sky & Grove status = %d body=%s, want 200", rec.Code, rec.Body)
	}
	rec = doGET(t, h, "/api/config")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET Sky & Grove status = %d body=%s, want 200", rec.Code, rec.Body)
	}
	var got configResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.AppearanceSkin != config.AppearanceSkinSkyGrove || got.AppearanceSkinWarning != "" {
		t.Fatalf("GET Sky & Grove = skin %q warning %q", got.AppearanceSkin, got.AppearanceSkinWarning)
	}
	// Omitting the optional field from a later partial update preserves it.
	rec = doRequest(t, h, http.MethodPut, "/api/config", map[string]any{"onboarding_complete": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT omitting appearance status = %d body=%s, want 200", rec.Code, rec.Body)
	}
	preserved, err := srv.configStore.ReadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if preserved.AppearanceSkin != config.AppearanceSkinSkyGrove {
		t.Fatalf("appearance after omitted partial update = %q, want %q", preserved.AppearanceSkin, config.AppearanceSkinSkyGrove)
	}

	// Studio is one more value on the same route (TS-03.R45).
	rec = doRequest(t, h, http.MethodPut, "/api/config", map[string]any{"appearance_skin": config.AppearanceSkinStudio})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT Studio status = %d body=%s, want 200", rec.Code, rec.Body)
	}
	rec = doGET(t, h, "/api/config")
	got = configResponse{}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.AppearanceSkin != config.AppearanceSkinStudio || got.AppearanceSkinWarning != "" {
		t.Fatalf("GET Studio = skin %q warning %q", got.AppearanceSkin, got.AppearanceSkinWarning)
	}

	// Boring Night is one more value on the same route (TS-03.R77).
	rec = doRequest(t, h, http.MethodPut, "/api/config", map[string]any{"appearance_skin": config.AppearanceSkinBoringNight})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT Boring Night status = %d body=%s, want 200", rec.Code, rec.Body)
	}
	rec = doGET(t, h, "/api/config")
	got = configResponse{}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.AppearanceSkin != config.AppearanceSkinBoringNight || got.AppearanceSkinWarning != "" {
		t.Fatalf("GET Boring Night = skin %q warning %q", got.AppearanceSkin, got.AppearanceSkinWarning)
	}

	rec = doRequest(t, h, http.MethodPut, "/api/config", map[string]any{"appearance_skin": ""})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT Core status = %d body=%s, want 200", rec.Code, rec.Body)
	}
	raw, err := os.ReadFile(filepath.Join(srv.configStore.Home(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc["appearance_skin"]; ok {
		t.Fatalf("Core PUT retained appearance_skin: %s", raw)
	}
}

func TestPutConfigRejectsUnsupportedAppearanceWithoutWriting(t *testing.T) {
	srv := testServer(t, true)
	path := filepath.Join(srv.configStore.Home(), "config.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	rec := doRequest(t, srv.routes(), http.MethodPut, "/api/config", map[string]any{
		"appearance_skin":     "forest-night",
		"onboarding_complete": true,
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT unsupported skin status = %d body=%s, want 400", rec.Code, rec.Body)
	}
	var body validationFailedBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Errors) != 1 || body.Errors[0].Field != "appearance_skin" {
		t.Fatalf("unsupported skin errors = %+v", body.Errors)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("invalid PUT changed config.json:\nbefore=%s\nafter=%s", before, after)
	}
}

func TestGetConfigAppearanceSkinWarnings(t *testing.T) {
	t.Run("unknown hand edit", func(t *testing.T) {
		srv := testServer(t, true)
		cfg, err := srv.configStore.ReadConfig()
		if err != nil {
			t.Fatal(err)
		}
		cfg.AppearanceSkin = "forest-night"
		if err := srv.configStore.WriteConfig(cfg); err != nil {
			t.Fatal(err)
		}

		rec := doGET(t, srv.routes(), "/api/config")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET status = %d body=%s, want 200", rec.Code, rec.Body)
		}
		var got configResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.AppearanceSkin != "forest-night" || got.AppearanceSkinWarning != "unsupported" {
			t.Fatalf("unknown hand edit = skin %q warning %q", got.AppearanceSkin, got.AppearanceSkinWarning)
		}
	})

	t.Run("corrupt config", func(t *testing.T) {
		srv := testServer(t, true)
		path := filepath.Join(srv.configStore.Home(), "config.json")
		if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}

		rec := doGET(t, srv.routes(), "/api/config")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET status = %d body=%s, want 200", rec.Code, rec.Body)
		}
		var got configResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.AppearanceSkin != "" || got.AppearanceSkinWarning != "config_unreadable" {
			t.Fatalf("corrupt config = skin %q warning %q", got.AppearanceSkin, got.AppearanceSkinWarning)
		}
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		if _, ok := doc["appearance_skin"]; ok {
			t.Fatalf("corrupt fallback returned a persisted skin: %s", rec.Body.Bytes())
		}
	})
}

func TestPutConfigWriteFailurePreservesAppearanceChoice(t *testing.T) {
	srv := testServer(t, true)
	cfg, err := srv.configStore.ReadConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.AppearanceSkin = config.AppearanceSkinSkyGrove
	if err := srv.configStore.WriteConfig(cfg); err != nil {
		t.Fatal(err)
	}
	srv.writeConfig = func(config.Config) error { return errors.New("injected write failure") }

	rec := doRequest(t, srv.routes(), http.MethodPut, "/api/config", map[string]any{"appearance_skin": ""})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("PUT with failed write status = %d body=%s, want 500", rec.Code, rec.Body)
	}
	got, err := srv.configStore.ReadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got.AppearanceSkin != config.AppearanceSkinSkyGrove {
		t.Fatalf("appearance after failed Core write = %q, want %q", got.AppearanceSkin, config.AppearanceSkinSkyGrove)
	}
}

// wantBackendSupportJSON is FS-09.A30's matrix spelled on the wire, independent
// of the adapter declarations and projection builder under test (INV §17).
const wantBackendSupportJSON = `{
	"claude-acp":    {"chat": {"available": true, "effort": true, "fast": true},  "terminal": {"available": true,  "effort": true,  "fast": false}},
	"codex-acp":     {"chat": {"available": true, "effort": true, "fast": true},  "terminal": {"available": false, "effort": false, "fast": false}},
	"opencode-acp":  {"chat": {"available": true, "effort": false, "fast": false}, "terminal": {"available": false, "effort": false, "fast": false}},
	"antigravity-acp": {"chat": {"available": true, "effort": false, "fast": false}, "terminal": {"available": false, "effort": false, "fast": false}}
}`

func assertBackendSupportJSON(t *testing.T, body []byte) {
	t.Helper()
	var raw struct {
		BackendSupport json.RawMessage `json:"backend_support"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	var got, want any
	if err := json.Unmarshal(raw.BackendSupport, &got); err != nil {
		t.Fatalf("backend_support = %s: %v", raw.BackendSupport, err)
	}
	if err := json.Unmarshal([]byte(wantBackendSupportJSON), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("backend_support = %s, want %s", raw.BackendSupport, wantBackendSupportJSON)
	}
}

// FS-09.A30 / TS-03.R47: every GET variant reports support for every registered
// type, independently of which backends are configured.
func TestGetBackendsReportsLaunchSupport(t *testing.T) {
	for name, file := range map[string]string{
		"empty catalog": `{"version":2,"backends":{}}`,
		"fallback":      `{"version":2}`,
		"missing":       "",
	} {
		t.Run(name, func(t *testing.T) {
			srv := testServer(t, false)
			if file != "" {
				if err := os.WriteFile(filepath.Join(srv.configStore.Home(), "backends.json"), []byte(file), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			rec := doGET(t, srv.routes(), "/api/backends")
			if rec.Code != http.StatusOK {
				t.Fatalf("GET /api/backends = %d body=%s", rec.Code, rec.Body)
			}
			assertBackendSupportJSON(t, rec.Body.Bytes())
		})
	}
}

// FS-09.A30 / TS-03.R47: an echoed backend_support gains no authority — it is
// neither persisted nor used for validation, and the catalog ETag covers only
// editable data.
func TestPutBackendsIgnoresEchoedLaunchSupport(t *testing.T) {
	srv := testServerWithOkCreds(t)
	h := srv.routes()
	body := validBackendsBody()
	body["backend_support"] = map[string]any{
		"opencode-acp": map[string]any{"chat": map[string]any{"available": true, "effort": true, "fast": true}},
	}
	rec := doBackendsPut(t, h, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/backends = %d body=%s", rec.Code, rec.Body)
	}
	assertBackendSupportJSON(t, rec.Body.Bytes())

	stored, err := os.ReadFile(filepath.Join(srv.configStore.Home(), "backends.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stored), "backend_support") {
		t.Fatalf("stored catalog persisted response-only metadata: %s", stored)
	}
	plain := testServerWithOkCreds(t)
	plainRec := doBackendsPut(t, plain.routes(), validBackendsBody())
	if got, want := rec.Header().Get("ETag"), plainRec.Header().Get("ETag"); got == "" || got != want {
		t.Fatalf("ETag with echoed support = %q, without = %q", got, want)
	}

	// An echoed claim of OpenCode effort support does not let an effort
	// declaration through validation (FS-09.R39).
	bad := map[string]any{
		"version": 2,
		"backend_support": map[string]any{
			"opencode-acp": map[string]any{"chat": map[string]any{"available": true, "effort": true}},
		},
		"backends": map[string]any{
			"oc": map[string]any{
				"name": "OpenCode", "type": "opencode-acp", "default": true, "default_model": "m",
				"models": map[string]any{"m": map[string]any{"name": "M", "model": "p/m", "efforts": []string{"high"}}},
			},
		},
	}
	if rec := doBackendsPut(t, h, bad); rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT with echoed support and OpenCode efforts = %d body=%s, want 400", rec.Code, rec.Body)
	}
}
