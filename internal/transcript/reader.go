package transcript

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync/atomic"

	"github.com/AsaphNoam/Chuck/internal/runtime"
)

const maxRecordSize = 8 * 1024 * 1024

// ReadOptions controls transcript replay.
type ReadOptions struct {
	SinceSeq    int64
	IncludeMeta bool
	// ResumeMarkers keeps, when IncludeMeta is false, each resume session_meta
	// reduced to its resumed_at boundary. Chat reads need the generation fence
	// that closes rows the previous runtime owned (FS-03.R11, TS-04.R64).
	ResumeMarkers bool
	// UnconfirmedSeq queries the journal after pinning the file prefix.
	// ReadFile and ForEachFileContext exclude that sequence and its suffix
	// from both the history fold and event replay. Zero means no cutoff.
	UnconfirmedSeq func() (int64, error)
	beforeSeq      int64
	// OnOversized, when set, is called once for each physical record the reader
	// skipped for exceeding maxRecordSize, with the sequence of the last event
	// parsed before it (0 before the first). It is an additive diagnostic: the
	// tolerant skip-and-continue behavior every existing caller relies on is
	// unchanged, but a caller that composes readable context can emit a bounded
	// omission marker at that stream position instead of returning a clean page
	// that silently implies the record was rendered (TS-01.R22, INV §7).
	OnOversized func(afterSeq int64) error
	// Tee, when set, receives every byte ForEachFilePrefix scans, so a caller
	// can fingerprint the prefix in the same pass (TS-02.R49).
	Tee io.Writer
	// Raw reads retained bytes without the revision fold: explicit immutable
	// references, attachment ownership and audit counters (TS-02.R70). Every
	// other file read returns active history.
	Raw bool
	// OnSuperseded reports sequence numbers omitted by the active revision
	// fold. A caller can identify a saved locator without reading hidden text.
	OnSuperseded func(seq int64)
	// OnHistoricalAnnotation reports retained annotations with a transcript
	// anchor superseded within this same prefix.
	OnHistoricalAnnotation func(seq int64)
	// OnWrittenPrompt identifies an admitted chat prompt that crossed its
	// write fence. Reindexing uses its original search-document boundary.
	OnWrittenPrompt func(seq int64)
	// OnPendingPrompt identifies a retained prompt before visibility rewriting.
	// The callback receives only its locator, including for a hidden prompt.
	OnPendingPrompt func(seq int64, requestID string, visible bool)
	// OnPendingSteer reports the original request and its folded outcome.
	OnPendingSteer func(seq int64, requestID, outcome string)
}

// historyFold resolves controls against the same fixed prefix as the read.
type historyFold struct {
	revisions [][2]int64
	steers    map[int64]string
	// pendingVisible resolves each pending_write prompt's request ID: true
	// once its receipt reached writing, submitted or unknown (TS-01.R54).
	pendingVisible map[string]bool
}

var promptVisibility atomic.Pointer[func(ctx context.Context, agentID, requestID string) (visible, decided bool)]

// SetPromptVisibility installs the receipt resolver for pending_write user
// events (TS-01.R54): the receipt, not the transcript, decides visibility.
// The resolver's second result reports that it decided: an unreadable
// receipt must decide hidden, never defer to the marker. Without a resolver,
// or for a request with no receipt, a prompt is visible once its synced
// marker is present and no prompt_unsent settlement follows. Every process
// that rebuilds history or search from transcripts installs the resolver.
func SetPromptVisibility(fn func(ctx context.Context, agentID, requestID string) (visible, decided bool)) {
	if fn == nil {
		promptVisibility.Store(nil)
		return
	}
	promptVisibility.Store(&fn)
}

// pendingPrompt reports a pending_write user event's request ID.
func pendingPrompt(ev runtime.Event) (string, bool) {
	if ev.Type != runtime.EvUserPrompt || !bytes.Contains(ev.Data, []byte(runtime.PromptPendingWrite)) {
		return "", false
	}
	var d runtime.UserPromptData
	if json.Unmarshal(ev.Data, &d) != nil || d.Delivery != runtime.PromptPendingWrite {
		return "", false
	}
	return d.RequestID, true
}

// hidesPrompt reports a pending_write prompt, or a delivery marker, that the
// reader must not expose. Markers are delivery bookkeeping, never content.
func (r historyFold) hidesPrompt(ev runtime.Event) bool {
	if ev.Type == runtime.EvPromptWritten || ev.Type == runtime.EvPromptUnsent {
		return true
	}
	requestID, ok := pendingPrompt(ev)
	return ok && !r.pendingVisible[requestID]
}

// revisionKept are records a revision never hides: launch metadata, the
// revision records themselves and durable control/audit markers unrelated to
// the superseded turn's conversation.
var revisionKept = map[string]bool{
	runtime.EvSessionMeta:          true,
	runtime.EvConversationRevision: true,
	runtime.EvAnnotation:           true,
	runtime.EvBackendSwitch:        true,
	runtime.EvForkBoundary:         true,
}

func (r historyFold) hides(ev runtime.Event) bool {
	if revisionKept[ev.Type] {
		return false
	}
	return r.supersedes(ev.Seq)
}

func (r historyFold) supersedes(seq int64) bool {
	for _, span := range r.revisions {
		if seq >= span[0] && seq <= span[1] {
			return true
		}
	}
	return false
}

var revisionMarker = []byte(`"` + runtime.EvConversationRevision + `"`)

// scanHistoryFold collects committed revisions and Steer settlements in rd, so the
// fold applies before any since-seq filter, including to a reader starting
// after the boundary it needs. Only records naming the revision type are
// decoded.
func scanHistoryFold(ctx context.Context, rd io.Reader, beforeSeq int64) (historyFold, error) {
	out := historyFold{steers: make(map[int64]string)}
	prompts, written, unsent := map[string]string{}, map[string]bool{}, map[string]bool{}
	br := bufio.NewReaderSize(rd, 64*1024)
	for {
		line, oversized, err := readLine(br)
		if !oversized && bytes.Contains(line, revisionMarker) {
			if ev, ok := decodeRecord(line); ok && (beforeSeq == 0 || ev.Seq < beforeSeq) && ev.Type == runtime.EvConversationRevision {
				var d runtime.ConversationRevisionData
				if json.Unmarshal(ev.Data, &d) == nil && d.ReplacesFromSeq > 0 && d.ReplacesThroughSeq >= d.ReplacesFromSeq {
					out.revisions = append(out.revisions, [2]int64{d.ReplacesFromSeq, d.ReplacesThroughSeq})
				}
			}
		}
		if !oversized && (bytes.Contains(line, []byte(runtime.PromptPendingWrite)) || bytes.Contains(line, []byte(`"prompt_`))) {
			if ev, ok := decodeRecord(line); ok && (beforeSeq == 0 || ev.Seq < beforeSeq) {
				switch ev.Type {
				case runtime.EvUserPrompt:
					if requestID, pending := pendingPrompt(ev); pending {
						prompts[requestID] = ev.AgentID
					}
				case runtime.EvPromptWritten, runtime.EvPromptUnsent:
					var d runtime.PromptReceiptData
					if json.Unmarshal(ev.Data, &d) == nil && d.RequestID != "" {
						if ev.Type == runtime.EvPromptWritten {
							written[d.RequestID] = true
						} else {
							unsent[d.RequestID] = true
						}
					}
				}
			}
		}
		if !oversized && bytes.Contains(line, []byte(`"steer_resolution"`)) {
			if ev, ok := decodeRecord(line); ok && (beforeSeq == 0 || ev.Seq < beforeSeq) && ev.Type == runtime.EvSteerResolution {
				var d runtime.SteerResolutionData
				if json.Unmarshal(ev.Data, &d) == nil && d.PromptSeq > 0 && d.PromptSeq < ev.Seq {
					out.steers[d.PromptSeq] = d.Outcome
				}
			}
		}
		if err == io.EOF {
			out.pendingVisible = resolvePendingPrompts(ctx, prompts, written, unsent)
			return out, ctx.Err()
		}
		if err != nil {
			return historyFold{}, fmt.Errorf("transcript: scan history controls: %w", err)
		}
	}
}

func resolvePendingPrompts(ctx context.Context, prompts map[string]string, written, unsent map[string]bool) map[string]bool {
	if len(prompts) == 0 {
		return nil
	}
	resolve := promptVisibility.Load()
	visible := make(map[string]bool, len(prompts))
	for requestID, agentID := range prompts {
		if ctx.Err() != nil {
			break
		}
		if resolve != nil {
			if v, known := (*resolve)(ctx, agentID, requestID); known {
				visible[requestID] = v
				continue
			}
		}
		visible[requestID] = written[requestID] && !unsent[requestID]
	}
	return visible
}

// forEachActive folds the first limit bytes of f into active history: one
// fixed prefix serves both passes, so a revision appended between them
// cannot produce a mixed page.
func forEachActive(ctx context.Context, f *os.File, limit int64, opts ReadOptions, visit func(runtime.Event) error) error {
	prefix := func() io.Reader {
		return cancelableReader{ctx: ctx, reader: io.NewSectionReader(f, 0, limit)}
	}
	if opts.Raw {
		return forEachFrom(prefix(), opts, historyFold{}, visit)
	}
	hidden, err := scanHistoryFold(ctx, prefix(), opts.beforeSeq)
	if err != nil {
		return err
	}
	return forEachFrom(prefix(), opts, hidden, visit)
}

type cancelableReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r cancelableReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

// Reader replays one transcript.ndjson file.
type Reader struct {
	path string
}

func NewReader(path string) *Reader {
	return &Reader{path: path}
}

func ReadFile(home, agentID string, opts ReadOptions) ([]runtime.Event, error) {
	return NewReader(transcriptPath(home, agentID)).ReadAll(opts)
}

// ForEachFile streams one agent's durable transcript without retaining it in
// memory, so a bounded reader can render a span of an arbitrarily long session.
func ForEachFile(home, agentID string, opts ReadOptions, visit func(runtime.Event) error) error {
	return NewReader(transcriptPath(home, agentID)).ForEach(opts, visit)
}

// ForEachFileContext also observes cancellation during tail inspection and
// history folding, before any events are delivered to visit.
func ForEachFileContext(ctx context.Context, home, agentID string, opts ReadOptions, visit func(runtime.Event) error) error {
	return NewReader(transcriptPath(home, agentID)).forEach(ctx, opts, visit)
}

// ErrPrefixUnavailable reports that a transcript no longer holds a previously
// captured complete prefix: it was truncated, replaced, or removed.
var ErrPrefixUnavailable = errors.New("transcript: captured prefix is unavailable")

// CompletePrefix returns the current byte length of agentID's transcript
// through its last complete record, or 0 when it has none. The log is
// append-only, so the bytes inside a captured prefix never change and a
// reader bounded by it sees one fixed history while appends continue.
func CompletePrefix(home, agentID string) (int64, error) {
	return CompletePrefixWithBudget(home, agentID, nil)
}

// CompletePrefixWithBudget charges backward tail inspection to the same
// writer used to bound a subsequent prefix read. This includes a crash-torn
// tail, whose size need not obey the ordinary complete-record limit.
func CompletePrefixWithBudget(home, agentID string, budget io.Writer) (int64, error) {
	f, err := os.Open(transcriptPath(home, agentID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, fmt.Errorf("transcript: open prefix: %w", err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return 0, fmt.Errorf("transcript: stat prefix: %w", err)
	}
	var observe func([]byte) error
	if budget != nil {
		observe = func(p []byte) error { _, err := budget.Write(p); return err }
	}
	n, err := completeLengthObserved(f, fi.Size(), observe)
	if err != nil {
		return 0, fmt.Errorf("transcript: read prefix: %w", err)
	}
	return n, nil
}

// PrefixTailSeq returns the sequence of the last physical record in a prefix
// captured by CompletePrefix, including records a history fold would hide. It
// reads backward from the end only, and charges those bytes to budget. An
// empty prefix has sequence 0.
func PrefixTailSeq(home, agentID string, limit int64, budget io.Writer) (int64, error) {
	if limit == 0 {
		return 0, nil
	}
	f, err := os.Open(transcriptPath(home, agentID))
	if errors.Is(err, os.ErrNotExist) {
		return 0, ErrPrefixUnavailable
	}
	if err != nil {
		return 0, fmt.Errorf("transcript: open tail: %w", err)
	}
	defer f.Close()
	start, err := completeLengthObserved(f, limit-1, func(p []byte) error { _, err := budget.Write(p); return err })
	if err != nil {
		return 0, fmt.Errorf("transcript: read tail: %w", err)
	}
	// seq precedes data in every record, so an oversized payload is not decoded.
	dec := json.NewDecoder(io.NewSectionReader(f, start, limit-start))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return 0, ErrPrefixUnavailable
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return 0, ErrPrefixUnavailable
		}
		if key == "seq" {
			var seq int64
			if err := dec.Decode(&seq); err != nil {
				return 0, ErrPrefixUnavailable
			}
			return seq, nil
		}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return 0, ErrPrefixUnavailable
		}
	}
	return 0, ErrPrefixUnavailable
}

// ForEachFilePrefix streams the first limit bytes of agentID's transcript,
// which must end on a record boundary. It returns ErrPrefixUnavailable when
// the file no longer holds that prefix.
func ForEachFilePrefix(home, agentID string, limit int64, opts ReadOptions, visit func(runtime.Event) error) error {
	return ForEachFilePrefixContext(context.Background(), home, agentID, limit, opts, visit)
}

// ForEachFilePrefixContext also observes cancellation while folding history
// controls and between reads of the replay pass, so a long prefix cannot hold
// a caller past its deadline before any event reaches visit.
func ForEachFilePrefixContext(ctx context.Context, home, agentID string, limit int64, opts ReadOptions, visit func(runtime.Event) error) error {
	return forEachFilePrefixContext(ctx, home, agentID, limit, 0, opts, visit)
}

// ForEachFileRecentPrefixContext folds a bounded, newline-aligned suffix of a
// captured prefix. Every revision affecting a retained event follows that
// event and remains inside the suffix. The caller reports the omitted prefix.
func ForEachFileRecentPrefixContext(ctx context.Context, home, agentID string, limit, maxBytes int64, opts ReadOptions, visit func(runtime.Event) error) error {
	return forEachFilePrefixContext(ctx, home, agentID, limit, maxBytes, opts, visit)
}

func forEachFilePrefixContext(ctx context.Context, home, agentID string, limit, maxBytes int64, opts ReadOptions, visit func(runtime.Event) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if limit == 0 {
		return nil
	}
	f, err := os.Open(transcriptPath(home, agentID))
	if errors.Is(err, os.ErrNotExist) {
		return ErrPrefixUnavailable
	}
	if err != nil {
		return fmt.Errorf("transcript: open read: %w", err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return fmt.Errorf("transcript: stat read: %w", err)
	}
	if fi.Size() < limit {
		return ErrPrefixUnavailable
	}
	var last [1]byte
	if _, err := f.ReadAt(last[:], limit-1); err != nil {
		return fmt.Errorf("transcript: read prefix: %w", err)
	}
	if last[0] != '\n' {
		return ErrPrefixUnavailable
	}
	var start int64
	if maxBytes > 0 && limit > maxBytes {
		start = limit - maxBytes
		tail := cancelableReader{ctx: ctx, reader: io.NewSectionReader(f, start, maxBytes)}
		br := bufio.NewReaderSize(tail, 64*1024)
		for {
			fragment, err := br.ReadSlice('\n')
			start += int64(len(fragment))
			if err == nil {
				break
			}
			if !errors.Is(err, bufio.ErrBufferFull) {
				return err
			}
		}
	}
	prefix := func() io.Reader {
		return cancelableReader{ctx: ctx, reader: io.NewSectionReader(f, start, limit-start)}
	}
	var hidden historyFold
	if !opts.Raw {
		if hidden, err = scanHistoryFold(ctx, prefix(), 0); err != nil {
			return err
		}
	}
	rd := prefix()
	if opts.Tee != nil {
		rd = io.TeeReader(rd, opts.Tee)
	}
	return forEachFrom(rd, opts, hidden, visit)
}

func (r *Reader) ReadAll(opts ReadOptions) ([]runtime.Event, error) {
	out := make([]runtime.Event, 0)
	if err := r.ForEach(opts, func(ev runtime.Event) error {
		out = append(out, ev)
		return nil
	}); err != nil {
		return nil, err
	}
	return out, nil
}

// ForEach streams transcript events without retaining the complete session in
// memory. The same parser and filtering rules back ReadAll and index replays.
func (r *Reader) ForEach(opts ReadOptions, visit func(runtime.Event) error) error {
	return r.forEach(context.Background(), opts, visit)
}

func (r *Reader) forEach(ctx context.Context, opts ReadOptions, visit func(runtime.Event) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := os.Open(r.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("transcript: open read: %w", err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return fmt.Errorf("transcript: stat read: %w", err)
	}
	// Bytes after the last '\n' are a torn append every reader discards.
	limit, err := completeLengthObserved(f, fi.Size(), func([]byte) error { return ctx.Err() })
	if err != nil {
		return fmt.Errorf("transcript: read prefix: %w", err)
	}
	if opts.UnconfirmedSeq != nil {
		opts.beforeSeq, err = opts.UnconfirmedSeq()
		if err != nil {
			return errors.New("transcript: read committed history boundary")
		}
	}
	return forEachActive(ctx, f, limit, opts, visit)
}

func readAll(rd io.Reader, opts ReadOptions) ([]runtime.Event, error) {
	br := bufio.NewReaderSize(rd, 64*1024)
	out := make([]runtime.Event, 0)
	err := forEachBuffered(br, opts, historyFold{}, func(ev runtime.Event) error {
		out = append(out, ev)
		return nil
	})
	return out, err
}

// forEach is a raw single pass over rd, without the revision fold.
func forEach(rd io.Reader, opts ReadOptions, visit func(runtime.Event) error) error {
	return forEachFrom(rd, opts, historyFold{}, visit)
}

func forEachFrom(rd io.Reader, opts ReadOptions, hidden historyFold, visit func(runtime.Event) error) error {
	return forEachBuffered(bufio.NewReaderSize(rd, 64*1024), opts, hidden, visit)
}

func forEachBuffered(br *bufio.Reader, opts ReadOptions, hidden historyFold, visit func(runtime.Event) error) error {
	var lastSeq int64
	for {
		line, oversized, err := readLine(br)
		if err == io.EOF {
			// Bytes after the last '\n' are a torn append that writer recovery
			// truncates; readers consume the same complete-record prefix.
			break
		}
		if oversized && opts.OnOversized != nil {
			if skipErr := opts.OnOversized(lastSeq); skipErr != nil {
				return fmt.Errorf("transcript: report oversized record after seq %d: %w", lastSeq, skipErr)
			}
		}
		if !oversized && len(line) > 0 {
			if ev, ok := decodeRecord(line); ok {
				if opts.beforeSeq > 0 && ev.Seq >= opts.beforeSeq {
					return nil
				}
				lastSeq = ev.Seq
				keep := true
				if !opts.IncludeMeta && (ev.Seq == 0 || ev.Type == runtime.EvSessionMeta) {
					keep = false
					if opts.ResumeMarkers && ev.Seq > 0 && ev.Type == runtime.EvSessionMeta {
						keep = resumeMarker(&ev)
					}
				}
				if opts.SinceSeq > 0 && ev.Seq <= opts.SinceSeq {
					keep = false
				}
				if keep && hidden.hides(ev) {
					if opts.OnSuperseded != nil {
						opts.OnSuperseded(ev.Seq)
					}
					keep = false
				}
				if keep && !opts.Raw {
					if opts.OnPendingPrompt != nil {
						if requestID, pending := pendingPrompt(ev); pending {
							opts.OnPendingPrompt(ev.Seq, requestID, hidden.pendingVisible[requestID])
						}
					}
					if hidden.hidesPrompt(ev) {
						// Keep sequence continuity without exposing an unwritten
						// prompt or a delivery marker (TS-01.R54).
						ev.Type = runtime.EvSteerResolution
						ev.Data = nil
					} else if _, pending := pendingPrompt(ev); pending {
						if opts.OnWrittenPrompt != nil {
							opts.OnWrittenPrompt(ev.Seq)
						}
						// A resolved prompt reads as ordinary history, so a copy
						// (clone, fork prefix) never re-hides it elsewhere.
						var prompt runtime.UserPromptData
						if json.Unmarshal(ev.Data, &prompt) == nil {
							prompt.Delivery = ""
							ev.Data, _ = json.Marshal(prompt)
						}
					}
				}
				if keep && ev.Type == runtime.EvUserPrompt {
					if opts.OnPendingSteer != nil && bytes.Contains(ev.Data, []byte(`"steer_pending"`)) {
						var prompt runtime.UserPromptData
						if json.Unmarshal(ev.Data, &prompt) == nil && prompt.SteerPending {
							opts.OnPendingSteer(ev.Seq, prompt.RequestID, hidden.steers[ev.Seq])
						}
					}
					switch hidden.steers[ev.Seq] {
					case "retracted":
						// Keep sequence continuity for incremental readers without exposing the text.
						ev.Type = runtime.EvSteerResolution
						ev.Data = nil
					case "accepted":
						var prompt runtime.UserPromptData
						if json.Unmarshal(ev.Data, &prompt) == nil {
							prompt.SteerPending = false
							prompt.Steered = true
							ev.Data, _ = json.Marshal(prompt)
						}
					}
				}
				if keep && !opts.Raw && ev.Type == runtime.EvSteerResolution {
					var resolution runtime.SteerResolutionData
					if json.Unmarshal(ev.Data, &resolution) == nil && resolution.Prompt != nil {
						resolution.Prompt = nil
						ev.Data, _ = json.Marshal(resolution)
					}
				}
				if keep {
					if opts.OnHistoricalAnnotation != nil && ev.Type == runtime.EvAnnotation && len(hidden.revisions) > 0 {
						var data runtime.AnnotationData
						if json.Unmarshal(ev.Data, &data) == nil {
							for _, anchor := range data.Annotations {
								if anchor.AnchorKind != "file" && hidden.supersedes(anchor.Seq) {
									opts.OnHistoricalAnnotation(ev.Seq)
									break
								}
							}
						}
					}
					if visitErr := visit(ev); visitErr != nil {
						return fmt.Errorf("transcript: consume event seq %d: %w", ev.Seq, visitErr)
					}
				}
			}
		}
		if err != nil {
			return fmt.Errorf("transcript: scan: %w", err)
		}
	}
	return nil
}

// resumeMarker reduces a resume session_meta to its boundary, reporting
// whether ev was one. Launch metadata stays behind include_meta.
func resumeMarker(ev *runtime.Event) bool {
	var meta struct {
		ResumedAt *string `json:"resumed_at"`
	}
	if json.Unmarshal(ev.Data, &meta) != nil || meta.ResumedAt == nil || *meta.ResumedAt == "" {
		return false
	}
	ev.Data, _ = json.Marshal(meta)
	return true
}

// readLine reads one newline-terminated record from br. A record whose length
// exceeds maxRecordSize is skipped: oversized is set true, its bytes are
// discarded, but the stream is still consumed up to the next newline so the
// reader stays aligned to the following record. The returned line has any
// trailing '\n' stripped. err is nil for a normal line, io.EOF at end of
// stream (possibly with a final unterminated fragment, which callers discard as
// a torn record), or a real read error.
func readLine(br *bufio.Reader) (line []byte, oversized bool, err error) {
	var buf []byte
	for {
		frag, e := br.ReadSlice('\n')
		if !oversized {
			if len(buf)+len(frag) > maxRecordSize {
				oversized = true
				buf = nil
			} else {
				buf = append(buf, frag...)
			}
		}
		if e == bufio.ErrBufferFull {
			continue
		}
		if e != nil {
			// io.EOF or a real read error terminates this record.
			return trimNewline(buf), oversized, e
		}
		return trimNewline(buf), oversized, nil
	}
}

func trimNewline(b []byte) []byte {
	if n := len(b); n > 0 && b[n-1] == '\n' {
		return b[:n-1]
	}
	return b
}

func recoverMaxSeq(path string) (maxSeq int64, existed bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("transcript: open recover: %w", err)
	}
	defer f.Close()
	err = forEach(f, ReadOptions{IncludeMeta: true}, func(ev runtime.Event) error {
		if ev.Seq > maxSeq {
			maxSeq = ev.Seq
		}
		return nil
	})
	if err != nil {
		return 0, true, err
	}
	return maxSeq, true, nil
}
