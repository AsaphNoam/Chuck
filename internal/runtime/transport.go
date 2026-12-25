package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"sync"
	"time"
)

// maxFrameBytes is the scanner's max token size. ACP tool_result/diff frames can
// be large (full file patches); the default 64 KiB bufio cap would truncate them
// (techspec §2 — "buffer enlargement is load-bearing").
const maxFrameBytes = 36 * 1024 * 1024 // 36 MiB; binary bytes remain separately bounded.

// errTransportClosed is returned to pending Calls when the read loop ends.
var errTransportClosed = errors.New("runtime: transport closed")

// IncomingRequest is a peer→us JSON-RPC request (e.g. session/request_permission)
// that expects a reply. The handler may hold it and Respond later — withholding
// the response is exactly how permission gating pauses the agent (techspec §5.1).
type IncomingRequest struct {
	// ID is the peer's id exactly as sent; JSON-RPC allows numbers or strings.
	ID     json.RawMessage
	Method string
	Params json.RawMessage

	t        *Transport
	mu       sync.Mutex
	answered bool
}

// Respond sends a success result for this request. Safe to call once; a second
// call is a no-op error.
func (r *IncomingRequest) Respond(result any) error {
	return r.reply(context.Background(), result, nil, false)
}

// RespondError sends a JSON-RPC error for this request.
func (r *IncomingRequest) RespondError(code int, message string) error {
	return r.reply(context.Background(), nil, &rpcError{Code: code, Message: message}, false)
}

func (r *IncomingRequest) respondBoundedError(ctx context.Context, code int, message string) error {
	return r.reply(ctx, nil, &rpcError{Code: code, Message: message}, true)
}

func (r *IncomingRequest) reply(ctx context.Context, result any, rerr *rpcError, bounded bool) error {
	r.mu.Lock()
	if r.answered {
		r.mu.Unlock()
		return fmt.Errorf("runtime: request %s already answered", r.ID)
	}
	r.answered = true
	r.mu.Unlock()

	msg := rpcMessage{JSONRPC: jsonrpcVersion, ID: r.ID}
	if rerr != nil {
		msg.Error = rerr
	} else {
		raw, err := json.Marshal(result)
		if err != nil {
			return fmt.Errorf("runtime: marshal response: %w", err)
		}
		msg.Result = raw
	}
	return r.t.writeMessageBefore(ctx, msg, nil, nil, bounded)
}

// Transport is one JSON-RPC-over-NDJSON stdio channel to a child process. It
// owns a serialized writer to the child's stdin and a read loop over its stdout.
// Outbound writes are serialized so concurrent Calls/Notifies/Responds never
// interleave a half-written frame (techspec §2, §8.1).
type Transport struct {
	w                             io.Writer
	writeSlot                     chan struct{}
	isolatedStdin                 io.Closer
	sourceAgent, sourceGeneration string // bound Antigravity diagnostic scope

	mu      sync.Mutex
	nextID  int64
	pending map[int64]pendingRPC
	closed  bool

	onNotification func(method string, params json.RawMessage)
	onRequest      func(req *IncomingRequest)

	done chan struct{} // closed when the read loop exits
	err  error         // read-loop terminal error (EOF or scanner error)
}

type pendingRPC struct {
	result     chan rpcResult
	onResponse func(json.RawMessage)
}

type rpcResult struct {
	result json.RawMessage
	// err is `error` (not `*rpcError`) so shutdown can deliver the
	// errTransportClosed sentinel itself — the read side uses errors.Is to
	// distinguish a crash/stop from a genuine RPC error.
	err error
}

// NewTransport builds a transport writing to w. Handlers may be nil (frames of
// that kind are then logged and dropped). Call Run with the child's stdout to
// start the read loop.
func NewTransport(w io.Writer, onNotification func(string, json.RawMessage), onRequest func(*IncomingRequest)) *Transport {
	return &Transport{
		w:              w,
		writeSlot:      make(chan struct{}, 1),
		pending:        map[int64]pendingRPC{},
		onNotification: onNotification,
		onRequest:      onRequest,
		done:           make(chan struct{}),
	}
}

// newIsolatedTransport bounds every write to a disposable adapter process.
// Closing its stdin must interrupt an in-flight write (exec.Cmd.StdinPipe).
func newIsolatedTransport(stdin io.WriteCloser, onNotification func(string, json.RawMessage), onRequest func(*IncomingRequest)) *Transport {
	t := NewTransport(stdin, onNotification, onRequest)
	t.isolatedStdin = stdin
	return t
}

// Run reads NDJSON frames from r until EOF or a fatal scanner error, dispatching
// each. It blocks; run it in a goroutine. On exit it fails all pending Calls.
// The returned error is the terminal read error (nil on clean EOF).
func (t *Transport) Run(r io.Reader) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), maxFrameBytes)

	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var msg rpcMessage
		if err := json.Unmarshal(line, &msg); err != nil {
			// Malformed frame: log truncated raw, resync on the next line
			// boundary — do not kill the session for one bad frame (§8.3).
			t.frameDiagnostic("malformed_frame", "runtime: skip malformed frame", "err", err, "raw", truncate(line, 256))
			continue
		}
		t.dispatch(&msg)
	}

	err := sc.Err()
	t.shutdown(err)
	return err
}

// dispatch routes one decoded frame by kind.
func (t *Transport) dispatch(msg *rpcMessage) {
	switch msg.kind() {
	case frameNotification:
		if t.onNotification != nil {
			t.onNotification(msg.Method, msg.Params)
		}
	case frameRequest:
		if t.onRequest != nil {
			t.onRequest(&IncomingRequest{ID: msg.ID, Method: msg.Method, Params: msg.Params, t: t})
		} else {
			t.frameDiagnostic("unhandled_request", "runtime: no handler for incoming request", "method", msg.Method, "id", string(msg.ID))
		}
	case frameResponse:
		// Guard the typed-nil trap: a nil *rpcError stored in an `error` field
		// would read as non-nil. Only set err on a genuine RPC error object.
		res := rpcResult{result: msg.Result}
		// Our Calls use integer ids, so any other id answers nothing we sent.
		var id int64
		if json.Unmarshal(msg.ID, &id) != nil {
			t.frameDiagnostic("invalid_response_id", "runtime: response to an id this client never used", "id", truncate(msg.ID, 64))
			return
		}
		if msg.Error != nil {
			if t.sourceAgent != "" {
				t.sourceDiagnostic("rpc_refused")
				msg.Error = &rpcError{Code: msg.Error.Code, Message: "Antigravity refused the request."}
			}
			msg.Error.arrivedAt = time.Now().UTC()
			res.err = msg.Error
		}
		t.deliver(id, res)
	default:
		t.frameDiagnostic("unknown_frame", "runtime: unknown frame shape", "raw", truncate(rawOf(msg), 256))
	}
}

func (t *Transport) sourceDiagnostic(reason string, attrs ...any) {
	slog.Warn("runtime: bound Antigravity diagnostic",
		append([]any{"agent", t.sourceAgent, "generation", t.sourceGeneration, "reason", reason}, attrs...)...)
}

func (t *Transport) frameDiagnostic(reason, message string, attrs ...any) {
	if t.sourceAgent != "" {
		t.sourceDiagnostic(reason)
		return
	}
	slog.Warn(message, attrs...)
}

// deliver routes a response to the waiting Call, if any.
func (t *Transport) deliver(id int64, res rpcResult) {
	t.mu.Lock()
	call, ok := t.pending[id]
	if ok {
		delete(t.pending, id)
	}
	t.mu.Unlock()
	if !ok {
		t.frameDiagnostic("unknown_response_id", "runtime: response for unknown request id", "id", id)
		return
	}
	if res.err == nil && call.onResponse != nil {
		call.onResponse(res.result)
	}
	call.result <- res
}

// shutdown closes done once and fails every pending Call.
func (t *Transport) shutdown(err error) {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	t.err = err
	pending := t.pending
	t.pending = map[int64]pendingRPC{}
	t.mu.Unlock()

	for _, call := range pending {
		call.result <- rpcResult{err: errTransportClosed}
	}
	close(t.done)
}

// Call sends a request and blocks until the response, ctx cancellation, or the
// transport closing. Returns the raw result or the peer/transport error.
func (t *Transport) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	return t.CallBeforeWrite(ctx, method, params, nil)
}

// CallBeforeWrite is Call with a hook run while the write slot is held, after
// the frame is marshaled and the final context and closure checks pass, and
// before the first byte (TS-01.R54 step 4). A hook error sends nothing and is
// returned as is. Any error before the hook runs is likewise a definite
// non-write; only an error after it succeeds may have left a partial frame.
func (t *Transport) CallBeforeWrite(ctx context.Context, method string, params any, beforeWrite func() error) (json.RawMessage, error) {
	return t.call(ctx, method, params, beforeWrite, nil, nil, false)
}

func (t *Transport) callWithWriteDeadline(ctx context.Context, method string, params any, beforeWrite func() error) (json.RawMessage, error) {
	return t.call(ctx, method, params, beforeWrite, nil, nil, true)
}

// paramsAtWrite serializes live parameters after admission, inside the write
// slot. Ordinary parameters are still serialized before the admission hook.
type paramsAtWrite func() (json.RawMessage, error)

// callOnResponse consumes a successful reply on the read goroutine, in wire
// order with notifications. The callback must use only read-loop-safe state.
func (t *Transport) callOnResponse(ctx context.Context, method string, params any, onResponse func(json.RawMessage)) (json.RawMessage, error) {
	return t.call(ctx, method, params, nil, nil, onResponse, false)
}

func (t *Transport) call(ctx context.Context, method string, params any, beforeWrite func() error, afterWrite func(), onResponse func(json.RawMessage), bounded bool) (json.RawMessage, error) {
	prepare, deferred := params.(paramsAtWrite)
	var raw json.RawMessage
	if !deferred {
		var err error
		raw, err = marshalParams(params)
		if err != nil {
			return nil, err
		}
	}

	ch := make(chan rpcResult, 1)
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil, errTransportClosed
	}
	t.nextID++
	id := t.nextID
	t.pending[id] = pendingRPC{result: ch, onResponse: onResponse}
	t.mu.Unlock()

	msg := rpcMessage{JSONRPC: jsonrpcVersion, ID: json.RawMessage(strconv.FormatInt(id, 10)), Method: method, Params: raw}
	err := t.writeMessageBefore(ctx, msg, beforeWrite, prepare, bounded)
	if afterWrite != nil {
		afterWrite()
	}
	if err != nil {
		t.mu.Lock()
		delete(t.pending, id)
		t.mu.Unlock()
		return nil, err
	}

	select {
	case <-ctx.Done():
		t.mu.Lock()
		delete(t.pending, id)
		t.mu.Unlock()
		return nil, ctx.Err()
	case res := <-ch:
		if res.err != nil {
			return nil, res.err
		}
		return res.result, nil
	}
}

// Notify sends a notification (no id, no response expected).
func (t *Transport) Notify(method string, params any) error {
	raw, err := marshalParams(params)
	if err != nil {
		return err
	}
	return t.writeMessage(context.Background(), rpcMessage{JSONRPC: jsonrpcVersion, Method: method, Params: raw})
}

// writeMessage owns the write slot through the final byte so frames never
// interleave on stdin.
func (t *Transport) writeMessage(ctx context.Context, msg rpcMessage) error {
	return t.writeMessageBefore(ctx, msg, nil, nil, false)
}

func encodeRPCFrame(msg rpcMessage) ([]byte, error) {
	msg.JSONRPC = jsonrpcVersion
	b, err := json.Marshal(msg)
	if err != nil {
		return nil, fmt.Errorf("runtime: marshal frame: %w", err)
	}
	return append(b, '\n'), nil
}

func (t *Transport) writeMessageBefore(ctx context.Context, msg rpcMessage, beforeWrite func() error, prepare paramsAtWrite, bounded bool) error {
	var b []byte
	var err error
	if prepare == nil {
		b, err = encodeRPCFrame(msg)
		if err != nil {
			return err
		}
	}
	if t.isolatedStdin == nil {
		if beforeWrite == nil && prepare == nil && !bounded {
			ctx = context.Background()
		}
	} else {
		if _, hasDeadline := ctx.Deadline(); !hasDeadline {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, QuotaCheckCleanupGrace)
			defer cancel()
		}
	}
	select {
	case t.writeSlot <- struct{}{}:
		defer func() { <-t.writeSlot }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if beforeWrite != nil || prepare != nil || bounded {
		if t.isClosed() {
			return errTransportClosed
		}
	}
	if bounded && t.isolatedStdin == nil {
		deadline, ok := ctx.Deadline()
		writer, supported := t.w.(interface{ SetWriteDeadline(time.Time) error })
		if !ok || !supported {
			return errors.New("runtime: transport does not support a bounded write")
		}
		if err := writer.SetWriteDeadline(deadline); err != nil {
			return fmt.Errorf("runtime: set transport write deadline: %w", err)
		}
		defer writer.SetWriteDeadline(time.Time{})
	}
	if beforeWrite != nil {
		if err := beforeWrite(); err != nil {
			return err
		}
	}
	if prepare != nil {
		msg.Params, err = prepare()
		if err != nil {
			return err
		}
		b, err = encodeRPCFrame(msg)
		if err != nil {
			return err
		}
	}
	var written int
	if t.isolatedStdin == nil {
		written, err = t.w.Write(b)
	} else {
		// Cancellation can leave an incomplete frame in the pipe. Retire the
		// input stream before releasing the slot, then let the owner reap the
		// process and record any session disposal still owed.
		closed := make(chan struct{})
		stop := context.AfterFunc(ctx, func() {
			_ = t.isolatedStdin.Close()
			close(closed)
		})
		written, err = t.w.Write(b)
		if !stop() {
			<-closed
			return ctx.Err()
		}
	}
	if err != nil {
		return fmt.Errorf("runtime: write frame: %w", err)
	}
	if written != len(b) {
		return fmt.Errorf("runtime: write frame: %w", io.ErrShortWrite)
	}
	return nil
}

// Done returns a channel closed when the read loop exits.
func (t *Transport) Done() <-chan struct{} { return t.done }

func (t *Transport) isClosed() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.closed
}

// Err returns the read loop's terminal error after Done is closed (nil on EOF).
func (t *Transport) Err() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.err
}

// marshalParams renders params to a RawMessage, treating nil as absent.
func marshalParams(params any) (json.RawMessage, error) {
	if params == nil {
		return nil, nil
	}
	if raw, ok := params.(json.RawMessage); ok {
		return raw, nil
	}
	b, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("runtime: marshal params: %w", err)
	}
	return b, nil
}

func truncate(b []byte, n int) string {
	if len(b) <= n {
		return string(b)
	}
	return string(b[:n]) + "…"
}

func rawOf(msg *rpcMessage) []byte {
	b, _ := json.Marshal(msg)
	return b
}
