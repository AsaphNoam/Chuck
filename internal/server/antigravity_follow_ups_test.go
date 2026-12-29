package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

type antigravityFollowUpFixture struct {
	antigravityHistoryFixture
	agent string
	route atomic.Uint32
}

const (
	fixtureFresh uint32 = 1 << iota
	fixtureNative
)

func newAntigravityFollowUpFixture(t *testing.T) *antigravityFollowUpFixture {
	t.Helper()
	f := &antigravityFollowUpFixture{antigravityHistoryFixture: newAntigravityHistoryFixture(t, state.AntigravityHistoryRoutes{Binding: "history-only"})}
	f.srv.registry.Chat().SetAntigravitySidecarQualifier(f.qualifySidecar)
	f.agent = f.launch(t).Agent.AgentID
	f.prompt(t, f.agent, "earlier idea: retry indefinitely")
	f.prompt(t, f.agent, "latest correction: three attempts")
	return f
}

func (f *antigravityFollowUpFixture) qualifySidecar(sel runtime.AntigravitySidecarSelection, route string) runtime.AntigravitySidecarQualification {
	routes := f.route.Load()
	if sel.Executable != f.executable || sel.ExecutorIdentity == "" || sel.ModelID != "native-pro" ||
		sel.Interface != "acp" || sel.ProtocolVersion != 1 || sel.ProviderSource != "detected" ||
		(route == "native" && routes&fixtureNative == 0) || (route == "fresh" && routes&fixtureFresh == 0) {
		return runtime.AntigravitySidecarQualification{}
	}
	return runtime.AntigravitySidecarQualification{Receipt: route + "-fixture", Scope: "isolated-fixture-account",
		ProviderRoute: "fixture-provider", ConfigIdentity: "isolated-fixture-config", Profile: "read-only-excerpts-v1"}
}

func (f *antigravityFollowUpFixture) sidecarMode(t *testing.T, mode string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, "sidecar-mode"), []byte(mode), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *antigravityFollowUpFixture) capture(t *testing.T, request string) state.FollowUp {
	t.Helper()
	code, raw := sendJSON(t, f.srv.routes(), http.MethodPost, "/api/follow-ups", map[string]any{
		"request_id": request, "origin_agent_id": f.agent, "input": "Revisit the retry policy.",
	})
	if code != http.StatusCreated {
		t.Fatalf("capture = %d %s", code, raw)
	}
	return decodeFollowUp(t, raw)
}

type antigravitySidecarWireFrame struct {
	Method string
	Params struct {
		SessionID    string            `json:"sessionId"`
		AllocationID string            `json:"allocationId"`
		Cwd          string            `json:"cwd"`
		MCP          []json.RawMessage `json:"mcpServers"`
		Prompt       []struct{ Text string }
		Meta         struct {
			Sidecar struct {
				AllocationID string `json:"allocationId"`
				Route        string `json:"route"`
			} `json:"chuckSidecar"`
		} `json:"_meta"`
	}
}

func (f *antigravityFollowUpFixture) wire(t *testing.T) []antigravitySidecarWireFrame {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.dir, "wire"))
	if err != nil {
		t.Fatal(err)
	}
	var frames []antigravitySidecarWireFrame
	for _, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
		var frame antigravitySidecarWireFrame
		if err := json.Unmarshal(line, &frame); err != nil {
			t.Fatalf("fixture wire: %v", err)
		}
		frames = append(frames, frame)
	}
	return frames
}

func sidecarFrameCounts(t *testing.T, frames []antigravitySidecarWireFrame) ([]string, int) {
	t.Helper()
	var routes []string
	prompts := 0
	for _, frame := range frames {
		switch frame.Method {
		case "session/new", "session/fork":
			q := frame.Params.Meta.Sidecar
			if q.AllocationID == "" || frame.Params.MCP == nil || len(frame.Params.MCP) != 0 ||
				!strings.HasPrefix(filepath.Base(frame.Params.Cwd), "chuck-agy-sidecar-") {
				t.Fatalf("unrestricted or unreserved allocation frame: %+v", frame)
			}
			routes = append(routes, q.Route)
		case "session/prompt":
			if strings.HasPrefix(frame.Params.SessionID, "sidecar-") {
				prompts++
			}
		}
	}
	return routes, prompts
}

func waitAntigravityFollowUp(t *testing.T, f *antigravityFollowUpFixture, item state.FollowUp) state.FollowUp {
	t.Helper()
	return waitFollowUp(t, f.srv, item.ItemID, func(g state.FollowUp) bool {
		return g.Generation.State == "completed" || g.Generation.State == "failed"
	})
}

func TestAntigravityFollowUpRouteAdmission(t *testing.T) {
	f := newAntigravityFollowUpFixture(t)
	before, _ := f.srv.stateStore.ReadRunning(f.agent)
	eventsBefore := readEvents(t, f.srv, f.agent)
	for _, tc := range []struct {
		name, mode, result string
		qualify            uint32
		routes             []string
		prompts            int
		staysOwed          bool
	}{
		{name: "neither"},
		{name: "fresh only", qualify: fixtureFresh, routes: []string{"fresh"}, prompts: 1, result: "fresh"},
		{name: "native only", qualify: fixtureNative, routes: []string{"native"}, prompts: 1, result: "native"},
		{name: "both prefer native", qualify: fixtureFresh | fixtureNative, routes: []string{"native"}, prompts: 1, result: "native"},
		{name: "refused native without fresh qualification", mode: "refuse-native", qualify: fixtureNative, routes: []string{"native"}},
		{name: "refused native with fresh qualification", mode: "refuse-native", qualify: fixtureNative | fixtureFresh, routes: []string{"native", "fresh"}, prompts: 1, result: "fresh"},
		{name: "unconfirmed native prompt", mode: "unconfirmed-native-terminal", qualify: fixtureNative | fixtureFresh, routes: []string{"native"}, prompts: 1},
		{name: "latest correction withheld in child", mode: "missing-correction", qualify: fixtureFresh | fixtureNative, routes: []string{"native", "fresh"}, prompts: 1, result: "fresh"},
		{name: "tool tail withheld under identical prose", mode: "missing-tool-tail", qualify: fixtureNative, routes: []string{"native"}},
		{name: "dependent native lifetime", mode: "dependent-child", qualify: fixtureNative, routes: []string{"native"}},
		{name: "account wrong before allocation", mode: "scope-mismatch", qualify: fixtureFresh},
		{name: "account rebound at session", mode: "scope-mismatch-_chuck/sidecarInspect", qualify: fixtureFresh, routes: []string{"fresh"}},
		{name: "wrong readback", mode: "wrong-model", qualify: fixtureFresh, routes: []string{"fresh"}},
		{name: "missing readback", mode: "missing-model", qualify: fixtureFresh, routes: []string{"fresh"}},
		{name: "unechoed model setup", mode: "no-model-ack", qualify: fixtureFresh, routes: []string{"fresh"}},
		{name: "spoofed retrieval", mode: "tool", qualify: fixtureFresh, routes: []string{"fresh"}, prompts: 1},
		{name: "ordinary tool permission", mode: "permission", qualify: fixtureFresh, routes: []string{"fresh"}, prompts: 1},
		{name: "source ID echo", mode: "echo-source", qualify: fixtureFresh | fixtureNative, routes: []string{"native"}, staysOwed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.route.Store(tc.qualify)
			if tc.qualify == 0 {
				f.srv.registry.Chat().SetAntigravitySidecarQualifier(nil)
				defer f.srv.registry.Chat().SetAntigravitySidecarQualifier(f.qualifySidecar)
			}
			f.sidecarMode(t, tc.mode)
			offset := len(f.wire(t))
			done := waitAntigravityFollowUp(t, f, f.capture(t, tc.name))
			frames := f.wire(t)[offset:]
			routes, prompts := sidecarFrameCounts(t, frames)
			if !slices.Equal(routes, tc.routes) || prompts != tc.prompts {
				methods := make([]string, 0, len(frames))
				for _, frame := range frames {
					methods = append(methods, frame.Method)
				}
				t.Fatalf("routes/prompts = %v/%d, want %v/%d; methods = %v, item = %+v", routes, prompts, tc.routes, tc.prompts, methods, done)
			}
			if tc.result != "" {
				provenance := done.Generation.Provenance
				if done.Generation.State != "completed" || done.Generation.Route != tc.result || done.Title != "Use three attempts" || done.Revision != 2 ||
					provenance == nil || provenance.Head <= 0 || provenance.Revision != 0 ||
					provenance.Backend != antigravityHistoryBackend || provenance.ModelID != "native-pro" {
					t.Fatalf("publication = %+v", done)
				}
			} else if done.Generation.State != "failed" || done.Revision != 1 {
				t.Fatalf("unproved result published: %+v", done)
			}
			if tc.mode == "permission" {
				decision, _ := os.ReadFile(filepath.Join(f.dir, "sidecar-approval"))
				if !bytes.Contains(decision, []byte(`"outcome":"cancelled"`)) {
					t.Fatalf("ordinary permission = %s", decision)
				}
			}
			owed, err := f.srv.stateStore.PendingSidecarCleanups()
			if err != nil || (len(owed) > 0) != tc.staysOwed {
				t.Fatalf("cleanup = %+v %v", owed, err)
			}
			if len(routes) == 2 {
				var native, fresh, disposed string
				for _, frame := range frames {
					switch frame.Method {
					case "session/fork":
						native = frame.Params.Meta.Sidecar.AllocationID
					case "_chuck/sidecarDispose":
						disposed = frame.Params.AllocationID
					case "_chuck/sidecarLookup":
						if tc.mode == "refuse-native" && fileExists(filepath.Join(f.dir, "disposed-"+frame.Params.AllocationID)) {
							disposed = frame.Params.AllocationID
						}
					case "session/new":
						fresh = frame.Params.Meta.Sidecar.AllocationID
						if native == "" || disposed != native || fresh == native {
							t.Fatalf("fresh admitted before exact native disposal: %q %q %q", native, disposed, fresh)
						}
					}
				}
			}
		})
	}
	after, _ := f.srv.stateStore.ReadRunning(f.agent)
	agents, _ := f.srv.stateStore.ListAgents()
	if before.Generation != after.Generation || before.SessionID != after.SessionID || len(agents) != 1 ||
		len(readEvents(t, f.srv, f.agent)) != len(eventsBefore) || f.srv.registry.Chat().OwnsWork(f.agent) {
		t.Fatal("sidecar changed origin history, registration or working state")
	}
	if _, err := os.Stat(filepath.Join(f.dir, before.SessionID+".json")); err != nil {
		t.Fatalf("source session removed: %v", err)
	}
	f.sidecarMode(t, "")
	f.srv.reconcileSidecarCleanups(context.Background())
}

func (f *antigravityFollowUpFixture) waitHeld(t *testing.T, stage string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if _, err := os.Stat(filepath.Join(f.dir, stage+"-held")); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("fixture never reached %s", stage)
}

func TestAntigravityFollowUpRechecksAtProviderWrite(t *testing.T) {
	f := newAntigravityFollowUpFixture(t)
	for _, tc := range []struct {
		name, stage string
		withdraw    bool
		routes      []string
	}{
		{name: "receipt withdrawn before allocation", stage: "initialize", withdraw: true},
		{name: "executable replaced before allocation", stage: "initialize"},
		{name: "receipt withdrawn before prompt", stage: "inspect", withdraw: true, routes: []string{"fresh"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.route.Store(fixtureFresh)
			f.sidecarMode(t, "hold-"+tc.stage)
			_ = os.Remove(filepath.Join(f.dir, tc.stage+"-held"))
			before := len(f.wire(t))
			item := f.capture(t, tc.name)
			f.srv.dispatchFollowUpGenerations(context.Background())
			f.waitHeld(t, tc.stage)
			if tc.withdraw {
				f.route.Store(0)
			} else {
				original := f.executable + "-original"
				raw, err := os.ReadFile(f.executable)
				if err != nil || os.Rename(f.executable, original) != nil || os.WriteFile(f.executable, raw, 0o700) != nil {
					t.Fatal("replace fixture executable")
				}
				t.Cleanup(func() { _ = os.Rename(original, f.executable) })
			}
			f.sidecarMode(t, "")
			done := waitAntigravityFollowUp(t, f, item)
			routes, prompts := sidecarFrameCounts(t, f.wire(t)[before:])
			if !slices.Equal(routes, tc.routes) || prompts != 0 || done.Generation.State != "failed" {
				t.Fatalf("changed execution admitted: %v/%d %+v", routes, prompts, done)
			}
		})
	}
	t.Run("replacement before allocation", func(t *testing.T) {
		f := newAntigravityFollowUpFixture(t)
		f.route.Store(fixtureFresh)
		f.sidecarMode(t, "hold-initialize")
		before := len(f.wire(t))
		item := f.capture(t, "original")
		f.srv.dispatchFollowUpGenerations(t.Context())
		f.waitHeld(t, "initialize")
		claimed, err := f.srv.stateStore.ReadFollowUp(item.ItemID)
		if err != nil {
			t.Fatal(err)
		}
		code, raw := sendJSON(t, f.srv.routes(), http.MethodPatch, "/api/follow-ups/"+item.ItemID,
			map[string]any{"request_id": "replace-before-write", "expected_revision": claimed.Revision, "title": "Replacement"})
		if code != http.StatusOK {
			t.Fatalf("replace = %d %s", code, raw)
		}
		f.sidecarMode(t, "")
		waitFor(t, func() bool { return !f.srv.followUps().generation.IsRunning(claimed.Generation.Attempt) })
		routes, prompts := sidecarFrameCounts(t, f.wire(t)[before:])
		got, err := f.srv.stateStore.ReadFollowUp(item.ItemID)
		if err != nil || len(routes) != 0 || prompts != 0 || got.Title != "Replacement" || got.Generation.State != "superseded" {
			t.Fatalf("stale provider admission = %v/%d, item=%+v err=%v", routes, prompts, got, err)
		}
	})
}

func TestAntigravityFollowUpFrozenPrefixAndSupersession(t *testing.T) {
	f := newAntigravityFollowUpFixture(t)
	f.route.Store(fixtureFresh | fixtureNative)
	f.sidecarMode(t, "hold-prompt-native")
	before := len(f.wire(t))
	item := f.capture(t, "parent advance")
	f.srv.dispatchFollowUpGenerations(context.Background())
	f.waitHeld(t, "prompt-native")
	f.prompt(t, f.agent, "new turn after capture: five attempts")
	f.sidecarMode(t, "")
	done := waitAntigravityFollowUp(t, f, item)
	routes, prompts := sidecarFrameCounts(t, f.wire(t)[before:])
	if !slices.Equal(routes, []string{"native", "fresh"}) || prompts != 2 ||
		done.Generation.State != "completed" || done.Generation.Route != "fresh" || done.Title != "Use three attempts" {
		t.Fatalf("parent append result = %v/%d %+v", routes, prompts, done)
	}
	for _, frame := range f.wire(t)[before:] {
		if frame.Method == "session/prompt" && strings.HasPrefix(frame.Params.SessionID, "sidecar-") &&
			strings.Contains(frame.Params.Prompt[0].Text, "five attempts") {
			t.Fatalf("fresh prompt included text beyond the frozen head: %+v", frame.Params)
		}
	}
	f.sidecarMode(t, "hold-allocate-native")
	item = f.capture(t, "manual edit")
	f.srv.dispatchFollowUpGenerations(context.Background())
	f.waitHeld(t, "allocate-native")
	owed, err := f.srv.stateStore.PendingSidecarCleanups()
	if err != nil || len(owed) != 1 || owed[0].Allocation == nil || owed[0].Allocation.Child != "" {
		t.Fatalf("allocation before acknowledgement = %+v %v", owed, err)
	}
	h := f.srv.routes()
	path := "/api/follow-ups/" + item.ItemID
	code, raw := sendJSON(t, h, http.MethodPatch, path, map[string]any{"request_id": "manual", "expected_revision": item.Revision, "title": "Manual title"})
	if code != http.StatusOK {
		t.Fatalf("manual edit while owed = %d %s", code, raw)
	}
	edited := decodeFollowUp(t, raw)
	code, raw = sendJSON(t, h, http.MethodPatch, path, map[string]any{"request_id": "retry", "expected_revision": edited.Revision, "retry": true})
	if code != http.StatusConflict || !bytes.Contains(raw, []byte(`"cleanup_owed"`)) {
		t.Fatalf("retry while owed = %d %s", code, raw)
	}
	f.sidecarMode(t, "")
	waitFollowUp(t, f.srv, item.ItemID, func(g state.FollowUp) bool {
		owed, _ := f.srv.stateStore.PendingSidecarCleanups()
		return len(owed) == 0 && g.Title == "Manual title" && g.Generation.State == "superseded"
	})
}

func TestAntigravityFollowUpReconcilesExactAllocationAfterRestart(t *testing.T) {
	f := newAntigravityFollowUpFixture(t)
	f.route.Store(fixtureFresh | fixtureNative)
	f.call(t, f.agent, "stop", nil, http.StatusOK)
	parent, err := f.srv.stateStore.ReadSession(f.agent)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode, failedRoute string
		routes            []string
		prompts           int
	}{
		{mode: "lose-native", failedRoute: "native", routes: []string{"native"}},
		{mode: "lose-fresh", failedRoute: "fresh", routes: []string{"native", "fresh"}},
		{mode: "lose-dispose-reply", failedRoute: "native", routes: []string{"native"}, prompts: 1},
		{mode: "dispose-fails", failedRoute: "native", routes: []string{"native"}, prompts: 1},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			f.route.Store(fixtureFresh | fixtureNative)
			if tc.mode == "lose-fresh" {
				// A provider-side head divergence refuses the native cut even
				// though the local retained transcript and reply prose agree.
				path := filepath.Join(f.dir, parent.LastSessionID+".json")
				raw, err := os.ReadFile(path)
				if err != nil || !bytes.Contains(raw, []byte("tool-")) {
					t.Fatalf("provider source unavailable: %s %v", raw, err)
				}
				changed := bytes.Replace(raw, []byte("tool-"), []byte("different-tool-"), 1)
				if err := os.WriteFile(path, changed, 0o600); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.WriteFile(path, raw, 0o600) })
			}
			offset := len(f.wire(t))
			f.sidecarMode(t, tc.mode)
			failed := waitAntigravityFollowUp(t, f, f.capture(t, tc.mode))
			owed, err := f.srv.stateStore.PendingSidecarCleanups()
			if err != nil || len(owed) != 1 || owed[0].Allocation == nil || owed[0].Allocation.Route != tc.failedRoute ||
				failed.Generation.State != "failed" || failed.Generation.Route != tc.failedRoute {
				t.Fatalf("failed route/cleanup = %+v / %+v %v", failed, owed, err)
			}
			a := owed[0]
			if strings.HasPrefix(tc.mode, "lose-") && tc.mode != "lose-dispose-reply" && a.Allocation.Child != "" {
				t.Fatal("lost allocation acknowledgement recorded a child")
			}
			routes, prompts := sidecarFrameCounts(t, f.wire(t)[offset:])
			if !slices.Equal(routes, tc.routes) || prompts != tc.prompts {
				t.Fatalf("ambiguous allocation replay or fallback: %v/%d", routes, prompts)
			}
			path := "/api/follow-ups/" + failed.ItemID
			retry := map[string]any{"request_id": "retry-" + tc.mode, "expected_revision": failed.Revision, "retry": true}
			code, raw := sendJSON(t, f.srv.routes(), http.MethodPatch, path, retry)
			if code != http.StatusConflict || !bytes.Contains(raw, []byte(`"cleanup_owed"`)) {
				t.Fatalf("owed retry = %d %s", code, raw)
			}

			reopened, err := state.Open(f.srv.configStore.Home())
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			if _, err := reopened.InterruptFollowUpGenerations(); err != nil {
				t.Fatal(err)
			}
			recovered := New(f.srv.configStore, reopened, runtime.NewRegistry(reopened), config.DefaultConfig(), f.srv.log)
			recovered.registry.Chat().SetAntigravitySidecarQualifier(f.qualifySidecar)
			reconcileOffset := len(f.wire(t))
			f.sidecarMode(t, "scope-mismatch")
			if err := recovered.registry.Chat().CleanupAntigravitySidecar(t.Context(), recovered.sidecarScratchOwner(), a,
				func() (runtime.QuotaCheckSpec, error) { return recovered.sidecarCleanupSpec(a) },
				reopened.UpdateSidecarAllocation, reopened.RecordSidecarAllocationChild); err == nil {
				t.Fatal("changed account settled an owed allocation")
			}
			f.sidecarMode(t, "")
			recovered.reconcileSidecarCleanups(t.Context())
			owed, err = reopened.PendingSidecarCleanups()
			if err != nil || len(owed) != 0 {
				t.Fatalf("restart did not settle exact allocation: %+v %v", owed, err)
			}
			if routes, prompts := sidecarFrameCounts(t, f.wire(t)[reconcileOffset:]); len(routes) != 0 || prompts != 0 {
				t.Fatalf("reconciliation created provider work: %v/%d", routes, prompts)
			}
			if _, err := os.Stat(a.Allocation.Scratch); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("reconciliation did not remove exact scratch: %v", err)
			}
			if _, err := os.Stat(filepath.Join(f.dir, parent.LastSessionID+".json")); err != nil {
				t.Fatalf("provider source was disposed: %v", err)
			}
			code, raw = sendJSON(t, recovered.routes(), http.MethodPatch, path, retry)
			if code != http.StatusOK || decodeFollowUp(t, raw).Generation.State != "pending" {
				t.Fatalf("retry after reconciliation = %d %s", code, raw)
			}
			if tc.mode == "lose-fresh" {
				// Fresh can use the frozen local prefix while the native
				// provider head is still divergent.
				t.Run("fresh retry from diverged head", func(t *testing.T) {
					f.route.Store(fixtureFresh)
					got := waitFollowUp(t, recovered, failed.ItemID, func(g state.FollowUp) bool { return g.Generation.State == "completed" })
					if got.Title != "Use three attempts" || got.Generation.Attempt == failed.Generation.Attempt || got.Generation.Route != "fresh" {
						t.Fatalf("fresh retry = %+v", got)
					}
				})
			} else {
				waitFollowUp(t, recovered, failed.ItemID, func(g state.FollowUp) bool { return g.Generation.State == "completed" })
			}
			if recovered.registry.Owns(f.agent) {
				t.Fatal("restart or retry woke the stopped source")
			}
		})
	}
}

func TestAntigravityFollowUpBusyOriginKeepsItsApproval(t *testing.T) {
	f := newAntigravityFollowUpFixture(t)
	f.mode(t, "ordinary-approval")
	f.call(t, f.agent, "prompt", map[string]string{"text": "work that needs ordinary approval"}, http.StatusAccepted)
	waitStatus(t, f.srv, f.agent, "waiting_input")
	defer func() {
		f.call(t, f.agent, "permission", map[string]string{"tool_call_id": "ordinary-tool", "decision": "approve"}, http.StatusOK)
		waitTurnReleased(t, f.srv, f.agent)
	}()
	before := len(f.wire(t))
	f.route.Store(fixtureNative)
	refused := waitAntigravityFollowUp(t, f, f.capture(t, "busy native only"))
	f.route.Store(fixtureNative | fixtureFresh)
	got := waitAntigravityFollowUp(t, f, f.capture(t, "busy independent fresh"))
	routes, prompts := sidecarFrameCounts(t, f.wire(t)[before:])
	if refused.Generation.State != "failed" || got.Generation.Route != "fresh" || got.Title != "Use three attempts" ||
		!slices.Equal(routes, []string{"fresh"}) || prompts != 1 ||
		fileExists(filepath.Join(f.dir, "ordinary-approval")) || !f.srv.registry.Chat().OwnsWork(f.agent) {
		t.Fatalf("busy parent admission = %v/%d failed=%+v fresh=%+v", routes, prompts, refused, got)
	}
}

func TestAntigravityFollowUpEditFencesNativeAndFresh(t *testing.T) {
	f := newAntigravityFollowUpFixture(t)
	f.route.Store(fixtureNative | fixtureFresh)
	f.sidecarMode(t, "hold-inspect")
	offset := len(f.wire(t))
	item := f.capture(t, "edit source")
	f.srv.dispatchFollowUpGenerations(t.Context())
	f.waitHeld(t, "inspect")
	const edit = "source-change-during-formulation"
	store := f.srv.stateStore
	if err := store.CreateEdit(state.EditTransition{AgentID: f.agent, RequestID: edit, MessageSeq: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DecideEdit(f.agent, edit, 1, 1, ""); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishEdit(f.agent, edit); err != nil {
		t.Fatal(err)
	}
	f.sidecarMode(t, "")
	done := waitAntigravityFollowUp(t, f, item)
	routes, prompts := sidecarFrameCounts(t, f.wire(t)[offset:])
	if done.Generation.State != "failed" || !strings.Contains(done.Generation.Error, "originating conversation changed") ||
		!slices.Equal(routes, []string{"native"}) || prompts != 0 {
		t.Fatalf("stale origin used fresh or prompted: %v/%d %+v", routes, prompts, done)
	}
}

func TestAntigravityFollowUpTimeoutDoesNotReplay(t *testing.T) {
	f := newAntigravityFollowUpFixture(t)
	f.route.Store(fixtureNative | fixtureFresh)
	f.sidecarMode(t, "hold-inspect")
	offset := len(f.wire(t))
	item := f.capture(t, "timeout during inspect")
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	f.srv.dispatchFollowUpGenerations(ctx)
	f.waitHeld(t, "inspect")
	<-ctx.Done()
	f.sidecarMode(t, "")
	done := waitAntigravityFollowUp(t, f, item)
	routes, prompts := sidecarFrameCounts(t, f.wire(t)[offset:])
	if done.Generation.State != "failed" || !strings.Contains(done.Generation.Error, "time bound") ||
		!slices.Equal(routes, []string{"native"}) || prompts != 0 {
		t.Fatalf("timeout dispatched work: %v/%d %+v", routes, prompts, done)
	}
	if owed, err := f.srv.stateStore.PendingSidecarCleanups(); err != nil || len(owed) != 0 {
		t.Fatalf("timeout cleanup = %+v %v", owed, err)
	}
}

func TestAntigravityFollowUpFinalPublicationFence(t *testing.T) {
	for _, name := range []string{"append", "edit", "deadline", "cancel"} {
		t.Run(name, func(t *testing.T) {
			f := newAntigravityFollowUpFixture(t)
			f.route.Store(fixtureNative | fixtureFresh)
			offset := len(f.wire(t))
			item := f.capture(t, name)
			head, err := f.srv.sidecarRetrieval.refs.TranscriptHead(f.agent)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			if name == "deadline" {
				cancel()
				ctx, cancel = context.WithTimeout(t.Context(), 3*time.Second)
			}
			defer cancel()
			atPublication := make(chan runtime.SidecarOutcome, 1)
			release := make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			f.srv.beforeFollowUpPublication = func(out runtime.SidecarOutcome) {
				atPublication <- out
				<-release
			}
			f.srv.dispatchFollowUpGenerations(ctx)
			select {
			case out := <-atPublication:
				if out.Status != runtime.SidecarSucceeded || out.Route != "native" || !out.Cleaned {
					t.Fatalf("fixture reached publication without a settled native result: %+v", out)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("fixture never reached publication")
			}
			switch name {
			case "append":
				f.prompt(t, f.agent, "late parent correction: five attempts")
			case "edit":
				store := f.srv.stateStore
				const edit = "edit-at-formulation-publication"
				if err := store.CreateEdit(state.EditTransition{AgentID: f.agent, RequestID: edit, MessageSeq: 1}); err != nil {
					t.Fatal(err)
				}
				if _, err := store.DecideEdit(f.agent, edit, 1, 1, ""); err != nil {
					t.Fatal(err)
				}
				if err := store.FinishEdit(f.agent, edit); err != nil {
					t.Fatal(err)
				}
			case "cancel":
				cancel()
			case "deadline":
				<-ctx.Done()
			}
			unblock()
			done := waitAntigravityFollowUp(t, f, item)
			frames := f.wire(t)[offset:]
			routes, prompts := sidecarFrameCounts(t, frames)
			if name == "append" {
				p := done.Generation.Provenance
				if !slices.Equal(routes, []string{"native", "fresh"}) || prompts != 2 || done.Generation.State != "completed" ||
					done.Generation.Route != "fresh" || done.Title != "Use three attempts" || p == nil || p.Head != head {
					t.Fatalf("late append lost frozen continuation: %v/%d %+v", routes, prompts, done)
				}
				for _, frame := range frames {
					if frame.Method == "session/prompt" && strings.HasPrefix(frame.Params.SessionID, "sidecar-") &&
						strings.Contains(frame.Params.Prompt[0].Text, "late parent correction") {
						t.Fatal("fresh prompt incorporated a turn after the frozen head")
					}
				}
			} else {
				reason := map[string]string{"edit": "originating conversation changed", "cancel": "cancelled", "deadline": "time bound"}[name]
				if !slices.Equal(routes, []string{"native"}) || prompts != 1 || done.Generation.State != "failed" ||
					!strings.Contains(done.Generation.Error, reason) || done.Revision != item.Revision ||
					done.Title != item.Title || done.Description != item.Description {
					t.Fatalf("late publication escaped the fence: %v/%d %+v", routes, prompts, done)
				}
			}
		})
	}
}

func TestAntigravityFollowUpNativePublicationSerializesOrdinaryTurn(t *testing.T) {
	f := newAntigravityFollowUpFixture(t)
	origin, err := f.srv.readFollowUpOrigin(f.agent)
	if err != nil {
		t.Fatal(err)
	}
	refs := f.srv.sidecarRetrieval.refs
	frozen, err := refs.TranscriptHead(f.agent)
	if err != nil {
		t.Fatal(err)
	}
	checked := make(chan struct{})
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	published := make(chan bool, 1)
	go func() {
		published <- f.srv.execution.PublishFollowUpResult(f.agent, func(busy bool) bool {
			return !busy && f.srv.registry.Chat().WithIdleAntigravitySidecarOrigin(f.agent, origin.Generation, origin.Session, func() bool {
				close(checked)
				<-release
				head, err := refs.TranscriptHead(f.agent)
				return err == nil && head == frozen
			})
		})
	}()
	select {
	case <-checked:
	case <-time.After(5 * time.Second):
		t.Fatal("fixture never entered the native publication fence")
	}
	type sendResult struct {
		held bool
		err  error
	}
	ordinary := make(chan sendResult, 1)
	go func() {
		held, err := f.srv.registry.SendMessageOrHold(t.Context(), f.agent, runtime.Message{Text: "ordinary parent turn during native commit"})
		ordinary <- sendResult{held, err}
	}()
	select {
	case result := <-ordinary:
		t.Fatalf("ordinary turn crossed the native commit fence: %+v", result)
	case <-time.After(100 * time.Millisecond):
	}
	unblock()
	if !<-published {
		t.Fatal("ordinary turn changed the head inside the publication fence")
	}
	select {
	case result := <-ordinary:
		if result.err != nil || result.held {
			t.Fatalf("ordinary turn did not send after publication: %+v", result)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ordinary turn did not proceed after publication")
	}
	waitTurnReleased(t, f.srv, f.agent)
	if head, err := refs.TranscriptHead(f.agent); err != nil || head <= frozen {
		t.Fatalf("ordinary turn did not extend the parent: %d -> %d (%v)", frozen, head, err)
	}
}

func TestAntigravityFollowUpCrashDuringInitialize(t *testing.T) {
	const marker = "CHUCK_FIXTURE_SIDECAR_CRASH_FILE"
	const crashExit = 42
	type crashFixture struct{ Home, ProviderHome, Dir, Executable, ItemID string }
	pinTestEnvironment := func(t *testing.T, dir string) {
		// TestMain normally gives each process different inert executables.
		// Keep even these unused environment keys stable across this restart.
		t.Setenv("CLAUDE_CODE_EXECUTABLE", filepath.Join(dir, "unused-claude"))
		t.Setenv("CODEX_PATH", filepath.Join(dir, "unused-codex"))
	}
	if report := os.Getenv(marker); report != "" {
		pinTestEnvironment(t, filepath.Dir(report))
		f := newAntigravityFollowUpFixture(t)
		f.route.Store(fixtureFresh)
		f.call(t, f.agent, "stop", nil, http.StatusOK)
		recovery := os.Getenv("CHUCK_FIXTURE_SIDECAR_CRASH_PHASE") == "reconcile"
		if recovery {
			f.sidecarMode(t, "dispose-fails")
		} else {
			f.sidecarMode(t, "hold-initialize")
		}
		item := f.capture(t, "sidecar crash")
		if recovery {
			item = waitAntigravityFollowUp(t, f, item)
			rt := f.srv.followUps()
			for deadline := time.Now().Add(3 * time.Second); ; {
				if !rt.generation.IsRunning(item.Generation.Attempt) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("formulation did not release cleanup ownership")
				}
				time.Sleep(5 * time.Millisecond)
			}
			f.sidecarMode(t, "hold-initialize")
			go f.srv.reconcileSidecarCleanups(t.Context())
		} else {
			f.srv.dispatchFollowUpGenerations(t.Context())
		}
		f.waitHeld(t, "initialize")
		data, err := json.Marshal(crashFixture{f.srv.configStore.Home(), os.Getenv("HOME"), f.dir, f.executable, item.ItemID})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(report, data, 0o600); err != nil {
			t.Fatal(err)
		}
		// Exit without defers or graceful shutdown while the peer is
		// processing initialize and its process is still owned.
		os.Exit(crashExit)
	}
	for _, phase := range []string{"startup", "reconcile"} {
		t.Run(phase, func(t *testing.T) {
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			pinTestEnvironment(t, tmp)
			report := filepath.Join(tmp, "crash.json")
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestAntigravityFollowUpCrashDuringInitialize$")
			cmd.Env = append(os.Environ(), marker+"="+report, "CHUCK_FIXTURE_SIDECAR_CRASH_PHASE="+phase)
			output, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != crashExit {
				t.Fatalf("fixture did not crash during initialize: %v\n%s", err, output)
			}
			var info crashFixture
			data, err := os.ReadFile(report)
			if err != nil || json.Unmarshal(data, &info) != nil {
				t.Fatalf("fixture crash receipt: %s %v", data, err)
			}
			t.Setenv("HOME", info.ProviderHome)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(info.ProviderHome, "config"))
			t.Setenv("XDG_DATA_HOME", filepath.Join(info.ProviderHome, "data"))
			store, err := state.Open(info.Home)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			srv := New(config.NewWithHome(info.Home), store, runtime.NewRegistry(store), config.DefaultConfig(), slog.Default())
			f := &antigravityFollowUpFixture{antigravityHistoryFixture: antigravityHistoryFixture{srv: srv, dir: info.Dir, executable: info.Executable}}
			f.route.Store(fixtureFresh)
			owed, err := store.PendingSidecarCleanups()
			if err != nil || len(owed) != 1 || owed[0].Allocation == nil {
				t.Fatalf("initialize reached peer without durable ownership: %+v %v", owed, err)
			}
			a := owed[0].Allocation
			pid, birth := a.PID, a.Birth
			if phase == "reconcile" {
				if a.BeforeAllocation || a.Recovery == nil || !fileExists(a.Recovery.Scratch) {
					t.Fatalf("reconciliation initialize lacked scratch ownership: %+v", a)
				}
				pid, birth = a.Recovery.PID, a.Recovery.Birth
			} else if !a.BeforeAllocation || a.Child != "" {
				t.Fatalf("pre-allocation crash crossed provider allocation boundary: %+v", a)
			}
			if pid <= 0 || birth.IsZero() || !fileExists(a.Scratch) {
				t.Fatalf("incomplete local startup ownership: %+v", a)
			}
			foreign := filepath.Join(tmp, "chuck-agy-sidecar-"+runtime.SidecarScratchOwner(t.TempDir())+"-foreign")
			abandoned := filepath.Join(tmp, "chuck-agy-sidecar-"+srv.sidecarScratchOwner()+"-abandoned")
			for _, dir := range []string{foreign, abandoned} {
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			offset := len(f.wire(t))
			f.sidecarMode(t, "")
			if phase == "reconcile" {
				srv.registry.Chat().SetAntigravitySidecarQualifier(f.qualifySidecar)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			srv.startFollowUpWorker(ctx)
			for deadline := time.Now().Add(5 * time.Second); ; {
				owed, err = store.PendingSidecarCleanups()
				if err != nil || time.Now().After(deadline) {
					t.Fatalf("restart did not settle local ownership: %+v %v", owed, err)
				}
				if len(owed) == 0 {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if fileExists(a.Scratch) || fileExists(abandoned) || !fileExists(foreign) ||
				a.Recovery != nil && fileExists(a.Recovery.Scratch) || runtime.ClassifyProcess(pid, birth) != runtime.ProcessExited {
				t.Fatalf("restart did not release exactly its local resources: %+v", a)
			}
			frames := f.wire(t)[offset:]
			routes, prompts := sidecarFrameCounts(t, frames)
			if len(routes) != 0 || prompts != 0 || phase == "startup" && len(frames) != 0 {
				t.Fatalf("restart replayed work or contacted provider before allocation: %+v", frames)
			}
			item, err := store.ReadFollowUp(info.ItemID)
			if err != nil || item.Revision != 1 || phase == "startup" && item.Generation.State != "interrupted" ||
				phase == "reconcile" && item.Generation.State != "failed" {
				t.Fatalf("restart replayed formulation or lost its capture: %+v %v", item, err)
			}
		})
	}
}
