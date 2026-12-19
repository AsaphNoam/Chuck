// FS-03.A62, FS-03.A64, FS-03.A65: ordered input, held ownership and capability limits.
package runtime

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/AsaphNoam/Chuck/internal/attachment"
	"github.com/AsaphNoam/Chuck/internal/state"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func imageBytes(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestAttachmentPromptMaximumNativeWireAndFileOrder(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	home := t.TempDir()
	c.transcriptHome = home
	dump := filepath.Join(t.TempDir(), "prompt.json")
	spec.Env = append(spec.Env, "FAKEACP_IMAGE_INPUT=1", "FAKEACP_PROMPT_DUMP="+dump)
	h, err := c.Start(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Stop(context.Background(), h.AgentID) })
	ch, unsub, _ := c.Subscribe(h.AgentID)
	defer unsub()
	data := imageBytes(t)
	data = append(data, make([]byte, 10*1024*1024-len(data))...)
	img, err := attachment.New(home).Put(h.AgentID, "picture.png", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	file, err := attachment.New(home).Put(h.AgentID, "notes.txt", strings.NewReader("uploaded notes"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := attachment.New(home).Put(h.AgentID, "second.png", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	thirdData := imageBytes(t)
	thirdData = append(thirdData, make([]byte, 5*1024*1024-int(file.Size)-len(thirdData))...)
	third, err := attachment.New(home).Put(h.AgentID, "third.png", bytes.NewReader(thirdData))
	if err != nil {
		t.Fatal(err)
	}
	m := Message{Text: "exact text", Attachments: []attachment.Descriptor{img, file, second, third}, RequestID: "req-native"}
	if held, err := c.SendMessageOrHold(context.Background(), h.AgentID, m); err != nil || held {
		t.Fatalf("send=%v %v", held, err)
	}
	events := drainTurnWithin(t, ch, 20*time.Second) // 15 MiB of attachments
	raw, err := os.ReadFile(dump)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Prompt []map[string]any `json:"prompt"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if len(wire.Prompt) != 6 || wire.Prompt[0]["text"] != "exact text" || wire.Prompt[1]["type"] != "image" || wire.Prompt[2]["type"] != "resource_link" || wire.Prompt[4]["type"] != "image" || wire.Prompt[5]["type"] != "image" {
		t.Fatalf("wire order or exact text changed")
	}
	decoded, err := base64.StdEncoding.DecodeString(wire.Prompt[1]["data"].(string))
	if err != nil || !bytes.Equal(decoded, data) {
		t.Fatal("native image bytes changed")
	}
	if !strings.HasPrefix(wire.Prompt[2]["uri"].(string), "file://") {
		t.Fatal("file reference is not a local URI")
	}
	for _, ev := range events {
		if bytes.Contains(ev.Data, []byte(wire.Prompt[1]["data"].(string))) {
			t.Fatal("inline image entered transcript")
		}
		if ev.Type == EvUserPrompt {
			var d UserPromptData
			json.Unmarshal(ev.Data, &d)
			if d.RequestID != m.RequestID || len(d.Attachments) != 4 || d.Attachments[0] != img || d.Attachments[1] != file || d.Attachments[2] != second || d.Attachments[3] != third {
				t.Fatal("accepted message identity changed")
			}
		}
	}
}

func TestUnsupportedNativeImageRefusesBeforeHold(t *testing.T) {
	c, h, _, _, _ := busyAgent(t)
	home := t.TempDir()
	c.transcriptHome = home
	d, err := attachment.New(home).Put(h.AgentID, "picture.png", bytes.NewReader(imageBytes(t)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.SendMessageOrHold(context.Background(), h.AgentID, Message{Attachments: []attachment.Descriptor{d}}); !errors.Is(err, ErrAttachmentCapability) {
		t.Fatalf("unsupported=%v", err)
	}
	m, _, _ := c.HeldMessage(h.AgentID)
	if !m.empty() {
		t.Fatal("refused image was held")
	}
}

func TestAttachmentOnlyHeldPromotionPreservesIdentityAndFallbackOnce(t *testing.T) {
	for _, outcome := range []string{"injected", "promptRequired"} {
		t.Run(outcome, func(t *testing.T) {
			steerLog := filepath.Join(t.TempDir(), "steer.log")
			c, h, _, release, promptLog := busyAgent(t, "FAKEACP_STEERING=1", "FAKEACP_IMAGE_INPUT=1", "FAKEACP_STEER_LOG="+steerLog, "FAKEACP_STEER_OUTCOME="+outcome)
			history := recordHistory(c)
			home := t.TempDir()
			c.transcriptHome = home
			d, err := attachment.New(home).Put(h.AgentID, "image.png", bytes.NewReader(imageBytes(t)))
			if err != nil {
				t.Fatal(err)
			}
			m := Message{Attachments: []attachment.Descriptor{d}, RequestID: "held-image"}
			if held, err := c.SendMessageOrHold(context.Background(), h.AgentID, m); err != nil || !held {
				t.Fatalf("hold=%v %v", held, err)
			}
			got, _, _ := c.HeldMessage(h.AgentID)
			if got.RequestID != m.RequestID || len(got.Attachments) != 1 || got.Attachments[0] != d {
				t.Fatal("held identity changed")
			}
			got.Attachments[0].Name = "client-mutated"
			again, _, _ := c.HeldMessage(h.AgentID)
			if again.Attachments[0].Name != d.Name {
				t.Fatal("held slice aliases caller")
			}
			if _, err := c.SteerMessage(context.Background(), h.AgentID, Message{}); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(steerLog)
			if err != nil {
				t.Fatal(err)
			}
			var wire struct {
				Prompt []map[string]any `json:"prompt"`
			}
			json.Unmarshal(bytes.TrimSpace(raw), &wire)
			if len(wire.Prompt) != 1 || wire.Prompt[0]["type"] != "image" {
				t.Fatal("attachment-only steer changed")
			}
			if outcome == "promptRequired" {
				waitForPrompts(t, promptLog, 2)
			} else {
				waitForPrompts(t, promptLog, 1)
			}
			release()
			waitForRuntimeStatus(t, c, h.AgentID, "idle")
			events := history()
			var pendingSeq int64
			var settlement SteerResolutionData
			ordinary := 0
			for _, ev := range events {
				switch ev.Type {
				case EvUserPrompt:
					var d UserPromptData
					json.Unmarshal(ev.Data, &d)
					if d.RequestID == m.RequestID {
						if d.SteerPending {
							if pendingSeq != 0 {
								t.Fatal("attachment Steer recorded twice")
							}
							pendingSeq = ev.Seq
						} else {
							ordinary++
						}
					}
				case EvSteerResolution:
					json.Unmarshal(ev.Data, &settlement)
				}
			}
			wantOutcome, wantOrdinary := "accepted", 0
			if outcome == "promptRequired" {
				wantOutcome, wantOrdinary = "retracted", 1
			}
			if pendingSeq == 0 || settlement.PromptSeq != pendingSeq || settlement.Outcome != wantOutcome || ordinary != wantOrdinary {
				t.Fatalf("pending seq %d settlement %+v ordinary prompts %d, want %s and %d ordinary", pendingSeq, settlement, ordinary, wantOutcome, wantOrdinary)
			}
		})
	}
}

// FS-03.R132: a sixth Send is refused without changing the five accepted
// entries or their order, and the refused receipt stays prepared for the
// caller's rollback.
func TestHeldReceiptFailureKeepsPreviousOwner(t *testing.T) {
	c, h, _, _, _ := busyAgent(t)
	for i := range state.ChatQueueCapacity {
		if held, err := c.SendMessageOrHold(context.Background(), h.AgentID, Message{Text: fmt.Sprintf("m%d", i), RequestID: fmt.Sprintf("q%d", i)}); err != nil || !held {
			t.Fatalf("queue %d: %v %v", i, held, err)
		}
	}
	if _, err := c.SendMessageOrHold(context.Background(), h.AgentID, Message{Text: "sixth", RequestID: "q6"}); !errors.Is(err, ErrChatQueueFull) {
		t.Fatalf("sixth send = %v, want queue full", err)
	}
	queue, err := c.store.ChatQueue(h.AgentID)
	if err != nil || len(queue) != state.ChatQueueCapacity || queue[0].RequestID != "q0" || queue[4].RequestID != "q4" {
		t.Fatalf("queue after refusal = %+v %v", queue, err)
	}
	if rec, err := c.store.AttachmentReceipt(h.AgentID, "q6"); err != nil || rec.Delivery != "prepared" {
		t.Fatalf("refused receipt = %+v %v", rec, err)
	}
}

func TestStoppedOrCrashedInflightSteerIsNeverReleasedForRecovery(t *testing.T) {
	for _, exit := range []string{"stop", "crash"} {
		t.Run(exit, func(t *testing.T) {
			dir := t.TempDir()
			log := filepath.Join(dir, "steer.log")
			var history func() []Event
			c, h, _, _, _ := busyAgentRecording(t, &history, "FAKEACP_STEERING=1", "FAKEACP_STEER_LOG="+log, "FAKEACP_STEER_ACK_FILE="+filepath.Join(dir, "never-release"))
			home := t.TempDir()
			c.transcriptHome = home
			d, err := attachment.New(home).Put(h.AgentID, "notes.txt", strings.NewReader("selected contents"))
			if err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			states := []string{}
			c.SetMessageOutcomeHandler(func(_ string, id, state string) error {
				if id == "in-flight" {
					mu.Lock()
					states = append(states, state)
					mu.Unlock()
				}
				return nil
			})
			result := make(chan error, 1)
			go func() {
				_, err := c.SteerMessage(context.Background(), h.AgentID, Message{Text: "steer", Attachments: []attachment.Descriptor{d}, RequestID: "in-flight"})
				result <- err
			}()
			waitForPrompts(t, log, 1)
			pending := false
			for _, ev := range history() {
				var prompt UserPromptData
				if ev.Type == EvUserPrompt && json.Unmarshal(ev.Data, &prompt) == nil && prompt.RequestID == "in-flight" {
					pending = prompt.SteerPending
				}
			}
			if !pending {
				t.Fatal("provider got Steer before its pending row was recorded")
			}
			if exit == "stop" {
				if err := c.Stop(context.Background(), h.AgentID); err != nil {
					t.Fatal(err)
				}
			} else {
				as, err := c.lookup(h.AgentID)
				if err != nil {
					t.Fatal(err)
				}
				if err := as.cmd.Process.Kill(); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case err := <-result:
				if !errors.Is(err, ErrMessageAccepted) {
					t.Fatalf("ambiguous steer=%v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("steer did not settle after exit")
			}
			mu.Lock()
			defer mu.Unlock()
			if len(states) < 2 || states[0] != "unknown" || states[len(states)-1] != "unknown" {
				t.Fatalf("in-flight outcomes=%v", states)
			}
			for _, state := range states {
				if state == "released" {
					t.Fatal("in-flight steer became a duplicate-prone recovery")
				}
			}
		})
	}
}

type messageTestWriter struct {
	mu     sync.Mutex
	file   *os.File
	synced bool
}

func (w *messageTestWriter) Append(ev Event) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	b, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	_, err = w.file.Write(append(b, '\n'))
	return err
}
func (w *messageTestWriter) Sync() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	err := w.file.Sync()
	w.synced = err == nil
	return err
}
func (w *messageTestWriter) Close() error   { return w.file.Close() }
func (w *messageTestWriter) Discard() error { w.file.Close(); return os.Remove(w.file.Name()) }
func (w *messageTestWriter) NextSeq() int64 { return 1 }

type markerFaultWriter struct {
	*messageTestWriter
	marker    bool
	appended  chan struct{}
	proceed   chan struct{}
	failSync  bool
	afterSync func()
}

func (w *markerFaultWriter) Append(event Event) error {
	w.marker = event.Type == EvPromptWritten
	return w.messageTestWriter.Append(event)
}

func (w *markerFaultWriter) Sync() error {
	if !w.marker {
		return w.messageTestWriter.Sync()
	}
	close(w.appended)
	<-w.proceed
	if w.failSync {
		return errors.New("injected marker sync failure")
	}
	err := w.messageTestWriter.Sync()
	w.afterSync()
	return err
}

func TestChatQueueUnwrittenMarkerFaults(t *testing.T) {
	for _, sendNow := range []bool{false, true} {
		for _, failSync := range []bool{false, true} {
			t.Run(fmt.Sprintf("send_now=%t/sync_failure=%t", sendNow, failSync), func(t *testing.T) {
				c, spec := newChatTest(t, "stream_text")
				home := t.TempDir()
				path := filepath.Join(home, "log.ndjson")
				file, err := os.Create(path)
				if err != nil {
					t.Fatal(err)
				}
				writer := &markerFaultWriter{messageTestWriter: &messageTestWriter{file: file}, appended: make(chan struct{}), proceed: make(chan struct{}), failSync: failSync}
				proceed := sync.OnceFunc(func() { close(writer.proceed) })
				defer proceed()
				c.SetPersistence(home, func(string, string, *SessionMetaData) (TranscriptWriter, error) { return writer, nil }, &removalIndexer{})
				dump := filepath.Join(home, "provider-prompt.json")
				spec.Env = append(spec.Env, "FAKEACP_PROMPT_DUMP="+dump)
				ctx := context.Background()
				h, err := c.Start(ctx, spec)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = c.Stop(ctx, h.AgentID) })
				as, err := c.lookup(h.AgentID)
				if err != nil {
					t.Fatal(err)
				}
				writer.afterSync = func() { as.transport.shutdown(errors.New("injected shutdown before Call")) }
				events, unsubscribe := as.hub.Subscribe()
				defer unsubscribe()
				message := Message{Text: "private pre-write marker test", RequestID: "marker-request"}
				admission := make(chan error, 1)
				if sendNow {
					if err := c.ensureMessageReceipt(as, &message); err != nil {
						t.Fatal(err)
					}
					row, err := c.store.QueueChatInput(h.AgentID, message.RequestID, state.ChatEnqueue{Generation: as.queueGeneration()})
					if err != nil {
						t.Fatal(err)
					}
					defer func() {
						if rec, _, _, err := c.store.ChatQueueAdmission(h.AgentID, "admit-marker"); err != nil || rec.Delivery != "released" {
							t.Errorf("Send now replay: %+v %v", rec, err)
						}
					}()
					go func() { admission <- c.SendNow(ctx, h.AgentID, "admit-marker", row.QueueEntryID, row.Revision) }()
				} else {
					go func() { _, err := c.SendMessageOrHold(ctx, h.AgentID, message); admission <- err }()
				}
				select {
				case <-writer.appended:
				case <-time.After(5 * time.Second):
					t.Fatal("marker did not reach sync barrier")
				}
				raw, err := os.ReadFile(path)
				if err != nil || !bytes.Contains(raw, []byte(`"type":"prompt_written"`)) {
					t.Fatalf("marker not readable at sync barrier: %s %v", raw, err)
				}
				if rec, err := c.store.AttachmentReceipt(h.AgentID, message.RequestID); err != nil || rec.Delivery != "claimed" {
					t.Fatalf("premature writing receipt: %+v %v", rec, err)
				}
				select {
				case err := <-admission:
					if err != nil {
						t.Fatalf("admission failed while the marker was blocked: %v", err)
					}
				case <-time.After(time.Second):
					t.Fatal("the claimed receipt did not acknowledge admission before marker sync")
				}
			inspect:
				for {
					select {
					case event := <-events:
						if event.Type == EvUserPrompt {
							t.Fatal("claimed prompt reached the live stream")
						}
					default:
						break inspect
					}
				}
				proceed()
				waitFor(t, "release of unwritten marker", func() bool {
					rec, err := c.store.AttachmentReceipt(h.AgentID, message.RequestID)
					return err == nil && rec.Delivery == "released" && rec.ReleaseReason == "unsent"
				})
				if _, err := os.Stat(dump); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("an unwritten prompt reached the provider")
				}
			})
		}
	}
}

type partialPromptWriter struct {
	io.Writer
	entered chan struct{}
}

func (w partialPromptWriter) Write(frame []byte) (int, error) {
	if bytes.Contains(frame, []byte(`"method":"session/prompt"`)) {
		written, err := w.Writer.Write(frame[:len(frame)/2])
		close(w.entered)
		return written, err
	}
	return w.Writer.Write(frame)
}

func TestChatQueuePartialFrameKeepsPossibleDelivery(t *testing.T) {
	c, h, events, as := startQuotaTestAgent(t, "stream_text")
	tr := as.transport
	tr.writeSlot <- struct{}{}
	entered := make(chan struct{})
	tr.w = partialPromptWriter{Writer: tr.w, entered: entered}
	<-tr.writeSlot
	requestID := "partial-frame"
	if _, err := c.SendMessageOrHold(t.Context(), h.AgentID, Message{Text: "a partially written prompt", RequestID: requestID}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the partial frame did not reach the writer")
	}
	waitFor(t, "possible-delivery settlement", func() bool {
		rec, err := c.store.AttachmentReceipt(h.AgentID, requestID)
		return err == nil && rec.Delivery == "unknown"
	})
	select {
	case event := <-events:
		if event.Type != EvUserPrompt || !bytes.Contains(event.Data, []byte(requestID)) {
			t.Fatalf("the writing receipt did not publish its prompt: %+v", event)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing visible prompt")
	}
	if status, err := c.store.AttachmentRecoveryStatus(h.AgentID, requestID); err != nil || status != "offered" {
		t.Fatalf("partial prompt recovery %q %v", status, err)
	}
}

func TestReceiptFailureAfterDurableMessageNeverRequestsByteRollback(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	home := t.TempDir()
	path := filepath.Join(home, "durable.ndjson")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := &messageTestWriter{file: f}
	c.SetPersistence(home, func(string, string, *SessionMetaData) (TranscriptWriter, error) { return w, nil }, &removalIndexer{})
	dump := filepath.Join(home, "provider-prompt.json")
	spec.Env = append(spec.Env, "FAKEACP_PROMPT_DUMP="+dump)
	h, err := c.Start(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Stop(context.Background(), h.AgentID) })
	d, err := attachment.New(home).Put(h.AgentID, "notes.txt", strings.NewReader("retained copy"))
	if err != nil {
		t.Fatal(err)
	}
	// The exact claim is lost after the user event is durable and before the
	// pre-write commit, as when a fence wins: nothing reaches the provider and
	// the owned bytes stay with the released receipt (TS-01.R54 step 4).
	c.beforePromptWrite = func(id string) {
		w.mu.Lock()
		synced := w.synced
		w.mu.Unlock()
		if id != "accepted" || !synced {
			t.Error("pre-write commit preceded synced accepted event")
		}
		rec, err := c.store.AttachmentReceipt(h.AgentID, id)
		if err != nil {
			t.Error(err)
			return
		}
		if _, err := c.store.ReleaseChatInputUnsent(h.AgentID, id, rec.ClaimTurnID); err != nil {
			t.Error(err)
		}
	}
	if _, err = c.SendMessageOrHold(context.Background(), h.AgentID, Message{Attachments: []attachment.Descriptor{d}, RequestID: "accepted"}); err != nil {
		t.Fatalf("send: %v", err)
	}
	waitFor(t, "unsent release", func() bool {
		rec, err := c.store.AttachmentReceipt(h.AgentID, "accepted")
		return err == nil && rec.Delivery == "released" && rec.ReleaseReason == "unsent"
	})
	raw, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(raw, []byte(`"request_id":"accepted"`)) {
		t.Fatal("accepted message not durable")
	}
	if _, err := os.Stat(dump); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("provider consumed a message after receipt failure")
	}
	blob, _, err := attachment.New(home).Open(h.AgentID, d.ID)
	if err != nil {
		t.Fatal("accepted message lost owned bytes")
	}
	blob.Close()
}

func TestAssistantImagePersistsBeforeEventAndStripsToolBlob(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	history := recordHistory(c)
	home := t.TempDir()
	c.transcriptHome = home
	data := imageBytes(t)
	data = append(data, make([]byte, 10*1024*1024-len(data))...)
	b := acpContentBlock{Type: "image", Data: base64.StdEncoding.EncodeToString(data), MIMEType: "image/png"}
	raw, _ := json.Marshal(b)
	outputFile := filepath.Join(t.TempDir(), "image.json")
	if err := os.WriteFile(outputFile, raw, 0600); err != nil {
		t.Fatal(err)
	}
	spec.Env = append(spec.Env, "FAKEACP_IMAGE_OUTPUT_FILE="+outputFile)
	h, err := c.Start(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Stop(context.Background(), h.AgentID) })
	ch, unsub, _ := c.Subscribe(h.AgentID)
	defer unsub()
	if err := c.SendPrompt(context.Background(), h.AgentID, "generate"); err != nil {
		t.Fatal(err)
	}
	events := drainTurnWithin(t, ch, 20*time.Second) // 10 MiB image frame
	found := false
	for _, ev := range events {
		if ev.Type != EvAssistantImage {
			continue
		}
		found = true
		var d AssistantImageData
		json.Unmarshal(ev.Data, &d)
		if d.Attachment == nil {
			t.Fatalf("image unavailable: %s", ev.Data)
		}
		f, _, err := attachment.New(home).Open(h.AgentID, d.Attachment.ID)
		if err != nil {
			t.Fatal("event precedes owned bytes")
		}
		f.Close()
	}
	if !found {
		t.Fatal("assistant image missing")
	}
	as, _ := c.lookup(h.AgentID)
	b.Data = base64.StdEncoding.EncodeToString(imageBytes(t))
	params, _ := json.Marshal(map[string]any{"update": map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "tool-1", "status": "completed", "content": []any{map[string]any{"type": "content", "content": b}}}})
	mapped := mapSessionUpdateImages(params, func(b acpContentBlock, id string) AssistantImageData { return c.persistImage(as, b, id) })
	if len(mapped) != 2 || mapped[0].Type != EvToolResult || mapped[1].Type != EvAssistantImage {
		t.Fatal("tool image ordering changed")
	}
	for _, m := range mapped {
		encoded, _ := json.Marshal(m.Data)
		if bytes.Contains(encoded, []byte(b.Data)) {
			t.Fatal("tool image blob entered transcript")
		}
	}
	bad, _ := json.Marshal(map[string]any{"update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": acpContentBlock{Type: "image", Data: "not base64", MIMEType: "image/png"}}})
	scope := activityScope{ActivityID: "child", ParentActivityID: "parent"}
	c.mapScoped(as, scope, "agent_message_chunk", bad)
	text, _ := json.Marshal(map[string]any{"update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": acpContentBlock{Type: "text", Text: "still readable"}}})
	c.mapScoped(as, scope, "agent_message_chunk", text)
	all := history()
	last := all[len(all)-2:]
	if last[0].Type != EvAssistantImage || last[1].Type != EvAssistantText || last[0].ActivityID != "child" || last[0].ParentActivityID != "parent" {
		t.Fatal("child image failure corrupted surrounding activity or ordering")
	}
	var unavailable AssistantImageData
	json.Unmarshal(last[0].Data, &unavailable)
	if unavailable.Error == "" || unavailable.Attachment != nil {
		t.Fatal("invalid base64 was retained")
	}
	c.mapScoped(as, scope, "tool_call_update", params)
	all = history()
	var childImage AssistantImageData
	json.Unmarshal(all[len(all)-1].Data, &childImage)
	if all[len(all)-1].Type != EvAssistantImage || childImage.ToolCallID != scope.toolCallID("tool-1") {
		t.Fatal("child tool image identity is not scoped")
	}
	malformed := json.RawMessage(`{"update":{"sessionUpdate":"tool_call_update","toolCallId":"tool-bad","status":"completed","content":[{"type":"content","content":{"type":"image","data":"SECRET_BASE64","mimeType":[]}}]}}`)
	for _, m := range mapSessionUpdateImages(malformed, func(b acpContentBlock, id string) AssistantImageData { return c.persistImage(as, b, id) }) {
		raw, _ := json.Marshal(m.Data)
		if bytes.Contains(raw, []byte("SECRET_BASE64")) {
			t.Fatal("malformed image metadata bypassed blob stripping")
		}
	}
}

func TestAttachmentCapabilityAdvertisementIsIndependentOfSteer(t *testing.T) {
	for _, test := range []struct {
		wire         string
		image, steer bool
	}{
		{`{"agentCapabilities":{"promptCapabilities":{"image":true}}}`, true, false},
		{`{"_meta":{"steering":{"supported":true}}}`, false, true},
		{`{"agentCapabilities":{"promptCapabilities":{"image":"yes"}}}`, false, false},
	} {
		caps := negotiateCapabilities(json.RawMessage(test.wire), clientOffer{})
		if caps.ImageInput == nil || *caps.ImageInput != test.image || decodeSteeringSupport(json.RawMessage(test.wire)) != test.steer {
			t.Fatalf("capabilities inferred outside advertisement: %s", test.wire)
		}
	}
}
