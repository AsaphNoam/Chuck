package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Follow-ups (TS-16): retained project records bound to a follow-up
// collection. A collection is identified by the incarnation token carried in
// its active project definition, never by the reusable project slug (R1).

// ErrFollowUpConflict is returned when a mutation's expected revision is not
// the item's current revision (TS-16.R5).
var ErrFollowUpConflict = errors.New("state: follow-up revision conflict")

// ErrFollowUpRequestConflict is returned when a caller reuses a request id
// with a different payload (TS-16.R5).
var ErrFollowUpRequestConflict = errors.New("state: follow-up request id conflict")

// ErrFollowUpInvalid is returned for a transition the item's state refuses.
var ErrFollowUpInvalid = errors.New("state: follow-up transition invalid")

type FollowUpCollection struct {
	CollectionID string    `json:"collection_id"`
	ProjectSlug  string    `json:"project"`
	Token        string    `json:"-"`
	Title        string    `json:"title"`
	CreatedAt    time.Time `json:"created_at"`
}

type FollowUpSource struct {
	SourceID string `json:"source_id"`
	Ordinal  int    `json:"ordinal"`
	Label    string `json:"label"`
	Kind     string `json:"kind"` // passage | file | annotation | conversation
	Excerpt  string `json:"excerpt"`
	AgentID  string `json:"agent_id,omitempty"`
	SeqFrom  int64  `json:"seq_from,omitempty"`
	SeqTo    int64  `json:"seq_to,omitempty"`
	Path     string `json:"path,omitempty"`
	LineFrom int    `json:"line_from,omitempty"`
	LineTo   int    `json:"line_to,omitempty"`
	// HistoryRevision is the source chat's conversation revision when a
	// transcript source was saved (TS-16.R3).
	HistoryRevision int64 `json:"history_revision,omitempty"`
	// FileIdentity is a file source's path resolved against the source
	// chat's workspace when saved; it never leaves the server.
	FileIdentity string    `json:"-"`
	CreatedAt    time.Time `json:"created_at"`
	// ExcerptTruncated marks a list entry's shortened excerpt; read the item
	// for the exact evidence.
	ExcerptTruncated bool `json:"excerpt_truncated,omitempty"`
}

// FollowUpGeneration is the consumer-owned formulation state (TS-16.R7).
type FollowUpGeneration struct {
	State            string              `json:"state"` // none | pending | running | failed | completed | superseded | interrupted
	Attempt          string              `json:"attempt,omitempty"`
	ExpectedRevision int64               `json:"expected_revision,omitempty"`
	Error            string              `json:"error,omitempty"`
	Route            string              `json:"route,omitempty"`
	Session          string              `json:"-"` // private cleanup handle (TS-15.R9)
	UpdatedAt        time.Time           `json:"updated_at,omitempty"`
	Provenance       *FollowUpProvenance `json:"provenance,omitempty"`
}

// FollowUpProvenance records the frozen evidence of a published formulation.
// Provider session identifiers stay in private runtime and cleanup records.
type FollowUpProvenance struct {
	Revision int64  `json:"revision"`
	Head     int64  `json:"head"`
	Backend  string `json:"backend"`
	ModelID  string `json:"model_id"`
}

type FollowUp struct {
	ItemID             string             `json:"item_id"`
	CollectionID       string             `json:"collection_id"`
	OriginAgentID      string             `json:"origin_agent_id"`
	OriginName         string             `json:"origin_name"`
	OriginSession      string             `json:"-"`
	Revision           int64              `json:"revision"`
	Status             string             `json:"status"` // open | resolved
	Title              string             `json:"title"`
	Description        string             `json:"description"`
	CaptureSelection   string             `json:"capture_selection,omitempty"`
	CaptureInstruction string             `json:"capture_instruction,omitempty"`
	CaptureInput       string             `json:"capture_input,omitempty"`
	CreatedBy          string             `json:"created_by"`
	CreatedAt          time.Time          `json:"created_at"`
	UpdatedAt          time.Time          `json:"updated_at"`
	Generation         FollowUpGeneration `json:"generation"`
	Sources            []FollowUpSource   `json:"sources"`
	// SourceCount is the item's saved source total. A list entry carries at
	// most FollowUpListSources of them with bounded excerpts; the full-item
	// read carries every source exactly (TS-16.R4, ARCH-POST028-17).
	SourceCount int `json:"source_count"`
}

// List entries are a bounded projection: appended sources and their excerpts
// never grow a page beyond these limits (TS-16.R4, INV §16).
const (
	FollowUpListSources      = 20
	FollowUpListExcerptRunes = 280
)

// FollowUpRequest is the idempotency key and normalized payload hash of one
// mutation, scoped to caller, collection and operation (TS-16.R5).
type FollowUpRequest struct {
	Caller       string
	CollectionID string
	Op           string
	RequestID    string
	PayloadHash  string
}

// FollowUpMutation is one versioned change. Nil fields are unchanged.
type FollowUpMutation struct {
	Title       *string
	Description *string
	AddSources  []FollowUpSource
	Status      string // "", open or resolved
	Retry       bool   // request a fresh formulation attempt
}

// FollowUpFilter selects a bounded, stably ordered page.
type FollowUpFilter struct {
	CollectionID  string
	Status        string // "", open or resolved
	OriginAgentID string
	Limit         int
	AfterItemID   string // keyset cursor: items created after this one
	// ItemIDs, when set, selects exactly these items (at most
	// FollowUpListItemIDs), for progress reads of loaded items.
	ItemIDs []string
}

// FollowUpListItemIDs bounds one selected-items read.
const FollowUpListItemIDs = 50

const followUpColumns = `item_id, collection_id, origin_agent_id, origin_name, origin_session, revision, status, title,
 description, capture_selection, capture_instruction, capture_input, created_by, created_at, updated_at,
 gen_state, gen_attempt, gen_expected_revision, gen_error, gen_route, gen_session, gen_updated_at, gen_provenance_json`

func newFollowUpID(prefix string) (string, error) { return newContextID(prefix) }

// EnsureFollowUpCollection returns the collection for token, creating it for
// slug on first use. A token never moves to another slug.
func (s *Store) EnsureFollowUpCollection(slug, token, title string) (FollowUpCollection, error) {
	if slug == "" || token == "" {
		return FollowUpCollection{}, fmt.Errorf("%w: collection needs a project and token", ErrFollowUpInvalid)
	}
	if c, err := s.FollowUpCollectionByToken(token); err == nil {
		if c.ProjectSlug != slug {
			return FollowUpCollection{}, fmt.Errorf("%w: token belongs to another project", ErrFollowUpInvalid)
		}
		return c, nil
	} else if !errors.Is(err, ErrNotFound) {
		return FollowUpCollection{}, err
	}
	id, err := newFollowUpID("fc")
	if err != nil {
		return FollowUpCollection{}, err
	}
	now := timeNow()
	if _, err := s.db.Exec(`INSERT INTO follow_up_collections (collection_id, project_slug, token, title, created_at)
 VALUES (?,?,?,?,?) ON CONFLICT(token) DO NOTHING`, id, slug, token, title, formatTime(now)); err != nil {
		return FollowUpCollection{}, fmt.Errorf("state: create follow-up collection: %w", err)
	}
	return s.FollowUpCollectionByToken(token)
}

func scanCollection(row interface{ Scan(...any) error }) (FollowUpCollection, error) {
	var c FollowUpCollection
	var created string
	if err := row.Scan(&c.CollectionID, &c.ProjectSlug, &c.Token, &c.Title, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return c, ErrNotFound
		}
		return c, err
	}
	c.CreatedAt, _ = parseTime(created)
	return c, nil
}

func (s *Store) FollowUpCollectionByToken(token string) (FollowUpCollection, error) {
	return scanCollection(s.db.QueryRow(`SELECT collection_id, project_slug, token, title, created_at
 FROM follow_up_collections WHERE token = ?`, token))
}

func (s *Store) FollowUpCollection(id string) (FollowUpCollection, error) {
	return scanCollection(s.db.QueryRow(`SELECT collection_id, project_slug, token, title, created_at
 FROM follow_up_collections WHERE collection_id = ?`, id))
}

// FollowUpCollectionsForSlug lists every retained collection a slug has had,
// oldest first, including those of removed project definitions.
func (s *Store) FollowUpCollectionsForSlug(slug string) ([]FollowUpCollection, error) {
	rows, err := s.db.Query(`SELECT collection_id, project_slug, token, title, created_at
 FROM follow_up_collections WHERE project_slug = ? ORDER BY created_at, collection_id`, slug)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FollowUpCollection
	for rows.Next() {
		c, err := scanCollection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// FollowUpOrigin returns the collection an agent is bound to.
func (s *Store) FollowUpOrigin(agentID string) (string, error) {
	var id string
	err := s.db.QueryRow(`SELECT collection_id FROM follow_up_origins WHERE agent_id = ?`, agentID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return id, err
}

// BindFollowUpOrigin binds agentID to collectionID once. An existing binding
// is never moved; the bound collection is returned.
func (s *Store) BindFollowUpOrigin(agentID, collectionID string) (string, error) {
	if _, err := s.db.Exec(`INSERT INTO follow_up_origins (agent_id, collection_id, bound_at) VALUES (?,?,?)
 ON CONFLICT(agent_id) DO NOTHING`, agentID, collectionID, formatTime(timeNow())); err != nil {
		return "", fmt.Errorf("state: bind follow-up origin: %w", err)
	}
	return s.FollowUpOrigin(agentID)
}

type followUpQueryer interface {
	QueryRow(string, ...any) *sql.Row
	Query(string, ...any) (*sql.Rows, error)
}

func scanFollowUp(row interface{ Scan(...any) error }) (FollowUp, error) {
	var f FollowUp
	var created, updated, genUpdated, provenance string
	err := row.Scan(&f.ItemID, &f.CollectionID, &f.OriginAgentID, &f.OriginName, &f.OriginSession, &f.Revision, &f.Status,
		&f.Title, &f.Description, &f.CaptureSelection, &f.CaptureInstruction, &f.CaptureInput, &f.CreatedBy, &created, &updated,
		&f.Generation.State, &f.Generation.Attempt, &f.Generation.ExpectedRevision, &f.Generation.Error, &f.Generation.Route,
		&f.Generation.Session, &genUpdated, &provenance)
	if errors.Is(err, sql.ErrNoRows) {
		return f, ErrNotFound
	}
	if err != nil {
		return f, err
	}
	f.CreatedAt, _ = parseTime(created)
	f.UpdatedAt, _ = parseTime(updated)
	if genUpdated != "" {
		f.Generation.UpdatedAt, _ = parseTime(genUpdated)
	}
	if provenance != "" {
		if err := json.Unmarshal([]byte(provenance), &f.Generation.Provenance); err != nil {
			return f, err
		}
	}
	return f, nil
}

func readFollowUp(q followUpQueryer, itemID string) (FollowUp, error) {
	f, err := scanFollowUp(q.QueryRow(`SELECT `+followUpColumns+` FROM follow_ups WHERE item_id = ?`, itemID))
	if err != nil {
		return f, err
	}
	rows, err := q.Query(`SELECT source_id, ordinal, label, kind, excerpt, agent_id, seq_from, seq_to, path, line_from, line_to, history_revision, file_identity, created_at
 FROM follow_up_sources WHERE item_id = ? ORDER BY ordinal`, itemID)
	if err != nil {
		return f, err
	}
	defer rows.Close()
	f.Sources = []FollowUpSource{}
	for rows.Next() {
		var src FollowUpSource
		var created string
		if err := rows.Scan(&src.SourceID, &src.Ordinal, &src.Label, &src.Kind, &src.Excerpt, &src.AgentID, &src.SeqFrom,
			&src.SeqTo, &src.Path, &src.LineFrom, &src.LineTo, &src.HistoryRevision, &src.FileIdentity, &created); err != nil {
			return f, err
		}
		src.CreatedAt, _ = parseTime(created)
		f.Sources = append(f.Sources, src)
	}
	f.SourceCount = len(f.Sources)
	return f, rows.Err()
}

// ReadFollowUp returns one item with its ordered sources.
func (s *Store) ReadFollowUp(itemID string) (FollowUp, error) { return readFollowUp(s.db, itemID) }

// FollowUpCreateReplay returns the item an earlier identical create request
// committed, so a lost response replays even when admission would now refuse.
func (s *Store) FollowUpCreateReplay(req FollowUpRequest) (FollowUp, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return FollowUp{}, false, fmt.Errorf("state: begin follow-up receipt read: %w", err)
	}
	defer tx.Rollback()
	itemID, replay, err := checkFollowUpReceipt(tx, req)
	if err != nil || !replay {
		return FollowUp{}, false, err
	}
	f, err := readFollowUp(tx, itemID)
	return f, err == nil, err
}

// checkFollowUpReceipt reports a replayed request's item, or a conflict when
// the request id carries a different payload.
func checkFollowUpReceipt(tx *sql.Tx, req FollowUpRequest) (string, bool, error) {
	var itemID, hash string
	err := tx.QueryRow(`SELECT item_id, payload_hash FROM follow_up_receipts WHERE caller = ? AND collection_id = ? AND op = ? AND request_id = ?`,
		req.Caller, req.CollectionID, req.Op, req.RequestID).Scan(&itemID, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("state: read follow-up receipt: %w", err)
	}
	if hash != req.PayloadHash {
		return "", false, ErrFollowUpRequestConflict
	}
	return itemID, true, nil
}

func insertFollowUpSources(tx *sql.Tx, itemID string, first int, sources []FollowUpSource, now time.Time) error {
	for i, src := range sources {
		id, err := newFollowUpID("fs")
		if err != nil {
			return err
		}
		switch src.Kind {
		case "passage", "file", "annotation", "conversation":
		default:
			return fmt.Errorf("%w: source kind %q", ErrFollowUpInvalid, src.Kind)
		}
		if _, err := tx.Exec(`INSERT INTO follow_up_sources (source_id, item_id, ordinal, label, kind, excerpt, agent_id, seq_from, seq_to,
 path, line_from, line_to, history_revision, file_identity, created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, id, itemID, first+i, src.Label,
			src.Kind, src.Excerpt, src.AgentID, src.SeqFrom, src.SeqTo, src.Path, src.LineFrom, src.LineTo, src.HistoryRevision, src.FileIdentity,
			formatTime(now)); err != nil {
			return fmt.Errorf("state: insert follow-up source: %w", err)
		}
	}
	return nil
}

// CreateFollowUp commits the item, its exact capture, sources, receipt and
// pending formulation (when generate) in one transaction (TS-16.R6). A replay
// returns the original item with replay=true.
func (s *Store) CreateFollowUp(req FollowUpRequest, item FollowUp, sources []FollowUpSource, generate bool) (FollowUp, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return FollowUp{}, false, fmt.Errorf("state: begin follow-up create: %w", err)
	}
	defer tx.Rollback()
	if itemID, replay, err := checkFollowUpReceipt(tx, req); err != nil {
		return FollowUp{}, false, err
	} else if replay {
		f, err := readFollowUp(tx, itemID)
		return f, true, err
	}
	id, err := newFollowUpID("fu")
	if err != nil {
		return FollowUp{}, false, err
	}
	now := timeNow()
	gen := "none"
	if generate {
		gen = "pending"
	}
	if _, err := tx.Exec(`INSERT INTO follow_ups (item_id, collection_id, origin_agent_id, origin_name, origin_session, revision, status,
 title, description, capture_selection, capture_instruction, capture_input, created_by, created_at, updated_at, gen_state, gen_updated_at)
 VALUES (?,?,?,?,?,1,'open',?,?,?,?,?,?,?,?,?,?)`, id, req.CollectionID, item.OriginAgentID, item.OriginName, item.OriginSession,
		item.Title, item.Description, item.CaptureSelection, item.CaptureInstruction, item.CaptureInput, req.Caller,
		formatTime(now), formatTime(now), gen, formatTime(now)); err != nil {
		return FollowUp{}, false, fmt.Errorf("state: insert follow-up: %w", err)
	}
	if err := insertFollowUpSources(tx, id, 0, sources, now); err != nil {
		return FollowUp{}, false, err
	}
	if _, err := tx.Exec(`INSERT INTO follow_up_receipts (caller, collection_id, op, request_id, payload_hash, item_id, revision, created_at)
 VALUES (?,?,?,?,?,?,1,?)`, req.Caller, req.CollectionID, req.Op, req.RequestID, req.PayloadHash, id, formatTime(now)); err != nil {
		return FollowUp{}, false, fmt.Errorf("state: insert follow-up receipt: %w", err)
	}
	f, err := readFollowUp(tx, id)
	if err != nil {
		return FollowUp{}, false, err
	}
	return f, false, tx.Commit()
}

// MutateFollowUp applies one versioned change (TS-16.R5). A stale expected
// revision returns the current item with ErrFollowUpConflict. Any change to
// prose, sources or status supersedes a pending or running formulation, whose
// attempt is returned so the caller can revoke and dispose it (TS-16.R8).
func (s *Store) MutateFollowUp(req FollowUpRequest, itemID string, expected int64, m FollowUpMutation) (f FollowUp, replay bool, superseded string, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return FollowUp{}, false, "", fmt.Errorf("state: begin follow-up mutation: %w", err)
	}
	defer tx.Rollback()
	if prior, replay, err := checkFollowUpReceipt(tx, req); err != nil {
		return FollowUp{}, false, "", err
	} else if replay {
		if prior != itemID {
			return FollowUp{}, false, "", ErrFollowUpRequestConflict
		}
		f, err := readFollowUp(tx, itemID)
		return f, true, "", err
	}
	cur, err := readFollowUp(tx, itemID)
	if err != nil {
		return FollowUp{}, false, "", err
	}
	if cur.CollectionID != req.CollectionID {
		return FollowUp{}, false, "", ErrNotFound
	}
	if cur.Revision != expected {
		return cur, false, "", ErrFollowUpConflict
	}
	now := timeNow()
	next := cur.Revision
	sets := []string{}
	args := []any{}
	content := m.Title != nil || m.Description != nil || len(m.AddSources) > 0 || m.Status != "" && m.Status != cur.Status
	if m.Title != nil {
		sets, args = append(sets, "title = ?"), append(args, strings.TrimSpace(*m.Title))
	}
	if m.Description != nil {
		sets, args = append(sets, "description = ?"), append(args, strings.TrimSpace(*m.Description))
	}
	if m.Status != "" {
		if m.Status != "open" && m.Status != "resolved" {
			return FollowUp{}, false, "", fmt.Errorf("%w: status %q", ErrFollowUpInvalid, m.Status)
		}
		sets, args = append(sets, "status = ?"), append(args, m.Status)
	}
	if content {
		next++
		if cur.Generation.State == "pending" || cur.Generation.State == "running" {
			superseded = cur.Generation.Attempt
			sets = append(sets, "gen_state = 'superseded'", "gen_updated_at = ?")
			args = append(args, formatTime(now))
		}
	}
	if m.Retry {
		status := cur.Status
		if m.Status != "" {
			status = m.Status
		}
		if status != "open" || cur.Generation.State == "pending" || cur.Generation.State == "running" {
			return cur, false, "", fmt.Errorf("%w: only an open item without a running formulation can retry", ErrFollowUpInvalid)
		}
		var owed bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sidecar_cleanups
 WHERE consumer = 'follow-up' AND owner_id = ? AND allocation_json <> '')`, itemID).Scan(&owed); err != nil {
			return cur, false, "", err
		}
		if owed {
			return cur, false, "", ErrFollowUpCleanupOwed
		}
		sets = append(sets, "gen_state = 'pending'", "gen_attempt = ''", "gen_error = ''", "gen_route = ''", "gen_session = ''", "gen_provenance_json = ''", "gen_updated_at = ?")
		args = append(args, formatTime(now))
	}
	if len(sets) == 0 && len(m.AddSources) == 0 {
		return FollowUp{}, false, "", fmt.Errorf("%w: no change", ErrFollowUpInvalid)
	}
	sets = append(sets, "revision = ?", "updated_at = ?")
	args = append(args, next, formatTime(now), itemID)
	if _, err := tx.Exec(`UPDATE follow_ups SET `+strings.Join(sets, ", ")+` WHERE item_id = ?`, args...); err != nil {
		return FollowUp{}, false, "", fmt.Errorf("state: update follow-up: %w", err)
	}
	if len(m.AddSources) > 0 {
		if err := insertFollowUpSources(tx, itemID, len(cur.Sources), m.AddSources, now); err != nil {
			return FollowUp{}, false, "", err
		}
	}
	if _, err := tx.Exec(`INSERT INTO follow_up_receipts (caller, collection_id, op, request_id, payload_hash, item_id, revision, created_at)
 VALUES (?,?,?,?,?,?,?,?)`, req.Caller, req.CollectionID, req.Op, req.RequestID, req.PayloadHash, itemID, next, formatTime(now)); err != nil {
		return FollowUp{}, false, "", fmt.Errorf("state: insert follow-up receipt: %w", err)
	}
	f, err = readFollowUp(tx, itemID)
	if err != nil {
		return FollowUp{}, false, "", err
	}
	return f, false, superseded, tx.Commit()
}

// ListFollowUps returns one page in creation order with its saved sources.
func (s *Store) ListFollowUps(filter FollowUpFilter) ([]FollowUp, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	where := []string{"collection_id = ?"}
	args := []any{filter.CollectionID}
	if filter.Status != "" {
		where, args = append(where, "status = ?"), append(args, filter.Status)
	}
	if filter.OriginAgentID != "" {
		where, args = append(where, "origin_agent_id = ?"), append(args, filter.OriginAgentID)
	}
	if len(filter.ItemIDs) > 0 {
		marks := make([]string, len(filter.ItemIDs))
		for i, id := range filter.ItemIDs {
			marks[i] = "?"
			args = append(args, id)
		}
		where = append(where, "item_id IN ("+strings.Join(marks, ",")+")")
	}
	if filter.AfterItemID != "" {
		where = append(where, "(created_at, item_id) > (SELECT created_at, item_id FROM follow_ups WHERE item_id = ?)")
		args = append(args, filter.AfterItemID)
	}
	args = append(args, limit)
	rows, err := s.db.Query(`SELECT `+followUpColumns+` FROM follow_ups WHERE `+strings.Join(where, " AND ")+
		` ORDER BY created_at, item_id LIMIT ?`, args...)
	if err != nil {
		return nil, fmt.Errorf("state: list follow-ups: %w", err)
	}
	defer rows.Close()
	out := []FollowUp{}
	for rows.Next() {
		f, err := scanFollowUp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Release the list cursor before reading sources: SQLite may use a single
	// connection, and issuing reads with rows open can deadlock that connection.
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := s.listFollowUpSources(out); err != nil {
		return nil, err
	}
	return out, nil
}

// followUpListSourcesSQL reads the bounded source prefix and indexed total for
// n items; arguments are excerpt bound twice, the item IDs, then the source bound.
func followUpListSourcesSQL(n int) string {
	return `SELECT s.item_id, (SELECT MAX(m.ordinal) FROM follow_up_sources m WHERE m.item_id = s.item_id) + 1,
 s.source_id, s.ordinal, s.label, s.kind, substr(s.excerpt, 1, ?), length(s.excerpt) > ?, s.agent_id,
 s.seq_from, s.seq_to, s.path, s.line_from, s.line_to, s.history_revision, s.created_at
 FROM follow_up_sources s WHERE s.item_id IN (` + strings.TrimSuffix(strings.Repeat("?,", n), ",") + `) AND s.ordinal < ?
 ORDER BY s.item_id, s.ordinal`
}

// listFollowUpSources attaches each page item's first FollowUpListSources
// sources, with excerpts cut to FollowUpListExcerptRunes, and its source total,
// in one read for the whole page. Ordinals are contiguous from zero and never
// removed, so the (item_id, ordinal) index bounds both the source range and
// the total (MAX(ordinal)+1) however many sources were appended.
func (s *Store) listFollowUpSources(items []FollowUp) error {
	if len(items) == 0 {
		return nil
	}
	byID := make(map[string]int, len(items))
	args := []any{FollowUpListExcerptRunes, FollowUpListExcerptRunes}
	for i := range items {
		items[i].Sources = []FollowUpSource{}
		byID[items[i].ItemID] = i
		args = append(args, items[i].ItemID)
	}
	args = append(args, FollowUpListSources)
	rows, err := s.db.Query(followUpListSourcesSQL(len(items)), args...)
	if err != nil {
		return fmt.Errorf("state: list follow-up sources: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var itemID, created string
		var total int
		var src FollowUpSource
		if err := rows.Scan(&itemID, &total, &src.SourceID, &src.Ordinal, &src.Label, &src.Kind, &src.Excerpt, &src.ExcerptTruncated, &src.AgentID,
			&src.SeqFrom, &src.SeqTo, &src.Path, &src.LineFrom, &src.LineTo, &src.HistoryRevision, &created); err != nil {
			return err
		}
		src.CreatedAt, _ = parseTime(created)
		item := &items[byID[itemID]]
		item.SourceCount = total
		item.Sources = append(item.Sources, src)
	}
	return rows.Err()
}

// FollowUpOpenCounts returns open items per origin agent in a collection.
func (s *Store) FollowUpOpenCounts(collectionID string) (map[string]int, error) {
	rows, err := s.db.Query(`SELECT origin_agent_id, COUNT(*) FROM follow_ups WHERE collection_id = ? AND status = 'open' GROUP BY origin_agent_id`, collectionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var origin string
		var n int
		if err := rows.Scan(&origin, &n); err != nil {
			return nil, err
		}
		out[origin] = n
	}
	return out, rows.Err()
}

// PendingFollowUp names one waiting item and its place in the stored order. Its
// zero value starts a sweep from the beginning.
type PendingFollowUp struct{ updated, ItemID string }

// PendingFollowUpGenerations pages items waiting for a formulation attempt,
// oldest first.
func (s *Store) PendingFollowUpGenerations(limit int, after PendingFollowUp) ([]PendingFollowUp, error) {
	rows, err := s.db.Query(`SELECT gen_updated_at, item_id FROM follow_ups WHERE gen_state = 'pending' AND status = 'open'
 AND (gen_updated_at, item_id) > (?, ?) ORDER BY gen_updated_at, item_id LIMIT ?`, after.updated, after.ItemID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PendingFollowUp
	for rows.Next() {
		var item PendingFollowUp
		var itemID sql.NullString // SQLite lets a TEXT primary key hold NULL
		if err := rows.Scan(&item.updated, &itemID); err != nil {
			return nil, err
		}
		item.ItemID = itemID.String
		out = append(out, item)
	}
	return out, rows.Err()
}

// ClaimFollowUpGeneration atomically moves a pending, open item to running
// under a new attempt pinned to its current revision. ok is false when another
// worker claimed it or it is no longer pending (TS-16.R7). If the claim commits
// and its read-back fails, the returned item still names the claimed attempt so
// the caller can settle it.
func (s *Store) ClaimFollowUpGeneration(itemID string) (FollowUp, bool, error) {
	attempt, err := newFollowUpID("fa")
	if err != nil {
		return FollowUp{}, false, err
	}
	res, err := s.db.Exec(`UPDATE follow_ups SET gen_state = 'running', gen_attempt = ?, gen_expected_revision = revision,
 gen_error = '', gen_route = '', gen_session = '', gen_updated_at = ? WHERE item_id = ? AND gen_state = 'pending' AND status = 'open'
 AND NOT EXISTS (SELECT 1 FROM sidecar_cleanups WHERE consumer = 'follow-up' AND owner_id = ? AND allocation_json <> '')`,
		attempt, formatTime(timeNow()), itemID, itemID)
	if err != nil {
		return FollowUp{}, false, fmt.Errorf("state: claim follow-up generation: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return FollowUp{}, false, nil
	}
	f, err := s.ReadFollowUp(itemID)
	if err != nil {
		return FollowUp{ItemID: itemID, Generation: FollowUpGeneration{Attempt: attempt}}, false, err
	}
	return f, true, nil
}

// RecordFollowUpGenerationSession records the attempt's provider session
// before any prompt, for cleanup reconciliation (TS-15.R8/R9).
func (s *Store) RecordFollowUpGenerationSession(itemID, attempt, session string) error {
	res, err := s.db.Exec(`UPDATE follow_ups SET gen_session = ? WHERE item_id = ? AND gen_attempt = ? AND gen_state = 'running'`,
		session, itemID, attempt)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrFollowUpConflict
	}
	return nil
}

// FollowUpGenerationResult is a validated terminal outcome for one attempt.
type FollowUpGenerationResult struct {
	Title       string
	Description string
	Route       string
	Error       string // non-empty for a failed attempt
	Provenance  *FollowUpProvenance
}

// FinishFollowUpGeneration settles attempt. Prose applies only while the item
// is open, the attempt is current and the revision still matches the one the
// attempt was pinned to; otherwise the attempt settles as superseded and
// nothing is overwritten (TS-16.R8). applied reports whether prose was written.
func (s *Store) FinishFollowUpGeneration(itemID, attempt string, r FollowUpGenerationResult) (bool, error) {
	return s.FinishFollowUpGenerationContext(context.Background(), itemID, attempt, r)
}

// FinishFollowUpGenerationContext also fences a result waiting for SQLite.
func (s *Store) FinishFollowUpGenerationContext(ctx context.Context, itemID, attempt string, r FollowUpGenerationResult) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	cur, err := readFollowUp(tx, itemID)
	if err != nil {
		return false, err
	}
	if cur.Generation.Attempt != attempt || cur.Generation.State != "running" {
		return false, nil // a late callback has no publication authority
	}
	now := formatTime(timeNow())
	switch {
	case r.Error != "":
		_, err = tx.Exec(`UPDATE follow_ups SET gen_state = 'failed', gen_error = ?, gen_route = ?, gen_updated_at = ? WHERE item_id = ?`,
			truncateBytes(r.Error, 1024), r.Route, now, itemID)
	case cur.Status != "open" || cur.Revision != cur.Generation.ExpectedRevision:
		_, err = tx.Exec(`UPDATE follow_ups SET gen_state = 'superseded', gen_route = ?, gen_updated_at = ? WHERE item_id = ?`, r.Route, now, itemID)
	default:
		var owed bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sidecar_cleanups
 WHERE consumer = 'follow-up' AND owner_id = ? AND allocation_json <> '')`, itemID).Scan(&owed); err != nil {
			return false, err
		}
		if owed {
			return false, ErrFollowUpConflict
		}
		var provenance string
		if r.Provenance != nil {
			raw, err := json.Marshal(r.Provenance)
			if err != nil {
				return false, err
			}
			provenance = string(raw)
		}
		_, err = tx.ExecContext(ctx, `UPDATE follow_ups SET title = ?, description = ?, revision = revision + 1, updated_at = ?, gen_state = 'completed',
 gen_route = ?, gen_updated_at = ?, gen_provenance_json = ? WHERE item_id = ?`, r.Title, r.Description, now, r.Route, now, provenance, itemID)
		if err == nil {
			err = tx.Commit()
			return err == nil, err
		}
	}
	if err != nil {
		return false, err
	}
	return false, tx.Commit()
}

// AbandonFollowUpGeneration ends one attempt that no worker runs any more but
// whose outcome never committed. The item becomes interrupted and explicitly
// retryable; its prose is untouched. A settled or superseded attempt is a no-op.
func (s *Store) AbandonFollowUpGeneration(itemID, attempt string) error {
	_, err := s.db.Exec(`UPDATE follow_ups SET gen_state = 'interrupted', gen_error = 'Chuck could not save the outcome of this formulation. Retry it.',
 gen_updated_at = ? WHERE item_id = ? AND gen_attempt = ? AND gen_state = 'running'`, formatTime(timeNow()), itemID, attempt)
	return err
}

// InterruptFollowUpGenerations fences every attempt a previous server left
// running as interrupted and explicitly retryable; it never replays a model
// request (TS-15.R9, TS-16.R7). It returns the fenced items' sessions for
// cleanup reconciliation, keyed by item ID.
func (s *Store) InterruptFollowUpGenerations() (map[string]string, error) {
	rows, err := s.db.Query(`SELECT item_id, gen_session FROM follow_ups WHERE gen_state = 'running'`)
	if err != nil {
		return nil, err
	}
	sessions := map[string]string{}
	for rows.Next() {
		var id, session string
		if err := rows.Scan(&id, &session); err != nil {
			rows.Close()
			return nil, err
		}
		sessions[id] = session
	}
	rows.Close()
	if _, err := s.db.Exec(`UPDATE follow_ups SET gen_state = 'interrupted', gen_error = 'Chuck restarted while the formulation ran.',
 gen_updated_at = ? WHERE gen_state = 'running'`, formatTime(timeNow())); err != nil {
		return nil, err
	}
	return sessions, nil
}

func truncateBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}
