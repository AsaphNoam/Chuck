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
  'login --status')
    if [ "$mode" = signed-out ]; then exit 1; fi
    if [ "$mode" = unknown ]; then exit 2; fi ;;
  'models --help')
    if [ "$mode" = baseline ]; then printf 'Usage of agy:\nFlags:\n  --help  Show help\n'; exit 0; fi
    printf 'Usage: agy models [flags]\n\nList available models\n\nFlags:\n'
    if [ "$mode" = aligned-json ]; then
      printf '  -h, --help   Show help\n      --json   JSON output\n'
      exit 0
    fi
    printf '  -h      Show help\n  --help  Show help\n'
    case "$mode" in
      plain|unknown|mixed|header|compact-header|progress-row|duplicate|empty|oversized|bad-utf8|too-many|failed-plain) ;;
      wrapped-json) printf '  --filter  Match names or IDs\n            in the results\n  --json    JSON output\n' ;;
      *) printf '  --json  JSON output\n' ;;
    esac ;;
  'models --json')
    case "$mode" in
      failed-json|wrapped-json|aligned-json) printf 'unknown flag\n' >&2; exit 1 ;;
    esac
    if [ "$mode" = ambiguous-json ]; then printf '{"models":[{"id":"one","id":"two"}]}\n'; exit 0; fi
    if [ "$mode" = timeout ]; then exec /bin/sleep 10; fi
    if [ "$mode" = race ]; then
      touch "$FIXTURE/waiting"
      until [ -e "$FIXTURE/release" ]; do sleep 0.02; done
    fi
    printf '{"models":[{"id":"native-pro"},{"id":"native-flash"},{"id":"native-flash"}]}\n' ;;
  models)
    printf 'loading\tMisleading model name\n' >&2
    case "$mode" in
      empty) exit 0 ;;
      header) printf 'ID\tDisplay name\n' ;;
      compact-header) printf 'ModelID\tDisplayName\n' ;;
      progress-row) printf 'Loading...\tFetching available models (1/3)\n' ;;
      mixed) printf 'partial\tValid first row\nretry later\n'; exit 0 ;;
      duplicate) printf 'same\tFirst\r\nsame\tSecond\r\n'; exit 0 ;;
      oversized) printf 'huge\t%65536s\n' Name; exit 0 ;;
      bad-utf8) printf 'bad\t\377\n'; exit 0 ;;
      too-many) awk 'BEGIN { for (i=0;i<257;i++) print "same\tSame name" }'; exit 0 ;;
      failed-plain) printf 'unavailable\tPlausible row\n'; exit 1 ;;
    esac
    printf 'gemini-4-neon-high\tGemini Neon (High)\ngemini-4-hydrogen-medium\tGemini Hydrogen (Medium)\nclaude-opus-5-5-high\tClaude Opus 5.5 (High)\n' ;;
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
			res.Runtime == nil ||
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
	// Issue #13: successful model help with only help flags selects the plain
	// command. Verify argv separately from the durable catalog.
	resetCalls := func() {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "calls"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	resetCalls()
	setMode("plain")
	plainETag := check(imported, "", "ok", "", "added")
	calls, err = os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil || string(calls) != "--version\n--help\nlogin --help\nlogin --status\n--help\nmodels --help\nmodels\n" {
		t.Fatalf("plain listing commands = %q, %v", calls, err)
	}
	// Drop the first reply's representation and read through the ordinary API.
	plain, readETag := backendsBody(t, h)
	if readETag != plainETag {
		t.Fatal("ordinary catalog read did not see the saved import")
	}
	now, err = srv.configStore.ReadBackends()
	if err != nil {
		t.Fatal(err)
	}
	target = now.Backends["google-work"]
	if len(target.Models) != 5 {
		t.Fatalf("unexpected catalog after plain import: %s", plain["backends"])
	}
	for _, id := range []string{"gemini-4-neon-high", "gemini-4-hydrogen-medium", "claude-opus-5-5-high"} {
		if model := target.Models[id]; model.Name != id || model.Model != id ||
			!reflect.DeepEqual(model.Env, original.Models["custom-pro"].Env) || len(model.Efforts) != 0 {
			t.Fatalf("unexpected imported model %s: %+v", id, model)
		}
	}
	setMode("unknown")
	check(plainETag, "", "skipped", "status_check_unavailable", "unchanged")
	for _, mode := range []string{"mixed", "header", "compact-header", "progress-row", "duplicate", "empty", "oversized", "bad-utf8", "too-many", "failed-plain", "failed-json", "ambiguous-json", "wrapped-json", "aligned-json"} {
		t.Run(mode, func(t *testing.T) {
			resetCalls()
			setMode(mode)
			if check(plainETag, "", "ok", "", "unavailable") != plainETag {
				t.Fatal("invalid listing changed the catalog")
			}
			calls, err := os.ReadFile(filepath.Join(dir, "calls"))
			want := "\nmodels\n"
			if strings.HasSuffix(mode, "-json") {
				want = "\nmodels --json\n"
			}
			if err != nil || !bytes.HasSuffix(calls, []byte(want)) || (strings.HasSuffix(mode, "-json") && bytes.Contains(calls, []byte("\nmodels\n"))) {
				t.Fatalf("listing selection = %q, %v", calls, err)
			}
		})
	}
	holdListing := func(etag string) <-chan *httptest.ResponseRecorder {
		t.Helper()
		os.Remove(filepath.Join(dir, "waiting"))
		os.Remove(filepath.Join(dir, "release"))
		setMode("race")
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- request(etag, "") }()
		deadline := time.Now().Add(5 * time.Second)
		for {
			if _, err := os.Stat(filepath.Join(dir, "waiting")); err == nil {
				return done
			}
			if time.Now().After(deadline) {
				t.Fatal("discovery did not reach its barrier")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	expectConflict := func(done <-chan *httptest.ResponseRecorder) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "release"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if rec := <-done; rec.Code != http.StatusConflict || errorCodeOf(t, rec.Body.Bytes()) != "backend_catalog_changed" {
			t.Fatalf("racing discovery = %d %s", rec.Code, rec.Body)
		}
	}
	done := holdListing(plainETag)
	srv.catalogMu.Lock()
	target.Name = "Renamed while checking"
	now.Backends["google-work"] = target
	err = srv.configStore.WriteBackends(now)
	srv.catalogMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	expectConflict(done)
	_, latest := backendsBody(t, h)

	// Delete and restore identical catalog bytes through the real writer. The
	// catalog ETag repeats, but the original import cannot touch the new item.
	done = holdListing(latest)
	put := func(etag string) string {
		t.Helper()
		body, err := json.Marshal(now)
		if err != nil {
			t.Fatal(err)
		}
		req := newLocalRequest(http.MethodPut, "/api/backends", bytes.NewReader(body))
		req.Header.Set("If-Match", etag)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("catalog PUT = %d %s", rec.Code, rec.Body)
		}
		return rec.Header().Get("ETag")
	}
	delete(now.Backends, "google-work")
	deleted := put(latest)
	now.Backends["google-work"] = target
	if restored := put(deleted); restored != latest {
		t.Fatalf("restore ETag = %q, want %q", restored, latest)
	}
	expectConflict(done)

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
