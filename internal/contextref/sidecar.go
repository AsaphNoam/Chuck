package contextref

import (
	"context"
	"errors"
	"strings"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// Attempt-scoped reads for contextual sidecars (TS-15.R4/R5). A sidecar reads
// one originating conversation up to the byte prefix frozen when its attempt
// was admitted, so later activity never enters an attempt and every page is
// rendered from the same stream. The retained transcript keeps text from before
// a provider compaction, so these reads reach it too. Authority is the attempt
// grant held by the caller; nothing here wakes, mails or marks anything read.

const (
	// MaxSidecarSearchHits bounds one search_conversation answer.
	MaxSidecarSearchHits = 20
	// sidecarSnippetBytes is the context kept around each match.
	sidecarSnippetBytes = 480
	// maxSidecarQueryBytes bounds one search query.
	maxSidecarQueryBytes = 256
)

// TranscriptHead is the agent's current complete transcript prefix, the
// boundary an attempt freezes.
func (s *Service) TranscriptHead(agentID string) (int64, error) {
	return transcript.CompletePrefix(s.home, agentID)
}

// SidecarHistory describes the frozen prefix and identifies sources whose
// saved sequence ranges include events hidden by the active revision fold.
func (s *Service) SidecarHistory(ctx context.Context, agentID string, prefix int64, sources []state.FollowUpSource) (lastSeq int64, superseded map[int]bool, err error) {
	release, err := s.admitPeerScan()
	if err != nil {
		return 0, nil, err
	}
	defer release()
	superseded = make(map[int]bool)
	mark := func(seq int64) {
		for i, src := range sources {
			if SourceCovers(src, agentID, seq) {
				superseded[i] = true
			}
		}
	}
	opts := transcript.ReadOptions{IncludeMeta: true, OnSuperseded: mark, OnHistoricalAnnotation: mark}
	err = transcript.ForEachFilePrefixContext(ctx, s.home, agentID, prefix, opts, func(ev runtime.Event) error {
		lastSeq = max(lastSeq, ev.Seq)
		return nil
	})
	return lastSeq, superseded, err
}

// SourceCovers reports whether seq lies in src's saved transcript range of
// agentID. Formulation, retrieval and navigation share this identity rule
// (TS-16.R3).
func SourceCovers(src state.FollowUpSource, agentID string, seq int64) bool {
	return src.AgentID == agentID && src.SeqFrom > 0 && seq >= src.SeqFrom && seq <= max(src.SeqTo, src.SeqFrom)
}

// Source match states for retained navigation (FS-23.R4, TS-16.R3). Only
// exact permits revealing the saved range as the source.
const (
	SourceExact      = "exact"
	SourceSuperseded = "superseded" // an Edit hid part of the saved range
	SourceMissing    = "missing"    // an endpoint is absent from active history
)

var errSourceScanned = errors.New("contextref: source range scanned")

// MatchTranscriptSource checks a retained transcript source against the source
// chat's active history. A match is exact only when both saved endpoints are
// present, no event in the range was superseded by an Edit, and the chat's
// revision has not moved behind the one the source was saved under.
func (s *Service) MatchTranscriptSource(ctx context.Context, src state.FollowUpSource, revision int64) (string, error) {
	// A saved end of zero is a single-event range, as SourceCovers reads it.
	src.SeqTo = max(src.SeqTo, src.SeqFrom)
	if src.AgentID == "" || src.SeqFrom <= 0 || revision < src.HistoryRevision {
		return SourceMissing, nil
	}
	release, err := s.admitPeerScan()
	if err != nil {
		return "", err
	}
	defer release()
	head, err := transcript.CompletePrefix(s.home, src.AgentID)
	if err != nil {
		return "", err
	}
	superseded, first, last := false, false, false
	mark := func(seq int64) {
		if SourceCovers(src, src.AgentID, seq) {
			superseded = true
		}
	}
	opts := transcript.ReadOptions{ResumeMarkers: true, OnSuperseded: mark, OnHistoricalAnnotation: mark}
	err = transcript.ForEachFilePrefixContext(ctx, s.home, src.AgentID, head, opts, func(ev runtime.Event) error {
		if ev.Seq > src.SeqTo {
			return errSourceScanned
		}
		first = first || ev.Seq == src.SeqFrom
		last = last || ev.Seq == src.SeqTo
		return nil
	})
	if err != nil && !errors.Is(err, errSourceScanned) {
		if errors.Is(err, transcript.ErrPrefixUnavailable) {
			return SourceMissing, nil
		}
		return "", err
	}
	switch {
	case superseded:
		return SourceSuperseded, nil
	case !first || !last:
		return SourceMissing, nil
	}
	return SourceExact, nil
}

// SidecarHit is one matching passage, located by its sequence range.
type SidecarHit struct {
	SeqFrom int64  `json:"seq_from"`
	SeqTo   int64  `json:"seq_to"`
	Snippet string `json:"snippet"`
}

const historicalAnnotationMarker = "[Annotation contains a quote superseded by an Edit; historical evidence only.]"

// SidecarSearch is a bounded search answer. More reports further matches past
// the hit limit; LastSeq is the last sequence inside the frozen boundary.
type SidecarSearch struct {
	Hits    []SidecarHit `json:"hits"`
	More    bool         `json:"more"`
	Clipped bool         `json:"clipped"`
	LastSeq int64        `json:"last_seq"`
}

// SearchTranscriptWithin finds passages containing every query term
// (case-insensitive) in agentID's transcript up to prefix.
func (s *Service) SearchTranscriptWithin(ctx context.Context, agentID string, prefix int64, query string, limit int) (SidecarSearch, error) {
	terms := strings.Fields(strings.ToLower(query))
	if len(terms) == 0 || len(query) > maxSidecarQueryBytes {
		return SidecarSearch{}, failf(CodeValidation, "query must name 1 to 256 bytes of search terms.")
	}
	if limit <= 0 || limit > MaxSidecarSearchHits {
		limit = MaxSidecarSearchHits
	}
	release, err := s.admitPeerScan()
	if err != nil {
		return SidecarSearch{}, err
	}
	defer release()
	var out SidecarSearch
	var passage strings.Builder
	var from, to int64
	var scope string
	var historicalSeq int64
	var historicalPassage bool
	match := func() {
		if passage.Len() == 0 {
			return
		}
		text := passage.String()
		passage.Reset()
		lower := strings.ToLower(text)
		at := -1
		for _, term := range terms {
			i := strings.Index(lower, term)
			if i < 0 {
				return
			}
			if at < 0 || i < at {
				at = i
			}
		}
		if len(out.Hits) == limit {
			out.More = true
			return
		}
		excerpt := snippet(text, at)
		if historicalPassage {
			excerpt = historicalAnnotationMarker + "\n" + excerpt
		}
		out.Hits = append(out.Hits, SidecarHit{SeqFrom: from, SeqTo: to, Snippet: excerpt})
	}
	// add appends seq's text to the passage, matching and starting a new
	// passage at each page boundary: however many deltas a reply streams, or
	// however large one record is, no passage scanned exceeds one page.
	add := func(seq int64, text string) {
		for text != "" {
			room := MaxPageBytes - passage.Len()
			cut := min(room, len(text))
			for cut > 0 && cut < len(text) && !isRuneStart(text, cut) {
				cut--
			}
			if cut <= 0 {
				match()
				from = seq
				continue
			}
			passage.WriteString(text[:cut])
			text, to = text[cut:], seq
		}
	}
	opts := transcript.ReadOptions{IncludeMeta: true, OnHistoricalAnnotation: func(seq int64) { historicalSeq = seq }, OnOversized: func(int64) error {
		match()
		scope = ""
		out.Clipped = true
		return nil
	}}
	err = transcript.ForEachFilePrefixContext(ctx, s.home, agentID, prefix, opts, func(ev runtime.Event) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if ev.Seq > out.LastSeq {
			out.LastSeq = ev.Seq
		}
		if ev.Seq == 0 || ev.Type == runtime.EvSessionMeta || ev.Type == runtime.EvBackendSwitch {
			return nil
		}
		p, err := transcript.ProjectEvent(ev)
		if err != nil || p.Disposition == transcript.DispositionMetadata || p.Disposition == transcript.DispositionUnknown {
			return nil
		}
		// A streamed reply is one passage, split only at page boundaries: its
		// deltas fold until another event.
		if p.Type == runtime.EvAssistantText && scope == "reply:"+ev.ActivityID {
			add(ev.Seq, partText(p, transcript.PartAssistantDelta))
			return nil
		}
		match()
		from, to = ev.Seq, ev.Seq
		historicalPassage = ev.Seq == historicalSeq
		if p.Type == runtime.EvAssistantText {
			scope = "reply:" + ev.ActivityID
			add(ev.Seq, "assistant:\n"+partText(p, transcript.PartAssistantDelta))
		} else {
			scope = ""
			add(ev.Seq, renderProjection(p))
		}
		return nil
	})
	if err != nil {
		if ctx.Err() != nil {
			return SidecarSearch{}, ctx.Err()
		}
		return SidecarSearch{}, transcriptUnavailable()
	}
	match()
	return out, nil
}

// ReadTranscriptWithin renders agentID's turns with sequences fromSeq..toSeq,
// up to prefix, as one page of at most MaxPageBytes. complete is false when the
// page was clipped.
func (s *Service) ReadTranscriptWithin(ctx context.Context, agentID string, prefix, fromSeq, toSeq int64) (text string, complete bool, err error) {
	if fromSeq < 1 || toSeq < fromSeq {
		return "", false, failf(CodeValidation, "from_seq must be positive and not after to_seq.")
	}
	release, err := s.admitPeerScan()
	if err != nil {
		return "", false, err
	}
	defer release()
	out := newPageWriter(0, MaxPageBytes)
	renderer := newTranscriptRenderer(state.ContextSource{FirstSeq: fromSeq, LastSeq: toSeq}, out)
	opts := transcript.ReadOptions{IncludeMeta: true, OnOversized: renderer.oversized,
		OnHistoricalAnnotation: func(seq int64) { renderer.historicalAnnotationSeq = seq }}
	err = transcript.ForEachFilePrefixContext(ctx, s.home, agentID, prefix, opts, func(ev runtime.Event) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return renderer.event(ev)
	})
	if err != nil {
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		return "", false, transcriptUnavailable()
	}
	renderer.done()
	text, _, complete = out.page()
	return text, complete, nil
}

func (s *Service) admitPeerScan() (func(), error) {
	select {
	case s.peerScans <- struct{}{}:
		return func() { <-s.peerScans }, nil
	default:
		return nil, failf(CodePeerBusy, "Too many transcript reads are in progress.")
	}
}

// snippet keeps about sidecarSnippetBytes of text around byte offset at, on
// rune boundaries, marking clipped ends.
func snippet(text string, at int) string {
	start := max(at-sidecarSnippetBytes/3, 0)
	end := min(start+sidecarSnippetBytes, len(text))
	for start > 0 && !isRuneStart(text, start) {
		start--
	}
	for end < len(text) && !isRuneStart(text, end) {
		end--
	}
	out := strings.TrimSpace(text[start:end])
	if start > 0 {
		out = "…" + out
	}
	if end < len(text) {
		out += "…"
	}
	return out
}

func isRuneStart(s string, i int) bool { return s[i]&0xC0 != 0x80 }
