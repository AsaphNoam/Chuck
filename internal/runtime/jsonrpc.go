package runtime

import (
	"encoding/json"
	"time"
)

// JSON-RPC 2.0 message plumbing for the ACP stdio protocol. One JSON object per
// line (NDJSON). A frame is a request (id + method), a response (id, no method),
// or a notification (method, no id). See techspec §2, §8.1.

const jsonrpcVersion = "2.0"

// rpcMessage is the union of all three JSON-RPC frame shapes. The presence of
// ID and Method disambiguates: id+method = request, id only = response,
// method only = notification. ID stays raw because JSON-RPC 2.0 allows string
// ids: a peer request's id is echoed byte-for-byte (the Antigravity front
// process sends ids such as "jetski-acp-front:2"), while our own Calls use
// integers.
type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// rpcError is the JSON-RPC error object.
type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
	// arrivedAt is stamped when the transport decodes a peer error, before
	// any processing can delay it (TS-04.R105/R107).
	arrivedAt time.Time
}

// Error implements error so a peer error can be returned from Call.
func (e *rpcError) Error() string { return e.Message }

// kind classifies a decoded frame.
type frameKind int

const (
	frameUnknown      frameKind = iota
	frameRequest                // id + method (peer→us request, e.g. session/request_permission)
	frameResponse               // id, no method (reply to one of our Calls)
	frameNotification           // method, no id (e.g. session/update)
)

func (m *rpcMessage) hasID() bool {
	return len(m.ID) > 0 && string(m.ID) != "null"
}

// validID reports whether a present id has a JSON-RPC shape: a string or a
// number. The frame already decoded, so the raw value is valid JSON without
// surrounding whitespace and its first byte decides its type.
func (m *rpcMessage) validID() bool {
	switch c := m.ID[0]; {
	case c == '"', c == '-', c >= '0' && c <= '9':
		return true
	default:
		return false
	}
}

func (m *rpcMessage) kind() frameKind {
	switch {
	case m.hasID() && !m.validID():
		// A boolean, object or array id is malformed: it must not create a
		// pending approval or answer one of our Calls (TS-04.R117).
		return frameUnknown
	case m.hasID() && m.Method != "":
		return frameRequest
	case m.hasID() && m.Method == "":
		return frameResponse
	case !m.hasID() && m.Method != "":
		return frameNotification
	default:
		return frameUnknown
	}
}
