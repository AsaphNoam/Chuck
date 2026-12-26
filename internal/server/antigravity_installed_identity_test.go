package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/runtime/terminal"
)

// An Installed Antigravity CLI updated after lifecycle preflight is refused at
// the final ACP child boundary with the typed executable error, and no child
// generation is recorded. A later start admits the file it then resolves
// (TS-04.R137, AGY-DISTRIBUTION-SOURCE-1).
func TestAntigravityInstalledStartRefusesLauncherChangedAfterPreflight(t *testing.T) {
	proof := runtime.AntigravityChatQualification{}
	srv, desktop, session := antigravityChatServer(t, map[string]string{}, proof)
	id := session.Agent.AgentID
	url := desktop.URL + "/api/sessions/" + id
	backends, err := srv.configStore.ReadBackends()
	if err != nil {
		t.Fatal(err)
	}
	agy := filepath.Join(strings.SplitN(backends.Backends["agy-fixture"].Env["PATH"], ":", 2)[0], "agy")
	original, err := os.ReadFile(agy)
	if err != nil {
		t.Fatal(err)
	}
	if response, body := post(t, url+"/stop", nil); response.StatusCode != http.StatusOK {
		t.Fatalf("stop: %d %s", response.StatusCode, body)
	}

	// The qualifier runs inside the start, after preflight resolved and
	// recorded the identity. Simulate an ordinary installed CLI update there.
	var once sync.Once
	srv.registry.Chat().SetAntigravityChatQualifier(func(path string, _, _ []string) runtime.AntigravityChatQualification {
		once.Do(func() {
			if err := os.WriteFile(path, append(append([]byte{}, original...), '\n'), 0o700); err != nil {
				t.Error(err)
			}
		})
		return runtime.AntigravityChatQualification{Contract: "fake-acp-chat-v1"}
	})
	response, body := post(t, url+"/resume", nil)
	if response.StatusCode == http.StatusOK || !strings.Contains(string(body), "changed after preflight") ||
		!strings.Contains(string(body), runtime.CodeProviderExecutableInvalid) {
		t.Fatalf("changed Installed launcher started: %d %s", response.StatusCode, body)
	}
	if row, err := srv.stateStore.ReadRunning(id); err == nil {
		t.Fatalf("refused start recorded a running generation: %+v", row)
	}

	// Restore on a fresh inode. macOS can kill a previously executed Mach-O
	// after an in-place rewrite even when its original signed bytes are back.
	restored := filepath.Join(filepath.Dir(agy), "agy-restored")
	if err := os.WriteFile(restored, original, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(restored, agy); err != nil {
		t.Fatal(err)
	}
	srv.registry.Chat().SetAntigravityChatQualifier(func(string, []string, []string) runtime.AntigravityChatQualification {
		return runtime.AntigravityChatQualification{Contract: "fake-acp-chat-v1"}
	})
	if response, body := post(t, url+"/resume", nil); response.StatusCode != http.StatusOK {
		t.Fatalf("resume after restore: %d %s", response.StatusCode, body)
	}
}

// A Switch whose source restoration meets an Installed launcher updated
// during the handoff cannot prove the frozen source identity. The restore
// start is refused at the child boundary and the source session stays
// recorded for recovery, rather than restoring a different executable.
func TestAntigravitySwitchRestoreRefusesLauncherChangedDuringHandoff(t *testing.T) {
	srv, desktop, chat := antigravityChatServer(t, map[string]string{}, runtime.AntigravityChatQualification{})
	id := chat.Agent.AgentID
	backends, err := srv.configStore.ReadBackends()
	if err != nil {
		t.Fatal(err)
	}
	agy := filepath.Join(strings.SplitN(backends.Backends["agy-fixture"].Env["PATH"], ":", 2)[0], "agy")
	original, err := os.ReadFile(agy)
	if err != nil {
		t.Fatal(err)
	}
	evidence := &serverTerminalEvidence{t: t, srv: srv}
	var receipts []terminal.Receipt
	for _, fingerprint := range []string{"fixture-executable", "replaced-at-teardown"} {
		evidence.fingerprint = func() string { return fingerprint }
		sel, _ := evidence.Selection("agy-fixture", "flash", "xterm")
		receipts = append(receipts, terminal.Receipt{Selection: sel, Operation: terminal.ChatToTerminal, SafeCleanup: true, ExactSourceRestore: true})
	}
	evidence.fingerprint = func() string {
		if _, err := srv.stateStore.ReadRunning(id); err != nil {
			return "replaced-at-teardown" // late target failure after source stop
		}
		return "fixture-executable"
	}
	evidence.receipts = receipts
	srv.setAntigravityTerminalEvidence(evidence)
	before, err := srv.stateStore.ReadRunning(id)
	if err != nil {
		t.Fatal(err)
	}
	var restores int
	srv.registry.Chat().SetAntigravityChatQualifier(func(path string, _, _ []string) runtime.AntigravityChatQualification {
		restores++
		if err := os.WriteFile(path, append(append([]byte{}, original...), '\n'), 0o700); err != nil {
			t.Error(err)
		}
		return runtime.AntigravityChatQualification{Contract: "fake-acp-chat-v1"}
	})
	response, body := post(t, desktop.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"interface": "terminal"})
	t.Logf("switch: %d %s (restore starts %d)", response.StatusCode, body, restores)
	if response.StatusCode == http.StatusOK {
		t.Fatalf("switch reported success: %s", body)
	}
	if row, err := srv.stateStore.ReadRunning(id); err == nil {
		t.Fatalf("a changed executable was restored as the admitted source: %+v (before %+v)", row, before)
	}
	snap, err := srv.stateStore.ReadSession(id)
	if err != nil || snap.LastSessionID != before.SessionID {
		t.Fatalf("source session not preserved for recovery: %+v %v", snap.LastSessionID, err)
	}
}

// An available Installed launcher whose bytes cannot be read at preflight has
// no verifiable identity. The start is refused at the final boundary instead
// of running with an empty recorded identity.
func TestAntigravityInstalledStartRefusesUnverifiableLauncher(t *testing.T) {
	srv, desktop, session := antigravityChatServer(t, map[string]string{}, runtime.AntigravityChatQualification{})
	id := session.Agent.AgentID
	url := desktop.URL + "/api/sessions/" + id
	backends, err := srv.configStore.ReadBackends()
	if err != nil {
		t.Fatal(err)
	}
	agy := filepath.Join(strings.SplitN(backends.Backends["agy-fixture"].Env["PATH"], ":", 2)[0], "agy")
	if response, body := post(t, url+"/stop", nil); response.StatusCode != http.StatusOK {
		t.Fatalf("stop: %d %s", response.StatusCode, body)
	}
	if err := os.Chmod(agy, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(agy, 0o700) })
	response, body := post(t, url+"/resume", nil)
	if response.StatusCode == http.StatusOK || !strings.Contains(string(body), runtime.CodeProviderExecutableInvalid) {
		t.Fatalf("unverifiable Installed launcher started: %d %s", response.StatusCode, body)
	}
	if row, err := srv.stateStore.ReadRunning(id); err == nil {
		t.Fatalf("refused start recorded a running generation: %+v", row)
	}
}
