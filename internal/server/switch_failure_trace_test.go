package server

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

func TestSwitchCancellationBeforeSourceTeardown(t *testing.T) {
	for _, owner := range []string{"client", "server"} {
		t.Run(owner, func(t *testing.T) {
			t.Setenv("CODEX_HOME", t.TempDir())
			srv, ts := switchTestServer(t)
			id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
			before, err := srv.stateStore.ReadRunning(id)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if owner == "client" {
				cancel()
			} else {
				srv.beginShutdown()
			}
			req := newLocalRequest(http.MethodPost, "/api/sessions/"+id+"/switch-runtime",
				strings.NewReader(`{"backend":"codex","model":"gpt-5.5"}`)).WithContext(ctx)
			rec := httptest.NewRecorder()
			srv.routes().ServeHTTP(rec, req)
			if rec.Code != http.StatusConflict || apiErrorCode(t, rec.Body.Bytes()) != runtime.CodeConflict {
				t.Fatalf("canceled switch = %d: %s", rec.Code, rec.Body)
			}
			if run, err := srv.stateStore.ReadRunning(id); err != nil || run.Generation != before.Generation ||
				run.PID != before.PID || run.SessionID != before.SessionID || srv.registry.Generation(id) != before.Generation {
				t.Fatalf("canceled switch disturbed the source: before=%+v after=%+v err=%v", before, run, err)
			}
		})
	}
}

// UR-2026-11-21 J7: the browser went away mid-switch (Claude → Codex) and the
// request context's cancellation aborted the target start after the old
// runtime had stopped, so the switch rolled back and answered 500 with no log
// line. Once the switch has begun tearing down the source it must finish
// independently of the client (FS-01.R13/R26).
func TestSwitchCompletesAfterClientDisconnect(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	srv, ts := switchTestServer(t)
	closing, release, closed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	releaseSource := sync.OnceFunc(func() { close(release) })
	defer releaseSource()
	var source sync.Once
	srv.registry.SetPersistence(srv.configStore.Home(), func(home, id string, meta *runtime.SessionMetaData) (runtime.TranscriptWriter, error) {
		w, err := transcript.Open(home, id, meta)
		if err != nil {
			return nil, err
		}
		var writer runtime.TranscriptWriter = w
		source.Do(func() { writer = stopQuotaSlowCloseWriter{w, closing, release, closed} })
		return writer, nil
	}, srv.indexer)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req := newLocalRequest(http.MethodPost, "/api/sessions/"+id+"/switch-runtime",
		strings.NewReader(`{"backend":"codex","model":"gpt-5.5"}`)).WithContext(ctx)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		srv.routes().ServeHTTP(rec, req)
		close(done)
	}()
	defer func() {
		releaseSource()
		<-done
	}()
	select {
	case <-closing:
		cancel()
		releaseSource()
	case <-time.After(10 * time.Second):
		t.Fatal("switch did not reach source journal close")
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("switch did not settle after client disconnect")
	}

	if rec.Code != http.StatusOK {
		t.Fatalf("switch after disconnect = %d: %s", rec.Code, rec.Body.String())
	}
	if a, err := srv.stateStore.ReadAgent(id); err != nil || a.Backend != "codex" || a.Model != "gpt-5.5" {
		t.Fatalf("identity = %+v, %v; want codex/gpt-5.5", a, err)
	}
	if run, err := srv.stateStore.ReadRunning(id); err != nil || srv.registry.Generation(id) != run.Generation {
		t.Fatalf("target runtime not running: %+v, %v", run, err)
	}
}

type switchMarkerFailureWriter struct{ runtime.TranscriptWriter }

func (w switchMarkerFailureWriter) Append(ev runtime.Event) error {
	if ev.Type == runtime.EvBackendSwitch {
		return errors.New("fixture switch marker append failure")
	}
	return w.TranscriptWriter.Append(ev)
}

func TestSwitchMarkerFailureKeepsTargetRegistration(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	srv, ts := switchTestServer(t)
	srv.registry.SetPersistence(srv.configStore.Home(), func(home, id string, meta *runtime.SessionMetaData) (runtime.TranscriptWriter, error) {
		w, err := transcript.Open(home, id, meta)
		if err != nil {
			return nil, err
		}
		return switchMarkerFailureWriter{w}, nil
	}, srv.indexer)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	previous := srv.registry.Generation(id)
	oldToken := readMessagingToken(t, srv, id)
	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"backend": "codex", "model": "gpt-5.5"})
	if resp.StatusCode != http.StatusInternalServerError || !strings.Contains(string(body), "Refresh before taking another action") {
		t.Fatalf("failed marker response = %d: %s", resp.StatusCode, body)
	}
	row, err := srv.stateStore.ReadRunning(id)
	if err != nil || row.Generation == "" || row.Generation == previous || row.Generation != srv.registry.Generation(id) {
		t.Fatalf("failed marker displaced the target runtime: %+v, %v", row, err)
	}
	agent, err := srv.stateStore.ReadAgent(id)
	if err != nil || agent.Backend != "codex" || agent.Model != "gpt-5.5" {
		t.Fatalf("failed marker displaced the target identity: %+v, %v", agent, err)
	}
	if _, active := srv.messaging.Lookup(oldToken); active {
		t.Fatal("source access survived cutover")
	}
	if got, active := srv.messaging.Lookup(readMessagingToken(t, srv, id)); !active || got != id {
		t.Fatalf("target access after marker failure = %q, %v", got, active)
	}
}

// A switch that fails after stopping the source leaves one bounded Chuck log
// record naming the agent, the operation and the typed reason (INV 22), for
// both the rolled-back and the unrecoverable outcome.
func TestSwitchFailureIsLogged(t *testing.T) {
	for _, tc := range []struct {
		name, code    string
		breakRollback bool
	}{
		{"rolled back", runtime.CodeSwitchFailedRolledBack, false},
		{"rollback failed", runtime.CodeSwitchFailed, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The fake chat peer restores the exact requested native ID (TS-04.R135).
			t.Setenv("FAKEACP_LOAD_EMPTY", "1")
			srv, ts := switchTestServer(t)
			id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
			var logs bytes.Buffer
			var mu sync.Mutex
			srv.log = slog.New(slog.NewJSONHandler(&lockedWriter{w: &logs, mu: &mu}, nil))
			srv.terminal.SetCommand("/nonexistent/chuck-no-such-binary")
			if tc.breakRollback {
				installAppliedIdentityFailure(t, srv, "NEW.interface = 'chat'")
			}

			resp, body := post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"interface": "terminal"})
			if resp.StatusCode != http.StatusInternalServerError || apiErrorCode(t, body) != tc.code {
				t.Fatalf("switch = %d: %s", resp.StatusCode, body)
			}
			mu.Lock()
			out := logs.String()
			mu.Unlock()
			var line string
			for _, l := range strings.Split(out, "\n") {
				if strings.Contains(l, `"operation":"switch-runtime"`) {
					line = l
				}
			}
			if line == "" || !strings.Contains(line, `"agent_id":"`+id+`"`) || !strings.Contains(line, `"code":"`+tc.code+`"`) ||
				!strings.Contains(line, `"reason":"`) {
				t.Fatalf("no correlated switch failure record; logs:\n%s", out)
			}
		})
	}
}
