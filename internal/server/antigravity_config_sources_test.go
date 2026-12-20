package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/backend/credcheck"
	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/configsource"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

const agyPreviewBody = `{"backend_id":"agy-fixture","provider":"antigravity","mode":"linked","root":"auto","claims":["setup"]}`
const agySourceURL = "/api/config-sources/agy-fixture"

type agyConfigFixture struct {
	server          *Server
	home, root, cwd string
}

func agyConfigServer(t *testing.T) agyConfigFixture {
	t.Helper()
	home := canonicalPath(t, t.TempDir())
	t.Setenv("HOME", home)
	s := testServer(t, true)
	s.credCheck = func(context.Context, config.Backend, config.Model, map[string]string) credcheck.CredResult {
		return credcheck.CredResult{Status: "ok"}
	}
	t.Cleanup(func() { s.registry.Shutdown(context.Background()) })
	cwd := canonicalPath(t, t.TempDir())
	root := filepath.Join(home, ".gemini", "antigravity-cli")
	agyFixtureWrite(t, filepath.Join(root, "settings.json"), `{"model":"Fixture native display label","env":{"private-key-sentinel":"private-value-sentinel"}}`)
	agyFixtureWrite(t, filepath.Join(home, ".gemini", "config", "hooks.json"), `{"fixture":"personal-only-sentinel"}`)
	agyFixtureWrite(t, filepath.Join(cwd, ".agents", "hooks.json"), `{"fixture":"workspace-wins-sentinel","model":"private-project-model-sentinel"}`)
	if err := s.configStore.WriteProject("agy-project", config.Project{Title: "Antigravity project", Cwd: cwd, FollowUpToken: "fixture-project-identity"}); err != nil {
		t.Fatal(err)
	}
	skip := false
	if err := s.configStore.WriteRole("impl", config.Role{Title: "Fixture", SystemPrompt: "Use the fixture project.", SkipPermissions: &skip}); err != nil {
		t.Fatal(err)
	}
	catalog, err := s.configStore.ReadBackends()
	if err != nil {
		t.Fatal(err)
	}
	catalog.Backends["agy-fixture"] = config.Backend{
		Name: "Antigravity fixture", Type: "antigravity-acp", DefaultModel: "catalog-alias",
		Models: map[string]config.Model{
			"catalog-alias":  {Name: "Catalog model", Model: "fixture-catalog-id"},
			"override-alias": {Name: "Override model", Model: "fixture-override-id"},
		},
	}
	if err := s.configStore.WriteBackends(catalog); err != nil {
		t.Fatal(err)
	}
	return agyConfigFixture{s, home, root, cwd}
}

func agyFixtureWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func agyAPI(t *testing.T, h http.Handler, method, url, body string, want int) *httptest.ResponseRecorder {
	t.Helper()
	rec := doJSON(t, h, method, url, body)
	if rec.Code != want || strings.Contains(rec.Body.String(), "sentinel") || strings.Contains(rec.Body.String(), "Fixture native display label") {
		t.Fatalf("%s %s = %d, want %d: %s", method, url, rec.Code, want, rec.Body)
	}
	return rec
}

func agyPreview(t *testing.T, h http.Handler, body string) previewResponse {
	t.Helper()
	rec := agyAPI(t, h, http.MethodPost, "/api/config-sources/preview", body, http.StatusOK)
	var preview previewResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil || preview.PreviewToken == "" {
		t.Fatalf("preview: %v, %s", err, rec.Body)
	}
	return preview
}

func agyConnectBody(token string) string {
	return `{"operation":"connect","preview_token":"` + token + `"}`
}

func agyConnect(t *testing.T, h http.Handler, token string) configSourceBindingView {
	t.Helper()
	rec := agyAPI(t, h, http.MethodPut, agySourceURL, agyConnectBody(token), http.StatusOK)
	var view configSourceBindingView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil || view.Revision == "" {
		t.Fatalf("connect response: %s (%v)", rec.Body, err)
	}
	return view
}

func agyAssertCode(t *testing.T, rec *httptest.ResponseRecorder, want string) {
	t.Helper()
	var env struct{ Error runtime.APIError }
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.Error.Code != want {
		t.Fatalf("wanted %s: %s (%v)", want, rec.Body, err)
	}
}

// FS-08.A15, TS-07.R21: consent targets an incarnation; only the manifest
// changes and failed writes leave the previous authority and token intact.
func TestAntigravityConfigConsentAndCatalogOwnership(t *testing.T) {
	f := agyConfigServer(t)
	h := f.server.routes()
	settings := filepath.Join(f.root, "settings.json")
	original, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte("private-malformed-sentinel"), 0o600); err != nil {
		t.Fatal(err)
	}
	agyAPI(t, h, http.MethodGet, "/api/config-sources", "", 200)
	agyAPI(t, h, http.MethodPost, "/api/config-sources/preview", strings.ReplaceAll(agyPreviewBody, "agy-fixture", "draft"), 409)
	agyAPI(t, h, http.MethodPost, "/api/config-sources/preview", agyPreviewBody, 422)
	if err := os.WriteFile(settings, original, 0o600); err != nil {
		t.Fatal(err)
	}
	preview := agyPreview(t, h, agyPreviewBody)
	sources, err := f.server.readConfigSources()
	if err != nil || len(sources.Sources) != 0 {
		t.Fatalf("preview connected: %+v %v", sources, err)
	}
	agyAssertCode(t, agyAPI(t, h, http.MethodPut, "/api/config-sources/claude", agyConnectBody(preview.PreviewToken), 409), runtime.CodeApprovalRequired)
	agyAPI(t, h, http.MethodPut, agySourceURL, strings.TrimSuffix(agyConnectBody(preview.PreviewToken), "}")+`,"enable_model_sync":true}`, 400)
	agyFixtureWrite(t, filepath.Join(f.home, ".gemini", "config", "mcp_config.json"), `{"mcpServers":{"private-server-sentinel":{"headers":{"key":"private-header-sentinel"}}}}`)
	agyAssertCode(t, agyAPI(t, h, http.MethodPut, agySourceURL, agyConnectBody(preview.PreviewToken), 409), runtime.CodeSourceChanged)
	preview = agyPreview(t, h, agyPreviewBody)

	catalog, err := f.server.configStore.ReadBackends()
	if err != nil {
		t.Fatal(err)
	}
	preimage, _ := json.Marshal(catalog)
	item := catalog.Backends["agy-fixture"]
	delete(catalog.Backends, "agy-fixture")
	if rec := doBackendsPut(t, h, catalog); rec.Code != 200 {
		t.Fatal(rec.Body)
	}
	catalog.Backends["agy-fixture"] = item
	if rec := doBackendsPut(t, h, catalog); rec.Code != 200 {
		t.Fatal(rec.Body)
	}
	agyAssertCode(t, agyAPI(t, h, http.MethodPut, agySourceURL, agyConnectBody(preview.PreviewToken), 409), runtime.CodeApprovalRequired)
	preview = agyPreview(t, h, agyPreviewBody)
	if err := os.Chmod(f.server.configStore.Home(), 0o500); err != nil {
		t.Fatal(err)
	}
	failure := doJSON(t, h, http.MethodPut, agySourceURL, agyConnectBody(preview.PreviewToken))
	if err := os.Chmod(f.server.configStore.Home(), 0o700); err != nil {
		t.Fatal(err)
	}
	if failure.Code != 500 {
		t.Fatalf("manifest write in read-only fixture = %d %s", failure.Code, failure.Body)
	}
	sources, err = f.server.readConfigSources()
	if err != nil || len(sources.Sources) != 0 {
		t.Fatalf("failed connection persisted authority: %+v %v", sources, err)
	}
	first := agyConnect(t, h, preview.PreviewToken)
	agyAPI(t, h, http.MethodPut, agySourceURL, agyConnectBody(preview.PreviewToken), 409)
	latest := agyConnect(t, h, agyPreview(t, h, agyPreviewBody).PreviewToken)
	if latest.Revision == first.Revision {
		t.Fatal("identical source reapproval reused the binding revision")
	}
	postimage, _ := f.server.configStore.ReadBackends()
	got, _ := json.Marshal(postimage)
	if !bytes.Equal(preimage, got) {
		t.Fatal("source operations changed the catalog")
	}
	if data, err := os.ReadFile(settings); err != nil || !bytes.Equal(data, original) {
		t.Fatalf("source operations changed the native file: %v", err)
	}
	paired := f.server.remoteRoutes(testDomain, testWhoIs(map[string]string{"100.64.0.2:5000": "fixture-phone"}))
	token := pairTestDevice(t, f.server, "fixture-phone", "fixture-phone")
	rec := httptest.NewRecorder()
	paired.ServeHTTP(rec, phoneRequest(http.MethodGet, "/api/config-sources", "", token))
	if rec.Code < 400 || strings.Contains(rec.Body.String(), "sentinel") {
		t.Fatalf("source projection reached paired phone: %d %s", rec.Code, rec.Body)
	}
	agyAssertCode(t, agyAPI(t, h, http.MethodPost, "/api/sessions", `{"backend":"agy-fixture","project":"agy-project","role":"impl"}`, 422), runtime.CodeSourceInvalid)
}

func TestAntigravityConfigHeldPreviewRejectsRecreatedTarget(t *testing.T) {
	f := agyConfigServer(t)
	entered, release := make(chan struct{}), make(chan struct{})
	resolver := configsource.NewAntigravityResolver(f.home, func(ctx context.Context, cwd string) string {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return "fixture-project-trust"
	})
	f.server.sourceMgr = configsource.NewManager(f.server.configStore, map[string]configsource.Resolver{configsource.ProviderAntigravity: resolver}, nil)
	h := f.server.routes()
	body := strings.TrimSuffix(agyPreviewBody, "}") + `,"project":"agy-project"}`
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() { result <- doJSON(t, h, http.MethodPost, "/api/config-sources/preview", body) }()
	select {
	case <-entered:
	case <-time.After(4 * time.Second):
		t.Fatal("preview did not reach scoped reader")
	}
	catalog, err := f.server.configStore.ReadBackends()
	if err != nil {
		t.Fatal(err)
	}
	delete(catalog.Backends, "agy-fixture")
	if rec := doBackendsPut(t, h, catalog); rec.Code != 200 {
		t.Fatal(rec.Body)
	}
	agyAPI(t, h, http.MethodPost, "/api/backends", `{"backend_id":"agy-fixture","type":"antigravity-acp","name":"Replacement"}`, 201)
	close(release)
	select {
	case rec := <-result:
		agyAssertCode(t, rec, runtime.CodeApprovalRequired)
		if strings.Contains(rec.Body.String(), "preview_token") {
			t.Fatal("retired preview minted consent")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("retired preview did not return")
	}
	agyConnect(t, h, agyPreview(t, h, agyPreviewBody).PreviewToken)
}

func TestAntigravityConfigConcurrentConsentAndOverride(t *testing.T) {
	f := agyConfigServer(t)
	f.server.antigravityConfigEvidence = &antigravityConfigEvidence{
		modelDelivery: func(_ config.Backend, model string) bool { return model == "fixture-override-id" },
	}
	h := f.server.routes()
	bound := agyConnect(t, h, agyPreview(t, h, agyPreviewBody).PreviewToken)
	frozen, _ := f.server.readConfigSources()
	token := agyPreview(t, h, agyPreviewBody).PreviewToken
	syncStart := make(chan struct{})
	connect, override := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
	go func() {
		<-syncStart
		connect <- doJSON(t, h, http.MethodPut, agySourceURL, agyConnectBody(token))
	}()
	go func() {
		<-syncStart
		override <- doJSON(t, h, http.MethodPut, agySourceURL,
			`{"operation":"set_model_override","binding_revision":"`+bound.Revision+`","model":"fixture-override-id"}`)
	}()
	close(syncStart)
	conn, edit := <-connect, <-override
	if (conn.Code != 200 || edit.Code != 409) && (conn.Code != 409 || edit.Code != 200) {
		t.Fatalf("concurrent mutations: Connect=%d Apply=%d", conn.Code, edit.Code)
	}
	stored, err := f.server.readConfigSources()
	if err != nil {
		t.Fatal(err)
	}
	binding := stored.Sources["agy-fixture"]
	if binding.Revision == bound.Revision || (binding.Approval == frozen.Sources["agy-fixture"].Approval) != (edit.Code == 200) ||
		(binding.Overrides.Model != nil) != (edit.Code == 200) {
		t.Fatalf("manifest mixed two writers: %+v", binding)
	}
	agyAPI(t, h, http.MethodPut, agySourceURL, agyConnectBody(token), 409)
}

func TestAntigravityConfigProofRefusals(t *testing.T) {
	f := agyConfigServer(t)
	binary, wire, _ := f.withFakeACP(t)
	h := f.server.routes()
	bound := agyConnect(t, h, agyPreview(t, h, agyPreviewBody).PreviewToken)
	live := agyLaunch(t, h, bound.Revision, "")
	original, err := f.server.stateStore.ReadRunning(live.Agent.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	url := "/api/sessions/" + live.Agent.AgentID
	raw, err := os.ReadFile(wire)
	if err != nil {
		t.Fatal(err)
	}
	for _, selector := range []string{"HOME", "AGY_CONFIG_DIR"} {
		f.updateBackend(t, func(be *config.Backend) { be.Env[selector] = canonicalPath(t, t.TempDir()) })
		agyAssertCode(t, agyAPI(t, h, http.MethodPost, url+"/switch-runtime", `{"model":"override-alias"}`, 422), runtime.CodeSourceInvalid)
		f.updateBackend(t, func(be *config.Backend) { delete(be.Env, selector) })
	}
	replacement := binary + ".original"
	if err := os.Rename(binary, replacement); err != nil {
		t.Fatal(err)
	}
	agyFixtureWrite(t, binary, "#!/bin/sh\nexit 97\n")
	if err := os.Chmod(binary, 0o700); err != nil {
		t.Fatal(err)
	}
	agyAssertCode(t, agyAPI(t, h, http.MethodPost, url+"/switch-runtime", `{"model":"override-alias"}`, 422), runtime.CodeSourceInvalid)
	if err := os.Rename(replacement, binary); err != nil {
		t.Fatal(err)
	}
	current, err := f.server.stateStore.ReadRunning(live.Agent.AgentID)
	if err != nil || current.Generation != original.Generation || current.PID != original.PID {
		t.Fatalf("refused Switch tore down source: %+v %v", current, err)
	}
	if after, err := os.ReadFile(wire); err != nil || !bytes.Equal(raw, after) {
		t.Fatalf("preflight refusal started a candidate: %v", err)
	}
	agyAPI(t, h, http.MethodPost, url+"/switch-runtime", `{"model":"override-alias"}`, 200)
	agyAssertFrozen(t, f.server, live.Agent.AgentID, "fixture-override-id", "fixture-override-id")
	agyAPI(t, h, http.MethodPost, url+"/stop", "", 200)

	source := filepath.Join(f.root, "settings.json")
	agyFixtureWrite(t, source, `{"model":"Unavailable label"}`)
	agyAssertCode(t, agyAPI(t, h, http.MethodPost, "/api/sessions", agyLaunchBody(bound.Revision, ""), 422), runtime.CodeSourceInvalid)
	agyFixtureWrite(t, source, `{"model":"Fixture native display label"}`)
	qualify := f.server.antigravityConfigEvidence.qualify
	f.server.antigravityConfigEvidence.qualify = func(input antigravityConfigInput) (antigravityConfigRoute, bool) {
		route, ok := qualify(input)
		route.Labels["Fixture native display label"] = []string{"fixture-native-id", "another-id"}
		return route, ok
	}
	agyAssertCode(t, agyAPI(t, h, http.MethodPost, "/api/sessions", agyLaunchBody(bound.Revision, ""), 422), runtime.CodeSourceInvalid)
	f.server.antigravityConfigEvidence.qualify = qualify
	f.updateBackend(t, func(be *config.Backend) { be.Env["FAKEACP_UNREPORTED_OPTION"] = "model" })
	agyAssertCode(t, agyAPI(t, h, http.MethodPost, "/api/sessions", agyLaunchBody(bound.Revision, ""), 422), runtime.CodeSourceInvalid)
	f.updateBackend(t, func(be *config.Backend) {
		delete(be.Env, "FAKEACP_UNREPORTED_OPTION")
		be.Env["FAKEACP_AGY_CONFIG_MODEL"] = "unmatched-default"
	})
	agyAssertCode(t, agyAPI(t, h, http.MethodPost, "/api/sessions", agyLaunchBody(bound.Revision, ""), 422), runtime.CodeSourceInvalid)
	for _, unset := range []string{`{}`, `{"model":""}`} {
		agyFixtureWrite(t, source, unset)
		fresh := agyLaunch(t, h, bound.Revision, "")
		agyAssertFrozen(t, f.server, fresh.Agent.AgentID, "", "unmatched-default")
		agyAPI(t, h, http.MethodPost, "/api/sessions/"+fresh.Agent.AgentID+"/stop", "", 200)
	}
	agyFixtureWrite(t, filepath.Join(f.cwd, ".agents", "mcp_config.json"), `{"mcpServers":{"chuck-messaging":{"url":"private-sentinel"}}}`)
	agyAssertCode(t, agyAPI(t, h, http.MethodPost, "/api/sessions", agyLaunchBody(bound.Revision, ""), 409), runtime.CodeSourceConflict)
}

func TestAntigravityConfigAdmittedAbruptExitRetainsArchive(t *testing.T) {
	f := agyConfigServer(t)
	f.withFakeACP(t)
	closed := make(chan struct{})
	f.server.registry.SetPersistence(f.server.configStore.Home(), func(home, id string, meta *runtime.SessionMetaData) (runtime.TranscriptWriter, error) {
		writer, err := transcript.Open(home, id, meta)
		if err != nil {
			return nil, err
		}
		return &agyCloseWriter{Writer: writer, closed: closed}, nil
	}, f.server.indexer)
	f.updateBackend(t, func(be *config.Backend) { be.Env["FAKEACP_SCENARIO"] = "crash_midturn" })
	h := f.server.routes()
	bound := agyConnect(t, h, agyPreview(t, h, agyPreviewBody).PreviewToken)
	launched := agyLaunch(t, h, bound.Revision, "")
	id := launched.Agent.AgentID
	agyAPI(t, h, http.MethodPost, "/api/sessions/"+id+"/prompt", `{"text":"exercise detached fixture output"}`, 202)
	waitFor(t, func() bool {
		_, err := f.server.stateStore.ReadRunning(id)
		f.server.hookMu.Lock()
		_, registered := f.server.hookTokens[id]
		f.server.hookMu.Unlock()
		return errors.Is(err, state.ErrNotFound) && f.server.registry.Generation(id) == "" && !registered
	})
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("exited chat did not close its transcript")
	}
	agyAssertFrozen(t, f.server, id, "", "fixture-native-id")
}

type agyCloseWriter struct {
	*transcript.Writer
	closed chan struct{}
}

func (w *agyCloseWriter) Close() error {
	err := w.Writer.Close()
	close(w.closed)
	return err
}

func (f agyConfigFixture) withFakeACP(t *testing.T) (binary, wire, configCalls string) {
	t.Helper()
	binary = filepath.Join(f.home, "bin", "agy")
	data, err := os.ReadFile(buildFakeACP(t))
	if err != nil {
		t.Fatal(err)
	}
	agyFixtureWrite(t, binary, string(data))
	if err := os.Chmod(binary, 0o700); err != nil {
		t.Fatal(err)
	}
	wire, configCalls = filepath.Join(f.home, "wire"), filepath.Join(f.home, "calls")
	f.updateBackend(t, func(be *config.Backend) {
		be.Env = map[string]string{
			"PATH": filepath.Dir(binary) + ":/usr/bin:/bin", "FAKEACP_ANTIGRAVITY": "1",
			"FAKEACP_LOAD_EMPTY": "1", "FAKEACP_CAPS": "1",
			"FAKEACP_AGY_CONFIG_TRACE": wire, "FAKEACP_CONFIG_LOG": configCalls, "FAKEACP_AGY_CONFIG_TRUST_CWD": f.cwd,
		}
	})
	resolver := configsource.NewAntigravityResolver(f.home, func(_ context.Context, cwd string) string {
		if cwd == f.cwd {
			return "fixture-route-cwd"
		}
		return ""
	})
	f.server.sourceMgr = configsource.NewManager(f.server.configStore, map[string]configsource.Resolver{configsource.ProviderAntigravity: resolver}, nil)
	digest := sha256.Sum256(data)
	f.server.antigravityConfigEvidence = &antigravityConfigEvidence{
		modelDelivery: func(_ config.Backend, id string) bool {
			return id == "fixture-catalog-id" || id == "fixture-override-id"
		},
		qualify: func(input antigravityConfigInput) (antigravityConfigRoute, bool) {
			if input.Path != binary || input.PersonalRoot != f.root || !filepath.IsAbs(input.Cwd) ||
				(input.Operation != "launch" && input.Operation != "resume") ||
				len(input.Args) < 2 || !slices.Equal(input.Args[:2], []string{"acp", "--process-per-session"}) ||
				childEnvValue(input.Env, "AGY_CONFIG_DIR") != "" ||
				(input.TrustedProject != (input.Cwd == f.cwd)) {
				return antigravityConfigRoute{}, false
			}
			for i := 2; i < len(input.Args); i += 2 {
				if i+1 >= len(input.Args) || input.Args[i] != "--add-dir" ||
					!strings.HasPrefix(input.Args[i+1], f.server.configStore.Home()+string(os.PathSeparator)) {
					return antigravityConfigRoute{}, false
				}
			}
			content, err := os.ReadFile(input.Path)
			return antigravityConfigRoute{Labels: map[string][]string{"Fixture native display label": {"fixture-native-id"}}},
				err == nil && sha256.Sum256(content) == digest
		},
	}
	return binary, wire, configCalls
}

func (f agyConfigFixture) updateBackend(t *testing.T, update func(*config.Backend)) {
	t.Helper()
	catalog, err := f.server.configStore.ReadBackends()
	if err != nil {
		t.Fatal(err)
	}
	be := catalog.Backends["agy-fixture"]
	update(&be)
	catalog.Backends["agy-fixture"] = be
	if err := f.server.configStore.WriteBackends(catalog); err != nil {
		t.Fatal(err)
	}
}

func agyOverride(t *testing.T, h http.Handler, revision, value string, want int) configSourceBindingView {
	t.Helper()
	rec := agyAPI(t, h, http.MethodPut, agySourceURL, `{"operation":"set_model_override","binding_revision":"`+revision+`","model":`+value+`}`, want)
	var view configSourceBindingView
	if want == 200 && json.Unmarshal(rec.Body.Bytes(), &view) != nil {
		t.Fatal(rec.Body)
	}
	return view
}

func agyLaunchBody(revision, selection string) string {
	return `{"name":"Config fixture","backend":"agy-fixture","project":"agy-project","role":"impl","config_source_revision":"` + revision + `"` + selection + `}`
}

func agyLaunch(t *testing.T, h http.Handler, revision, selection string) sessionResponse {
	t.Helper()
	rec := agyAPI(t, h, http.MethodPost, "/api/sessions", agyLaunchBody(revision, selection), 201)
	var response sessionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || response.Running == nil {
		t.Fatalf("launch response: %s (%v)", rec.Body, err)
	}
	return response
}

func agyAssertFrozen(t *testing.T, s *Server, id, sent, confirmed string) state.SessionSnapshot {
	t.Helper()
	snap, err := s.stateStore.ReadSession(id)
	if err != nil || snap.ExecutionContract == nil || snap.ExecutionContract.Setup.Antigravity == nil ||
		snap.ExecutionContract.ProviderModelID() != sent || snap.ExecutionContract.Setup.Antigravity.ConfirmedModel != confirmed {
		t.Fatalf("frozen model sent=%q confirmed=%q: %+v (%v)", sent, confirmed, snap.ExecutionContract, err)
	}
	return snap
}

// FS-08.A15, TS-04.R136: observe ACP's own effective model, the actual
// setup request, and the durable selection across Stop and ordinary Resume.
func TestAntigravityConfigBoundModelLifecycle(t *testing.T) {
	f := agyConfigServer(t)
	_, wire, calls := f.withFakeACP(t)
	h := f.server.routes()
	bound := agyConnect(t, h, agyPreview(t, h, agyPreviewBody).PreviewToken)
	fresh := agyLaunch(t, h, bound.Revision, "")
	id := fresh.Agent.AgentID
	url := "/api/sessions/" + id
	before := agyAssertFrozen(t, f.server, id, "", "fixture-native-id")
	if got, err := os.ReadFile(wire); err != nil || !bytes.Contains(got, []byte(`"hooks":"workspace-wins-sentinel"`)) ||
		bytes.Contains(got, []byte(`"configOptions"`)) || strings.Count(string(got), "chuck-messaging") != 1 {
		t.Fatalf("inherited startup wire = %s (%v)", got, err)
	}
	if _, err := os.Stat(calls); !os.IsNotExist(err) {
		t.Fatalf("inherited startup selected a model: %v", err)
	}
	agyAPI(t, h, http.MethodPost, url+"/stop", "", 200)
	updated := agyOverride(t, h, bound.Revision, `"fixture-override-id"`, 200)
	agyOverride(t, h, bound.Revision, "null", 409)
	if updated.Revision == bound.Revision {
		t.Fatal("override reused its revision")
	}
	f.server.sourceMgr.HydrateBindings(context.Background(), nil)
	agyAPI(t, h, http.MethodPost, url+"/resume", "", 200)
	after := agyAssertFrozen(t, f.server, id, "", "fixture-native-id")
	if after.ExecutionContract.Setup.Antigravity.Approval != before.ExecutionContract.Setup.Antigravity.Approval ||
		after.LastSessionID != before.LastSessionID {
		t.Fatal("ordinary Resume changed approval or conversation")
	}
	agyAPI(t, h, http.MethodPost, url+"/stop", "", 200)
	f.updateBackend(t, func(be *config.Backend) { be.Env["FAKEACP_AGY_CONFIG_LOAD_DEFAULT"] = "1" })
	agyAssertCode(t, agyAPI(t, h, http.MethodPost, url+"/resume", "", 422), runtime.CodeSourceInvalid)
	agyAssertFrozen(t, f.server, id, "", "fixture-native-id")
	f.updateBackend(t, func(be *config.Backend) { delete(be.Env, "FAKEACP_AGY_CONFIG_LOAD_DEFAULT") })
	explicit := agyLaunch(t, h, updated.Revision, `,"model":"catalog-alias"`)
	agyAssertFrozen(t, f.server, explicit.Agent.AgentID, "fixture-catalog-id", "fixture-catalog-id")
	override := agyLaunch(t, h, updated.Revision, "")
	agyAssertFrozen(t, f.server, override.Agent.AgentID, "fixture-override-id", "fixture-override-id")
	got, err := os.ReadFile(calls)
	if err != nil || strings.Count(string(got), "\n") != 2 ||
		!strings.Contains(string(got), `"value":"fixture-catalog-id"`) || !strings.Contains(string(got), `"value":"fixture-override-id"`) {
		t.Fatalf("explicit/override ACP model writes = %s (%v)", got, err)
	}
	reset := agyOverride(t, h, updated.Revision, "null", 200)
	agyAssertCode(t, agyAPI(t, h, http.MethodPost, "/api/sessions", agyLaunchBody(updated.Revision, ""), 409), runtime.CodeApprovalRequired)
	reapproved := agyConnect(t, h, agyPreview(t, h, agyPreviewBody).PreviewToken)
	agyAssertCode(t, agyAPI(t, h, http.MethodPost, url+"/resume", "", 409), runtime.CodeApprovalRequired)
	project, _ := f.server.configStore.ReadProject("agy-project")
	project.Cwd = canonicalPath(t, t.TempDir())
	if err := f.server.configStore.WriteProject("agy-project", project); err != nil {
		t.Fatal(err)
	}
	agyAPI(t, h, http.MethodPost, url+"/resume", `{"config_refresh":true}`, 200)
	refreshed := agyAssertFrozen(t, f.server, id, "", "fixture-native-id")
	if reset.Revision == reapproved.Revision || refreshed.Cwd != f.cwd ||
		refreshed.ExecutionContract.Setup.Antigravity.Approval == before.ExecutionContract.Setup.Antigravity.Approval {
		t.Fatal("latest setup did not replace approval at the saved cwd")
	}
	freshElsewhere := agyLaunch(t, h, reapproved.Revision, "")
	agyAssertFrozen(t, f.server, freshElsewhere.Agent.AgentID, "", "fixture-native-id")
	trace, err := os.ReadFile(wire)
	lines := strings.Split(strings.TrimSpace(string(trace)), "\n")
	if err != nil || !strings.Contains(lines[len(lines)-1], `"hooks":"personal-only-sentinel"`) {
		t.Fatalf("new project cwd did not use personal-only setup: %v", err)
	}
}

// A late proof loss can reap an ACP candidate without admitting its setup,
// emitting a persisted session boundary, or allowing a first turn.
func TestAntigravityConfigStartupRevokedBeforeAdmission(t *testing.T) {
	f := agyConfigServer(t)
	f.withFakeACP(t)
	h := f.server.routes()
	bound := agyConnect(t, h, agyPreview(t, h, agyPreviewBody).PreviewToken)
	hold, reached := filepath.Join(f.home, "release"), filepath.Join(f.home, "received-new")
	f.updateBackend(t, func(be *config.Backend) {
		be.Env["FAKEACP_NEW_HOLD_FILE"] = hold
		be.Env["FAKEACP_NEW_RAW_DUMP"] = reached
	})
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() { result <- doJSON(t, h, http.MethodPost, "/api/sessions", agyLaunchBody(bound.Revision, "")) }()
	waitFor(t, func() bool { _, err := os.Stat(reached); return err == nil })
	agyAPI(t, h, http.MethodDelete, agySourceURL, "", 204)
	agyFixtureWrite(t, hold, "")
	select {
	case rec := <-result:
		if rec.Code != 409 {
			t.Fatalf("revoked startup = %d %s", rec.Code, rec.Body)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("revoked startup did not finish")
	}
	if _, err := f.server.stateStore.ReadAgent("config-fixture"); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("failed launch left its identity: %v", err)
	}
	if got := agyAPI(t, h, http.MethodGet, "/api/sessions", "", 200); strings.TrimSpace(got.Body.String()) != "[]" {
		t.Fatalf("failed launch left visible state: %s", got.Body)
	}
}
