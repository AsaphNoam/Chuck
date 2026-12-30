package runtime

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/mail"
	"net/url"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Agent questions are standard ACP form elicitation (TS-04.R118). A held
// question lives in the permission gate's pending registry under its own kind,
// sharing its mutex, published barrier and single-winner claim (INV §2/§5).

const (
	defaultQuestionTimeout = 5 * time.Minute
	maxQuestionFields      = 16
	maxQuestionOptions     = 32
	maxQuestionMessage     = 4 << 10
	maxQuestionText        = 1 << 10
	maxQuestionParams      = 64 << 10
)

// Status traces of a person gate holding the agent in waiting_input.
const (
	permissionTracePrefix = "PermissionRequest: "
	questionTrace         = "QuestionRequest"
)

// questionDetail is the held question's status detail: its first question, or
// the form's message, on one bounded line (TS-03.R101).
func questionDetail(data QuestionRequestData) string {
	text := data.Message
	for _, field := range data.Fields {
		if field.NoteFor != "" {
			continue
		}
		// Claude puts the question in the description under a short header.
		if field.Description != "" {
			text = field.Description
		} else if field.Title != "" {
			text = field.Title
		}
		break
	}
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) == 0 {
		return "Question"
	}
	return "Question: " + string(runes[:min(len(runes), 200)])
}

// IsGateTrace reports whether a status trace is a held permission or question.
// That gate raises its own permission_required/question_required notification,
// which stands in for the generic waiting_input one (TS-03.R97, FS-03.R128).
func IsGateTrace(trace string) bool {
	return trace == questionTrace || strings.HasPrefix(trace, permissionTracePrefix)
}

// Question outcomes recorded on question_resolved (TS-03.R97).
const (
	QuestionAnswered        = "answered"
	QuestionSkipped         = "skipped"
	QuestionTimedOut        = "timed_out"
	QuestionCancelled       = "cancelled"
	QuestionWithdrawn       = "withdrawn"
	QuestionSuperseded      = "superseded"
	QuestionDeliveryUnknown = "delivery_unknown"
)

// Question field kinds (TS-03.R97).
const (
	QuestionKindText    = "text"
	QuestionKindSingle  = "single"
	QuestionKindMulti   = "multi"
	QuestionKindNumber  = "number"
	QuestionKindInteger = "integer"
	QuestionKindBoolean = "boolean"
)

// QuestionOption is one choice of a single- or multiple-choice field.
type QuestionOption struct {
	Value       string `json:"value"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
}

// QuestionField is one normalized form field. A secret field never carries a
// default (FS-03.R125).
type QuestionField struct {
	Key         string           `json:"key"`
	Kind        string           `json:"kind"`
	Title       string           `json:"title,omitempty"`
	Description string           `json:"description,omitempty"`
	Required    bool             `json:"required"`
	Default     json.RawMessage  `json:"default,omitempty"`
	Options     []QuestionOption `json:"options,omitempty"`
	Format      string           `json:"format,omitempty"`
	MinLength   *int64           `json:"min_length,omitempty"`
	MaxLength   *int64           `json:"max_length,omitempty"`
	Minimum     *float64         `json:"minimum,omitempty"`
	Maximum     *float64         `json:"maximum,omitempty"`
	MinItems    *int64           `json:"min_items,omitempty"`
	MaxItems    *int64           `json:"max_items,omitempty"`
	NoteFor     string           `json:"note_for,omitempty"`
	Secret      bool             `json:"secret"`
}

// QuestionRequestData is the question_request payload and pending projection.
type QuestionRequestData struct {
	QuestionID string          `json:"question_id"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
	Message    string          `json:"message"`
	Fields     []QuestionField `json:"fields"`
	ExpiresAt  string          `json:"expires_at,omitempty"`
	Delivery   string          `json:"delivery,omitempty"`
	AnswerMode string          `json:"answer_mode,omitempty"`
	Claimed    bool            `json:"claimed,omitempty"`
}

// QuestionResolvedData is the question_resolved payload. A secret answer is
// recorded only as {"hidden": true} (TS-02.R71).
type QuestionResolvedData struct {
	QuestionID string         `json:"question_id"`
	Outcome    string         `json:"outcome"`
	RequestID  string         `json:"request_id,omitempty"`
	Answers    map[string]any `json:"answers,omitempty"`
}

// InvalidAnswerError names the field a question submission failed on. The
// question stays pending and untouched (TS-03.R97 422).
type InvalidAnswerError struct {
	Field  string
	Reason string
}

func (e *InvalidAnswerError) Error() string {
	return fmt.Sprintf("runtime: invalid answer for %q: %s", e.Field, e.Reason)
}

var (
	// ErrNoPendingQuestion: no question with that id is pending, including an
	// id that names a permission (TS-03.R97 409).
	ErrNoPendingQuestion = errors.New("runtime: no pending question")
	// ErrQuestionAlreadyResolved: the question was claimed by another outcome.
	ErrQuestionAlreadyResolved = errors.New("runtime: question already resolved")
)

// heldQuestion is the question half of a pending registry entry.
type heldQuestion struct {
	data QuestionRequestData
	// abandoned is set under as.mu before published closes when the request
	// record failed to commit; a settler then claims nothing (INV §8/§15).
	abandoned bool
	// committed is set under as.mu by the journal's post-commit hook, so the
	// pending projection never shows a question before its request event is
	// durable and appears in step with it (TS-03.R97, INV §5/§15).
	committed bool
}

// markQuestionCommitted publishes a held question once its question_request
// event commits. It runs under the journal lock with the live broadcast.
func (as *agentState) markQuestionCommitted(ev Event) {
	var head struct {
		QuestionID string `json:"question_id"`
	}
	if json.Unmarshal(ev.Data, &head) != nil || head.QuestionID == "" {
		return
	}
	as.mu.Lock()
	if p, ok := as.turn.pending[head.QuestionID]; ok && p.question != nil {
		p.question.committed = true
	}
	as.mu.Unlock()
}

func questionTimeout() time.Duration {
	if v := os.Getenv("CHUCK_QUESTION_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return defaultQuestionTimeout
}

func newQuestionID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "q_" + hex.EncodeToString(raw[:]), nil
}

func elicitationAction(action string) map[string]any { return map[string]any{"action": action} }

// asyncDelivery reports Codex's exact async marker, `_meta.codex.delivery:
// "async"`. Optional metadata of any other shape is ignored (TS-04.R119).
func asyncDelivery(meta json.RawMessage) bool {
	var m struct {
		Codex json.RawMessage `json:"codex"`
	}
	var codex struct {
		Delivery json.RawMessage `json:"delivery"`
	}
	var delivery string
	return json.Unmarshal(meta, &m) == nil && json.Unmarshal(m.Codex, &codex) == nil &&
		json.Unmarshal(codex.Delivery, &delivery) == nil && delivery == "async"
}

// onQuestionRequest admits, holds or declines one elicitation/create.
func (c *ChatRuntime) onQuestionRequest(as *agentState, req *IncomingRequest) {
	var head struct {
		Mode      string          `json:"mode"`
		SessionID *string         `json:"sessionId"`
		Meta      json.RawMessage `json:"_meta"`
	}
	if err := json.Unmarshal(req.Params, &head); err != nil {
		c.declineUnrenderable(as, activityScope{}, req, "malformed params")
		return
	}
	if asyncDelivery(head.Meta) {
		c.onAsyncQuestionRequest(as, req, head.Mode, head.SessionID)
		return
	}
	if head.Mode != "form" || head.SessionID == nil || *head.SessionID == "" {
		// URL, request-scoped and custom modes are not offered (TS-04.R118).
		slog.Info("runtime: elicitation declined", "agent", as.agentID, "mode", clip(head.Mode, 32), "session_scoped", head.SessionID != nil)
		_ = req.Respond(elicitationAction("decline"))
		return
	}
	scope, known := as.scopeFor(*head.SessionID)
	if !known {
		as.noteUnknownChild(*head.SessionID)
		_ = req.Respond(elicitationAction("cancel"))
		return
	}
	if len(req.Params) > maxQuestionParams {
		c.declineUnrenderable(as, scope, req, "params too large")
		return
	}
	data, reason := normalizeQuestion(req.Params)
	if reason != "" {
		c.declineUnrenderable(as, scope, req, reason)
		return
	}
	id, err := newQuestionID()
	if err != nil {
		slog.Error("runtime: question id", "agent", as.agentID, "err", err)
		_ = req.Respond(elicitationAction("decline"))
		return
	}
	timeout := questionTimeout()
	data.QuestionID = id
	data.ToolCallID = scope.toolCallID(data.ToolCallID)
	data.ExpiresAt = time.Now().UTC().Add(timeout).Format(time.RFC3339Nano)

	p := &pendingPerm{req: req, scope: scope, published: make(chan struct{}),
		question: &heldQuestion{data: data}, detail: questionDetail(data), trace: questionTrace}
	p.timer = time.AfterFunc(timeout, func() {
		_ = c.resolveQuestion(as, id, questionResolution{outcome: QuestionTimedOut})
	})
	as.mu.Lock()
	as.addPendingLocked(id, p)
	as.mu.Unlock()

	if _, ok := c.emitChecked(as, scope, EvQuestionRequest, data, true); !ok {
		// An unrecorded question is never shown: decline it at once, before
		// any waiting status could draw attention to it (INV §8/§15).
		as.mu.Lock()
		p.question.abandoned = true
		as.mu.Unlock()
		close(p.published)
		p.timer.Stop()
		slog.Error("runtime: question request not recorded; declined", "agent", as.agentID, "question", id)
		if _, err := c.takePendingKind(as, id, true); err == nil {
			c.markResolved(as, id)
		}
		_ = req.Respond(elicitationAction("decline"))
		return
	}
	// waiting_input follows the commit. A settler claiming the question in
	// this gap waits on published, so the waiting status still precedes its
	// resolution (INV §5, ARCH-POST027-2).
	c.updatePermissionStatus(as, p.detail, p.trace)
	close(p.published)
	slog.Info("runtime: question held", "agent", as.agentID, "question", id, "fields", fieldKeys(data.Fields))
}

// declineUnrenderable answers a form Chuck cannot render completely and records
// one notice in its place (FS-03.R125, TS-03.R97).
func (c *ChatRuntime) declineUnrenderable(as *agentState, scope activityScope, req *IncomingRequest, reason string) {
	slog.Info("runtime: unrenderable question declined", "agent", as.agentID, "reason", reason)
	_ = req.Respond(elicitationAction("decline"))
	c.noteQuestionNotShown(as, scope)
}

// noteQuestionNotShown records the one notice standing in for a question Chuck
// did not hold.
func (c *ChatRuntime) noteQuestionNotShown(as *agentState, scope activityScope) {
	c.emitIn(as, scope, EvNotice, NoticeData{Severity: "info", Title: "Question not shown",
		Description: "This agent asked for input Chuck cannot display."})
}

type questionResolution struct {
	outcome  string
	content  map[string]any // answered: sent to the peer
	recorded map[string]any // answered: journal form, secrets hidden
	// rpcCancelled answers the withdrawn request with -32800 rather than a
	// cancel action (the peer's own $/cancel_request).
	rpcCancelled bool
}

// resolveQuestion claims a question once, restores status, records the
// outcome and then answers the peer (TS-04.R118, TS-02.R71).
func (c *ChatRuntime) resolveQuestion(as *agentState, id string, r questionResolution) error {
	p, err := c.takePendingKind(as, id, true)
	if err != nil {
		return err
	}
	p.awaitPublished()
	as.mu.Lock()
	abandoned := p.question.abandoned
	as.mu.Unlock()
	if abandoned {
		return ErrNoPendingQuestion
	}
	p.timer.Stop()
	c.markResolved(as, id)
	c.restoreAfterPermission(as, "thinking", "QuestionResolved")
	data := QuestionResolvedData{QuestionID: id, Outcome: r.outcome, Answers: r.recorded}
	if _, ok := c.emitChecked(as, p.scope, EvQuestionResolved, data, true); !ok {
		// Withholding the answer would leave the agent paused with no legal
		// move; the journal's own degradation reports the failure (TS-02.R71).
		slog.Error("runtime: question resolution not recorded", "agent", as.agentID, "question", id, "outcome", r.outcome)
	}
	slog.Info("runtime: question resolved", "agent", as.agentID, "question", id, "outcome", r.outcome, "fields", answerKeys(r.recorded))
	switch {
	case r.rpcCancelled:
		_ = p.req.RespondError(-32800, "request cancelled")
	case r.outcome == QuestionAnswered:
		content := r.content
		if content == nil {
			content = map[string]any{}
		}
		_ = p.req.Respond(map[string]any{"action": "accept", "content": content})
	case r.outcome == QuestionSkipped || r.outcome == QuestionTimedOut:
		_ = p.req.Respond(elicitationAction("decline"))
	default:
		_ = p.req.Respond(elicitationAction("cancel"))
	}
	return nil
}

// AnswerQuestion submits or skips a pending question. Validation runs before
// the claim, so an invalid submission leaves the question pending and
// untouched (TS-04.R118, TS-03.R97).
func (c *ChatRuntime) AnswerQuestion(ctx context.Context, agentID, questionID, action string, answers map[string]json.RawMessage, answerMode ...string) (string, error) {
	as, err := c.lookup(agentID)
	if err != nil {
		return "", err
	}
	as.mu.Lock()
	async := as.asyncQuestions[questionID]
	asyncOutcome := as.asyncQuestionResults[questionID]
	if async != nil || asyncOutcome != "" {
		as.mu.Unlock()
		mode := ""
		if len(answerMode) > 0 {
			mode = answerMode[0]
		}
		return c.answerAsyncQuestion(ctx, as, async, asyncOutcome, action, mode, answers)
	}
	p, ok := as.turn.pending[questionID]
	_, resolved := as.turn.resolved[questionID]
	var fields []QuestionField
	if ok && p.question != nil {
		fields = p.question.data.Fields
	}
	as.mu.Unlock()
	switch {
	case ok && p.question == nil:
		return "", ErrNoPendingQuestion
	case !ok && resolved:
		return "", ErrQuestionAlreadyResolved
	case !ok:
		return "", ErrNoPendingQuestion
	}
	r := questionResolution{}
	switch action {
	case "skip":
		r.outcome = QuestionSkipped
	case "answer":
		content, recorded, verr := validateAnswers(fields, answers)
		if verr != nil {
			return "", verr
		}
		r = questionResolution{outcome: QuestionAnswered, content: content, recorded: recorded}
	default:
		return "", &InvalidAnswerError{Field: "action", Reason: "must be answer or skip"}
	}
	if err := c.resolveQuestion(as, questionID, r); err != nil {
		return "", err
	}
	return r.outcome, nil
}

// PendingQuestions lists the live questions in arrival order.
func (c *ChatRuntime) PendingQuestions(agentID string) []QuestionRequestData {
	as, err := c.lookup(agentID)
	if err != nil {
		return nil
	}
	as.mu.Lock()
	defer as.mu.Unlock()
	type entry struct {
		seq  uint64
		data QuestionRequestData
	}
	var held []entry
	for _, p := range as.turn.pending {
		if p.question != nil && p.question.committed && !p.question.abandoned {
			held = append(held, entry{p.seq, p.question.data})
		}
	}
	for _, q := range as.asyncQuestions {
		claimed := as.asyncDispatch != nil && as.asyncDispatch.question == q
		if q.seq == 0 || (q.closed != "" && !claimed) {
			continue
		}
		data := q.data
		data.AnswerMode = as.asyncQuestionModeLocked(q)
		data.Claimed = claimed
		held = append(held, entry{q.order, data})
	}
	sort.Slice(held, func(i, j int) bool { return held[i].seq < held[j].seq })
	out := make([]QuestionRequestData, len(held))
	for i, e := range held {
		out[i] = e.data
	}
	return out
}

func (c *ChatRuntime) AsyncQuestionOutcome(agentID, questionID string) string {
	as, err := c.lookup(agentID)
	if err != nil {
		return ""
	}
	as.mu.Lock()
	defer as.mu.Unlock()
	return as.asyncQuestionResults[questionID]
}

// onCancelRequest withdraws the held question whose JSON-RPC id matches.
// Any other $/cancel_request is ignored (TS-04.R118).
func (c *ChatRuntime) onCancelRequest(as *agentState, params json.RawMessage) {
	var body struct {
		RequestID json.RawMessage `json:"requestId"`
	}
	if json.Unmarshal(params, &body) != nil || len(body.RequestID) == 0 {
		return
	}
	as.mu.Lock()
	match := ""
	for id, p := range as.turn.pending {
		if p.question != nil && p.req != nil && jsonEqual(p.req.ID, body.RequestID) {
			match = id
			break
		}
	}
	as.mu.Unlock()
	if match != "" {
		_ = c.resolveQuestion(as, match, questionResolution{outcome: QuestionWithdrawn, rpcCancelled: true})
	} else {
		c.withdrawAsyncQuestion(as, body.RequestID)
	}
}

// withdrawQuestions resolves every held question as withdrawn when the prompt
// turn that asked it ended without awaiting the answer.
func (c *ChatRuntime) withdrawQuestions(as *agentState) {
	for _, id := range as.pendingIDs(true) {
		_ = c.resolveQuestion(as, id, questionResolution{outcome: QuestionWithdrawn})
	}
}

func jsonEqual(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}

func fieldKeys(fields []QuestionField) []string {
	keys := make([]string, len(fields))
	for i, f := range fields {
		keys[i] = f.Key
	}
	return keys
}

func answerKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// --- normalization ---

type rawOption struct {
	Const       *string `json:"const"`
	Title       *string `json:"title"`
	Description *string `json:"description"`
}

type rawProperty struct {
	Type        string          `json:"type"`
	Title       *string         `json:"title"`
	Description *string         `json:"description"`
	MinLength   *int64          `json:"minLength"`
	MaxLength   *int64          `json:"maxLength"`
	Pattern     *string         `json:"pattern"`
	Format      *string         `json:"format"`
	Default     json.RawMessage `json:"default"`
	Enum        []string        `json:"enum"`
	OneOf       []rawOption     `json:"oneOf"`
	Minimum     *json.Number    `json:"minimum"`
	Maximum     *json.Number    `json:"maximum"`
	MinItems    *int64          `json:"minItems"`
	MaxItems    *int64          `json:"maxItems"`
	Items       *struct {
		Type  *string     `json:"type"`
		Enum  []string    `json:"enum"`
		AnyOf []rawOption `json:"anyOf"`
	} `json:"items"`
	Meta struct {
		Codex struct {
			IsSecret json.RawMessage `json:"isSecret"`
		} `json:"codex"`
	} `json:"_meta"`
}

// normalizeQuestion turns elicitation/create params into the ordered field
// list. A non-empty reason means the question is unrenderable (TS-04.R118).
func normalizeQuestion(params json.RawMessage) (QuestionRequestData, string) {
	var form struct {
		Message         string  `json:"message"`
		ToolCallID      *string `json:"toolCallId"`
		RequestedSchema *struct {
			Type       *string         `json:"type"`
			Properties json.RawMessage `json:"properties"`
			Required   []string        `json:"required"`
		} `json:"requestedSchema"`
	}
	if err := json.Unmarshal(params, &form); err != nil {
		return QuestionRequestData{}, "malformed form"
	}
	if len(form.Message) > maxQuestionMessage {
		return QuestionRequestData{}, "message too long"
	}
	data := QuestionRequestData{Message: form.Message, Fields: []QuestionField{}}
	if form.ToolCallID != nil {
		data.ToolCallID = *form.ToolCallID
	}
	schema := form.RequestedSchema
	if schema == nil {
		return QuestionRequestData{}, "missing schema"
	}
	if schema.Type != nil && *schema.Type != "object" {
		return QuestionRequestData{}, "schema is not an object"
	}
	keys, props, reason := orderedProperties(schema.Properties)
	if reason != "" {
		return QuestionRequestData{}, reason
	}
	if len(keys) > maxQuestionFields {
		return QuestionRequestData{}, "too many fields"
	}
	required := map[string]bool{}
	for _, k := range schema.Required {
		if _, ok := props[k]; !ok {
			return QuestionRequestData{}, "unknown required key"
		}
		required[k] = true
	}
	for _, key := range keys {
		f, reason := normalizeField(key, props[key], required[key])
		if reason != "" {
			return QuestionRequestData{}, key + ": " + reason
		}
		data.Fields = append(data.Fields, f)
	}
	return data, ""
}

// orderedProperties decodes the properties object keeping its key order.
func orderedProperties(raw json.RawMessage) ([]string, map[string]json.RawMessage, string) {
	props := map[string]json.RawMessage{}
	if len(raw) == 0 || string(raw) == "null" {
		return nil, props, ""
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, nil, "properties is not an object"
	}
	var keys []string
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, nil, "malformed properties"
		}
		key, _ := tok.(string)
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, nil, "malformed properties"
		}
		if _, dup := props[key]; dup {
			return nil, nil, "duplicate property"
		}
		if key == "" || len(key) > maxQuestionText {
			return nil, nil, "bad property key"
		}
		props[key] = value
		keys = append(keys, key)
	}
	return keys, props, ""
}

func normalizeField(key string, raw json.RawMessage, required bool) (QuestionField, string) {
	var p rawProperty
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&p); err != nil {
		return QuestionField{}, "malformed property"
	}
	f := QuestionField{Key: key, Required: required}
	if p.Title != nil {
		f.Title = *p.Title
	}
	if p.Description != nil {
		f.Description = *p.Description
	}
	if len(f.Title) > maxQuestionText || len(f.Description) > maxQuestionText {
		return QuestionField{}, "title or description too long"
	}
	if p.Pattern != nil {
		return QuestionField{}, "pattern"
	}
	var reason string
	switch p.Type {
	case "string":
		reason = normalizeString(&f, p)
	case "number", "integer":
		reason = normalizeNumber(&f, p)
	case "boolean":
		f.Kind = QuestionKindBoolean
	case "array":
		reason = normalizeMulti(&f, p)
	default:
		return QuestionField{}, "unsupported type"
	}
	if reason != "" {
		return QuestionField{}, reason
	}
	if len(f.Options) > maxQuestionOptions {
		return QuestionField{}, "too many options"
	}
	if f.Kind == QuestionKindText && string(p.Meta.Codex.IsSecret) == "true" {
		f.Secret = true
	}
	// A secret default is discarded before it is validated or retained.
	if f.Secret || len(p.Default) == 0 || string(p.Default) == "null" {
		return f, ""
	}
	value, err := decodeAnswer(f, p.Default)
	if err != "" {
		return QuestionField{}, "default " + err
	}
	if value == nil {
		return f, ""
	}
	f.Default, _ = json.Marshal(value)
	return f, ""
}

func normalizeString(f *QuestionField, p rawProperty) string {
	if len(p.Enum) > 0 && len(p.OneOf) > 0 {
		return "both enum and oneOf"
	}
	if p.Enum != nil || p.OneOf != nil {
		f.Kind = QuestionKindSingle
		opts, reason := normalizeOptions(p.Enum, p.OneOf)
		f.Options = opts
		return reason
	}
	f.Kind = QuestionKindText
	if p.Format != nil {
		switch *p.Format {
		case "email", "uri", "date", "date-time":
			f.Format = *p.Format
		default:
			return "unsupported format"
		}
	}
	f.MinLength, f.MaxLength = p.MinLength, p.MaxLength
	return checkCountBounds(f.MinLength, f.MaxLength)
}

func normalizeNumber(f *QuestionField, p rawProperty) string {
	f.Kind = QuestionKindNumber
	if p.Type == "integer" {
		f.Kind = QuestionKindInteger
	}
	for _, b := range []struct {
		raw *json.Number
		out **float64
	}{{p.Minimum, &f.Minimum}, {p.Maximum, &f.Maximum}} {
		if b.raw == nil {
			continue
		}
		v, err := b.raw.Float64()
		if err != nil || math.IsInf(v, 0) {
			return "bad bound"
		}
		if f.Kind == QuestionKindInteger && v != math.Trunc(v) {
			return "fractional integer bound"
		}
		*b.out = &v
	}
	if f.Minimum != nil && f.Maximum != nil && *f.Minimum > *f.Maximum {
		return "minimum above maximum"
	}
	return ""
}

func normalizeMulti(f *QuestionField, p rawProperty) string {
	f.Kind = QuestionKindMulti
	if p.Items == nil || (p.Items.Type != nil && *p.Items.Type != "string") {
		return "unsupported items"
	}
	if len(p.Items.Enum) > 0 && len(p.Items.AnyOf) > 0 {
		return "both enum and anyOf"
	}
	if p.Items.Enum == nil && p.Items.AnyOf == nil {
		return "items without options"
	}
	opts, reason := normalizeOptions(p.Items.Enum, p.Items.AnyOf)
	if reason != "" {
		return reason
	}
	f.Options = opts
	f.MinItems, f.MaxItems = p.MinItems, p.MaxItems
	return checkCountBounds(f.MinItems, f.MaxItems)
}

func normalizeOptions(enum []string, titled []rawOption) ([]QuestionOption, string) {
	var opts []QuestionOption
	for _, v := range enum {
		opts = append(opts, QuestionOption{Value: v, Title: v})
	}
	for _, o := range titled {
		if o.Const == nil {
			return nil, "option without value"
		}
		opt := QuestionOption{Value: *o.Const, Title: *o.Const}
		if o.Title != nil && *o.Title != "" {
			opt.Title = *o.Title
		}
		if o.Description != nil {
			opt.Description = *o.Description
		}
		opts = append(opts, opt)
	}
	if len(opts) == 0 {
		return nil, "no options"
	}
	seen := map[string]bool{}
	for _, o := range opts {
		if seen[o.Value] {
			return nil, "duplicate option"
		}
		seen[o.Value] = true
		if len(o.Value) > maxQuestionText || len(o.Title) > maxQuestionText || len(o.Description) > maxQuestionText {
			return nil, "option text too long"
		}
	}
	return opts, ""
}

func checkCountBounds(lo, hi *int64) string {
	if (lo != nil && *lo < 0) || (hi != nil && *hi < 0) {
		return "negative bound"
	}
	if lo != nil && hi != nil && *lo > *hi {
		return "minimum above maximum"
	}
	return ""
}

// --- answer validation ---

// validateAnswers checks a submission against the held fields. It returns the
// peer content and the journal form, where a secret value is hidden.
func validateAnswers(fields []QuestionField, answers map[string]json.RawMessage) (map[string]any, map[string]any, *InvalidAnswerError) {
	known := make(map[string]bool, len(fields))
	for _, f := range fields {
		known[f.Key] = true
	}
	unknown := make([]string, 0)
	for k := range answers {
		if !known[k] {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return nil, nil, &InvalidAnswerError{Field: unknown[0], Reason: "unknown field"}
	}
	content, recorded := map[string]any{}, map[string]any{}
	for _, f := range fields {
		raw, present := answers[f.Key]
		var value any
		if present && len(raw) > 0 && string(raw) != "null" {
			v, reason := decodeAnswer(f, raw)
			if reason != "" {
				return nil, nil, &InvalidAnswerError{Field: f.Key, Reason: reason}
			}
			value = v
		}
		if value == nil {
			if f.Required {
				return nil, nil, &InvalidAnswerError{Field: f.Key, Reason: "required"}
			}
			continue
		}
		content[f.Key] = value
		if f.Secret {
			recorded[f.Key] = map[string]any{"hidden": true}
		} else {
			recorded[f.Key] = value
		}
	}
	return content, recorded, nil
}

// decodeAnswer validates one value against its field. A nil value with no
// reason is an empty answer: "" text or an empty selection.
func decodeAnswer(f QuestionField, raw json.RawMessage) (any, string) {
	switch f.Kind {
	case QuestionKindText:
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return nil, "must be a string"
		}
		if s == "" {
			return nil, ""
		}
		n := int64(utf8.RuneCountInString(s))
		if f.MinLength != nil && n < *f.MinLength {
			return nil, "too short"
		}
		if f.MaxLength != nil && n > *f.MaxLength {
			return nil, "too long"
		}
		if !validFormat(f.Format, s) {
			return nil, "not a valid " + f.Format
		}
		return s, ""
	case QuestionKindSingle:
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return nil, "must be a string"
		}
		if s == "" {
			return nil, ""
		}
		if !hasOption(f.Options, s) {
			return nil, "not an offered option"
		}
		return s, ""
	case QuestionKindMulti:
		var picks []string
		if json.Unmarshal(raw, &picks) != nil {
			return nil, "must be a list of options"
		}
		if len(picks) == 0 {
			return nil, ""
		}
		seen := map[string]bool{}
		for _, v := range picks {
			if !hasOption(f.Options, v) {
				return nil, "not an offered option"
			}
			if seen[v] {
				return nil, "duplicate selection"
			}
			seen[v] = true
		}
		n := int64(len(picks))
		if f.MinItems != nil && n < *f.MinItems {
			return nil, "too few selections"
		}
		if f.MaxItems != nil && n > *f.MaxItems {
			return nil, "too many selections"
		}
		return picks, ""
	case QuestionKindNumber, QuestionKindInteger:
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		// Decode into any: a json.Number target would also accept a quoted
		// numeral, and a string is the wrong JSON type (TS-03.R97).
		var decoded any
		if dec.Decode(&decoded) != nil {
			return nil, "must be a number"
		}
		num, isNum := decoded.(json.Number)
		if !isNum {
			return nil, "must be a number"
		}
		v, err := num.Float64()
		if err != nil || math.IsInf(v, 0) || math.IsNaN(v) {
			return nil, "must be a number"
		}
		if f.Minimum != nil && v < *f.Minimum {
			return nil, "below minimum"
		}
		if f.Maximum != nil && v > *f.Maximum {
			return nil, "above maximum"
		}
		if f.Kind == QuestionKindInteger {
			i, err := strconv.ParseInt(num.String(), 10, 64)
			if err != nil {
				return nil, "must be a whole number"
			}
			return i, ""
		}
		return v, ""
	case QuestionKindBoolean:
		var b bool
		if json.Unmarshal(raw, &b) != nil {
			return nil, "must be true or false"
		}
		return b, ""
	}
	return nil, "unsupported field"
}

func hasOption(opts []QuestionOption, v string) bool {
	for _, o := range opts {
		if o.Value == v {
			return true
		}
	}
	return false
}

func validFormat(format, s string) bool {
	switch format {
	case "email":
		addr, err := mail.ParseAddress(s)
		return err == nil && addr.Address == s
	case "uri":
		u, err := url.Parse(s)
		return err == nil && u.Scheme != ""
	case "date":
		_, err := time.Parse(time.DateOnly, s)
		return err == nil
	case "date-time":
		_, err := time.Parse(time.RFC3339, s)
		return err == nil
	}
	return true
}
