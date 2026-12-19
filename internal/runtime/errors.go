package runtime

import (
	"errors"
	"net/http"
)

// ErrNotImplemented is the sentinel returned by stubbed runtimes and dispatch
// paths (terminal interface, codex backend, Resume, StartActivation). The API
// layer maps it to HTTP 501 / code "not_implemented" (techspec §3.2, §7.7).
var ErrNotImplemented = errors.New("not implemented")

var ErrAttachmentCapability = errors.New("runtime: this agent does not support native image input")

// ErrMessageAccepted prevents callers rolling back bytes referenced by a durable
// message when receipt bookkeeping fails before its provider dispatch.
var ErrMessageAccepted = errors.New("runtime: message retained but delivery is uncertain")

// ErrSteerRefused identifies an explicit adapter refusal before provider
// consumption. A promoted hold may be restored, but callers must not report the
// operation as a successful steer or new turn.
var ErrSteerRefused = errors.New("runtime: adapter refused steered message")

// Runtime-state sentinels. The API layer maps these to 404/409 (techspec §7).
var (
	// ErrNoHandle: no live handle for the agent (not started / already stopped).
	ErrNoHandle = errors.New("runtime: agent not started")
	// ErrStopNotSettled: Stop ended the process but could not record the final
	// state; the running row stays so a retried Stop settles it (FS-01.R6).
	ErrStopNotSettled = errors.New("runtime: stopped process could not be settled")
	// ErrStopJournalPending: Stop ended the process and settled its running row,
	// but the old generation had not released its conversation journal when the
	// wait ended. Termination is committed; only a caller that appends to the
	// conversation next must treat the stop as failed (TS-01.R43).
	ErrStopJournalPending = errors.New("runtime: stopped process has not released its conversation journal")
	// ErrExitedDuringStart: the process exited before its launch committed, so
	// the start failed rather than registering a dead runtime (TS-01.R41).
	ErrExitedDuringStart = errors.New("runtime: agent process exited during startup")
	// ErrTerminalUnavailable: the terminal driver could not prove the agent
	// process's identity and control, so the launch is refused (FS-07.R25).
	ErrTerminalUnavailable = errors.New("the terminal driver could not prove control of the agent process")
	// ErrNativeIdentityMissing: Resume needs the native conversation ID, which
	// was never recorded, so it refuses instead of opening a different
	// conversation (FS-07.R25). Its text is the user-facing refusal.
	ErrNativeIdentityMissing = errors.New("this terminal agent's conversation ID was never recorded, so Resume cannot reopen it; start a new agent to continue the work")
	// ErrTurnInFlight: a turn is already running for the agent (no queue, §12.3).
	ErrTurnInFlight = errors.New("runtime: a turn is already in flight")
	// ErrNoPendingPermission: no pending permission for the given tool_call_id.
	ErrNoPendingPermission = errors.New("runtime: no pending permission request")
	// ErrPermissionAlreadyResolved: a concurrent approve/deny/cancel/timeout
	// already settled this permission request before the caller won the race.
	ErrPermissionAlreadyResolved = errors.New("runtime: permission request already resolved")
	// ErrInvalidDecision: a permission decision other than approve/deny.
	ErrInvalidDecision = errors.New("runtime: invalid permission decision")
	// ErrPermissionNotRecorded: a host decision could not be durably recorded,
	// so the request ended without its effect (TS-02.R49).
	ErrPermissionNotRecorded = errors.New("runtime: permission decision could not be recorded; the request was cancelled")
	// ErrProtocolVersion: the adapter negotiated an ACP protocol version outside
	// the pinned [minACPVersion, maxACPVersion] range (techspec §12.1).
	ErrProtocolVersion = errors.New("runtime: incompatible ACP protocol version")
	// ErrSteeringUnsupported: this live session's adapter did not advertise the
	// ACP steering extension, so there is no Steer control to reach this path
	// (FS-03.R50, TS-04.R49).
	ErrSteeringUnsupported = errors.New("runtime: this agent's adapter does not support steering")
	// ErrNothingHeld: a steer with no text asked to promote the agent's held
	// follow-up and there is none — typically because the turn ended and it was
	// already delivered (FS-03.R50).
	ErrNothingHeld = errors.New("runtime: no message is held for this agent")
	// ErrChatQueueFull: five follow-ups already wait (FS-03.R132).
	ErrChatQueueFull = errors.New("runtime: chat queue is full")
	// ErrTurnActive: Send now found an ordinary turn holding the gate
	// (TS-01.R54, TS-03.R99).
	ErrTurnActive = errors.New("runtime: a turn is active")
)

// Session-configuration sentinels (TS-03.R37). A live setting change fails for
// four reasons a person can act on differently, so each is typed and the API
// layer maps it to its own envelope code instead of collapsing all four into one
// upstream-failure status (INV §8, INV §11).
var (
	// ErrSettingUnsupported: the adapter declares no delivery mechanism for the
	// setting at all, so no session could ever accept it.
	ErrSettingUnsupported = errors.New("runtime: setting is not supported by this backend")
	// ErrSettingUnavailable: the adapter supports the setting but this live
	// session does not advertise it — typically because its current model does
	// not offer it. Live-confirmed against the pinned Claude adapter, which drops
	// the effort and fast options entirely once the model is set to one that has
	// neither.
	ErrSettingUnavailable = errors.New("runtime: setting is not available on this session")
	// ErrSettingRejected: the provider refused the requested value.
	ErrSettingRejected = errors.New("runtime: provider rejected the setting")
	// ErrSettingIgnored: the provider answered success but its own rebuilt option
	// list reports a different effective value. This is the silent-ignore class
	// BR-1 shipped, so accepting the RPC envelope as success is not enough
	// (INV §12).
	ErrSettingIgnored = errors.New("runtime: provider ignored the setting")
	// ErrSettingUnconfirmed: the call timed out or lost its reply, so the
	// provider may or may not run the new value. It is never proof the old value
	// remains effective, and it is never silently retried (TS-03.R37).
	ErrSettingUnconfirmed = errors.New("runtime: provider did not confirm the setting")
	// ErrProviderIncompatible: the selected provider executable is a version the
	// request or native session cannot use (TS-04.R76). Resume never replaces a
	// conversation to hide it.
	ErrProviderIncompatible = errors.New("runtime: selected provider is incompatible")
)

// Error code vocabulary (techspec §7.7). These are the project-wide error codes
// surfaced in the API error envelope; each maps to a fixed HTTP status.
const (
	CodeAttachmentCapability = "attachment_capability"
	CodeAttachmentLimit      = "attachment_limit"
	CodeAttachmentType       = "attachment_type"
	CodeAttachmentStorage    = "attachment_storage"
	CodeValidation           = "validation"           // 422
	CodeInvalidAnswer        = "invalid_answer"       // 422, details.field names the field
	CodeNotFound             = "not_found"            // 404
	CodeConflict             = "conflict"             // 409
	CodeDeliveryUncertain    = "delivery_uncertain"   // 409
	CodeHeldChanged          = "held_changed"         // 409
	CodeQueueFull            = "queue_full"           // 409
	CodeTurnActive           = "turn_active"          // 409
	CodeHandoffExpired       = "handoff_expired"      // 409
	CodeRecoveryChanged      = "recovery_changed"     // 409
	CodeNotImplemented       = "not_implemented"      // 501
	CodeRuntimeStartFailed   = "runtime_start_failed" // 502
	CodeInternal             = "internal"             // 500

	// switch-runtime error codes (Phase 6 techspec §8.1). Distinct code strings
	// the UI branches on, each with its own HTTP status.
	CodeNoChange               = "no_change"                 // 400
	CodeInvalidField           = "invalid_field"             // 400
	CodeAgentNotRunning        = "agent_not_running"         // 409
	CodeSwitchInProgress       = "switch_in_progress"        // 409
	CodeTerminalUnavailable    = "terminal_unavailable"      // 422
	CodeSwitchFailed           = "switch_failed"             // 500
	CodeSwitchFailedRolledBack = "switch_failed_rolled_back" // 500

	// identity/group edit error codes (Phase 6 techspec §8.2–8.4).
	CodeEmptyName        = "empty_name"         // 400
	CodeInvalidGroupName = "invalid_group_name" // 400
	CodeGroupNotFound    = "group_not_found"    // 404

	// configuration-federation error codes (Phase 7 techspec §2.7).
	CodeSourceNotFound   = "source_not_found"  // 404
	CodeSourceChanged    = "source_changed"    // 409
	CodeSourceConflict   = "source_conflict"   // 409
	CodeApprovalRequired = "approval_required" // 409
	CodeSourceInvalid    = "source_invalid"    // 422
	CodeAgentArchived    = "agent_archived"    // 409
	CodeAgentArchiving   = "agent_archiving"   // 409
	CodeProjectArchived  = "project_archived"  // 409
	CodeProjectArchiving = "project_archiving" // 409

	// CodeBackendExists rejects an item-scoped backend create that reuses an id
	// with a different name or type (TS-03.R23). An exact replay is idempotent
	// and never reaches this code.
	CodeBackendExists = "backend_exists" // 409
	// CodeBackendCatalogChanged rejects a whole-catalog replacement whose ETag
	// predates a committed catalog mutation in another tab.
	CodeBackendCatalogChanged = "backend_catalog_changed" // 409

	// directory-picker codes (TS-03.R26). Busy is the single-flight refusal: one
	// process-wide claim allows at most one open folder panel, so a concurrent
	// request is rejected rather than queued behind it or given a second panel.
	// Failed is the single safe outcome for a launch failure, unusable output, or
	// a selection that cannot be verified — none of them may carry script
	// diagnostics or a filesystem path into the response (TS-05.R15).
	CodeDirectoryPickerBusy   = "directory_picker_busy"   // 409
	CodeDirectoryPickerFailed = "directory_picker_failed" // 500

	// session file-read codes (TS-03.R40). Each names the boundary that was hit
	// rather than collapsing into one flat validation error, so the viewer can
	// state the actual reason (FS-03.R55). PathRefused is decided on the path's
	// form or on the root refusing to resolve it, so it never reveals whether a
	// file exists outside the working directory; FileUnreadable keeps a file that
	// is plainly inside the root but cannot be opened out of that containment
	// vocabulary (TS-05.R21, INV §8).
	CodePathRefused          = "path_refused"          // 422
	CodeNotAFile             = "not_a_file"            // 422
	CodeNotText              = "not_text"              // 422
	CodeFileUnreadable       = "file_unreadable"       // 422
	CodeWorkspaceUnavailable = "workspace_unavailable" // 422
	CodeFileChanging         = "file_changing"         // 409
	CodeFileConflict         = "file_conflict"         // 409
	CodeFileSaveUncertain    = "file_save_uncertain"   // 409
	CodeFileNotEditable      = "file_not_editable"     // 422

	// CodeBackgroundTaskControlUnavailable: no negotiated targeted stop (TS-03.R44).
	CodeBackgroundTaskControlUnavailable = "background_task_control_unavailable" // 422

	// Clone codes (TS-03.R43).
	CodeAgentBusy            = "agent_busy"             // 409
	CodeTransitionInProgress = "transition_in_progress" // 409
	CodeCloneUnavailable     = "clone_unavailable"      // 422
	// CodeForkSupportUnknown: the stored snapshot never reported fork support,
	// distinct from an explicit refusal (FS-01.R36, INV §20).
	CodeForkSupportUnknown = "fork_support_unknown" // 422

	// Last-message Edit codes (TS-03.R90).
	CodeEditConflict    = "edit_conflict"    // 409
	CodeEditUnavailable = "edit_unavailable" // 422
	CodeEditInProgress  = "edit_in_progress" // 409
	CodeRequestConflict = "request_conflict" // 409

	// Provider selection codes (TS-04.R76): the selected Claude/Codex
	// executable cannot start, named by its effective source.
	CodeProviderExecutableMissing = "provider_executable_missing"  // 422
	CodeProviderExecutableInvalid = "provider_executable_invalid"  // 422
	CodeBundledProviderMissing    = "bundled_provider_unavailable" // 422
	CodeProviderIncompatible      = "provider_incompatible"        // 422
	// CodeProviderCheckBusy: two provider refreshes are already running (TS-03.R53).
	CodeProviderCheckBusy = "provider_check_busy" // 429
	// CodeResourceScanBusy: four project file catalogs are already being built;
	// the caller retries (TS-03.R93).
	CodeResourceScanBusy = "resource_scan_busy" // 429
)

// APIError is the normalized error payload. It serializes to the §7.7 envelope:
//
//	{ "error": { "code": "...", "message": "...", "details": {} } }
//
// HTTPStatus returns the status code the API layer should respond with.
type APIError struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

// Error implements the error interface.
func (e *APIError) Error() string { return e.Code + ": " + e.Message }

// HTTPStatus maps the error code to its HTTP status (techspec §7.7).
func (e *APIError) HTTPStatus() int {
	return statusForCode(e.Code)
}

// statusForCode maps an error code to its HTTP status. Unknown codes map to 500.
func statusForCode(code string) int {
	switch code {
	case CodeFileNotEditable, CodeValidation, CodeInvalidAnswer, CodeTerminalUnavailable, CodeSourceInvalid,
		CodeAttachmentCapability, CodeAttachmentType,
		CodePathRefused, CodeNotAFile, CodeNotText, CodeFileUnreadable, CodeWorkspaceUnavailable,
		CodeBackgroundTaskControlUnavailable, CodeCloneUnavailable, CodeForkSupportUnknown, CodeEditUnavailable,
		CodeProviderExecutableMissing, CodeProviderExecutableInvalid, CodeBundledProviderMissing,
		CodeProviderIncompatible:
		return http.StatusUnprocessableEntity // 422
	case CodeNoChange, CodeInvalidField, CodeEmptyName, CodeInvalidGroupName:
		return http.StatusBadRequest // 400
	case CodeNotFound, CodeGroupNotFound, CodeSourceNotFound:
		return http.StatusNotFound // 404
	case CodeFileChanging, CodeFileConflict, CodeFileSaveUncertain, CodeConflict, CodeDeliveryUncertain, CodeHeldChanged, CodeQueueFull, CodeTurnActive, CodeHandoffExpired, CodeRecoveryChanged, CodeAgentNotRunning, CodeSwitchInProgress,
		CodeSourceChanged, CodeSourceConflict, CodeApprovalRequired,
		CodeAgentArchived, CodeAgentArchiving, CodeProjectArchived, CodeProjectArchiving,
		CodeBackendExists, CodeBackendCatalogChanged, CodeDirectoryPickerBusy,
		CodeAgentBusy, CodeTransitionInProgress, CodeEditConflict, CodeEditInProgress, CodeRequestConflict:
		return http.StatusConflict // 409
	case CodeProviderCheckBusy, CodeResourceScanBusy:
		return http.StatusTooManyRequests // 429
	case CodeNotImplemented:
		return http.StatusNotImplemented // 501
	case CodeRuntimeStartFailed:
		return http.StatusBadGateway // 502
	case CodeAttachmentLimit:
		return http.StatusRequestEntityTooLarge
	default:
		return http.StatusInternalServerError // 500
	}
}

// NewAPIError builds an APIError with the given code and message.
func NewAPIError(code, message string) *APIError {
	return &APIError{Code: code, Message: message}
}

// APIErrorFor classifies an arbitrary error into an APIError. ErrNotImplemented
// becomes a not_implemented (501) error; everything else becomes internal (500).
// Callers that already know the precise classification should build the APIError
// directly with NewAPIError.
func APIErrorFor(err error) *APIError {
	if err == nil {
		return nil
	}
	var typed *APIError
	if errors.As(err, &typed) {
		return typed
	}
	if errors.Is(err, ErrAttachmentCapability) {
		return NewAPIError(CodeAttachmentCapability, err.Error())
	}
	if errors.Is(err, ErrNotImplemented) {
		return NewAPIError(CodeNotImplemented, err.Error())
	}
	return NewAPIError(CodeInternal, err.Error())
}
