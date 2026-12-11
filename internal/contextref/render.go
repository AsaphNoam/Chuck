package contextref

import (
	"fmt"
	"strings"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// transcriptRenderer turns a resolved span into deterministic plain text. It
// consumes transcript.ProjectEvent rather than switching on runtime.Event
// itself, and folds adjacent assistant deltas the way every other transcript
// consumer does (TS-01.R22, INV §2).
type transcriptRenderer struct {
	span state.ContextSource
	out  *pageWriter
	// A folding reply streams through to out once it has visible text; only its
	// leading whitespace waits in pending, so a long reply is never accumulated
	// whole and a whitespace-only one still renders nothing (TS-04.R93).
	pending strings.Builder
	folding bool
	opened  bool
	// foldScope is the activity whose deltas are folding: a native child's
	// text is its own passage, never merged into the root's (TS-02.R35).
	foldScope               string
	empty                   bool
	historicalAnnotationSeq int64
	// Edge bookkeeping for skipped oversized records. An oversized record has no
	// sequence of its own, so its position is only knowable from the readable
	// records around it: adjacent means nothing readable has intervened since it
	// was skipped, and closed records whether the span's last event ended a turn.
	started  bool
	adjacent bool
	closed   bool
}

func newTranscriptRenderer(span state.ContextSource, out *pageWriter) *transcriptRenderer {
	return &transcriptRenderer{span: span, out: out, empty: true}
}

func (r *transcriptRenderer) event(ev runtime.Event) error {
	// Session snapshots and switch markers carry no span content, but they are
	// still stream positions: an oversized record on their far side belongs to
	// the other session and must not be marked at this span's leading edge.
	if ev.Seq == 0 || ev.Type == runtime.EvSessionMeta || ev.Type == runtime.EvBackendSwitch {
		r.adjacent = false
		return nil
	}
	if ev.Seq < r.span.FirstSeq || ev.Seq > r.span.LastSeq {
		r.adjacent = false
		return nil
	}
	if !r.started {
		r.started = true
		if r.adjacent {
			// The skipped record opened this turn: mark it before its content.
			r.emit(OversizedRecordMarker + "\n\n")
		}
	}
	r.adjacent = false
	if ev.Seq == r.span.LastSeq {
		r.closed = ev.Type == runtime.EvTurnEnd
	}
	p, err := transcript.ProjectEvent(ev)
	if err != nil {
		// A single undecodable record must not abort the span (INV §7).
		r.flush()
		r.emit(fmt.Sprintf("[Chuck could not decode the %s record at sequence %d]\n\n", ev.Type, ev.Seq))
		return nil
	}
	switch p.Disposition {
	case transcript.DispositionMetadata:
		return nil
	case transcript.DispositionUnknown:
		r.flush()
		r.emit(fmt.Sprintf("[Chuck could not render an unknown event type %q at sequence %d]\n\n", ev.Type, ev.Seq))
		return nil
	}
	if p.Type == runtime.EvAssistantText {
		if r.folding && r.foldScope != ev.ActivityID {
			r.flush()
		}
		r.foldScope = ev.ActivityID
		r.folding = true
		delta := partText(p, transcript.PartAssistantDelta)
		if r.opened {
			r.emit(delta)
			return nil
		}
		r.pending.WriteString(delta)
		if strings.TrimSpace(delta) != "" || r.pending.Len() > MaxPageBytes {
			r.opened = true
			r.emit("assistant:\n" + r.pending.String())
			r.pending.Reset()
		}
		return nil
	}
	r.flush()
	if ev.Seq == r.historicalAnnotationSeq {
		r.emit(line(historicalAnnotationMarker))
	}
	r.emit(renderProjection(p))
	return nil
}

// oversized records the reader's skipped-record diagnostic at its stream
// position whenever that position falls inside the selected span — including
// its two edges, where the skipped record is the turn's first or last record
// and the selector could only see the readable events beside it (FS-15.A5,
// TS-01.R22, TS-04.R28, INV §7).
func (r *transcriptRenderer) oversized(afterSeq int64) error {
	switch {
	case afterSeq >= r.span.FirstSeq && afterSeq < r.span.LastSeq:
		// Interior: readable records of this span sit on both sides of it.
	case afterSeq == r.span.LastSeq && !r.closed:
		// Trailing edge of a span that no turn_end closed: the record was written
		// inside the same still-open turn, after its last readable event.
	default:
		// Possibly the leading edge. Only the next readable record can tell, so
		// defer to event and let anything readable in between clear it.
		r.adjacent = true
		return nil
	}
	r.flush()
	r.emit(OversizedRecordMarker + "\n\n")
	return nil
}

func (r *transcriptRenderer) flush() {
	if !r.folding {
		return
	}
	r.pending.Reset()
	r.folding = false
	if r.opened {
		r.opened = false
		r.emit("\n\n")
	}
}

func (r *transcriptRenderer) emit(s string) {
	r.empty = false
	r.out.write(s)
}

func (r *transcriptRenderer) done() {
	r.flush()
}

func renderProjection(p transcript.Projection) string {
	switch p.Type {
	case runtime.EvUserPrompt:
		return section("user", partText(p, transcript.PartPrompt))
	case runtime.EvToolCall:
		header := "tool call " + partText(p, transcript.PartToolName)
		return section(header, partText(p, transcript.PartToolArgs))
	case runtime.EvToolCallUpdate:
		return section("tool input "+partText(p, transcript.PartToolName), partText(p, transcript.PartToolArgs))
	case runtime.EvToolResult:
		header := "tool result"
		if status := partText(p, transcript.PartToolResultStatus); status != "" {
			header += " (" + status + ")"
		}
		body := partText(p, transcript.PartToolResultContent)
		if e := partText(p, transcript.PartToolError); e != "" {
			body = strings.TrimRight(body, "\n") + "\nerror: " + e
		}
		return section(header, body)
	case runtime.EvDiff:
		body := partText(p, transcript.PartDiffPatch)
		if body == "" {
			body = partText(p, transcript.PartDiffText)
		}
		return section("diff "+partText(p, transcript.PartDiffPath), body)
	case runtime.EvPermissionRequest:
		return section("permission requested for "+partText(p, transcript.PartPermissionTool),
			partText(p, transcript.PartPermissionReason))
	case runtime.EvPermissionResolved:
		return line("permission " + partText(p, transcript.PartPermissionDecision))
	case runtime.EvQuestionRequest:
		var fields []string
		for _, part := range p.Parts {
			if part.Kind == transcript.PartQuestionField {
				fields = append(fields, "- "+part.Text)
			}
		}
		return section("question", strings.TrimRight(partText(p, transcript.PartQuestionMessage)+"\n"+strings.Join(fields, "\n"), "\n"))
	case runtime.EvQuestionResolved:
		var answers []string
		for _, part := range p.Parts {
			if part.Kind == transcript.PartQuestionAnswer {
				answers = append(answers, part.Text)
			}
		}
		return section("question "+partText(p, transcript.PartQuestionOutcome), strings.Join(answers, "\n"))
	case runtime.EvError:
		return section("error ("+partText(p, transcript.PartErrorScope)+")", partText(p, transcript.PartErrorMessage))
	case runtime.EvTurnEnd:
		return line("--- turn end (" + partText(p, transcript.PartTurnStopReason) + ") ---")
	case runtime.EvAnnotation:
		var b strings.Builder
		for _, part := range p.Parts {
			if strings.TrimSpace(part.Text) == "" {
				continue
			}
			switch part.Kind {
			case transcript.PartAnnotationExcerpt:
				b.WriteString("excerpt: " + part.Text + "\n")
			case transcript.PartAnnotationInstruction:
				b.WriteString("instruction: " + part.Text + "\n")
			case transcript.PartAnnotationOverall:
				b.WriteString("overall: " + part.Text + "\n")
			}
		}
		return section("annotation", strings.TrimRight(b.String(), "\n"))
	default:
		// Unreachable while ProjectEvent classifies every registered type, but a
		// silent empty string would be exactly the drop the registry prevents.
		return line(fmt.Sprintf("[Chuck has no renderer for event type %q]", p.Type))
	}
}

func section(header, body string) string {
	body = strings.TrimRight(body, "\n")
	if body == "" {
		return line(header)
	}
	return header + ":\n" + body + "\n\n"
}

func line(s string) string { return s + "\n\n" }

func partText(p transcript.Projection, kind transcript.PartKind) string {
	for _, part := range p.Parts {
		if part.Kind == kind {
			return part.Text
		}
	}
	return ""
}

// renderPipelineReport writes the accepted immutable report. Only the reported
// outcome, summary, details, checks, and declared outputs are included: run
// state, assignments, and mutable named values are not part of this source
// (TS-04.R28, FS-15.R16).
func renderPipelineReport(attempt state.PipelineAttemptRecord, out *pageWriter) {
	out.write(section("outcome", attempt.ReportOutcome))
	out.write(section("summary", attempt.ReportSummary))
	if attempt.ReportDetails != "" {
		out.write(section("details", attempt.ReportDetails))
	}
	if attempt.ReportChecks != "" {
		out.write(section("checks", attempt.ReportChecks))
	}
	if outputs := decodeOutputs(attempt.ReportOutputs); len(outputs) > 0 {
		var b strings.Builder
		for _, name := range sortedKeys(outputs) {
			b.WriteString(name + ": " + outputs[name] + "\n")
		}
		out.write(section("outputs", strings.TrimRight(b.String(), "\n")))
	}
}

// renderTaskResult is the v2 pipeline report projection. Task results are the
// shared immutable result source; the pipeline package only owns ordering and
// the short-lived share window (TS-09.R48, FS-16.R3).
func renderTaskResult(task state.Task, out *pageWriter) {
	out.write(section("outcome", task.Outcome))
	out.write(section("summary", task.OutcomeSummary))
	if task.OutcomeDetails != "" {
		out.write(section("details", task.OutcomeDetails))
	}
	if len(task.Outputs) > 0 {
		var b strings.Builder
		for _, name := range sortedKeys(task.Outputs) {
			b.WriteString(name + ": " + task.Outputs[name] + "\n")
		}
		out.write(section("outputs", strings.TrimRight(b.String(), "\n")))
	}
}
