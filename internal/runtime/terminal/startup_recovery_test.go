package terminal

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/index"
	rt "github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// bindingDriver runs the shipped xterm path with a test-owned durable
// binding step.
type bindingDriver struct {
	xtermDriver
	bind func(*Tab) error
}

func (d bindingDriver) StartTab(spec TabSpec) (*Tab, error) {
	spec.Bind = d.bind
	return d.xtermDriver.StartTab(spec)
}

// awaitMarker gives a child that was wrongly released time to execute while
// the binding step is still held.
func awaitMarker(marker string) {
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		if _, err := os.Stat(marker); err == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func markerAbsent(t *testing.T, marker string) {
	t.Helper()
	time.Sleep(200 * time.Millisecond) // a released child would have written by now
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("interactive child executed before its durable binding: %v", err)
	}
}

// AGY-TERMINAL-3: an ordinary xterm terminal waits for the same pre-execution
// ownership gate as Antigravity.
func TestSharedXtermRefusedBindingNeverRunsChild(t *testing.T) {
	f := newDriverFixture(t)
	spec, _ := antigravityTerminalFixture(t, f)
	spec.BackendType = "claude-acp"
	marker := filepath.Join(spec.Cwd, "fixture-exec")
	f.r.SetCommand("/bin/sh", "-c", `printf ran > "$1"; exec /bin/cat`, "fixture", marker)
	f.r.SetDriver(bindingDriver{bind: func(*Tab) error {
		awaitMarker(marker)
		return errors.New("fixture refuses the durable binding")
	}})
	if _, err := f.r.Start(t.Context(), spec); err == nil {
		t.Fatal("start succeeded despite a refused binding")
	}
	markerAbsent(t, marker)
	if _, err := f.store.ReadTerminalStart(spec.Agent.AgentID); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("refused binding kept its reservation: %v", err)
	}
}

// A host lost before binding leaves only an unadmitted reservation: its
// child never runs, so restart cleanup may treat the zero PID as unadmitted.
func TestSharedXtermLostHostBeforeBindingNeverRunsChild(t *testing.T) {
	f := newDriverFixture(t)
	spec, _ := antigravityTerminalFixture(t, f)
	spec.BackendType = "claude-acp"
	marker := filepath.Join(spec.Cwd, "fixture-exec")
	f.r.SetCommand("/bin/sh", "-c", `printf ran > "$1"; exec /bin/cat`, "fixture", marker)
	f.r.SetDriver(bindingDriver{bind: func(tab *Tab) error {
		if start, err := f.store.ReadTerminalStart(spec.Agent.AgentID); err != nil || start.PID != 0 {
			t.Errorf("binding was durable before the step that loses the host: %+v %v", start, err)
		}
		awaitMarker(marker)
		_ = tab.ptmx.Close() // the dashboard's PTY master disappears
		deadline := time.Now().Add(5 * time.Second)
		for !tab.reaped() && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if !tab.reaped() {
			t.Error("unadmitted child outlived its host")
		}
		return errors.New("host lost before binding")
	}})
	if _, err := f.r.Start(t.Context(), spec); err == nil {
		t.Fatal("start succeeded after losing its host")
	}
	markerAbsent(t, marker)
}

func persistentFixture(t *testing.T, f *driverFixture) (home string, ix *index.Indexer) {
	t.Helper()
	home, ix = t.TempDir(), index.New(f.store.DB())
	f.r.SetPersistence(home, func(home, agentID string, meta *rt.SessionMetaData) (rt.TranscriptWriter, error) {
		return transcript.Open(home, agentID, meta)
	}, ix)
	return home, ix
}

// AGY-TERMINAL-2: a Resume refused after its candidate metadata reached the
// archive leaves the committed snapshot authoritative, also on reindex and
// while view cleanup is still pending across restart.
func TestFailedTerminalResumeKeepsCommittedArchive(t *testing.T) {
	for _, closeFails := range []bool{false, true} {
		name := "cleanup succeeds"
		if closeFails {
			name = "view cleanup pending across restart"
		}
		t.Run(name, func(t *testing.T) {
			f := newDriverFixture(t)
			spec, root := antigravityTerminalFixture(t, f)
			home, ix := persistentFixture(t, f)
			apply := func() {
				if err := f.r.ApplyAntigravityEvent(spec.Agent.AgentID, spec.HookToken, root); err != nil {
					t.Error(err)
				}
			}
			f.r.SetDriver(startingPTY{after: apply})
			spec.SystemPrompt = "previous committed persona"
			if _, err := f.r.Start(t.Context(), spec); err != nil {
				t.Fatal(err)
			}
			if err := f.r.Stop(t.Context(), spec.Agent.AgentID); err != nil {
				t.Fatal(err)
			}
			before, err := f.store.ReadSession(spec.Agent.AgentID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.store.DB().Exec(`CREATE TRIGGER refuse_resume_running BEFORE INSERT ON running
				BEGIN SELECT RAISE(FAIL, 'fixture refuses the running row'); END;`); err != nil {
				t.Fatal(err)
			}
			closer := &closeObservingDriver{attempted: make(chan struct{}, 4)}
			closer.fail.Store(closeFails)
			f.r.SetDriver(startingPTY{after: apply, close: closer.CloseTab})
			spec.Generation, spec.HookToken = spec.Generation+"-resume", spec.HookToken+"-resume"
			root.Generation = spec.Generation
			spec.Driver = "xterm"
			spec.SystemPrompt = "candidate persona from a setup refresh"
			admitTerminal(&spec, f.r.antigravityEvidence, Resume)
			_, err = f.r.Resume(context.Background(), spec, before.LastSessionID)
			if err == nil {
				t.Fatal("Resume succeeded despite a refused running write")
			}
			if closeFails != errors.Is(err, rt.ErrTerminalCleanupPending) {
				t.Fatalf("cleanup outcome = %v", err)
			}
			check := func(stage string) {
				t.Helper()
				after, err := f.store.ReadSession(spec.Agent.AgentID)
				if err != nil || after.SystemPrompt != before.SystemPrompt || after.LastSessionID != before.LastSessionID {
					t.Fatalf("%s: committed archive replaced: %+v %v", stage, after, err)
				}
			}
			check("after failure")
			if err := ix.ReindexAgent(home, spec.Agent.AgentID); err != nil {
				t.Fatal(err)
			}
			check("after reindex")
			if !closeFails {
				return
			}
			start, err := f.store.ReadTerminalStart(spec.Agent.AgentID)
			if err != nil || start.Prior == nil || start.Reason == "" {
				t.Fatalf("pending cleanup lost its archive checkpoint or reason: %+v %v", start, err)
			}
			closer.fail.Store(false)
			restarted := New(f.store)
			restarted.SetDriver(startingPTY{close: closer.CloseTab})
			restarted.SetPersistence(home, func(home, agentID string, meta *rt.SessionMetaData) (rt.TranscriptWriter, error) {
				return transcript.Open(home, agentID, meta)
			}, ix)
			if err := restarted.Stop(context.Background(), spec.Agent.AgentID); err != nil {
				t.Fatal(err)
			}
			if _, err := f.store.ReadTerminalStart(spec.Agent.AgentID); !errors.Is(err, state.ErrNotFound) {
				t.Fatalf("restart Stop left ownership: %v", err)
			}
			if err := ix.ReindexAgent(home, spec.Agent.AgentID); err != nil {
				t.Fatal(err)
			}
			check("after restart repair")
		})
	}
}

// AGY-TERMINAL-4: execution re-resolves the claim's evidence and refuses an
// operation whose receipt or selection changed after admission.
func TestAntigravityTerminalExecutionRefusesChangedAdmission(t *testing.T) {
	cases := map[string]func(*fixtureEvidence){
		"receipt withdrawn": func(e *fixtureEvidence) { e.setReceipts() },
		"executable changed": func(e *fixtureEvidence) {
			e.mu.Lock()
			e.selection.Fingerprint = "replaced-executable"
			e.mu.Unlock()
		},
		// A receipt for the replacement still refuses: only the admitted
		// selection may execute (TS-06.R35).
		"executable changed under a matching receipt": func(e *fixtureEvidence) {
			e.mu.Lock()
			e.selection.Fingerprint = "replaced-executable"
			e.mu.Unlock()
			e.setReceipts(e.receipt(Launch))
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			f := newDriverFixture(t)
			spec, _, evidence := antigravityTerminalEvidence(t, f)
			marker := filepath.Join(spec.Cwd, "provider-ran")
			evidence.setCommand("/bin/sh", "-c", `printf ran > "$1"; exec /bin/cat`, "fixture", marker)
			change(evidence)
			if _, err := f.r.Start(t.Context(), spec); !errors.Is(err, rt.ErrTerminalUnavailable) {
				t.Fatalf("changed admission started: %v", err)
			}
			if _, err := f.store.ReadTerminalStart(spec.Agent.AgentID); !errors.Is(err, state.ErrNotFound) {
				t.Fatalf("refused admission reserved a start: %v", err)
			}
			markerAbsent(t, marker)
		})
	}
	t.Run("wrong operation", func(t *testing.T) {
		f := newDriverFixture(t)
		spec, _ := antigravityTerminalFixture(t, f)
		if _, err := f.r.Resume(t.Context(), spec, "saved-root"); !errors.Is(err, rt.ErrTerminalUnavailable) {
			t.Fatalf("Launch admission resumed: %v", err)
		}
	})
}

// AGY-TERMINAL-3: a CLI whose exec fails after admission (here a missing
// script interpreter) fails the start instead of publishing an exited view.
func TestXtermExecFailureAfterAdmissionFailsStart(t *testing.T) {
	f := newDriverFixture(t)
	spec, _ := antigravityTerminalFixture(t, f)
	spec.BackendType = "claude-acp"
	script := filepath.Join(t.TempDir(), "cli")
	if err := os.WriteFile(script, []byte("#!/nonexistent/interpreter\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	f.r.SetCommand(script)
	if _, err := f.r.Start(t.Context(), spec); err == nil || !strings.Contains(err.Error(), "exec") {
		t.Fatalf("failed exec started: %v", err)
	}
	if _, err := f.store.ReadRunning(spec.Agent.AgentID); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("failed exec published running ownership: %v", err)
	}
	if _, err := f.store.ReadTerminalStart(spec.Agent.AgentID); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("failed exec kept its reservation: %v", err)
	}
}

// AGY-TERMINAL-2: when the restoring transcript record also fails, the
// visible archive is already the committed one while cleanup stays pending.
func TestFailedArchiveRecordKeepsCommittedIndex(t *testing.T) {
	f := newDriverFixture(t)
	spec, root := antigravityTerminalFixture(t, f)
	home := t.TempDir()
	ix := index.New(f.store.DB())
	var refuse atomic.Bool
	f.r.SetPersistence(home, func(home, agentID string, meta *rt.SessionMetaData) (rt.TranscriptWriter, error) {
		if refuse.Load() && meta.SystemPrompt == "previous committed persona" {
			return nil, errors.New("fixture refuses the restoring record")
		}
		return transcript.Open(home, agentID, meta)
	}, ix)
	apply := func() {
		if err := f.r.ApplyAntigravityEvent(spec.Agent.AgentID, spec.HookToken, root); err != nil {
			t.Error(err)
		}
	}
	f.r.SetDriver(startingPTY{after: apply})
	spec.SystemPrompt = "previous committed persona"
	if _, err := f.r.Start(t.Context(), spec); err != nil {
		t.Fatal(err)
	}
	if err := f.r.Stop(t.Context(), spec.Agent.AgentID); err != nil {
		t.Fatal(err)
	}
	before, err := f.store.ReadSession(spec.Agent.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.DB().Exec(`CREATE TRIGGER refuse_running BEFORE INSERT ON running
		BEGIN SELECT RAISE(FAIL, 'fixture refuses the running row'); END;`); err != nil {
		t.Fatal(err)
	}
	refuse.Store(true)
	spec.Generation, spec.HookToken = spec.Generation+"-resume", spec.HookToken+"-resume"
	root.Generation = spec.Generation
	spec.SystemPrompt = "candidate persona"
	admitTerminal(&spec, f.r.antigravityEvidence, Resume)
	if _, err := f.r.Resume(context.Background(), spec, before.LastSessionID); !errors.Is(err, rt.ErrTerminalCleanupPending) {
		t.Fatalf("failed restore record did not keep cleanup pending: %v", err)
	}
	if after, err := f.store.ReadSession(spec.Agent.AgentID); err != nil || after.SystemPrompt != before.SystemPrompt {
		t.Fatalf("visible archive exposed the candidate: %+v %v", after, err)
	}
	refuse.Store(false)
	if err := f.r.Stop(context.Background(), spec.Agent.AgentID); err != nil {
		t.Fatal(err)
	}
	if err := ix.ReindexAgent(home, spec.Agent.AgentID); err != nil {
		t.Fatal(err)
	}
	if after, err := f.store.ReadSession(spec.Agent.AgentID); err != nil || after.SystemPrompt != before.SystemPrompt {
		t.Fatalf("Stop retry did not record the committed archive: %+v %v", after, err)
	}
}
