package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
)

func taskChatServer(t *testing.T, env map[string]string) (*Server, *httptest.Server, string) {
	t.Helper()
	return taskChatServerFor(t, "", env)
}

func taskChatServerFor(t *testing.T, backend string, env map[string]string) (*Server, *httptest.Server, string) {
	t.Helper()
	fake := buildFakeACP(t)
	t.Setenv("FAKEACP_SCENARIO", "task_flow")
	for k, v := range env {
		t.Setenv(k, v)
	}
	srv := testServer(t, true)
	srv.registry.Chat().SetCommand(fake)
	if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Tmp", Cwd: t.TempDir()}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "be helpful"}); err != nil {
		t.Fatalf("WriteRole: %v", err)
	}
	ts := httptest.NewServer(srv.routes())
	t.Cleanup(ts.Close)
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })
	resp, raw := post(t, ts.URL+"/api/sessions", map[string]string{"role": "impl", "project": "tmpproj", "backend": backend})
	var launched sessionResponse
	if resp.StatusCode != http.StatusCreated || json.Unmarshal(raw, &launched) != nil || launched.Agent.AgentID == "" {
		t.Fatalf("launch = %d %s", resp.StatusCode, raw)
	}
	id := launched.Agent.AgentID
	if resp, body := post(t, ts.URL+"/api/sessions/"+id+"/prompt", map[string]string{"text": "serve"}); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("prompt status = %d: %s", resp.StatusCode, body)
	}
	// The reply acknowledges admission. Wait for the main turn to end
	// while leaving its background task available to the caller.
	waitFor(t, func() bool {
		return slices.ContainsFunc(readEvents(t, srv, id), func(event runtime.Event) bool {
			return event.Type == runtime.EvTurnEnd
		})
	})
	return srv, ts, id
}

// TS-03.R44: 202 only after the runtime accepts; stale → 404; no negotiated
// control → 422 background_task_control_unavailable; refusal → retryable 409.
func TestBackgroundTaskStopRoute(t *testing.T) {
	srv, ts, id := taskChatServer(t, map[string]string{"FAKEACP_CAPS": "1"})
	update, err := srv.stateMgr.Touch(id)
	if err != nil || !update.RuntimeCapabilities.BackgroundTaskStop {
		t.Fatalf("runtime_capabilities = %+v err %v", update.RuntimeCapabilities, err)
	}
	stop := func(body map[string]string) (int, string) {
		resp, raw := post(t, ts.URL+"/api/sessions/"+id+"/background-task-stop", body)
		return resp.StatusCode, string(raw)
	}
	if code, body := stop(map[string]string{}); code != http.StatusUnprocessableEntity {
		t.Fatalf("missing task_id = %d %s", code, body)
	}
	if code, body := stop(map[string]string{"task_id": "task_1"}); code != http.StatusAccepted {
		t.Fatalf("stop = %d %s", code, body)
	}
	if code, body := stop(map[string]string{"task_id": "task_1"}); code != http.StatusNotFound {
		t.Fatalf("stale stop = %d %s", code, body)
	}
}

func TestBackgroundTaskStopRouteWithoutControl(t *testing.T) {
	_, ts, id := taskChatServer(t, nil)
	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/background-task-stop", map[string]string{"task_id": "task_1"})
	if resp.StatusCode != http.StatusUnprocessableEntity || apiErrorCode(t, body) != "background_task_control_unavailable" ||
		strings.Contains(string(body), "reason") || strings.Contains(string(body), "Update Codex") {
		t.Fatalf("stop without control = %d %s", resp.StatusCode, body)
	}
}

func TestBackgroundTaskStopRouteRefusalIsRetryable(t *testing.T) {
	_, ts, id := taskChatServer(t, map[string]string{"FAKEACP_CAPS": "1", "FAKEACP_TASK_STOP": "refuse"})
	for i := 0; i < 2; i++ {
		resp, body := post(t, ts.URL+"/api/sessions/"+id+"/background-task-stop", map[string]string{"task_id": "task_1"})
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("refused stop %d = %d %s", i, resp.StatusCode, body)
		}
	}
}

func TestBackgroundTaskMethodRefusalWithdrawsOnlyTheLiveStop(t *testing.T) {
	mode := filepath.Join(t.TempDir(), "stop-mode")
	writeMode := func(value string) {
		t.Helper()
		if err := os.WriteFile(mode, []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeMode("unsupported-codex-cli")
	srv, ts, id := taskChatServerFor(t, "codex", map[string]string{"FAKEACP_CAPS": "1", "FAKEACP_TASK_STOP_MODE_FILE": mode})
	stop := func() {
		t.Helper()
		resp, body := post(t, ts.URL+"/api/sessions/"+id+"/background-task-stop", map[string]string{"task_id": "task_1"})
		if resp.StatusCode != http.StatusUnprocessableEntity || apiErrorCode(t, body) != "background_task_control_unavailable" {
			t.Fatalf("unsupported stop = %d %s", resp.StatusCode, body)
		}
		var result struct{ Error runtime.APIError }
		if err := json.Unmarshal(body, &result); err != nil || result.Error.Details["reason"] != "codex_cli_method_unsupported" ||
			!strings.Contains(result.Error.Message, "Update Codex") || !strings.Contains(result.Error.Message, "next start") ||
			strings.Contains(result.Error.Message, "private diagnostic") {
			t.Fatalf("unsupported stop guidance = %s", body)
		}
	}
	stop()
	update, err := srv.stateMgr.Touch(id)
	if err != nil || update.RuntimeCapabilities.BackgroundTaskStop || !update.RuntimeCapabilities.BackgroundTasks {
		t.Fatalf("runtime_capabilities = %+v err %v", update.RuntimeCapabilities, err)
	}
	if wire, _ := json.Marshal(update.RuntimeCapabilities); !strings.Contains(string(wire), `"background_task_stop_refusal":"codex_cli_method_unsupported"`) {
		t.Fatalf("refusal projection = %s", wire)
	}
	writeMode("accepted")
	stop()
	if resp, body := post(t, ts.URL+"/api/sessions/"+id+"/stop", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("stop session = %d %s", resp.StatusCode, body)
	}
	if resp, body := post(t, ts.URL+"/api/sessions/"+id+"/resume", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("resume session = %d %s", resp.StatusCode, body)
	}
	update, err = srv.stateMgr.Touch(id)
	if err != nil || !update.RuntimeCapabilities.BackgroundTaskStop {
		t.Fatalf("replacement capabilities = %+v err %v", update.RuntimeCapabilities, err)
	}
	if wire, _ := json.Marshal(update.RuntimeCapabilities); strings.Contains(string(wire), "background_task_stop_refusal") {
		t.Fatalf("replacement retained refusal = %s", wire)
	}
}
