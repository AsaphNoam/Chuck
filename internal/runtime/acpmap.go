package runtime

import (
	"encoding/json"
	"log/slog"
	"strings"

	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/strutil"
	"github.com/AsaphNoam/Chuck/internal/toolresult"
)

// Bounds on the decoded available-commands snapshot so provider output cannot
// create an unbounded user-facing payload (TS-04.R24, INV §8).
const (
	maxCommandEntries = 256
	maxCommandName    = 256
	maxCommandText    = 2000
)

// Bounds on a decoded notice (TS-04.R80, INV §8).
const (
	maxNoticeTitle       = 256
	maxNoticeDescription = 2000
)

// Bound on a failed tool call's reason taken from rawOutput (TS-04.R99, INV §8).
const maxToolFailureReason = 2000

// toolFailureReason returns the bounded reason a failed tool_call_update carries
// in rawOutput when it has no content (TS-04.R99). The only evidenced shape is
// Codex ACP's MCP completion, {"result": ..., "error": {"message": "..."}}; any
// other shape yields "" so the result stays as before (INV §12).
func toolFailureReason(raw json.RawMessage) string {
	var out struct {
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &out) != nil || out.Error == nil {
		return ""
	}
	return strutil.ClipRunes(strings.TrimSpace(out.Error.Message), maxToolFailureReason)
}

type acpSessionConfigOption struct {
	ID           string          `json:"id"`
	ConfigID     string          `json:"configId"`
	CurrentValue json.RawMessage `json:"currentValue"`
}

// sessionConfigAdvertisement is the normalized answer to "which configuration
// options does this session offer, and what is each one effectively set to"
// (TS-04.R46). It carries no ACP option structs, no type/category vocabulary,
// and no provider display copy past this boundary (INV §8).
type sessionConfigAdvertisement map[string]string

func (a sessionConfigAdvertisement) has(id string) bool {
	if id == "" {
		return false
	}
	_, ok := a[id]
	return ok
}

// replace overwrites the advertisement in place so every holder of the map sees
// the peer's rebuilt option list. Applying a model resets which efforts exist and
// whether fast mode exists at all (TS-04.R47), so a later lookup against the
// pre-model list would gate the next setting on the wrong session state.
func (a sessionConfigAdvertisement) replace(next sessionConfigAdvertisement) {
	for id := range a {
		delete(a, id)
	}
	for id, value := range next {
		a[id] = value
	}
}

// decodeSessionConfigOptions reads a `configOptions` array from any response that
// carries one — `session/new`, `session/load`, and `session/set_config_option`
// alike. The value is the peer's own report of the option's effective setting, so
// a caller can check that a call it made was honored rather than only accepted
// (INV §12). An absent, null, or unparseable list advertises nothing, which fails
// open under TS-04.R45/R46 rather than failing the session (INV §7).
func decodeSessionConfigOptions(result json.RawMessage) sessionConfigAdvertisement {
	options, _ := decodeSessionConfigOptionsWithPresence(result)
	return options
}

// decodeSessionConfigOptionsWithPresence additionally reports whether the
// response carried a valid configOptions array. Callers replacing an existing
// advertisement need this distinction because an explicit [] is the peer's
// complete, empty replacement rather than an omitted update (TS-04.R46).
func decodeSessionConfigOptionsWithPresence(result json.RawMessage) (sessionConfigAdvertisement, bool) {
	options, present := readConfigOptions(result)
	out := sessionConfigAdvertisement{}
	for _, option := range options {
		if id := option.key(); id != "" {
			out[id] = normalizeConfigValue(option.CurrentValue)
		}
	}
	return out, present
}

func (o acpSessionConfigOption) key() string {
	if o.ID != "" {
		return o.ID
	}
	return o.ConfigID
}

func readConfigOptions(result json.RawMessage) ([]acpSessionConfigOption, bool) {
	var response struct {
		ConfigOptions json.RawMessage `json:"configOptions"`
	}
	if json.Unmarshal(result, &response) != nil {
		return nil, false
	}
	var options []acpSessionConfigOption
	if len(response.ConfigOptions) == 0 || json.Unmarshal(response.ConfigOptions, &options) != nil || options == nil {
		return nil, false
	}
	return options, true
}

// normalizeConfigValue reduces a reported option value to the string vocabulary
// Chuck sends. Chuck advertises no boolean client capability, so both
// pinned adapters degrade to a two-value select and a string is the expected
// form (TS-04.R45); a boolean or a wrapped select entry is folded to the same
// spelling instead of being rejected, and any other shape reports nothing so the
// caller treats the value as unreported rather than as a mismatch (INV §12).
func normalizeConfigValue(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var flag bool
	if json.Unmarshal(raw, &flag) == nil {
		if flag {
			return "on"
		}
		return "off"
	}
	var wrapped struct {
		ID    string `json:"id"`
		Value string `json:"value"`
	}
	if json.Unmarshal(raw, &wrapped) == nil && wrapped.ID != "" {
		return wrapped.ID
	}
	return wrapped.Value
}

// configOptionOffers reports whether a configOptions response lists value as a
// selectable entry of option id, flat or one level grouped as ACP allows.
func configOptionOffers(result json.RawMessage, id, value string) bool {
	type entry struct {
		Value   string  `json:"value"`
		Options []entry `json:"options"`
	}
	var response struct {
		ConfigOptions []struct {
			ID       string  `json:"id"`
			ConfigID string  `json:"configId"`
			Options  []entry `json:"options"`
		} `json:"configOptions"`
	}
	if json.Unmarshal(result, &response) != nil {
		return false
	}
	for _, option := range response.ConfigOptions {
		if option.ID != id && option.ConfigID != id {
			continue
		}
		for _, e := range option.Options {
			if e.Value == value {
				return true
			}
			for _, grouped := range e.Options {
				if grouped.Value == value {
					return true
				}
			}
		}
	}
	return false
}

// CommandItem is one entry of a chat runtime's advertised ACP command snapshot,
// projected verbatim to the composer command picker (TS-03.R24). InputHint is the
// unstructured `input.hint` when the adapter supplies one.
type CommandItem struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	InputHint   string `json:"input_hint,omitempty"`
}

// acpCommandsParams decodes an `available_commands_update` session/update. The
// standard item carries name, description, and an optional unstructured input hint.
type acpCommandsParams struct {
	Update struct {
		SessionUpdate     string            `json:"sessionUpdate"`
		AvailableCommands []acpCommandEntry `json:"availableCommands"`
	} `json:"update"`
}

type acpCommandEntry struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Input       *struct {
		Hint string `json:"hint"`
	} `json:"input"`
}

// decodeAvailableCommands recognizes an `available_commands_update` notification
// and returns its validated, bounded snapshot (TS-04.R24). ok is false for any
// other update kind so the caller falls through to normalized-event mapping. A
// valid update with no items returns an empty (non-nil) slice, which clears the
// snapshot. Entries without a name are skipped without dropping the valid ones
// (INV §7); names and text are rune-clamped at the decode boundary (INV §8).
func decodeAvailableCommands(params json.RawMessage) ([]CommandItem, bool) {
	var p acpCommandsParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, false
	}
	if p.Update.SessionUpdate != "available_commands_update" {
		return nil, false
	}
	out := make([]CommandItem, 0, len(p.Update.AvailableCommands))
	for _, c := range p.Update.AvailableCommands {
		if len(out) >= maxCommandEntries {
			break
		}
		if c.Name == "" {
			continue
		}
		item := CommandItem{
			Name:        strutil.ClipRunes(c.Name, maxCommandName),
			Description: strutil.ClipRunes(c.Description, maxCommandText),
		}
		if c.Input != nil {
			item.InputHint = strutil.ClipRunes(c.Input.Hint, maxCommandText)
		}
		out = append(out, item)
	}
	return out, true
}

// contextReading is one normalized context report: the capped percentage and
// the exact pair it came from, or a nil pair when only the percentage is known.
type contextReading struct {
	pct    float64
	counts *state.ContextCounts
}

// decodeContextUsage recognizes the ACP usage_update notification that carries
// the current context usage and window size (TS-04.R25/R68). Its percentage is
// bounded at the provider boundary because context_pct is a 0..1 dashboard
// contract; the reported integers are kept as-is, even when used > size. A
// missing, malformed or out-of-range pair rejects the whole update.
func decodeContextUsage(params json.RawMessage) (contextReading, bool) {
	var su acpSessionUpdate
	if err := json.Unmarshal(params, &su); err != nil || su.Update.SessionUpdate != "usage_update" {
		return contextReading{}, false
	}
	used, size := su.Update.Used, su.Update.Size
	if used == nil || size == nil || *used < 0 || *size <= 0 {
		return contextReading{}, false
	}
	pct := float64(*used) / float64(*size)
	if pct > 1 {
		pct = 1
	}
	return contextReading{pct: pct, counts: &state.ContextCounts{ContextUsed: *used, ContextSize: *size}}, true
}

// applyTo writes the percentage and its optional pair onto st together.
func (r contextReading) applyTo(st *state.Status) {
	st.ContextPct = r.pct
	st.ContextCounts = r.counts
}

// turnEnd is the terminal turn event carrying this reading.
// acpmap.go is the ONLY place ACP wire shapes are decoded (techspec §12.1
// isolation rule). Everything else in the package sees normalized Events. This
// keeps the blast radius of an ACP version bump — or a Codex backend — localized
// here. The shapes coded against are the §12.1 "assumed wire shapes"; the gated
// real-CLI test (1.6) verifies them and any drift is fixed in this file alone.

// peekSessionUpdate reads only a session/update's session id and kind. Every
// json.Unmarshal scans the whole payload whatever it decodes into, so the read
// loop peeks once and runs only the decoder for that kind: an in-limit image
// result is tens of megabytes (INV §16).
func peekSessionUpdate(params json.RawMessage) (sessionID, kind string) {
	var su struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			SessionUpdate string `json:"sessionUpdate"`
		} `json:"update"`
	}
	_ = json.Unmarshal(params, &su)
	return su.SessionID, su.Update.SessionUpdate
}

// acpSessionUpdate is the params of a `session/update` notification.
type acpSessionUpdate struct {
	SessionID string    `json:"sessionId"`
	Update    acpUpdate `json:"update"`
}

// acpUpdate is one streamed update, discriminated by SessionUpdate.
type acpUpdate struct {
	SessionUpdate string `json:"sessionUpdate"`

	// agent_message_chunk / agent_thought_chunk: a single content block.
	Content json.RawMessage `json:"content"`

	// tool_call / tool_call_update. Name is the adapter's canonical tool name
	// (ACP 1.12, TS-04.R66); older adapters omit it.
	ToolCallID string          `json:"toolCallId"`
	Name       string          `json:"name"`
	Title      string          `json:"title"`
	Kind       string          `json:"kind"`
	Status     string          `json:"status"`
	RawInput   json.RawMessage `json:"rawInput"`
	RawOutput  json.RawMessage `json:"rawOutput"`

	// usage_update: the current context usage and its window size.
	Used *int64 `json:"used"`
	Size *int64 `json:"size"`

	// notice: severity and an optional description; Title is shared above.
	Severity    string  `json:"severity"`
	Description *string `json:"description"`
}

// acpContentBlock is a single content item (text or diff). Tool-call content is
// an array of these; message-chunk content is one of these.
type acpContentBlock struct {
	Type     string           `json:"type"` // "text" | "diff" | ...
	Text     string           `json:"text,omitempty"`
	Data     string           `json:"data,omitempty"`
	MIMEType string           `json:"mimeType,omitempty"`
	URI      string           `json:"uri,omitempty"`
	Content  *acpContentBlock `json:"content,omitempty"`
	// diff fields (Type == "diff")
	Path    string `json:"path,omitempty"`
	OldText string `json:"oldText,omitempty"`
	NewText string `json:"newText,omitempty"`
}

// acpPromptResult is the result of our `session/prompt` request — it ends the turn.
type acpPromptResult struct {
	StopReason string    `json:"stopReason"`
	Usage      *acpUsage `json:"usage,omitempty"`
}

// acpUsage is the token accounting returned by the pinned Claude adapter after
// a prompt. It does not contain a context-window size, so it cannot itself
// produce context_pct (TS-04.R25).
type acpUsage struct {
	InputTokens       int `json:"inputTokens"`
	OutputTokens      int `json:"outputTokens"`
	CachedReadTokens  int `json:"cachedReadTokens"`
	CachedWriteTokens int `json:"cachedWriteTokens"`
	TotalTokens       int `json:"totalTokens"`
}

// acpPermissionRequest is the params of a server→client `session/request_permission`
// request (techspec §12.1). The runtime withholds its response to pause the agent.
type acpPermissionRequest struct {
	SessionID string             `json:"sessionId"`
	Reason    string             `json:"reason"`
	ToolCall  acpPermToolCall    `json:"toolCall"`
	Options   []acpPermissionOpt `json:"options"`
}

type acpPermToolCall struct {
	ToolCallID string          `json:"toolCallId"`
	Name       string          `json:"name"`
	Title      string          `json:"title"`
	Kind       string          `json:"kind"`
	RawInput   json.RawMessage `json:"rawInput"`
}

type acpPermissionOpt struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"` // allow_once | allow_always | reject_once | reject_always
}

func permissionToolIdentity(params json.RawMessage) string {
	var pr acpPermissionRequest
	if json.Unmarshal(params, &pr) != nil {
		return ""
	}
	return pr.ToolCall.Title
}

// mapPermissionRequest converts the ACP permission request into normalized
// PermissionRequestData plus a kind→optionId table for choosing the reply option
// (techspec §5.3). expiresAt is RFC3339; autoApproved reflects skip_permissions.
func mapPermissionRequest(params json.RawMessage, expiresAt string, autoApproved bool) (PermissionRequestData, map[string]string) {
	var pr acpPermissionRequest
	_ = json.Unmarshal(params, &pr)

	// The canonical name wins; the title-first fallback is unchanged. The
	// auto-approve identity stays the title (permissionToolIdentity) because the
	// adapters' MCP calls carry no canonical name.
	name := strutil.FirstNonEmpty(pr.ToolCall.Name, pr.ToolCall.Title, pr.ToolCall.Kind, "tool")
	if action := toolresult.PrivateThinkTankTool(pr.ToolCall.Name, pr.ToolCall.Title); action != "" {
		name, pr.ToolCall.RawInput, pr.Reason = action, nil, ""
	}
	opts := make([]PermOption, 0, len(pr.Options))
	byKind := make(map[string]string, len(pr.Options))
	for _, o := range pr.Options {
		opts = append(opts, PermOption{OptionID: o.OptionID, Label: o.Name, Kind: o.Kind})
		if _, dup := byKind[o.Kind]; !dup {
			byKind[o.Kind] = o.OptionID
		}
	}
	data := PermissionRequestData{
		ToolCallID:   pr.ToolCall.ToolCallID,
		Name:         name,
		Reason:       pr.Reason,
		Args:         nonNullRaw(pr.ToolCall.RawInput),
		Options:      opts,
		AutoApproved: autoApproved,
		ExpiresAt:    expiresAt,
	}
	return data, byKind
}

// selectOption picks the ACP optionId for an approve/deny decision (techspec
// §5.3): approve prefers allow_once then allow_always; deny prefers reject_once
// then reject_always. ok is false when no usable option exists.
func selectOption(byKind map[string]string, decision string) (string, bool) {
	var order []string
	switch decision {
	case "approve":
		order = []string{"allow_once", "allow_always"}
	case "deny":
		order = []string{"reject_once", "reject_always"}
	default:
		return "", false
	}
	for _, k := range order {
		if id, ok := byKind[k]; ok {
			return id, true
		}
	}
	return "", false
}

// mappedEvent pairs a normalized event type with its typed payload. The runtime
// stamps seq/agent_id/ts and marshals Data into the Event envelope.
type mappedEvent struct {
	Type string
	Data any
}

// mapSessionUpdate converts one `session/update` notification's params into zero
// or more normalized events (techspec §4.3). Unknown / dropped update kinds
// (agent_thought_chunk, plan) yield no events. A decode failure yields nil so the
// caller can log and continue (the transport already resyncs on bad frames).
func mapSessionUpdate(params json.RawMessage) []mappedEvent {
	return mapSessionUpdateImages(params, nil)
}

func mapSessionUpdateImages(params json.RawMessage, image func(acpContentBlock, string) AssistantImageData) []mappedEvent {
	return mapSessionUpdateWithPrivacy(params, image, nil)
}

func mapSessionUpdateWithPrivacy(params json.RawMessage, image func(acpContentBlock, string) AssistantImageData,
	privateCall func(string) string,
) []mappedEvent {
	var su acpSessionUpdate
	if err := json.Unmarshal(params, &su); err != nil {
		return nil
	}
	u := su.Update
	switch u.SessionUpdate {
	case "agent_message_chunk":
		if block, ok := decodeImageBlock(u.Content); ok && image != nil {
			return []mappedEvent{{Type: EvAssistantImage, Data: image(block, "")}}
		}
		var block acpContentBlock
		if err := json.Unmarshal(u.Content, &block); err != nil {
			return nil
		}
		if block.Type == "image" && image != nil {
			return []mappedEvent{{Type: EvAssistantImage, Data: image(block, "")}}
		}
		if block.Text == "" {
			return nil
		}
		return []mappedEvent{{Type: EvAssistantText, Data: AssistantTextData{Delta: block.Text}}}

	case "tool_call":
		name := toolName(u)
		return []mappedEvent{{Type: EvToolCall, Data: ToolCallData{
			ToolCallID: u.ToolCallID,
			Name:       name,
			Title:      strutil.FirstNonEmpty(u.Title, name),
			Args:       nonNullRaw(u.RawInput),
			Status:     defaultStr(u.Status, "in_progress"),
		}}}

	case "tool_call_update":
		action := toolresult.PrivateThinkTankTool(u.Name, u.Title)
		if action == "" && privateCall != nil {
			action = privateCall(u.ToolCallID)
		}
		if action != "" {
			// Suppress the adapter echo before it can materialize images
			// or diffs as separate persisted events.
			u.Name, u.Title = action, action
			u.RawInput, u.RawOutput, u.Content = nil, nil, nil
		}
		var safe []json.RawMessage
		_ = json.Unmarshal(u.Content, &safe)
		evs := make([]mappedEvent, 0, 2+maxImagesPerFrame)
		contentEvents := make([]mappedEvent, 0, maxImagesPerFrame)
		// Input or title the adapter supplies after the first tool_call frame
		// (TS-04.R98). The runtime fills the name and drops unchanged repeats.
		if args := toolInput(u.RawInput); args != nil || strings.TrimSpace(u.Title) != "" {
			evs = append(evs, mappedEvent{Type: EvToolCallUpdate, Data: ToolCallUpdateData{
				ToolCallID: u.ToolCallID,
				Name:       strutil.FirstNonEmpty(u.Name, u.Kind),
				Title:      strings.TrimSpace(u.Title),
				Args:       nonNullRaw(args),
			}})
		}
		budget := imageFrameBudget{}
		for i, raw := range safe {
			var b acpContentBlock
			_ = json.Unmarshal(raw, &b)
			if b.Type == "diff" {
				contentEvents = append(contentEvents, mappedEvent{Type: EvDiff, Data: DiffData{ToolCallID: u.ToolCallID, Path: b.Path, OldText: b.OldText, NewText: b.NewText}})
			}
			img, ok := decodeImageBlock(raw)
			if !ok {
				continue
			}
			d := AssistantImageData{ToolCallID: u.ToolCallID, Error: "image unavailable"}
			admitted, failure := budget.admit(img, u.ToolCallID)
			if !admitted {
				d = failure
			} else if image != nil {
				d = image(img, u.ToolCallID)
			}
			// Overflow remains an unavailable entry in the tool result. It must not
			// expand a frame containing thousands of tiny images into thousands of
			// normalized events or persisted files.
			if budget.count <= maxImagesPerFrame {
				contentEvents = append(contentEvents, mappedEvent{Type: EvAssistantImage, Data: d})
			}
			if i < len(safe) {
				safe[i], _ = json.Marshal(map[string]any{"type": "image", "image": d})
			}
		}
		content := u.Content
		if safe != nil {
			content, _ = json.Marshal(safe)
		}
		content = withoutParticipantInstructions(content)
		// Only a TERMINAL update produces a tool_result (ToolResultData.Status is
		// "completed" | "failed"). An intermediate/in-progress update — or one that
		// omits status — must not be mapped to a completed result, or the status
		// flips to done prematurely and the transcript repeats tool_results.
		if u.Status == "completed" || u.Status == "failed" {
			result := ToolResultData{
				ToolCallID: u.ToolCallID,
				Status:     u.Status,
				Content:    nonNullRaw(content),
			}
			if u.Status == "failed" && len(safe) == 0 {
				result.Error = toolFailureReason(u.RawOutput)
			}
			evs = append(evs, mappedEvent{Type: EvToolResult, Data: result})
		}
		// A tool_call_update may carry one or more diff blocks (one per file); diffs
		// can stream on in-progress updates, so emit them regardless of status.
		evs = append(evs, contentEvents...)
		return evs

	case "notice":
		title := strings.TrimSpace(u.Title)
		if title == "" {
			slog.Warn("runtime: notice without a title dropped")
			return nil
		}
		severity := "info"
		if u.Severity == "warning" {
			severity = "warning"
		}
		var description string
		if u.Description != nil {
			description = strutil.ClipRunes(strings.TrimSpace(*u.Description), maxNoticeDescription)
		}
		return []mappedEvent{{Type: EvNotice, Data: NoticeData{
			Severity:    severity,
			Title:       strutil.ClipRunes(title, maxNoticeTitle),
			Description: description,
		}}}

	default:
		// agent_thought_chunk, plan, and any unrecognized kind: dropped this phase.
		return nil
	}
}

// toolName picks a normalized tool name: the adapter's canonical name when it
// supplies one (TS-04.R66), else the ACP kind, else the title.
func toolName(u acpUpdate) string {
	return strutil.FirstNonEmpty(u.Name, u.Kind, u.Title, "tool")
}

func decodeContentArray(raw json.RawMessage) []acpContentBlock {
	if len(raw) == 0 {
		return nil
	}
	var blocks []acpContentBlock
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return nil
	}
	return blocks
}

// Image recognition is independent of optional field types. A malformed MIME
// value must not leave a provider's base64 blob inside a raw tool result.
func decodeImageBlock(raw json.RawMessage) (acpContentBlock, bool) {
	return decodeImageBlockDepth(raw, 0)
}

func decodeImageBlockDepth(raw json.RawMessage, depth int) (acpContentBlock, bool) {
	var envelope struct {
		Type    string          `json:"type"`
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return acpContentBlock{}, false
	}
	if envelope.Type == "content" {
		if depth >= 2 {
			return acpContentBlock{Type: "image"}, true
		}
		return decodeImageBlockDepth(envelope.Content, depth+1)
	}
	if envelope.Type != "image" {
		return acpContentBlock{}, false
	}
	var b acpContentBlock
	if json.Unmarshal(raw, &b) != nil {
		return acpContentBlock{Type: "image"}, true
	}
	return b, true
}

func defaultStr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// toolInput returns raw only when it is a JSON object with at least one field.
func toolInput(raw json.RawMessage) json.RawMessage {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) == 0 {
		return nil
	}
	return raw
}

func nonNullRaw(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("null")
	}
	return raw
}

// participantInstructionsKey is the private read_think_tank field an adapter
// may echo back in a tool result (TS-14.R32).
const participantInstructionsKey = "participant_instructions"
const judgeInstructionsKey = "judge_instructions"

// withoutParticipantInstructions drops a room participant's private
// instructions from an echoed tool result. The agent already received them
// from Chuck's own MCP response; the transcript, history and /api/events
// stream never carry them (TS-14.R32, INV §11/§14). Content without the key
// passes through unchanged.
func withoutParticipantInstructions(content json.RawMessage) json.RawMessage {
	if !strings.Contains(string(content), participantInstructionsKey) && !strings.Contains(string(content), judgeInstructionsKey) {
		return content
	}
	var blocks []map[string]any
	if json.Unmarshal(content, &blocks) != nil {
		return content
	}
	changed := false
	for _, b := range blocks {
		changed = stripInstructionsText(b) || changed
		if inner, ok := b["content"].(map[string]any); ok {
			changed = stripInstructionsText(inner) || changed
		}
	}
	if !changed {
		return content
	}
	out, err := json.Marshal(blocks)
	if err != nil {
		return content
	}
	return out
}

func stripInstructionsText(block map[string]any) bool {
	text, ok := block["text"].(string)
	if !ok {
		return false
	}
	var result map[string]any
	if json.Unmarshal([]byte(text), &result) != nil {
		return false
	}
	_, participant := result[participantInstructionsKey]
	_, judge := result[judgeInstructionsKey]
	if !participant && !judge {
		return false
	}
	delete(result, participantInstructionsKey)
	delete(result, judgeInstructionsKey)
	b, err := json.Marshal(result)
	if err != nil {
		return false
	}
	block["text"] = string(b)
	return true
}
