package transcript

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
)

const (
	dirSessions = "sessions"
	fileLog     = "transcript.ndjson"
)

// Writer appends normalized runtime events to one agent's durable transcript log.
type Writer struct {
	f       *os.File
	path    string
	agentID string
	nextSeq int64
	mu      sync.Mutex
}

// Open opens sessions/{agentID}/transcript.ndjson under home in append mode.
// If the log is new and meta is non-nil, it writes the seq:0 session_meta record.
func Open(home, agentID string, meta *runtime.SessionMetaData) (*Writer, error) {
	if agentID == "" {
		return nil, fmt.Errorf("transcript: agent id is required")
	}
	dir := filepath.Join(home, dirSessions, agentID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("transcript: mkdir: %w", err)
	}
	path := filepath.Join(dir, fileLog)
	// A crash mid-Append can leave a torn partial record after the last '\n'.
	// Every complete record ends with '\n', so truncate any trailing bytes
	// before we open in append mode — otherwise the next Append fuses onto the
	// partial bytes, producing one permanently unparseable line.
	if err := truncateToLastNewline(path); err != nil {
		return nil, err
	}
	maxSeq, existed, err := recoverMaxSeq(path)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("transcript: open: %w", err)
	}
	w := &Writer{f: f, path: path, agentID: agentID, nextSeq: maxSeq + 1}
	if !existed && meta != nil {
		if err := w.appendMeta(*meta); err != nil {
			_ = f.Close()
			return nil, err
		}
	}
	return w, nil
}

func (w *Writer) appendMeta(meta runtime.SessionMetaData) error {
	data, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("transcript: marshal session_meta: %w", err)
	}
	ev := runtime.Event{
		AgentID: w.agentID,
		Seq:     0,
		Type:    runtime.EvSessionMeta,
		Data:    data,
		Ts:      runtime.EventTime(time.Now()),
	}
	return w.appendLocked(ev)
}

// Path returns the transcript log path.
func (w *Writer) Path() string { return w.path }

// NextSeq returns the next event sequence discovered from the existing log.
func (w *Writer) NextSeq() int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.nextSeq
}

// Append writes one complete JSON record plus its trailing newline with one Write.
func (w *Writer) Append(ev runtime.Event) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if ev.AgentID == "" {
		ev.AgentID = w.agentID
	}
	if ev.AgentID != w.agentID {
		return fmt.Errorf("transcript: event agent_id %q does not match writer %q", ev.AgentID, w.agentID)
	}
	if ev.Seq == 0 && ev.Type != runtime.EvSessionMeta {
		ev.Seq = w.nextSeq
	}
	if ev.Ts == "" {
		ev.Ts = runtime.EventTime(time.Now())
	}
	if err := w.appendLocked(ev); err != nil {
		return err
	}
	if ev.Seq >= w.nextSeq {
		w.nextSeq = ev.Seq + 1
	}
	if ev.Type == runtime.EvTurnEnd || ev.Type == runtime.EvError {
		return w.syncLocked()
	}
	return nil
}

func (w *Writer) appendLocked(ev runtime.Event) error {
	if w.f == nil {
		return fmt.Errorf("transcript: writer is closed")
	}
	ev.Fork, ev.Point, ev.Outcome = nil, nil, ""
	b, err := json.Marshal(record{Event: ev, ForkPoint: ev.ForkPoint, TurnStartSeq: ev.TurnStartSeq})
	if err != nil {
		return fmt.Errorf("transcript: marshal event: %w", err)
	}
	b = append(b, '\n')
	if _, err := w.f.Write(b); err != nil {
		return fmt.Errorf("transcript: append: %w", err)
	}
	return nil
}

// Sync flushes the log to disk.
func (w *Writer) Sync() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.syncLocked()
}

func (w *Writer) syncLocked() error {
	if w.f == nil {
		return nil
	}
	if err := w.f.Sync(); err != nil {
		return fmt.Errorf("transcript: sync: %w", err)
	}
	return nil
}

// Close syncs and closes the log.
func (w *Writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return nil
	}
	errSync := w.syncLocked()
	errClose := w.f.Close()
	w.f = nil
	if errSync != nil {
		return fmt.Errorf("transcript: sync close: %w", errSync)
	}
	if errClose != nil {
		return fmt.Errorf("transcript: close: %w", errClose)
	}
	return nil
}

func transcriptPath(home, agentID string) string {
	return filepath.Join(home, dirSessions, agentID, fileLog)
}

// Exists reports whether an agent's log is on disk, or may be when it cannot
// be checked.
func Exists(home, agentID string) bool {
	_, err := os.Stat(transcriptPath(home, agentID))
	return !os.IsNotExist(err)
}

// Remove deletes an agent's closed log. It is the rollback for a fresh launch
// that was refused after its transcript was created (FS-01.R28, INV §15).
func Remove(home, agentID string) error {
	path := transcriptPath(home, agentID)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("transcript: remove: %w", err)
	}
	_ = os.Remove(filepath.Dir(path)) // only when empty
	return nil
}

// LogFileName is the canonical transcript's file name inside sessions/{agentID}/.
// Other files there (attachments, artifacts) are never transcript truth (TS-01.R8).
const LogFileName = fileLog

// truncateToLastNewline removes any trailing bytes after the file's last '\n',
// which represent a torn write from a crash mid-Append. A well-formed log ends
// with '\n' and is left untouched. If the file has no '\n' at all, it is
// truncated to zero. A missing or empty file is a no-op.
func truncateToLastNewline(path string) error {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("transcript: open truncate: %w", err)
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		return fmt.Errorf("transcript: stat truncate: %w", err)
	}
	size := fi.Size()
	if size == 0 {
		return nil
	}
	validLen, err := completeLength(f, size)
	if err != nil {
		return fmt.Errorf("transcript: read truncate: %w", err)
	}
	if size > validLen {
		if err := os.Truncate(path, validLen); err != nil {
			return fmt.Errorf("transcript: truncate: %w", err)
		}
	}
	return nil
}

// completeLength returns the length of the first size bytes of f through its
// last '\n': the prefix made only of complete records. It is 0 when no newline
// exists. The torn-tail repair and fixed-prefix readers share it.
func completeLength(f *os.File, size int64) (int64, error) {
	return completeLengthObserved(f, size, nil)
}

func completeLengthObserved(f *os.File, size int64, observe func([]byte) error) (int64, error) {
	const chunk = 64 * 1024
	buf := make([]byte, chunk)
	for off := size; off > 0; {
		readLen := int64(chunk)
		if off < readLen {
			readLen = off
		}
		start := off - readLen
		if _, err := f.ReadAt(buf[:readLen], start); err != nil {
			return 0, err
		}
		if observe != nil {
			if err := observe(buf[:readLen]); err != nil {
				return 0, err
			}
		}
		for i := int(readLen) - 1; i >= 0; i-- {
			if buf[i] == '\n' {
				return start + int64(i) + 1, nil
			}
		}
		off = start
	}
	return 0, nil
}

// record is the on-disk transcript line: the event plus its fork point, which
// Event never serializes to clients (TS-02.R65). The record-level field
// shadows Event's json:"-" one.
type record struct {
	runtime.Event
	ForkPoint *runtime.ForkPoint `json:"fork_point,omitempty"`
	// TurnStartSeq keys a root turn_end to its turn's cursor (TS-02.R72).
	TurnStartSeq int64 `json:"turn_start_seq,omitempty"`
}

func decodeRecord(line []byte) (runtime.Event, bool) {
	var r record
	if json.Unmarshal(line, &r) != nil {
		return runtime.Event{}, false
	}
	r.Event.ForkPoint, r.Event.TurnStartSeq = r.ForkPoint, r.TurnStartSeq
	r.Event.Fork, r.Event.Point, r.Event.Outcome = nil, nil, "" // server read projections, never stored
	return r.Event, true
}
