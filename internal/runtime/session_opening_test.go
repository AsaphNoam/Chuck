package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// A resume without native identity intentionally opens a new conversation.
// A refused Load must release the candidate and keep the original ID retryable.
func TestResumeOpeningPreservesNativeOperation(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	dir := t.TempDir()
	newDump := filepath.Join(dir, "new.json")
	loadDump := filepath.Join(dir, "load.json")
	spec.Env = append(spec.Env, "FAKEACP_NEW_DUMP="+newDump, "FAKEACP_LOAD_DUMP="+loadDump, "FAKEACP_LOAD_EMPTY=1")
	stop := func() { _ = c.Stop(context.Background(), spec.Agent.AgentID) }
	t.Cleanup(stop)

	h, err := c.Resume(t.Context(), spec, "")
	if err != nil {
		t.Fatal(err)
	}
	if h.SessionID != "fake-sess-1" {
		t.Fatalf("fresh Resume opened %q", h.SessionID)
	}
	if _, err := os.ReadFile(newDump); err != nil {
		t.Fatalf("fresh Resume did not send New: %v", err)
	}
	if _, err := os.Stat(loadDump); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fresh Resume sent Load: %v", err)
	}
	if err := c.Stop(t.Context(), h.AgentID); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(newDump); err != nil {
		t.Fatal(err)
	}

	history := recordHistory(c)
	spec.Generation = "g_retry"
	rejected := spec
	rejected.Generation = "g_rejected"
	rejected.Env = append(append([]string(nil), spec.Env...),
		`FAKEACP_LOAD_REJECT_DATA={"reason":"unavailable"}`)
	peer := c.command
	pidFile := filepath.Join(dir, "load.pid")
	c.SetCommand("/bin/sh", "-c", `printf '%s' "$$" > "$1" && exec "$2"`, "fakeacp-pid", pidFile, peer)
	if candidate, err := c.Resume(t.Context(), rejected, h.SessionID); err == nil || candidate != nil {
		t.Fatalf("refused Load returned candidate %v and error %v", candidate, err)
	}
	c.SetCommand(peer)
	checkLoad := func() {
		t.Helper()
		if _, err := os.Stat(newDump); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected New while resuming an existing session: %v", err)
		}
		raw, err := os.ReadFile(loadDump)
		if err != nil {
			t.Fatal(err)
		}
		var wire struct {
			SessionID string `json:"sessionId"`
			Cwd       string `json:"cwd"`
		}
		if err := json.Unmarshal(raw, &wire); err != nil {
			t.Fatal(err)
		}
		if wire.SessionID != h.SessionID || wire.Cwd != spec.Cwd {
			t.Fatalf("Load addressed the wrong session or cwd: %s", raw)
		}
	}
	checkLoad()
	rawPID, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(rawPID))
	if err != nil || pid <= 0 {
		t.Fatalf("invalid peer PID %q: %v", rawPID, err)
	}
	if err := syscall.Kill(-pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("refused Load left its process group %d: %v", pid, err)
	}
	if _, err := c.store.ReadRunning(h.AgentID); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("refused Load left a running row: %v", err)
	}
	if got := history(); len(got) != 0 {
		t.Fatalf("refused Load published history: %+v", got)
	}
	if err := os.Remove(loadDump); err != nil {
		t.Fatal(err)
	}

	retry, err := c.Resume(t.Context(), spec, h.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	checkLoad()
	row, err := c.store.ReadRunning(h.AgentID)
	if err != nil || retry.SessionID != h.SessionID || row.SessionID != h.SessionID ||
		row.Generation != spec.Generation || row.PID != retry.Pid {
		t.Fatalf("retry did not publish the loaded execution: handle %v, row %+v, error %v", retry, row, err)
	}
}
