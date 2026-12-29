package server

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"unicode/utf8"

	"github.com/AsaphNoam/Chuck/internal/backend"
	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/state"
)

const thinkTankAccessPageItems = 200

type thinkTankReadCursor struct {
	Binding  [32]byte
	After    int64
	Head     int64
	Offset   int
	Revision int64
	Snapshot [32]byte
}

func scopedThinkTankCursor(caller messaging.SessionIdentity, cursor string, selectors ...string) (thinkTankReadCursor, error) {
	raw, _ := json.Marshal(append([]string{caller.AgentID}, selectors...))
	binding := sha256.Sum256(raw)
	if cursor == "" {
		return thinkTankReadCursor{Binding: binding}, nil
	}
	var decoded thinkTankReadCursor
	if len(cursor) > 1024 {
		return decoded, state.ErrThinkTankCursor
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || json.Unmarshal(raw, &decoded) != nil || decoded.Binding != binding ||
		decoded.After < 0 || decoded.Head < decoded.After || decoded.Offset < 0 {
		return decoded, state.ErrThinkTankCursor
	}
	return decoded, nil
}

func (c thinkTankReadCursor) encode() string {
	raw, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(raw)
}

type thinkTankReadRecord struct {
	position int64
	kind     string
	value    any
}

type thinkTankPageItem struct {
	Position int64           `json:"position"`
	Kind     string          `json:"kind"`
	Value    json.RawMessage `json:"value,omitempty"`
	Fragment string          `json:"json_fragment,omitempty"`
	Offset   int             `json:"offset,omitempty"`
	More     bool            `json:"continues,omitempty"`
}

// packThinkTankRead packs complete records where possible. One large record
// is returned as consecutive UTF-8 fragments of its exact JSON representation.
func packThinkTankRead(out map[string]any, records []thinkTankReadRecord, cursor thinkTankReadCursor, more bool) (map[string]any, error) {
	items := []thinkTankPageItem{}
	envelope, _ := json.Marshal(out)
	remaining := state.ThinkTankPageBytes - len(envelope) - 1024 // cursor, result fields and separators
	for _, row := range records {
		if row.position <= cursor.After || row.position > cursor.Head {
			continue
		}
		if len(items) == thinkTankAccessPageItems {
			more = true
			break
		}
		raw, err := json.Marshal(row.value)
		if err != nil {
			return nil, err
		}
		item := thinkTankPageItem{Position: row.position, Kind: row.kind, Value: raw}
		encoded, err := json.Marshal(item)
		if err != nil {
			return nil, err
		}
		if cursor.Offset != 0 || len(encoded)+1 > remaining {
			if len(items) != 0 {
				more = true
				break
			}
			if cursor.Offset >= len(raw) || !utf8.RuneStart(raw[cursor.Offset]) {
				return nil, state.ErrThinkTankCursor
			}
			start := cursor.Offset
			// A byte can take up to six bytes in the outer JSON string.
			end := min(len(raw), start+max(remaining-256, 8)/6)
			for end < len(raw) && !utf8.RuneStart(raw[end]) {
				end--
			}
			item.Value, item.Fragment, item.Offset, item.More = nil, string(raw[start:end]), start, end < len(raw)
			items = append(items, item)
			if item.More {
				cursor.Offset = end
				more = true
			} else {
				cursor.After, cursor.Offset = row.position, 0
				more = more || row.position < cursor.Head
			}
			break
		}
		items = append(items, item)
		remaining -= len(encoded) + 1
		cursor.After, cursor.Offset = row.position, 0
	}
	out["items"] = items
	out["complete"] = !more
	if more {
		out["next_cursor"] = cursor.encode()
	}
	return out, nil
}

func thinkTankSnapshotPage(out map[string]any, records []thinkTankReadRecord, cursor thinkTankReadCursor, continued bool) (map[string]any, error) {
	// Catalogs and multi-part detail span several existing sources. Refuse an
	// offset into a changed projection instead of skipping or duplicating rows.
	digest := sha256.New()
	for i := range records {
		records[i].position = int64(i + 1)
		raw, err := json.Marshal([]any{records[i].kind, records[i].value})
		if err != nil {
			return nil, err
		}
		digest.Write(raw)
	}
	var snapshot [32]byte
	copy(snapshot[:], digest.Sum(nil))
	if continued && cursor.Snapshot != snapshot {
		return nil, state.ErrThinkTankCursor
	}
	cursor.Snapshot, cursor.Head = snapshot, int64(len(records))
	return packThinkTankRead(out, records, cursor, false)
}

func (s *Server) ReadThinkTankAccess(caller messaging.SessionIdentity, query any) (map[string]any, error) {
	switch in := query.(type) {
	case messaging.ListThinkTankOptions:
		return s.listThinkTankOptions(caller, in)
	case messaging.ListThinkTanks:
		return s.listAgentThinkTankRooms(caller, in)
	case messaging.ThinkTankTemplatePage:
		return s.listAgentThinkTankTemplates(caller, in)
	case messaging.ThinkTankTemplateRead:
		return s.readAgentThinkTankTemplate(caller, in)
	case messaging.ThinkTankInspect:
		return s.inspectAgentThinkTank(caller, in)
	default:
		return nil, invalidThinkTank("unknown inspection")
	}
}

func (s *Server) listThinkTankOptions(caller messaging.SessionIdentity, in messaging.ListThinkTankOptions) (map[string]any, error) {
	cursor, err := scopedThinkTankCursor(caller, in.Cursor, "options", in.Project)
	if err != nil {
		return nil, err
	}
	projects, err := s.configStore.ListProjects()
	if err != nil {
		return nil, err
	}
	roles, err := s.configStore.ListRoles()
	if err != nil {
		return nil, err
	}
	catalog, err := s.readBackendsOrDefault()
	if err != nil {
		return nil, err
	}
	agents, err := s.stateStore.ListAgents()
	if err != nil {
		return nil, err
	}
	options := map[string]map[string]any{"project": {}, "chat": {}, "persona": {}, "model": {}}
	for id, p := range projects {
		if in.Project == "" || in.Project == id {
			options["project"][id] = map[string]any{"id": id, "name": p.Title, "eligible": !p.Archived}
		}
	}
	for _, a := range agents {
		p, ok := projects[a.Project]
		if ok && !p.Archived && !a.Archived && a.Interface == "chat" && (in.Project == "" || in.Project == a.Project) {
			options["chat"][a.AgentID] = map[string]any{"id": a.AgentID, "name": a.Name, "project": a.Project, "eligible": true}
		}
	}
	for id, role := range roles {
		options["persona"][id] = map[string]any{"id": id, "name": role.Title}
	}
	for id, be := range catalog.Backends {
		support := backend.Support(be.Type, "chat")
		for modelID, model := range be.Models {
			selection, hasExecutable := providerexec.ForBackend(be, model)
			eligible := support.Available && (!hasExecutable || selection.Available())
			efforts := []string{}
			if support.Effort {
				efforts = append(efforts, model.Efforts...)
			}
			options["model"][id+"\x00"+modelID] = map[string]any{"backend": id, "backend_name": be.Name, "model": modelID,
				"name": model.Name, "eligible": eligible, "efforts": efforts, "default_effort": model.DefaultEffort,
				"fast": support.Fast && model.Fast, "default_backend": be.Default, "default_model": be.DefaultModel == modelID}
		}
	}
	var records []thinkTankReadRecord
	for _, kind := range []string{"project", "chat", "persona", "model"} {
		values := options[kind]
		keys := make([]string, 0, len(values))
		for k := range values {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			records = append(records, thinkTankReadRecord{kind: kind, value: values[k]})
		}
	}
	return thinkTankSnapshotPage(map[string]any{}, records, cursor, in.Cursor != "")
}

func (s *Server) listAgentThinkTankRooms(caller messaging.SessionIdentity, in messaging.ListThinkTanks) (map[string]any, error) {
	cursor, err := scopedThinkTankCursor(caller, in.Cursor, "rooms", in.Project)
	if err != nil {
		return nil, err
	}
	if in.Cursor == "" {
		cursor.Head, err = s.stateStore.ThinkTankRoomListHead()
		if err != nil {
			return nil, err
		}
	}
	rows, err := s.stateStore.ListThinkTankSupervisionRooms(in.Project, cursor.After, cursor.Head, thinkTankAccessPageItems+1)
	if err != nil {
		return nil, err
	}
	records := make([]thinkTankReadRecord, 0, len(rows))
	for _, row := range rows {
		r := row.Room
		records = append(records, thinkTankReadRecord{position: row.Position, kind: "room",
			value: map[string]any{"room_id": r.RoomID, "title": r.Title, "origin_project": r.OriginProject, "actor": r.Actor,
				"phase": r.Phase, "control": r.Control, "revision": r.Revision, "judge_status": r.JudgeStatus}})
	}
	return packThinkTankRead(map[string]any{}, records, cursor, false)
}

func (s *Server) listAgentThinkTankTemplates(caller messaging.SessionIdentity, in messaging.ThinkTankTemplatePage) (map[string]any, error) {
	cursor, err := scopedThinkTankCursor(caller, in.Cursor, "templates")
	if err != nil {
		return nil, err
	}
	before := ""
	if in.Cursor != "" {
		before = strconv.FormatInt(cursor.Head, 10)
	}
	rows, next, err := s.stateStore.ListThinkTankTemplates(before, 16)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"templates": rows, "complete": next == ""}
	if next != "" {
		cursor.Head, err = strconv.ParseInt(next, 10, 64)
		if err != nil {
			return nil, err
		}
		out["next_cursor"] = cursor.encode()
	}
	return out, nil
}

func (s *Server) readAgentThinkTankTemplate(caller messaging.SessionIdentity, in messaging.ThinkTankTemplateRead) (map[string]any, error) {
	cursor, err := scopedThinkTankCursor(caller, in.Cursor, "template", in.TemplateID)
	if err != nil {
		return nil, err
	}
	t, err := s.stateStore.ReadThinkTankTemplate(in.TemplateID)
	if err != nil {
		return nil, err
	}
	records := make([]thinkTankReadRecord, 0, len(t.Setup.Participants)+1)
	for i, p := range t.Setup.Participants {
		records = append(records, thinkTankReadRecord{kind: "participant",
			value: map[string]any{"setup": p, "brief_source": state.ThinkTankBriefRef{TemplateID: t.ID, Row: &i}}})
	}
	if t.Setup.Judge != nil {
		records = append(records, thinkTankReadRecord{kind: "judge",
			value: map[string]any{"launch": t.Setup.Judge, "instructions": t.Setup.JudgeInstructions, "brief_actor": t.Setup.JudgeBriefActor,
				"brief_source": state.ThinkTankBriefRef{TemplateID: t.ID, Judge: true}}})
	}
	return thinkTankSnapshotPage(map[string]any{"template_id": t.ID, "name": t.Name, "actor": t.Actor,
		"version": t.Version, "openings": t.Setup.Openings}, records, cursor, in.Cursor != "")
}

func (s *Server) inspectAgentThinkTank(caller messaging.SessionIdentity, in messaging.ThinkTankInspect) (map[string]any, error) {
	if in.View == "" {
		in.View = "detail"
	}
	cursor, err := scopedThinkTankCursor(caller, in.Cursor, "inspect", in.RoomID, in.View)
	if err != nil {
		return nil, err
	}
	room, err := s.stateStore.ReadThinkTankRecord(in.RoomID)
	if err != nil {
		return nil, err
	}
	if in.Cursor != "" && cursor.Revision != room.Revision {
		return nil, state.ErrThinkTankCursor
	}
	cursor.Revision = room.Revision
	out := map[string]any{"room_id": in.RoomID, "view": in.View, "revision": cursor.Revision}
	var records []thinkTankReadRecord
	switch in.View {
	case "detail":
		d, err := s.stateStore.ReadThinkTank(in.RoomID)
		if err != nil {
			return nil, err
		}
		records = s.agentThinkTankDetail(d)
	case "synthesis":
		e, err := s.stateStore.PublishedThinkTankSynthesis(in.RoomID)
		if err != nil && !errors.Is(err, state.ErrNotFound) {
			return nil, err
		}
		out["available"] = err == nil
		if err == nil {
			records = append(records, thinkTankReadRecord{kind: "synthesis", value: publicThinkTankEntry(e)})
		}
	case "entries", "activity":
		page, err := s.readThinkTankStream(out, in, cursor)
		if err != nil {
			return nil, err
		}
		return page, s.checkThinkTankInspectionRevision(in.RoomID, cursor.Revision)
	case "files", "commands":
		records, err = s.thinkTankSourceRecords(in.RoomID, in.View, out)
		if err != nil {
			return nil, err
		}
	default:
		return nil, invalidThinkTank("view must be detail, entries, activity, files, commands or synthesis")
	}
	if err := s.checkThinkTankInspectionRevision(in.RoomID, cursor.Revision); err != nil {
		return nil, err
	}
	return thinkTankSnapshotPage(out, records, cursor, in.Cursor != "")
}

func (s *Server) checkThinkTankInspectionRevision(roomID string, revision int64) error {
	room, err := s.stateStore.ReadThinkTankRecord(roomID)
	if err != nil {
		return err
	}
	if room.Revision != revision {
		return state.ErrThinkTankCursor
	}
	return nil
}

func publicThinkTankEntry(e state.ThinkTankEntry) thinkTankEntryWire {
	wire := thinkTankEntryFor(e)
	wire.Context = nil
	return wire
}

func (s *Server) readThinkTankStream(out map[string]any, in messaging.ThinkTankInspect, cursor thinkTankReadCursor) (map[string]any, error) {
	var records []thinkTankReadRecord
	more := false
	if in.View == "entries" {
		if in.Cursor == "" {
			head, err := s.stateStore.ThinkTankPublishedEntryHead(in.RoomID)
			if err != nil {
				return nil, err
			}
			cursor.Head = head
		}
		rows, err := s.stateStore.ListThinkTankEntries(in.RoomID, cursor.After, 16)
		if err != nil {
			return nil, err
		}
		for _, e := range rows {
			if e.Seq <= cursor.Head {
				records = append(records, thinkTankReadRecord{position: e.Seq, kind: "entry", value: publicThinkTankEntry(e)})
			}
		}
		more = len(records) == 16 && records[15].position < cursor.Head
	} else {
		if in.Cursor == "" {
			head, err := s.stateStore.ThinkTankPublicActivityHead(in.RoomID)
			if err != nil {
				return nil, err
			}
			cursor.Head = head
		}
		rows, err := s.stateStore.ListThinkTankActivity(in.RoomID, cursor.After, 4)
		if err != nil {
			return nil, err
		}
		for _, a := range rows {
			if a.Seq > cursor.Head {
				break
			}
			var ev struct {
				Type string `json:"type"`
				Data struct {
					ToolCallID string `json:"tool_call_id"`
					Status     string `json:"status"`
				} `json:"data"`
			}
			if err := json.Unmarshal([]byte(a.Payload), &ev); err != nil {
				return nil, fmt.Errorf("decode public room activity: %w", err)
			}
			records = append(records, thinkTankReadRecord{position: a.Seq, kind: "activity", value: map[string]any{
				"seq": a.Seq, "attempt_id": a.AttemptID, "agent_id": a.AgentID, "agent_name": a.AgentName,
				"project": a.Project, "event": ev, "truncated": a.Truncated, "published": a.Published,
			}})
		}
		more = len(records) == 4 && records[3].position < cursor.Head
	}
	return packThinkTankRead(out, records, cursor, more)
}

func (s *Server) agentThinkTankDetail(d state.ThinkTankDetail) []thinkTankReadRecord {
	projected := s.thinkTankDetailWire(d)
	r := d.Room
	summary := map[string]any{"title": r.Title, "goal": r.Goal, "origin_project": r.OriginProject, "actor": r.Actor,
		"phase": r.Phase, "control": r.Control, "hold": r.Hold, "end_reason": r.EndReason, "end_actor": r.EndActor, "openings": r.Openings,
		"pending_count": len(d.Pending), "attachments": projected.Attachments, "pipeline": projected.Pipeline,
		"next": projected.Next, "active_attempts": projected.ActiveAttempts, "deletable": projected.Deletable,
		"recent_controls": projected.RecentControls, "annotation_targets": projected.AnnotationTargets}
	records := []thinkTankReadRecord{{kind: "room", value: summary}}
	judgeLaunched := false
	for i, w := range projected.Members {
		m := d.Members[i]
		member := map[string]any{"member": w, "brief_actor": m.BriefActor}
		launched := m.SetupState == state.ThinkTankSetupReady
		s.addThinkTankLaunchInspection(member, m.AgentID, m.Project, m.SetupConfig, launched)
		if m.Role == state.ThinkTankRoleJudge && m.AgentID == r.JudgeAgentID {
			judgeLaunched = launched
		}
		if m.Role == state.ThinkTankRoleParticipant {
			remaining := 0
			if m.State != state.ThinkTankMemberDeparted {
				remaining = max(m.Cap-m.Completed, 0)
			}
			member["remaining"] = remaining
		}
		records = append(records, thinkTankReadRecord{kind: "member", value: member})
	}
	for _, failed := range projected.Failed {
		records = append(records, thinkTankReadRecord{kind: "failed_attempt", value: failed})
	}
	if r.JudgeConfig != "" {
		judge := map[string]any{"status": r.JudgeStatus,
			"agent_id": r.JudgeAgentID, "error": r.JudgeError, "instructions": r.JudgeInstructions,
			"brief_actor": r.JudgeBriefActor}
		s.addThinkTankLaunchInspection(judge, r.JudgeAgentID, r.OriginProject, r.JudgeConfig, judgeLaunched)
		records = append(records, thinkTankReadRecord{kind: "judge", value: judge})
	}
	return records
}

type thinkTankInspectedLaunch struct {
	state.ThinkTankLaunchChoice
	Project string `json:"project"`
}

func (s *Server) addThinkTankLaunchInspection(out map[string]any, agentID, project, raw string, launched bool) {
	if raw != "" {
		var req launchRequest
		if err := json.Unmarshal([]byte(raw), &req); err != nil {
			out["requested_launch_error"] = "Could not read the recorded launch request."
		} else {
			if req.Project == "" {
				req.Project = project
			}
			out["requested_launch"] = thinkTankInspectedLaunch{ThinkTankLaunchChoice: *templateLaunchChoice(&req), Project: req.Project}
		}
	}
	if !launched {
		return
	}
	snap, err := s.stateStore.ReadSession(agentID)
	if errors.Is(err, state.ErrNotFound) {
		out["launch_read_error"] = "No confirmed session settings are retained for this chat."
		return
	}
	if err != nil {
		out["launch_read_error"] = "Could not read confirmed session settings. Inspect the room again."
		s.log.Warn("Think Tank inspection could not read session settings", "agent", agentID, "err", err)
		return
	}
	out["confirmed_launch"] = thinkTankInspectedLaunch{Project: snap.Project, ThinkTankLaunchChoice: state.ThinkTankLaunchChoice{
		Role: snap.Role, Backend: snap.Backend, Model: snap.Model, Effort: snap.Effort, Fast: snap.Fast, Name: snap.Name}}
}

func (s *Server) thinkTankSourceRecords(roomID, view string, out map[string]any) ([]thinkTankReadRecord, error) {
	var records []thinkTankReadRecord
	if view == "commands" {
		_, commands, clipped, err := s.thinkTankProjectedCommands(roomID)
		if err != nil {
			return nil, err
		}
		out["clipped"] = clipped
		for _, command := range commands {
			records = append(records, thinkTankReadRecord{kind: "command", value: command})
		}
		return records, nil
	}
	_, files, clipped, err := s.thinkTankProjectedFiles(roomID)
	if err != nil {
		return nil, err
	}
	sources, err := s.stateStore.ThinkTankSources(roomID)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]string, len(sources))
	for _, s := range sources {
		byID[s.SourceID] = s.Cwd
	}
	out["clipped"] = clipped
	for _, f := range files {
		path := f.Path
		if cwd := byID[f.SourceID]; cwd != "" && !filepath.IsAbs(path) {
			path = filepath.Join(cwd, path)
		}
		records = append(records, thinkTankReadRecord{kind: "file", value: map[string]any{
			"source": f, "path": path,
		}})
	}
	room, err := s.stateStore.ReadThinkTankRecord(roomID)
	if err != nil {
		return nil, err
	}
	for _, f := range room.Attachments {
		ref := map[string]any{"name": f.Name, "mime_type": f.MIMEType, "size": f.Size}
		if path, err := s.stateStore.ThinkTankAttachmentReference(room, f); err == nil {
			ref["path"] = path
		} else {
			ref["unavailable"] = true
		}
		records = append(records, thinkTankReadRecord{kind: "goal_file", value: ref})
	}
	return records, nil
}
