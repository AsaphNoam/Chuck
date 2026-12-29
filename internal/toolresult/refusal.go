package toolresult

// RetryClass is the stable FS-17 retry vocabulary returned with every refused
// Chuck action.
type RetryClass string

const (
	RetryNever       RetryClass = "never"
	RetryAfterChange RetryClass = "after_change"
	RetryNextTurn    RetryClass = "next_turn"
	RetryTransient   RetryClass = "transient"
)

var retryClasses = map[string]RetryClass{
	"validation": RetryNever, "invalid_body": RetryNever, "invalid_subject": RetryNever,
	"invalid_outcome": RetryNever, "invalid_state": RetryNever, "invalid_cursor": RetryNever,
	"dependency_cycle": RetryNever, "target_ineligible": RetryNever, "already_reported": RetryNever,
	"not_assigned": RetryNever, "not_creator": RetryNever, "retry_requires_rearm": RetryNever,
	"task_not_found": RetryNever, "context_not_found": RetryNever, "context_source_unavailable": RetryNever,
	"not_found":          RetryNever,
	"proposal_forbidden": RetryNever, "session_unknown": RetryNever, "assignment_unknown": RetryNever,
	"stale_assignment": RetryNever,
	"room_not_found":   RetryNever, "room_forbidden": RetryNever, "stale_room_turn": RetryNever,
	"room_command_conflict": RetryNever, "room_turn_required": RetryNever,
	"leave_forbidden": RetryNever, "closing_only": RetryNever, "room_reply_conflict": RetryNever,
	"room_read_incomplete": RetryAfterChange,
	"ambiguous_recipient":  RetryAfterChange, "recipient_not_found": RetryAfterChange,
	"source_unavailable": RetryAfterChange, "validation_failed": RetryAfterChange,
	"room_revision_changed": RetryAfterChange,
	"wait_conflict":         RetryAfterChange, "invalid_decision": RetryAfterChange,
	"message_budget_exceeded": RetryNextTurn,
	"internal":                RetryTransient, "store_unavailable": RetryTransient,
	"context_unavailable": RetryTransient, "context_busy": RetryTransient,
	"pipeline_unavailable": RetryTransient,
	"stage_run_closed":     RetryNever, "stage_waiting": RetryNever,
	"stage_handle_required": RetryAfterChange, "stage_output_missing": RetryAfterChange,
	"stage_output_undeclared": RetryAfterChange, "stage_run_changed": RetryTransient,
	// Peer reads and approved Stop (FS-17.R22). A terminal Stop refusal never
	// invites a retry: another Stop needs a fresh operator decision.
	"agent_not_found":        RetryAfterChange,
	"transcript_unavailable": RetryTransient, "peer_control_busy": RetryTransient,
	"peer_stop_denied": RetryNever, "peer_stop_cancelled": RetryNever,
	"peer_stop_stale": RetryNever, "peer_stop_failed": RetryNever,
	// Follow-ups (TS-16.R5): a revision conflict returns the current item.
	"follow_up_conflict": RetryAfterChange, "request_conflict": RetryNever,
	"ambiguous_origin": RetryNever, "follow_ups_unavailable": RetryTransient,
}

func Classify(code string) RetryClass {
	if class, ok := retryClasses[code]; ok {
		return class
	}
	return RetryTransient
}

func Classes() map[string]RetryClass {
	copy := make(map[string]RetryClass, len(retryClasses))
	for code, class := range retryClasses {
		copy[code] = class
	}
	return copy
}

// StageReportGuidance derives the agent-facing consequence from the same class
// returned in the structured refusal. A refused call is not an accepted result.
func StageReportGuidance(code string) string {
	switch Classify(code) {
	case RetryAfterChange:
		return "Chuck did not accept this result and recorded nothing. This attempt still owes a result from you; correct the reported fields using the diagnostics, then call report_pipeline_stage_result again."
	case RetryTransient:
		return "Chuck did not accept this result and recorded nothing. This attempt still owes a result from you; retry report_pipeline_stage_result when the temporary problem is resolved."
	default:
		return ""
	}
}
