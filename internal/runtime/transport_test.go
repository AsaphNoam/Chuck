package runtime

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// feedTransport runs a transport whose read side is the given NDJSON text and
// whose write side is discarded. Returns the transport and a func to wait for
// the read loop to finish.
func feedTransport(t *testing.T, ndjson string, onNote func(string, json.RawMessage), onReq func(*IncomingRequest)) (*Transport, func()) {
	t.Helper()
	tr := NewTransport(io.Discard, onNote, onReq)
	done := make(chan struct{})
	go func() {
		_ = tr.Run(strings.NewReader(ndjson))
		close(done)
	}()
	return tr, func() {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("transport read loop did not finish")
		}
	}
}

// TestTransportBigFrame feeds a single notification whose params exceed 64 KiB,
// locking in the 8 MiB scanner buffer (techspec §2). A default bufio cap would
// drop this frame with bufio.ErrTooLong.
func TestTransportBigFrame(t *testing.T) {
	big := strings.Repeat("x", 100*1024) // 100 KiB > default 64 KiB cap
	frame := mustFrame(t, rpcMessage{
		JSONRPC: jsonrpcVersion,
		Method:  "session/update",
		Params:  json.RawMessage(`{"text":"` + big + `"}`),
	})

	var got json.RawMessage
	var mu sync.Mutex
	_, wait := feedTransport(t, frame+"\n", func(method string, params json.RawMessage) {
		mu.Lock()
		got = params
		mu.Unlock()
	}, nil)
	wait()

	mu.Lock()
	defer mu.Unlock()
	var payload struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(got, &payload); err != nil {
		t.Fatalf("unmarshal big params: %v", err)
	}
	if len(payload.Text) != len(big) {
		t.Fatalf("big frame truncated: got %d bytes, want %d", len(payload.Text), len(big))
	}
}

// TestTransportMalformedThenValid feeds a bad line followed by a valid
// notification, asserting resync: the bad line is skipped and the good frame
// still dispatches (techspec §8.3).
func TestTransportMalformedThenValid(t *testing.T) {
	good := mustFrame(t, rpcMessage{
		JSONRPC: jsonrpcVersion,
		Method:  "session/update",
		Params:  json.RawMessage(`{"ok":true}`),
	})
	ndjson := "{this is not valid json}\n" + good + "\n"

	var methods []string
	var mu sync.Mutex
	_, wait := feedTransport(t, ndjson, func(method string, _ json.RawMessage) {
		mu.Lock()
		methods = append(methods, method)
		mu.Unlock()
	}, nil)
	wait()

	mu.Lock()
	defer mu.Unlock()
	if len(methods) != 1 || methods[0] != "session/update" {
		t.Fatalf("resync failed: got notifications %v, want [session/update]", methods)
	}
}

// Regression (review fix): when the transport shuts down (crash/EOF) with a Call
// in flight, the pending Call must receive the errTransportClosed SENTINEL so the
// chat runtime's errors.Is(err, errTransportClosed) guard matches and it doesn't
// spuriously emit error{protocol} + a second turn_end. Previously shutdown wrapped
// a fresh *rpcError with the same message, which errors.Is could never match.
func TestTransportCallErrTransportClosedOnShutdown(t *testing.T) {
	respR, respW := io.Pipe() // transport reads from respR; closing respW → EOF
	tr := NewTransport(io.Discard, nil, nil)
	go func() { _ = tr.Run(respR) }()

	errc := make(chan error, 1)
	go func() {
		_, err := tr.Call(context.Background(), "session/prompt", map[string]any{})
		errc <- err
	}()
	// Let the Call register as pending, then close the read side (transport EOF).
	time.Sleep(50 * time.Millisecond)
	_ = respW.Close()

	select {
	case err := <-errc:
		if !errors.Is(err, errTransportClosed) {
			t.Fatalf("Call err = %v, want errors.Is errTransportClosed", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Call did not return after transport shutdown")
	}
}

// TestTransportCallResponse exercises request/response correlation: a Call
// blocks until a matching-id response arrives.
func TestTransportCallResponse(t *testing.T) {
	// Use an io.Pipe so the test can hand-write the response after seeing the
	// request id on the write side.
	reqR, reqW := io.Pipe()   // we read what the transport writes
	respR, respW := io.Pipe() // we write responses the transport reads

	tr := NewTransport(reqW, nil, nil)
	go tr.Run(respR)

	// Reader goroutine: parse the outgoing request, reply with its id.
	go func() {
		sc := bufio.NewScanner(reqR)
		sc.Buffer(make([]byte, 0, 64*1024), maxFrameBytes)
		for sc.Scan() {
			var m rpcMessage
			if err := json.Unmarshal(sc.Bytes(), &m); err != nil || m.ID == nil {
				continue
			}
			resp := mustFrameBytes(rpcMessage{
				JSONRPC: jsonrpcVersion, ID: m.ID,
				Result: json.RawMessage(`{"sessionId":"fake-sess-1"}`),
			})
			respW.Write(append(resp, '\n'))
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res, err := tr.Call(ctx, "session/new", map[string]any{"cwd": "/tmp"})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	var out struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	if out.SessionID != "fake-sess-1" {
		t.Fatalf("sessionId = %q, want fake-sess-1", out.SessionID)
	}
}

// TestTransportIncomingRequestRespond asserts a peer→us request reaches the
// handler and Respond writes a reply (the withhold-then-respond mechanism that
// powers permission gating in 1.4).
func TestTransportIncomingRequestRespond(t *testing.T) {
	// JSON-RPC 2.0 allows numeric and string ids; the Antigravity 1.5.20 front
	// process sends string ids, and the reply must echo each one exactly.
	for _, id := range []string{`7`, `"jetski-acp-front:2"`} {
		t.Run(id, func(t *testing.T) {
			var out strings.Builder
			tr := NewTransport(&lockedWriter{w: &out}, nil, nil)

			var captured *IncomingRequest
			var mu sync.Mutex
			tr.onRequest = func(req *IncomingRequest) {
				mu.Lock()
				captured = req
				mu.Unlock()
			}

			reqFrame := mustFrame(t, rpcMessage{
				JSONRPC: jsonrpcVersion, ID: json.RawMessage(id),
				Method: "session/request_permission",
				Params: json.RawMessage(`{"toolCall":{"toolCallId":"tc_1"}}`),
			})
			_, wait := feedTransportWith(t, tr, reqFrame+"\n")
			wait()

			mu.Lock()
			req := captured
			mu.Unlock()
			if req == nil {
				t.Fatal("incoming request not delivered to handler")
			}
			if req.Method != "session/request_permission" || string(req.ID) != id {
				t.Fatalf("unexpected request: id=%s method=%q", req.ID, req.Method)
			}
			if err := req.Respond(map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "o1"}}); err != nil {
				t.Fatalf("Respond: %v", err)
			}
			// A second response is rejected.
			if err := req.Respond(map[string]any{}); err == nil {
				t.Fatal("second Respond should error")
			}
			if !strings.Contains(out.String(), `"optionId":"o1"`) || !strings.Contains(out.String(), `"id":`+id) {
				t.Fatalf("response not written with the request id: %q", out.String())
			}
		})
	}
}

// ANTIGRAVITY-RPC-1 (TS-04.R117): a request whose id is neither a string nor
// a number never reaches the handler, so it cannot create a pending approval;
// the next well-formed request still dispatches.
func TestTransportDropsRequestsWithMalformedIDs(t *testing.T) {
	var ids []string
	var mu sync.Mutex
	onReq := func(req *IncomingRequest) {
		mu.Lock()
		ids = append(ids, string(req.ID))
		mu.Unlock()
	}
	var ndjson strings.Builder
	for _, id := range []string{`true`, `false`, `{"n":1}`, `[1]`, `9`} {
		ndjson.WriteString(mustFrame(t, rpcMessage{JSONRPC: jsonrpcVersion, ID: json.RawMessage(id),
			Method: "session/request_permission", Params: json.RawMessage(`{}`)}) + "\n")
	}
	_, wait := feedTransport(t, ndjson.String(), nil, onReq)
	wait()
	mu.Lock()
	defer mu.Unlock()
	if len(ids) != 1 || ids[0] != `9` {
		t.Fatalf("handler saw ids %v, want only the numeric id 9", ids)
	}
}

// A response carrying an id this client never issued, whether a string that
// spells the pending number or a malformed shape, leaves the pending integer
// Call waiting for its own reply.
func TestTransportIgnoresResponseToForeignID(t *testing.T) {
	reqR, reqW := io.Pipe()
	respR, respW := io.Pipe()
	tr := NewTransport(reqW, nil, nil)
	go func() { _ = tr.Run(respR) }()
	t.Cleanup(func() { _ = respW.Close() })

	go func() {
		sc := bufio.NewScanner(reqR)
		for sc.Scan() {
			var m rpcMessage
			if json.Unmarshal(sc.Bytes(), &m) != nil || !m.hasID() {
				continue
			}
			for _, foreign := range []string{`"` + string(m.ID) + `"`, `true`, `{"id":` + string(m.ID) + `}`} {
				_, _ = respW.Write(append(mustFrameBytes(rpcMessage{JSONRPC: jsonrpcVersion, ID: json.RawMessage(foreign),
					Result: json.RawMessage(`{"from":"foreign"}`)}), '\n'))
			}
			_, _ = respW.Write(append(mustFrameBytes(rpcMessage{JSONRPC: jsonrpcVersion, ID: m.ID,
				Result: json.RawMessage(`{"from":"peer"}`)}), '\n'))
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res, err := tr.Call(ctx, "session/new", map[string]any{})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if string(res) != `{"from":"peer"}` {
		t.Fatalf("Call result = %s, want the reply to its own integer id", res)
	}
}

// --- helpers ---

func mustFrame(t *testing.T, m rpcMessage) string {
	t.Helper()
	return string(mustFrameBytes(m))
}

func mustFrameBytes(m rpcMessage) []byte {
	b, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	return b
}

// feedTransportWith runs an already-constructed transport against ndjson.
func feedTransportWith(t *testing.T, tr *Transport, ndjson string) (*Transport, func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		_ = tr.Run(strings.NewReader(ndjson))
		close(done)
	}()
	return tr, func() {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("transport read loop did not finish")
		}
	}
}

// lockedWriter serializes concurrent writes for tests that read the output.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// TS-01.R54 step 4: the pre-write hook runs with the write slot held and
// before the first byte. Its refusal writes nothing; a closed transport never
// reaches it; a successful hook is followed by the frame.
func TestTransportCallBeforeWriteFencesTheFirstByte(t *testing.T) {
	var out strings.Builder
	w := &lockedWriter{w: &out}
	tr := NewTransport(w, nil, nil)
	refused := errors.New("not recorded")
	ran := 0
	if _, err := tr.CallBeforeWrite(context.Background(), "session/prompt", map[string]any{}, func() error { ran++; return refused }); !errors.Is(err, refused) {
		t.Fatalf("refused hook err = %v", err)
	}
	w.mu.Lock()
	written := out.Len()
	w.mu.Unlock()
	if ran != 1 || written != 0 {
		t.Fatalf("refused hook ran %d times and wrote %d bytes", ran, written)
	}

	respR, respW := io.Pipe()
	go func() { _ = tr.Run(respR) }()
	errc := make(chan error, 1)
	go func() {
		_, err := tr.CallBeforeWrite(context.Background(), "session/prompt", map[string]any{}, func() error {
			w.mu.Lock()
			defer w.mu.Unlock()
			if out.Len() != 0 {
				return errors.New("bytes preceded the hook")
			}
			return nil
		})
		errc <- err
	}()
	waitFor(t, "the frame after a successful hook", func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return strings.Contains(out.String(), `"method":"session/prompt"`)
	})
	_ = respW.Close()
	if err := <-errc; !errors.Is(err, errTransportClosed) {
		t.Fatalf("written call err = %v", err)
	}
	if _, err := tr.CallBeforeWrite(context.Background(), "session/prompt", map[string]any{}, func() error {
		t.Fatal("hook ran on a closed transport")
		return nil
	}); !errors.Is(err, errTransportClosed) {
		t.Fatalf("closed transport err = %v", err)
	}
}

func TestTransportCancelableClaimWaitsForWriteSlot(t *testing.T) {
	var wire bytes.Buffer
	tr := NewTransport(&wire, nil, nil)
	tr.writeSlot <- struct{}{}
	defer func() { <-tr.writeSlot }()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := tr.CallBeforeWrite(ctx, "session/prompt", nil, func() error {
			return errors.New("slot cancellation reached the pre-write hook")
		})
		done <- err
	}()
	waitFor(t, "registered Call waiting on the write slot", func() bool {
		tr.mu.Lock()
		defer tr.mu.Unlock()
		return len(tr.pending) == 1
	})
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || wire.Len() != 0 {
			t.Fatalf("cancelled call wrote %d bytes, error %v", wire.Len(), err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled call still waiting on a busy write slot")
	}
}
