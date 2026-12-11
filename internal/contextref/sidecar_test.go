package contextref

import (
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/runtime"
)

// TS-15.R4/R5: sidecar retrieval searches and reads only the transcript prefix
// frozen at admission; turns appended later are invisible to the attempt.
func TestSidecarRetrievalStaysWithinFrozenPrefix(t *testing.T) {
	f := newFixture(t)
	f.agent(t, "origin", "origin")
	f.appendEvents(t, "origin",
		ev(t, runtime.EvUserPrompt, runtime.UserPromptData{Text: "What Retry Policy should the uploader use?"}),
		ev(t, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "We settled on exponential "}),
		ev(t, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "backoff for the retry policy."}),
		ev(t, runtime.EvTurnEnd, runtime.TurnEndData{StopReason: "end_turn"}),
	)
	head, err := f.svc.TranscriptHead("origin")
	if err != nil || head <= 0 {
		t.Fatalf("head = %d, %v", head, err)
	}
	f.appendEvents(t, "origin", ev(t, runtime.EvUserPrompt, runtime.UserPromptData{Text: "Later: retry policy changed to linear."}))

	got, err := f.svc.SearchTranscriptWithin(t.Context(), "origin", head, "RETRY policy", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Hits) != 2 || got.More || got.LastSeq != 4 {
		t.Fatalf("search = %+v", got)
	}
	for _, hit := range got.Hits {
		if strings.Contains(hit.Snippet, "linear") {
			t.Fatalf("search saw a later turn: %+v", hit)
		}
	}
	// A streamed reply is one passage spanning its deltas.
	if reply := got.Hits[1]; reply.SeqFrom != 2 || reply.SeqTo != 3 || !strings.Contains(reply.Snippet, "exponential backoff") {
		t.Fatalf("reply hit = %+v", reply)
	}
	if none, err := f.svc.SearchTranscriptWithin(t.Context(), "origin", head, "retry linear", 0); err != nil || len(none.Hits) != 0 {
		t.Fatalf("every term must match inside the prefix: %+v %v", none, err)
	}
	if _, err := f.svc.SearchTranscriptWithin(t.Context(), "origin", head, "  ", 0); code(err) != CodeValidation {
		t.Fatalf("empty query error = %v", err)
	}

	text, complete, err := f.svc.ReadTranscriptWithin(t.Context(), "origin", head, 1, 100)
	if err != nil || !complete {
		t.Fatalf("read = %v %v", complete, err)
	}
	if !strings.Contains(text, "exponential backoff") || strings.Contains(text, "linear") {
		t.Fatalf("read text = %q", text)
	}
	if _, _, err := f.svc.ReadTranscriptWithin(t.Context(), "origin", head, 3, 2); code(err) != CodeValidation {
		t.Fatalf("inverted range error = %v", err)
	}
}

// TS-15.R5, INV §16: a reply streamed as many small deltas is scanned in
// passages of at most one page. A term late in the reply is located in the
// later passage, not credited to a buffer spanning the whole reply, and terms
// more than a page apart no longer match as one passage.
func TestSidecarSearchBoundsStreamedReplyPassages(t *testing.T) {
	f := newFixture(t)
	f.agent(t, "origin", "origin")
	events := []runtime.Event{ev(t, runtime.EvUserPrompt, runtime.UserPromptData{Text: "Summarise the incident."})}
	delta := func(text string) runtime.Event {
		e := ev(t, runtime.EvAssistantText, runtime.AssistantTextData{Delta: text})
		e.ActivityID = "reply-1"
		return e
	}
	events = append(events, delta("needle opens the reply. "))
	for range 3 * MaxPageBytes / 16 {
		events = append(events, delta("filler sixteen. "))
	}
	events = append(events, delta("haystack closes it."))
	f.appendEvents(t, "origin", events...)
	head, err := f.svc.TranscriptHead("origin")
	if err != nil {
		t.Fatal(err)
	}
	first, last := int64(2), int64(len(events))

	got, err := f.svc.SearchTranscriptWithin(t.Context(), "origin", head, "needle", 0)
	if err != nil || len(got.Hits) != 1 || got.Hits[0].SeqFrom != first || got.Hits[0].SeqTo >= last {
		t.Fatalf("needle = %+v %v", got, err)
	}
	got, err = f.svc.SearchTranscriptWithin(t.Context(), "origin", head, "haystack", 0)
	if err != nil || len(got.Hits) != 1 || got.Hits[0].SeqFrom <= first || got.Hits[0].SeqTo != last {
		t.Fatalf("haystack = %+v %v", got, err)
	}
	if got, err = f.svc.SearchTranscriptWithin(t.Context(), "origin", head, "needle haystack", 0); err != nil || len(got.Hits) != 0 {
		t.Fatalf("terms three pages apart matched as one passage: %+v %v", got, err)
	}
}
