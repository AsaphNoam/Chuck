package state

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Think Tank templates are project-independent snapshots of portable room
// setup (FS-21.R60–R61, TS-14.R30–R31). They never carry agent, project,
// workspace, session or room-history identity.

const (
	ThinkTankTemplateVersion     = 1
	ThinkTankTemplateMaxName     = 120
	ThinkTankTemplateMaxBytes    = 256 << 10
	ThinkTankTemplateListDefault = 100
	ThinkTankTemplateListMax     = 200
)

// ThinkTankLaunchChoice is the allowlisted portable part of a fresh chat
// launch. Role is the persona id; empty means No persona.
type ThinkTankLaunchChoice struct {
	Role    string `json:"role"`
	Backend string `json:"backend"`
	Model   string `json:"model"`
	Effort  string `json:"effort"`
	Fast    bool   `json:"fast"`
	Name    string `json:"name,omitempty"`
	// Legacy empty effort means inherit launch defaults. This flag retains
	// a deliberate empty selection without changing legacy JSON or receipts.
	EffortExplicit bool `json:"effort_explicit,omitempty"`
}

func (c ThinkTankLaunchChoice) RequestedEffort() *string {
	if c.Effort != "" || c.EffortExplicit {
		return &c.Effort
	}
	return nil
}

type ThinkTankTemplateParticipant struct {
	Launch       ThinkTankLaunchChoice `json:"launch"`
	Limit        int                   `json:"limit"`
	MayLeave     bool                  `json:"may_leave"`
	Instructions string                `json:"instructions,omitempty"`
	BriefActor   *ThinkTankActor       `json:"brief_actor,omitempty"`
}

type ThinkTankTemplateSetup struct {
	Participants      []ThinkTankTemplateParticipant `json:"participants"`
	Openings          bool                           `json:"openings"`
	Judge             *ThinkTankLaunchChoice         `json:"judge,omitempty"`
	JudgeInstructions string                         `json:"judge_instructions,omitempty"`
	JudgeBriefActor   *ThinkTankActor                `json:"judge_brief_actor,omitempty"`
}

type ThinkTankTemplate struct {
	ID      string                 `json:"id"`
	Name    string                 `json:"name"`
	Version int                    `json:"version"`
	Setup   ThinkTankTemplateSetup `json:"setup"`
	Actor   ThinkTankActor         `json:"actor"`
}

type ThinkTankTemplateSummary struct {
	ID    string         `json:"id"`
	Name  string         `json:"name"`
	Actor ThinkTankActor `json:"actor"`
}

// ThinkTankTemplateDraftRow is one unstarted participant: an existing chat
// (lookup input only) or a fresh launch choice.
type ThinkTankTemplateDraftRow struct {
	AgentID      string                 `json:"agent_id,omitempty"`
	Launch       *ThinkTankLaunchChoice `json:"launch,omitempty"`
	Limit        int                    `json:"limit"`
	MayLeave     bool                   `json:"may_leave"`
	Instructions string                 `json:"instructions,omitempty"`
	BriefSource  *ThinkTankBriefRef     `json:"brief_source,omitempty"`
}

type ThinkTankTemplateDraft struct {
	Participants      []ThinkTankTemplateDraftRow `json:"participants"`
	Openings          bool                        `json:"openings"`
	Judge             *ThinkTankLaunchChoice      `json:"judge,omitempty"`
	JudgeInstructions string                      `json:"judge_instructions,omitempty"`
	JudgeBriefSource  *ThinkTankBriefRef          `json:"judge_brief_source,omitempty"`
}

// ThinkTankTemplateSave names exactly one source: a committed room or a draft.
type ThinkTankTemplateSave struct {
	CommandID string                  `json:"-"`
	Actor     ThinkTankActor          `json:"-"`
	Name      string                  `json:"name"`
	RoomID    string                  `json:"room_id,omitempty"`
	Draft     *ThinkTankTemplateDraft `json:"draft,omitempty"`
}

func migrateThinkTankTemplates(tx *sql.Tx) error {
	_, err := tx.Exec(`CREATE TABLE think_tank_templates (
  template_id TEXT PRIMARY KEY,
  command_id  TEXT NOT NULL UNIQUE,
  name        TEXT NOT NULL,
  intent      TEXT NOT NULL,
  setup       TEXT NOT NULL CHECK(length(CAST(setup AS BLOB)) <= 262144),
  created_at  TEXT NOT NULL
)`)
	return err
}

// migrateThinkTankTemplateIdentity adds the stored payload version (existing
// rows are v1) and replaces each saved intent, which named its source room or
// agents, with the fingerprint SaveThinkTankTemplate now compares.
func migrateThinkTankTemplateIdentity(tx *sql.Tx) error {
	if _, err := tx.Exec(`ALTER TABLE think_tank_templates ADD COLUMN version INTEGER NOT NULL DEFAULT 1`); err != nil {
		return err
	}
	return fingerprintLegacyTemplateIntents(tx)
}

func fingerprintLegacyTemplateIntents(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT template_id, intent FROM think_tank_templates`)
	if err != nil {
		return err
	}
	intents := map[string]string{}
	for rows.Next() {
		var id, intent string
		if err := rows.Scan(&id, &intent); err != nil {
			rows.Close()
			return err
		}
		intents[id] = intent
	}
	if err := closeRows(rows, "think tank templates"); err != nil {
		return err
	}
	for id, intent := range intents {
		if _, err := tx.Exec(`UPDATE think_tank_templates SET intent = ? WHERE template_id = ?`, templateIntentFingerprint([]byte(intent)), id); err != nil {
			return err
		}
	}
	return nil
}

// templateIntentFingerprint identifies a normalized save request for exact
// replay without persisting the source identities it names.
func templateIntentFingerprint(normalized []byte) string {
	sum := sha256.Sum256(normalized)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// portableLaunch reads only the allowlisted fields of a stored fresh-launch
// request; project, group, driver and interface stay behind.
func portableLaunch(raw string) (ThinkTankLaunchChoice, error) {
	var stored struct {
		ThinkTankLaunchChoice
		ExplicitEffort *string `json:"room_explicit_effort"`
	}
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return ThinkTankLaunchChoice{}, err
	}
	c := stored.ThinkTankLaunchChoice
	if stored.ExplicitEffort != nil {
		c.Effort = *stored.ExplicitEffort
		c.EffortExplicit = c.Effort == ""
	}
	c.Name = strings.TrimSpace(c.Name)
	return c, nil
}

// agentLaunchChoiceTx reads an agent's portable launch choices for a fresh
// chat. A draft row selects a chat, so draft lookup requires one; a committed
// room member keeps its recoverable choices after switching to Terminal.
func agentLaunchChoiceTx(tx *sql.Tx, agentID string, requireChat bool) (ThinkTankLaunchChoice, error) {
	var c ThinkTankLaunchChoice
	var iface string
	var archived bool
	err := tx.QueryRow(`SELECT name, role, backend, model, effort, fast, interface, archived FROM agents WHERE agent_id = ?`, agentID).
		Scan(&c.Name, &c.Role, &c.Backend, &c.Model, &c.Effort, &c.Fast, &iface, &archived)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && requireChat && (iface != "chat" || archived)) {
		return ThinkTankLaunchChoice{}, ErrNotFound
	}
	if err != nil {
		return ThinkTankLaunchChoice{}, fmt.Errorf("state: read agent launch choices: %w", err)
	}
	return c, nil
}

func templateSetupFromDraftTx(tx *sql.Tx, d ThinkTankTemplateDraft, actor ThinkTankActor) (ThinkTankTemplateSetup, error) {
	out := ThinkTankTemplateSetup{Participants: []ThinkTankTemplateParticipant{}, Openings: d.Openings,
		Judge: d.Judge, JudgeInstructions: d.JudgeInstructions}
	var err error
	out.JudgeBriefActor, err = resolveThinkTankBrief(tx, d.JudgeInstructions, d.JudgeBriefSource, true, actor)
	if err != nil {
		return ThinkTankTemplateSetup{}, err
	}
	for i, r := range d.Participants {
		p := ThinkTankTemplateParticipant{Limit: r.Limit, MayLeave: r.MayLeave, Instructions: r.Instructions}
		p.BriefActor, err = resolveThinkTankBrief(tx, r.Instructions, r.BriefSource, false, actor)
		if err != nil {
			return ThinkTankTemplateSetup{}, err
		}
		switch {
		case r.AgentID != "" && r.Launch == nil:
			c, err := agentLaunchChoiceTx(tx, r.AgentID, true)
			if errors.Is(err, ErrNotFound) {
				return ThinkTankTemplateSetup{}, fmt.Errorf("%w: participant %d's launch choices cannot be recovered; replace or remove it",
					ErrThinkTankLaunchChoice, i+1)
			} else if err != nil {
				return ThinkTankTemplateSetup{}, err
			}
			p.Launch = c
		case r.AgentID == "" && r.Launch != nil:
			p.Launch = *r.Launch
		default:
			return ThinkTankTemplateSetup{}, thinkTankInvalid("each participant names an existing chat or new agent settings")
		}
		out.Participants = append(out.Participants, p)
	}
	return out, nil
}

func templateSetupFromRoomTx(tx *sql.Tx, roomID string) (ThinkTankTemplateSetup, error) {
	// Setup and roster only: attempts, history and pending input bodies are
	// never part of a template (TS-14.R31, INV §16).
	room, members, err := readThinkTankRoster(tx, roomID)
	if err != nil {
		return ThinkTankTemplateSetup{}, err
	}
	out := ThinkTankTemplateSetup{Participants: []ThinkTankTemplateParticipant{}, Openings: room.Openings,
		JudgeInstructions: room.JudgeInstructions, JudgeBriefActor: room.JudgeBriefActor}
	for _, m := range participantsOf(members) {
		p := ThinkTankTemplateParticipant{Limit: m.Cap, MayLeave: m.MayLeave, Instructions: m.Instructions, BriefActor: m.BriefActor}
		if m.SetupConfig != "" {
			p.Launch, err = portableLaunch(m.SetupConfig)
		} else {
			p.Launch, err = agentLaunchChoiceTx(tx, m.AgentID, false)
		}
		if err != nil {
			return ThinkTankTemplateSetup{}, thinkTankInvalid("%s's launch choices cannot be recovered", m.AgentName)
		}
		out.Participants = append(out.Participants, p)
	}
	if room.JudgeConfig != "" {
		j, err := portableLaunch(room.JudgeConfig)
		if err != nil {
			return ThinkTankTemplateSetup{}, thinkTankInvalid("the judge's launch choices cannot be recovered")
		}
		out.Judge = &j
	}
	return out, nil
}

func validateThinkTankTemplateSetup(s ThinkTankTemplateSetup) error {
	if n := len(s.Participants); n < ThinkTankMinParticipants || n > ThinkTankMaxParticipants {
		return thinkTankInvalid("a think tank needs %d to %d participants", ThinkTankMinParticipants, ThinkTankMaxParticipants)
	}
	for _, p := range s.Participants {
		if p.Limit < 1 || p.Limit > ThinkTankMaxTurnLimit {
			return thinkTankInvalid("turn limit must be 1 to %d", ThinkTankMaxTurnLimit)
		}
		if utf8.RuneCountInString(p.Instructions) > ThinkTankMaxInstructRunes {
			return thinkTankInvalid("participant instructions exceed %d characters", ThinkTankMaxInstructRunes)
		}
	}
	if s.JudgeInstructions != "" && s.Judge == nil {
		return thinkTankInvalid("synthesis instructions need a judge")
	}
	if utf8.RuneCountInString(s.JudgeInstructions) > ThinkTankMaxGoalRunes {
		return thinkTankInvalid("synthesis instructions exceed %d characters", ThinkTankMaxGoalRunes)
	}
	return nil
}

// SaveThinkTankTemplate normalizes a draft or a committed room into one
// portable snapshot and persists it in one transaction, with no launch or
// room mutation. Exact replay of CommandID returns the committed template
// even if its source has since changed; a different request conflicts.
func (s *Store) SaveThinkTankTemplate(req ThinkTankTemplateSave) (ThinkTankTemplateSummary, error) {
	actor, err := standaloneThinkTankActor(req.Actor)
	if err != nil {
		return ThinkTankTemplateSummary{}, err
	}
	req.Name = foldThinkTankWhitespace(req.Name)
	switch {
	case strings.TrimSpace(req.CommandID) == "":
		return ThinkTankTemplateSummary{}, thinkTankInvalid("command id is required")
	case req.Name == "":
		return ThinkTankTemplateSummary{}, thinkTankInvalid("a template needs a name")
	case utf8.RuneCountInString(req.Name) > ThinkTankTemplateMaxName:
		return ThinkTankTemplateSummary{}, thinkTankInvalid("template name exceeds %d characters", ThinkTankTemplateMaxName)
	case (req.RoomID == "") == (req.Draft == nil):
		return ThinkTankTemplateSummary{}, thinkTankInvalid("save names exactly one room or setup draft")
	}
	intentRaw, err := json.Marshal(req)
	if err != nil {
		return ThinkTankTemplateSummary{}, fmt.Errorf("state: encode template intent: %w", err)
	}
	intent := templateIntentFingerprint(intentRaw)
	var agentKey sql.NullString
	lookup := `SELECT template_id, name, intent, actor_kind, actor_id, actor_name
FROM think_tank_templates WHERE command_id = ? AND agent_save_key IS NULL`
	lookupKey := req.CommandID
	if actor.Kind == ThinkTankActorAgent {
		key, err := thinkTankAgentCommandKey(actor, "save-template", req.CommandID)
		if err != nil {
			return ThinkTankTemplateSummary{}, err
		}
		agentKey = sql.NullString{String: key, Valid: true}
		lookup = `SELECT template_id, name, intent, actor_kind, actor_id, actor_name
FROM think_tank_templates WHERE agent_save_key = ?`
		lookupKey = key
	}
	tx, err := s.db.Begin()
	if err != nil {
		return ThinkTankTemplateSummary{}, fmt.Errorf("state: begin save template: %w", err)
	}
	defer tx.Rollback()
	var existing ThinkTankTemplateSummary
	var savedIntent string
	err = tx.QueryRow(lookup, lookupKey).
		Scan(&existing.ID, &existing.Name, &savedIntent, &existing.Actor.Kind, &existing.Actor.ID, &existing.Actor.Name)
	if err == nil {
		if savedIntent != intent {
			return ThinkTankTemplateSummary{}, thinkTankConflict("command id reused for a different template")
		}
		return existing, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return ThinkTankTemplateSummary{}, fmt.Errorf("state: read template command: %w", err)
	}
	var setup ThinkTankTemplateSetup
	if req.Draft != nil {
		setup, err = templateSetupFromDraftTx(tx, *req.Draft, actor)
	} else {
		setup, err = templateSetupFromRoomTx(tx, req.RoomID)
	}
	if err != nil {
		return ThinkTankTemplateSummary{}, err
	}
	if err := validateThinkTankTemplateSetup(setup); err != nil {
		return ThinkTankTemplateSummary{}, err
	}
	raw, err := json.Marshal(setup)
	if err != nil {
		return ThinkTankTemplateSummary{}, fmt.Errorf("state: encode template: %w", err)
	}
	if len(raw) > ThinkTankTemplateMaxBytes {
		return ThinkTankTemplateSummary{}, thinkTankInvalid("the setup is too large to save")
	}
	id, err := newThinkTankID("ttt_", 8)
	if err != nil {
		return ThinkTankTemplateSummary{}, err
	}
	commandID := req.CommandID
	if agentKey.Valid {
		commandID, err = newThinkTankID("ttcmd_", 16)
		if err != nil {
			return ThinkTankTemplateSummary{}, err
		}
	}
	if _, err := tx.Exec(`INSERT INTO think_tank_templates(template_id, command_id, name, intent, setup, created_at, version,
  actor_kind, actor_id, actor_name, agent_save_key)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, commandID, req.Name, intent, string(raw), formatTime(timeNow()),
		ThinkTankTemplateVersion, actor.Kind, actor.ID, actor.Name, agentKey); err != nil {
		return ThinkTankTemplateSummary{}, fmt.Errorf("state: insert template: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return ThinkTankTemplateSummary{}, fmt.Errorf("state: commit template: %w", err)
	}
	return ThinkTankTemplateSummary{ID: id, Name: req.Name, Actor: actor}, nil
}

// ListThinkTankTemplates pages summaries newest first. The continuation is
// an opaque row position; an unreadable cursor is invalid input.
func (s *Store) ListThinkTankTemplates(cursor string, limit int) ([]ThinkTankTemplateSummary, string, error) {
	if limit <= 0 || limit > ThinkTankTemplateListMax {
		limit = ThinkTankTemplateListDefault
	}
	before := int64(1<<63 - 1)
	if cursor != "" {
		n, err := strconv.ParseInt(cursor, 10, 64)
		if err != nil || n <= 0 {
			return nil, "", thinkTankInvalid("invalid template cursor")
		}
		before = n
	}
	rows, err := s.db.Query(`SELECT rowid, template_id, name, actor_kind, actor_id, actor_name
FROM think_tank_templates WHERE rowid < ? ORDER BY rowid DESC LIMIT ?`,
		before, limit+1)
	if err != nil {
		return nil, "", fmt.Errorf("state: list templates: %w", err)
	}
	out := []ThinkTankTemplateSummary{}
	var last int64
	next := ""
	for rows.Next() {
		var t ThinkTankTemplateSummary
		var rowid int64
		if err := rows.Scan(&rowid, &t.ID, &t.Name, &t.Actor.Kind, &t.Actor.ID, &t.Actor.Name); err != nil {
			rows.Close()
			return nil, "", fmt.Errorf("state: scan template: %w", err)
		}
		if len(out) == limit {
			next = strconv.FormatInt(last, 10)
			break
		}
		out, last = append(out, t), rowid
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, "", fmt.Errorf("state: iterate templates: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, "", fmt.Errorf("state: close templates: %w", err)
	}
	return out, next, nil
}

func (s *Store) ReadThinkTankTemplate(id string) (ThinkTankTemplate, error) {
	return readThinkTankTemplate(s.db, id)
}

func readThinkTankTemplate(q thinkTankQueryer, id string) (ThinkTankTemplate, error) {
	t := ThinkTankTemplate{ID: id}
	var raw string
	err := q.QueryRow(`SELECT name, version, setup, actor_kind, actor_id, actor_name
FROM think_tank_templates WHERE template_id = ?`, id).Scan(&t.Name, &t.Version, &raw, &t.Actor.Kind, &t.Actor.ID, &t.Actor.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return ThinkTankTemplate{}, ErrNotFound
	} else if err != nil {
		return ThinkTankTemplate{}, fmt.Errorf("state: read template: %w", err)
	}
	// Each stored payload decodes by its own version; v1 is the current
	// shape. A later schema adds a case that upgrades older payloads here.
	if t.Version != 1 {
		return ThinkTankTemplate{}, fmt.Errorf("state: template %s has unsupported version %d", id, t.Version)
	}
	if err := json.Unmarshal([]byte(raw), &t.Setup); err != nil {
		return ThinkTankTemplate{}, fmt.Errorf("state: decode template %s: %w", id, err)
	}
	if t.Setup.Participants == nil {
		t.Setup.Participants = []ThinkTankTemplateParticipant{}
	}
	if t.Setup.JudgeInstructions != "" {
		t.Setup.JudgeBriefActor = briefActorOr(t.Setup.JudgeBriefActor, t.Actor)
	}
	for i := range t.Setup.Participants {
		p := &t.Setup.Participants[i]
		if p.Instructions != "" {
			p.BriefActor = briefActorOr(p.BriefActor, t.Actor)
		}
	}
	return t, nil
}
