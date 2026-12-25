package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
	"github.com/AsaphNoam/Chuck/internal/config"
)

// FS-09.A60: run the saved-item API against an isolated stand-in executable.
// The replies model the baseline help and a candidate's structured catalog.
func TestAntigravitySetupRefresh(t *testing.T) {
	srv := testServer(t, false)
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv(providerexec.RuntimeRootEnv, "")
	systemDirs := providerexec.SystemDirs
	providerexec.SystemDirs = nil
	t.Cleanup(func() { providerexec.SystemDirs = systemDirs })
	const script = `#!/bin/sh
mode=$(cat "$FIXTURE/mode")
printf '%s\n' "$*" >> "$FIXTURE/calls"
if [ "$mode" = stderr ]; then
  case "$*" in
    *--help) exec >&2 ;;
    'models --json') printf 'diagnostic\n' >&2 ;;
  esac
fi
case "$*" in
  --version) printf '1.5.28\n' ;;
  --help)
    printf '  models  List models\n'
    if [ "$mode" != baseline ]; then printf '  login  Sign in\n'; fi ;;
  'login --help') printf '  --status  Check sign-in\n' ;;
  'login --status') if [ "$mode" = signed-out ]; then exit 1; fi ;;
  'models --help')
    if [ "$mode" != baseline ]; then printf '  --json  JSON output\n'; fi ;;
  'models --json')
    if [ "$mode" = timeout ]; then exec /bin/sleep 10; fi
    if [ "$mode" = race ]; then
      touch "$FIXTURE/waiting"
      until [ -e "$FIXTURE/release" ]; do sleep 0.02; done
    fi
    printf '{"models":[{"id":"native-pro"},{"id":"native-flash"},{"id":"native-flash"}]}\n' ;;
  *) exit 2 ;;
esac
`
	exe := filepath.Join(dir, "agy")
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	setMode := func(mode string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "mode"), []byte(mode), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	catalog := config.DefaultBackends()
	catalog.Backends["google-work"] = config.Backend{
		Type: "antigravity-acp", Name: "Work Google", DefaultModel: "custom-pro",
		Models: map[string]config.Model{
			"custom-pro": {Name: "Pinned Pro", Model: "native-pro", Env: map[string]string{"PATH": dir + ":/usr/bin:/bin", "FIXTURE": dir}, Efforts: []string{}},
		},
	}
	if err := srv.configStore.WriteBackends(catalog); err != nil {
		t.Fatal(err)
	}
	h := srv.routes()
	request := func(etag, body string) *httptest.ResponseRecorder {
		req := newLocalRequest(http.MethodPost, "/api/backends/google-work/refresh-provider", strings.NewReader(body))
		req.Header.Set("If-Match", etag)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	check := func(etag, body, readiness, detail, importStatus string) string {
		t.Helper()
		rec := request(etag, body)
		var res refreshProviderResponse
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &res) != nil ||
			res.Credentials == nil || res.Credentials.Status != readiness || res.Credentials.Detail != detail ||
			res.Runtime == nil || res.Runtime.BundleAvailable ||
			res.Catalog == nil || res.Catalog.Status != importStatus {
			t.Fatalf("refresh (%s) = %d %s", importStatus, rec.Code, rec.Body)
		}
		return rec.Header().Get("ETag")
	}
	_, etag := backendsBody(t, h)
	setMode("baseline")
	check(etag, "", "skipped", "status_check_unavailable", "unavailable")
	calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
	if bytes.Contains(calls, []byte("login --status")) || bytes.Contains(calls, []byte("models --json")) {
		t.Fatalf("baseline ran unadvertised commands: %s", calls)
	}
	setMode("signed-out")
	check(etag, "", "failed", "not_logged_in", "unavailable")
	setMode("candidate")
	if check(etag, `{"check_only":true}`, "ok", "", "disabled") != etag {
		t.Fatal("check-only changed the catalog ETag")
	}
	if calls, _ := os.ReadFile(filepath.Join(dir, "calls")); bytes.Contains(calls, []byte("models --json")) {
		t.Fatal("readiness ran model discovery")
	}
	imported := check(etag, "", "ok", "", "added")
	if imported == etag || check(imported, "", "ok", "", "unchanged") != imported {
		t.Fatal("model import did not advance exactly one catalog revision")
	}
	// agy 1.6.4 advertises login and its status flag on stderr (issue #11).
	setMode("stderr")
	check(imported, "", "ok", "", "unchanged")
	now, err := srv.configStore.ReadBackends()
	if err != nil {
		t.Fatal(err)
	}
	target, original := now.Backends["google-work"], catalog.Backends["google-work"]
	if target.Default || target.DefaultModel != original.DefaultModel || target.AutoSyncModels || len(target.Models) != 2 ||
		!reflect.DeepEqual(target.Models["custom-pro"], original.Models["custom-pro"]) ||
		target.Models["native-flash"].Model != "native-flash" ||
		!reflect.DeepEqual(target.Models["native-flash"].Env, original.Models["custom-pro"].Env) ||
		!reflect.DeepEqual(now.Backends["claude"], catalog.Backends["claude"]) {
		t.Fatalf("import changed selection or aliases: %+v", target)
	}
	setMode("race")
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- request(imported, "") }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "waiting")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("discovery did not reach its barrier")
		}
		time.Sleep(10 * time.Millisecond)
	}
	srv.catalogMu.Lock()
	target.Name = "Renamed while checking"
	now.Backends["google-work"] = target
	err = srv.configStore.WriteBackends(now)
	srv.catalogMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "release"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if rec := <-done; rec.Code != http.StatusConflict || errorCodeOf(t, rec.Body.Bytes()) != "backend_catalog_changed" {
		t.Fatalf("racing discovery = %d %s", rec.Code, rec.Body)
	}
	_, latest := backendsBody(t, h)
	setMode("timeout")
	if check(latest, "", "ok", "", "unavailable") != latest {
		t.Fatal("timed-out discovery changed the catalog")
	}
	if err := os.Remove(exe); err != nil {
		t.Fatal(err)
	}
	if check(latest, `{"check_only":true}`, "skipped", "cli_not_installed", "disabled") != latest {
		t.Fatal("missing executable changed the catalog")
	}
}
