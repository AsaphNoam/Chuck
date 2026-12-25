package runtime

import "time"

// selectPromptFailure compares bounded records already scoped to the executing
// session. Isolated checks and sidecars accept a quota record over a non-quota
// record even when the quota revision is older or tied.
func selectPromptFailure(current, incoming *SessionFailureRecord, result, isolated bool) *SessionFailureRecord {
	if incoming == nil {
		return current
	}
	if current == nil {
		return incoming
	}
	if incoming.Quota && !current.Quota && (isolated || incoming.ID != current.ID) {
		return incoming
	}
	if incoming.ID != current.ID {
		return current
	}
	if incoming.Revision > current.Revision {
		return incoming
	}
	if result && incoming.Revision == current.Revision {
		if isolated {
			return incoming
		}
		selected := *incoming
		selected.ObservedAt = current.ObservedAt
		return &selected
	}
	return current
}

type promptEvidence struct {
	current, result *SessionFailureRecord
	provider        TurnOutcome
	err             error
}

func (e promptEvidence) failure(isolated, cancelled bool) *SessionFailureRecord {
	if !cancelled && e.err == nil && recoveredByTerminalSuccess(e.provider, e.result != nil) {
		return nil
	}
	return selectPromptFailure(e.current, e.result, true, isolated)
}

type chatPromptEvidence struct {
	failure         *SessionFailureRecord
	quota           *QuotaEvidence
	terminalFailure bool
}

func interpretChatPrompt(backendType, turnID string, e promptEvidence, negotiated, cancelled bool, rate rateLimitEvidence, arrival time.Time, zone *time.Location) chatPromptEvidence {
	failure := e.failure(false, cancelled)
	out := chatPromptEvidence{failure: failure}
	if cancelled {
		return out
	}
	switch {
	case negotiated && failure != nil && failure.Quota && backendType != antigravityBackendType:
		quota := promptQuotaReset(backendType, failure, e.err, rate, arrival, zone)
		quota.FailureID, quota.Revision = failure.ID, failure.Revision
		out.quota = &quota
	case failure == nil && rpcQuotaRefusal(backendType, e.err):
		quota := promptQuotaReset(backendType, nil, e.err, rate, arrival, zone)
		quota.FailureID, quota.Revision = "rpc:"+turnID, 1
		out.quota = &quota
	}
	out.terminalFailure = negotiated && failure != nil &&
		(out.quota != nil || e.result != nil && failure.Severity == "error")
	return out
}

func interpretQuotaCheck(backendType string, e promptEvidence, tool, hasReply bool, rate rateLimitEvidence, arrival time.Time, zone *time.Location) QuotaCheckOutcome {
	failure := e.failure(true, false)
	if failure != nil && failure.Quota || failure == nil && rpcQuotaRefusal(backendType, e.err) {
		quota := promptQuotaReset(backendType, failure, e.err, rate, arrival, zone)
		return QuotaCheckOutcome{Outcome: "quota", ResetAt: quota.ResetAt, ResetSource: quota.ResetSource, Intervention: quota.Intervention}
	}
	if e.err != nil || failure != nil || e.provider != TurnCompleted || tool || !hasReply {
		return QuotaCheckOutcome{Outcome: "failed"}
	}
	return QuotaCheckOutcome{Outcome: "ready"}
}

func interpretSidecarPrompt(backendType string, e promptEvidence, tool, hasReply bool) (SidecarStatus, string) {
	if tool {
		return SidecarIsolation, "The provider attempted a tool the sidecar does not offer."
	}
	failure := e.failure(true, false)
	if rpcQuotaRefusal(backendType, e.err) || failure != nil && failure.Quota {
		return SidecarQuota, "The provider's usage limit refused the operation."
	}
	if e.err != nil || failure != nil || e.provider != TurnCompleted {
		return SidecarFailed, "The provider did not complete the operation."
	}
	if !hasReply {
		return SidecarFailed, "The provider returned no result."
	}
	return SidecarSucceeded, ""
}

func promptQuotaReset(backendType string, failure *SessionFailureRecord, err error, rate rateLimitEvidence, observed time.Time, zone *time.Location) QuotaEvidence {
	text := promptErrorText(err)
	if failure != nil {
		text, observed = failure.Text+"\n"+text, failure.ObservedAt
	}
	reset, intervention := resolveQuotaReset(backendType, text, rate, observed, zone)
	evidence := QuotaEvidence{ResetAt: reset, Intervention: intervention}
	if reset != nil {
		evidence.ResetSource = "text"
		if backendType == "claude-acp" && rate.reset != nil {
			evidence.ResetSource = "structured"
		}
	}
	return evidence
}
