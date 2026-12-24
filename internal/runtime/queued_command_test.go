package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

type promptBlocks [][]string

// promptLogBlocks returns every logged provider prompt as its text blocks.
func promptLogBlocks(t *testing.T, logPath string) promptBlocks {
	t.Helper()
	raw, err := os.ReadFile(logPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	var out promptBlocks
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		var params struct {
			Prompt []struct {
				Text string `json:"text"`
			} `json:"prompt"`
		}
		if err := json.Unmarshal([]byte(line), &params); err != nil {
			t.Fatalf("decode prompt log %q: %v", line, err)
		}
		var blocks []string
		for _, b := range params.Prompt {
			blocks = append(blocks, b.Text)
		}
		out = append(out, blocks)
	}
	return out
}

// assignmentPrompts drops prompts outside the assignment turn (Codex session
// naming); assignment turns start with the stub task prompt or the command.
func (p promptBlocks) assignment() promptBlocks {
	var out promptBlocks
	for _, blocks := range p {
		if len(blocks) > 0 && (strings.HasPrefix(blocks[0], "assignment") || strings.HasPrefix(blocks[0], "/")) && !strings.HasPrefix(blocks[0], "/rename ") {
			out = append(out, blocks)
		}
	}
	return out
}

// queuedTestPeerMail asks startQueuedCommandAgent to leave deferred peer mail
// pending before the continuation starts.
const queuedTestPeerMail = "test:peer-mail"

type queuedCommandAgent struct {
	c         *ChatRuntime
	st        *state.Store
	id        string
	promptLog string
	holdFile  string
}

// startQueuedCommandAgent launches an assignee whose session advertises
// `compact`, queues text for its waiting assignment and starts the
// dependency continuation through the real activation path (TS-09.R69).
func startQueuedCommandAgent(t *testing.T, backend, scenario, text string, env ...string) *queuedCommandAgent {
	t.Helper()
	return startQueuedCommandWithHook(t, backend, scenario, text, nil, env...)
}

func startQueuedCommandWithHook(t *testing.T, backend, scenario, text string, hook func(string), env ...string) *queuedCommandAgent {
	t.Helper()
	c, spec := newChatTest(t, scenario)
	c.beforePromptWrite = hook
	c.SetTaskTurnPreparer(stubTaskTurn("assignment continuation"))
	spec.Generation = "g"
	spec.BackendType = backend
	dir := t.TempDir()
	a := &queuedCommandAgent{c: c, st: c.store, id: spec.Agent.AgentID,
		promptLog: filepath.Join(dir, "prompts.log"), holdFile: filepath.Join(dir, "hold")}
	spec.Env = append(spec.Env, "FAKEACP_PROMPT_LOG="+a.promptLog, "FAKEACP_HOLD_FILE="+a.holdFile,
		`FAKEACP_COMMANDS=[{"name":"compact","description":"Compact the conversation"}]`)
	peerMail := false
	for _, e := range env {
		if e == queuedTestPeerMail {
			peerMail = true
		} else {
			spec.Env = append(spec.Env, e)
		}
	}
	ctx := context.Background()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := a.st.DB().Exec(`INSERT INTO tasks(task_id, project, display_name, instruction, target_kind, state, created_by_kind, assigned_agent_id, created_at, updated_at)
VALUES ('tk_q', 'my-app', 'Assignment', '', 'agent', 'waiting', 'pipeline', ?, ?, ?)`, a.id, now, now); err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(Message{Text: text})
	if _, ok, err := a.st.QueueAssignmentInput(state.AttachmentReceipt{AgentID: a.id, RequestID: "queued-1", PayloadHash: "h", Action: "prompt", MessageJSON: string(encoded)}); err != nil || !ok {
		t.Fatalf("queue = %v %v", ok, err)
	}
	if _, err := a.st.DB().Exec(`UPDATE tasks SET state='running' WHERE task_id='tk_q'`); err != nil {
		t.Fatal(err)
	}
	c.SetMessageOutcomeHandler(func(agentID, requestID, delivery string) error {
		return a.st.SetAttachmentDelivery(agentID, requestID, delivery)
	})
	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.WriteFile(a.holdFile, []byte("go"), 0o644)
		_ = c.Stop(ctx, h.AgentID)
	})
	waitFor(t, "advertised commands", func() bool {
		cmds, _ := c.Commands(a.id)
		return len(cmds) == 1
	})
	waitForRuntimeStatus(t, c, a.id, "idle")
	if peerMail {
		// Deferred mail rides the continuation prompt, not the command.
		if _, err := a.st.InsertMessageWithWake(state.Message{FromAgent: "a_sender", FromAddress: "reviewer@test", FromName: "Nova",
			ToAgent: a.id, Subject: "FYI", Body: "Deferred note."}, false); err != nil {
			t.Fatal(err)
		}
	}
	act, err := a.st.EnsurePendingDependencyActivation(a.id, "tk_q")
	if err != nil {
		t.Fatal(err)
	}
	token, ok, err := a.st.ClaimActivation(state.ActivationKindDependency, act.ActivationID)
	if err != nil || !ok {
		t.Fatalf("claim activation = %v %v", ok, err)
	}
	started, err := c.StartActivation(ctx, a.id, state.ActivationKindDependency, func(turnID string) error {
		_, err := a.st.AttemptActivation(state.ActivationKindDependency, act.ActivationID, token, turnID, "g")
		return err
	})
	if err != nil || !started {
		t.Fatalf("activation = %v %v", started, err)
	}
	return a
}

func TestCarriedInputConsumptionDuringOpenTurn(t *testing.T) {
	a := startQueuedCommandAgent(t, "claude-acp", "hold_turn", "please check")
	waitFor(t, "streaming reply", func() bool { return a.receipt(t).Delivery == "submitted" })
	if err := a.st.ReleaseRestartedAttachments(); err != nil {
		t.Fatal(err)
	}
	if offers, _, err := a.st.AttachmentRecoveries(a.id, 0, 20); err != nil || len(offers) != 0 {
		t.Fatalf("consumed input offered: %v %v", offers, err)
	}
}

func TestCarriedInputCrashRecovery(t *testing.T) {
	for _, input := range []string{"check logs", "/compact"} {
		t.Run(input, func(t *testing.T) {
			entered, resume := make(chan struct{}), make(chan struct{})
			a := startQueuedCommandWithHook(t, "claude-acp", "hold_turn", input, func(string) {
				close(entered)
				<-resume
			}, "FAKEACP_HOLD_SILENT=1")
			check := func(delivery string) {
				t.Helper()
				dir := t.TempDir()
				if _, err := a.st.DB().Exec("VACUUM INTO ?", filepath.Join(dir, "state.db")); err != nil {
					t.Fatal(err)
				}
				restarted, err := state.Open(dir)
				if err != nil {
					t.Fatal(err)
				}
				defer restarted.Close()
				if err := restarted.ReleaseRestartedAttachments(); err != nil {
					t.Fatal(err)
				}
				offers, _, err := restarted.AttachmentRecoveries(a.id, 0, 20)
				if err != nil || len(offers) != 1 || offers[0].Delivery != delivery || offers[0].RequestID != "queued-1" || !strings.Contains(offers[0].MessageJSON, input) || delivery == "released" && offers[0].ReleaseReason != "unsent" {
					t.Fatalf("want one %s offer, got %+v, %v", delivery, offers, err)
				}
			}
			func() {
				defer close(resume)
				select {
				case <-entered:
					if len(promptLogBlocks(t, a.promptLog).assignment()) != 0 {
						t.Fatal("prompt already sent")
					}
					check("released")
				case <-time.After(3 * time.Second):
					t.Errorf("no pre-write hook, delivery %s", a.receipt(t).Delivery)
				}
			}()
			waitFor(t, "silent call", func() bool { return len(promptLogBlocks(t, a.promptLog).assignment()) == 1 })
			check("unknown")
		})
	}
}

func (a *queuedCommandAgent) receipt(t *testing.T) state.AttachmentReceipt {
	t.Helper()
	rec, err := a.st.AttachmentReceipt(a.id, "queued-1")
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

// COMPACT-WAIT-1 (FS-03.R33, TS-04.R24, TS-09.R69, FS-14.R100, INV §§11/19/20):
// an advertised command queued for a waiting assignment reaches the adapter
// as the first and only block of its own prompt, and the assignment
// continuation follows in the same turn. Before the repair the command was
// the third block of the continuation, which both adapters ignore as a
// command.
func TestQueuedAdvertisedCommandLeadsItsOwnPromptBeforeContinuation(t *testing.T) {
	for _, backend := range []string{"codex-acp", "claude-acp"} {
		t.Run(backend, func(t *testing.T) {
			a := startQueuedCommandAgent(t, backend, "stream_text", "/compact")
			waitFor(t, "two assignment prompts", func() bool { return len(promptLogBlocks(t, a.promptLog).assignment()) >= 2 })
			waitForRuntimeStatus(t, a.c, a.id, "idle")
			got := promptLogBlocks(t, a.promptLog).assignment()
			if len(got) != 2 {
				t.Fatalf("assignment prompts = %q, want command then continuation", got)
			}
			if len(got[0]) != 1 || got[0][0] != "/compact" {
				t.Fatalf("first prompt = %q, want exactly the queued command", got[0])
			}
			if !strings.HasPrefix(got[1][0], "assignment continuation") {
				t.Fatalf("second prompt = %q, want the assignment continuation", got[1])
			}
			for _, block := range got[1] {
				if strings.Contains(block, "/compact") || strings.Contains(block, queuedInputPreamble) {
					t.Fatalf("continuation repeats the delivered command: %q", got[1])
				}
			}
			if rec := a.receipt(t); rec.Delivery != "submitted" {
				t.Fatalf("command receipt = %+v, want submitted", rec)
			}
		})
	}
}

// Ordinary queued input keeps its attributed place inside the continuation
// (TS-09.R69): only an advertised command is split out.
func TestQueuedPlainInputStaysInsideContinuation(t *testing.T) {
	for _, text := range []string{"please also check the logs", "/unadvertised thing"} {
		t.Run(text, func(t *testing.T) {
			a := startQueuedCommandAgent(t, "codex-acp", "stream_text", text)
			waitFor(t, "assignment prompt", func() bool { return len(promptLogBlocks(t, a.promptLog).assignment()) >= 1 })
			waitForRuntimeStatus(t, a.c, a.id, "idle")
			got := promptLogBlocks(t, a.promptLog).assignment()
			if len(got) != 1 {
				t.Fatalf("assignment prompts = %q, want one continuation", got)
			}
			want := []string{"assignment continuation", queuedInputPreamble, text}
			if strings.Join(got[0], "|") != strings.Join(want, "|") {
				t.Fatalf("continuation = %q, want %q", got[0], want)
			}
		})
	}
}

// A Cancel while the queued command runs ends the turn there: the
// continuation is not sent behind the person's Cancel (FS-03.R49).
func TestCancelDuringQueuedCommandSkipsContinuation(t *testing.T) {
	a := startQueuedCommandAgent(t, "claude-acp", "hold_turn", "/compact", queuedTestPeerMail)
	waitFor(t, "command prompt", func() bool { return len(promptLogBlocks(t, a.promptLog).assignment()) >= 1 })
	if ok, err := a.c.Cancel(context.Background(), a.id); err != nil || !ok {
		t.Fatalf("Cancel = %v %v", ok, err)
	}
	waitForRuntimeStatus(t, a.c, a.id, "idle")
	time.Sleep(50 * time.Millisecond)
	if got := promptLogBlocks(t, a.promptLog).assignment(); len(got) != 1 || got[0][0] != "/compact" {
		t.Fatalf("assignment prompts after Cancel = %q, want only the command", got)
	}
	if unread, err := a.st.UnreadCount(a.id); err != nil || unread != 1 {
		t.Fatalf("unread after cancelled command = %d %v, want the continuation's mail still pending", unread, err)
	}
}

func TestLateCompletedQueuedCommandStaysDeliveredAfterCancel(t *testing.T) {
	a := startQueuedCommandAgent(t, "claude-acp", "hold_turn", "/compact",
		"FAKEACP_HOLD_SILENT=1", "FAKEACP_HOLD_IGNORE_CANCEL=1")
	waitFor(t, "command prompt", func() bool { return len(promptLogBlocks(t, a.promptLog).assignment()) == 1 })
	if ok, err := a.c.Cancel(context.Background(), a.id); err != nil || !ok {
		t.Fatalf("Cancel = %v %v", ok, err)
	}
	if err := os.WriteFile(a.holdFile, []byte("go"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitForRuntimeStatus(t, a.c, a.id, "idle")
	if status, err := a.st.ReadStatus(a.id); err != nil || status.Detail != "cancelled" {
		t.Fatalf("status = %+v, %v; want cancelled", status, err)
	}
	if got := promptLogBlocks(t, a.promptLog).assignment(); len(got) != 1 || got[0][0] != "/compact" {
		t.Fatalf("provider prompts = %q, want only the command", got)
	}
	if receipt := a.receipt(t); receipt.Delivery != "submitted" {
		t.Errorf("delivery = %q, want submitted", receipt.Delivery)
	}
	if offers, _, err := a.st.AttachmentRecoveries(a.id, 0, 20); err != nil || len(offers) != 0 {
		t.Errorf("recovery offers = %v, %v, want none", offers, err)
	}
}

// COMPACT-WAIT-1 sibling (FS-03.R33, FS-06): at normal idle, pending peer mail
// is not appended to a person's command, where it would become the command's
// arguments and be marked delivered unseen. It stays unread for the next turn,
// which carries it as usual.
func TestIdleCommandLeavesPeerMailForNextTurn(t *testing.T) {
	for _, backend := range []string{"codex-acp", "claude-acp"} {
		t.Run(backend, func(t *testing.T) {
			c, spec := newChatTest(t, "stream_text")
			spec.BackendType = backend
			promptLog := filepath.Join(t.TempDir(), "prompts.log")
			spec.Env = append(spec.Env, "FAKEACP_PROMPT_LOG="+promptLog,
				`FAKEACP_COMMANDS=[{"name":"compact","description":"Compact the conversation"}]`)
			ctx := context.Background()
			h, err := c.Start(ctx, spec)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = c.Stop(ctx, h.AgentID) })
			waitFor(t, "advertised commands", func() bool { cmds, _ := c.Commands(h.AgentID); return len(cmds) == 1 })
			if _, err := c.store.InsertMessage(state.Message{FromAgent: "a_sender", FromAddress: "reviewer@test", FromName: "Nova",
				ToAgent: h.AgentID, Subject: "Review", Body: "Please review."}); err != nil {
				t.Fatal(err)
			}
			sent := func(text string, n int) []string {
				if err := c.SendPrompt(ctx, h.AgentID, text); err != nil {
					t.Fatalf("SendPrompt %q: %v", text, err)
				}
				waitFor(t, "prompt", func() bool { return len(promptLogBlocks(t, promptLog)) >= n })
				waitTurnSettled(t, c, h.AgentID)
				all := promptLogBlocks(t, promptLog)
				return all[len(all)-1]
			}
			base := len(promptLogBlocks(t, promptLog))
			if got := sent("/compact", base+1); len(got) != 1 || got[0] != "/compact" {
				t.Fatalf("command prompt = %q, want exactly /compact", got)
			}
			if unread, err := c.store.UnreadCount(h.AgentID); err != nil || unread != 1 {
				t.Fatalf("unread after command = %d %v, want the mail still pending", unread, err)
			}
			if got := sent("hello", base+2); !strings.Contains(strings.Join(got, "\n"), "Please review.") {
				t.Fatalf("next prompt = %q, want it to carry the pending mail", got)
			}
		})
	}
}

// A transient failure update that the command's clean end_turn recovers is
// not a failed command: completion counts the turn successful, so the
// continuation must still be sent (recoveredByTerminalSuccess).
func TestQueuedCommandRecoveredFailureUpdateStillContinues(t *testing.T) {
	a := startQueuedCommandAgent(t, "claude-acp", "stream_text", "/compact",
		"FAKEACP_CAPS=1", "FAKEACP_FAILURE_UPDATE="+quotaFailure("turn-1:error", 1, "connection", "error", "retry"))
	waitFor(t, "two assignment prompts", func() bool { return len(promptLogBlocks(t, a.promptLog).assignment()) >= 2 })
	waitForRuntimeStatus(t, a.c, a.id, "idle")
	if got := promptLogBlocks(t, a.promptLog).assignment(); len(got) != 2 || got[0][0] != "/compact" {
		t.Fatalf("assignment prompts = %q, want command then continuation", got)
	}
}

func TestInvokesAdvertisedCommandMatchesComposerInvocation(t *testing.T) {
	as := &agentState{commands: []CommandItem{{Name: "compact"}, {Name: "$review"}}}
	for text, want := range map[string]bool{
		"/compact": true, " /compact \n": true, "/Compact": true, "/compact focus on tests": true,
		"/compact\tfocus": true, "/compact\nfocus": true, "/$review": true,
		"/ compact": false, "/compacted": false, "compact": false, "please /compact": false, "/": false, "/other": false,
	} {
		if got := as.invokesAdvertisedCommand(text); got != want {
			t.Errorf("invokesAdvertisedCommand(%q) = %v, want %v", text, got, want)
		}
	}
}
