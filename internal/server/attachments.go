package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/AsaphNoam/Chuck/internal/attachment"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

const attachmentRequestLimit = 26 << 20
const attachmentMessageLimit = 64 << 10

var errAttachmentBusy = errors.New("another message is being prepared; retry shortly")

// errMessageTooLarge is proof that the message metadata or JSON body exceeded
// its bound: a permanent refusal for that exact request (TS-03.R99).
var errMessageTooLarge = errors.New("message exceeds the size limit")

// draftSendHeader carries a draft-tracked Send's request ID ahead of its body.
const draftSendHeader = "X-Chuck-Draft-Send-ID"

func isMultipartMessageRoute(r *http.Request) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "multipart/form-data" || r.Method != http.MethodPost && r.Method != http.MethodPatch {
		return false
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if r.Method == http.MethodPatch {
		// A queued edit carries new uploads under the same bound (TS-03.R99).
		return len(parts) == 4 && parts[0] == "api" && parts[1] == "sessions" && parts[2] != "" && parts[3] == "prompt"
	}
	return len(parts) == 4 && parts[0] == "api" && parts[1] == "sessions" && parts[2] != "" && (parts[3] == "prompt" || parts[3] == "steer")
}

func (s *Server) knownAttachmentSession(id string) *runtime.APIError {
	a, err := s.stateStore.ReadAgent(id)
	if errors.Is(err, state.ErrNotFound) {
		return apiError(runtime.CodeNotFound, "no such conversation")
	}
	if err != nil {
		return apiError(runtime.CodeInternal, "cannot read conversation")
	}
	if a.Interface != "chat" {
		return apiError(runtime.CodeConflict, "images are only available for chat conversations")
	}
	if _, err = s.stateStore.ReadSession(id); errors.Is(err, state.ErrNotFound) {
		return apiError(runtime.CodeNotFound, "no such conversation")
	} else if err != nil {
		return apiError(runtime.CodeInternal, "cannot read conversation")
	}
	return nil
}

func serveAttachmentBytes(w http.ResponseWriter, r *http.Request, f *os.File, d attachment.Descriptor) {
	w.Header().Set("Content-Type", d.MIMEType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	disposition := "attachment"
	if d.Kind == attachment.KindImage {
		disposition = "inline"
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": d.Name}))
	// No range/If-Modified cache behavior: validated immutable bytes are private.
	w.Header().Set("Content-Length", fmt.Sprint(d.Size))
	_, _ = io.CopyN(w, f, d.Size)
}

func (s *Server) handleAttachmentRead(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if ae := s.knownAttachmentSession(id); ae != nil {
		writeAPIError(w, ae)
		return
	}
	f, d, err := attachment.New(s.configStore.Home()).Open(id, r.PathValue("attachment_id"))
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeNotFound, "uploaded attachment is unavailable"))
		return
	}
	defer f.Close()
	serveAttachmentBytes(w, r, f, d)
}

func (s *Server) handleImageRead(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if ae := s.knownAttachmentSession(id); ae != nil {
		writeAPIError(w, ae)
		return
	}
	if read, _ := r.Context().Value(remoteFileReadKey{}).(remoteFileRead); read.project != "" {
		noStore(w)
		fd, ae := s.openProjectResource(read.project, read.resourcePath)
		if ae != nil {
			s.log.Warn("remote resource image refused", "agent_id", id, "project", read.project, "code", ae.Code)
			writeAPIError(w, ae)
			return
		}
		f := os.NewFile(uintptr(fd), read.resourcePath)
		defer f.Close()
		serveOpenedImage(w, r, f, filepath.Base(read.resourcePath), nil)
		return
	}
	snap, err := s.stateStore.ReadSession(id)
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeInternal, "cannot read conversation"))
		return
	}
	path, display, ae := resolveFileReadPath(snap.Cwd, r.URL.Query().Get("path"))
	if ae != nil {
		writeAPIError(w, ae)
		return
	}
	noFollow := remoteNoFollowFileRead(r.Context())
	workspaceRoot := ""
	if noFollow {
		root, ae := resolveWorkspaceRoot(snap.Cwd)
		if ae != nil {
			writeAPIError(w, ae)
			return
		}
		workspaceRoot = root
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			writeRemoteError(w, http.StatusNotFound, codeRemoteFileNotTracked, "that image is outside this workspace")
			return
		}
		current := root
		for _, part := range strings.Split(rel, string(filepath.Separator)) {
			current = filepath.Join(current, part)
			st, err := os.Lstat(current)
			if err != nil || st.Mode()&os.ModeSymlink != 0 {
				writeRemoteError(w, http.StatusNotFound, codeRemoteFileNotTracked, "that image is unavailable or uses a symbolic link")
				return
			}
		}
	}
	// Classify before open to reject known special files; nonblocking open and
	// descriptor classification also close a replacement race with FIFO/devices.
	stat := os.Stat
	if noFollow {
		stat = os.Lstat
	}
	st, err := stat(path)
	if err != nil || !st.Mode().IsRegular() {
		writeAPIError(w, apiError(runtime.CodeNotAFile, "that image is not an available regular file"))
		return
	}
	flags := syscall.O_RDONLY | syscall.O_NONBLOCK | syscall.O_CLOEXEC
	if noFollow {
		flags |= syscall.O_NOFOLLOW
	}
	fd, err := syscall.Open(path, flags, 0)
	if noFollow {
		if err == nil {
			syscall.Close(fd)
		}
		fd, err = openWorkspaceImage(workspaceRoot, path)
	}
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeFileUnreadable, "that image cannot be read"))
		return
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	serveOpenedImage(w, r, f, filepath.Base(display), st)
}

func serveOpenedImage(w http.ResponseWriter, r *http.Request, f *os.File, name string, expected os.FileInfo) {
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || (expected != nil && !os.SameFile(expected, opened)) || opened.Size() > attachment.MaxFileBytes {
		writeAPIError(w, apiError(runtime.CodeValidation, "image is unavailable or exceeds 10 MiB"))
		return
	}
	d, err := attachment.Inspect(f, name)
	if err != nil || d.Kind != attachment.KindImage {
		writeAPIError(w, apiError(runtime.CodeValidation, "image format or contents are unsupported"))
		return
	}
	d.Size = opened.Size()
	d.Name = name
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		writeAPIError(w, apiError(runtime.CodeFileUnreadable, "that image cannot be read"))
		return
	}
	serveAttachmentBytes(w, r, f, d)
}

// Each relative directory is opened through the previously owned descriptor,
// so replacing an intermediate path with a symlink cannot escape the phone's
// tracked workspace boundary between inspection and open.
func openWorkspaceImage(root, path string) (int, error) {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return -1, fmt.Errorf("image outside workspace")
	}
	fd, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	return openatNoFollow(fd, strings.Split(rel, string(filepath.Separator)), false)
}

// openatNoFollow walks parts beneath the directory descriptor dirfd, opening
// every component without following a symlink, and returns the final
// descriptor. It takes ownership of dirfd and closes it on every path. Every
// intermediate component must be a directory; finalDir requires the last one to
// be a directory too (TS-05.R30).
func openatNoFollow(dirfd int, parts []string, finalDir bool) (int, error) {
	fd := dirfd
	for i, part := range parts {
		flags := unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
		if i < len(parts)-1 || finalDir {
			flags |= unix.O_DIRECTORY
		}
		next, err := unix.Openat(fd, part, flags, 0)
		unix.Close(fd)
		if err != nil {
			return -1, err
		}
		fd = next
	}
	return fd, nil
}

type messageRequest struct {
	RequestID string `json:"request_id"`
	Text      string `json:"text"`
	Files     []struct {
		Part string `json:"part"`
		Name string `json:"name"`
	} `json:"files"`
	AttachmentIDs     []string `json:"attachment_ids"`
	RecoveryRequestID string   `json:"recovery_request_id"`
	HeldID            string   `json:"held_id"`
	// Admit "head" is Send now for the displayed head and revision
	// (TS-03.R99).
	Admit            string `json:"admit,omitempty"`
	ExpectedRevision int64  `json:"expected_revision,omitempty"`
	// TrackDraftAdmission marks a composer Send whose exact admission
	// decision the browser may check later (TS-03.R99, TS-08.R186).
	TrackDraftAdmission bool `json:"track_draft_admission,omitempty"`
}

// originalRequest is the immutable replay evidence of an accepted Send: the
// action, recovery source, text and ordered attachment selectors with their
// fingerprinted descriptor metadata, never bytes (TS-02.R73).
type originalRequest struct {
	Action            string                  `json:"action"`
	RecoveryRequestID string                  `json:"recovery_request_id,omitempty"`
	Text              string                  `json:"text"`
	Attachments       []attachment.Descriptor `json:"attachments,omitempty"`
}

func originalRequestJSON(action, recoverySource string, msg runtime.Message) string {
	data, err := json.Marshal(originalRequest{Action: action, RecoveryRequestID: recoverySource, Text: msg.Text, Attachments: msg.Attachments})
	if err != nil {
		return ""
	}
	return string(data)
}

// errRequestContentConflict reports a request ID reused for other content.
var errRequestContentConflict = state.ErrChatSubmissionConflict

var errMessageReceiptRead = errors.New("cannot read message receipt")

func chatSubmissionLookupError(err error) *runtime.APIError {
	if errors.Is(err, errRequestContentConflict) {
		return apiError(runtime.CodeConflict, errRequestContentConflict.Error())
	}
	return apiError(runtime.CodeInternal, errMessageReceiptRead.Error())
}

// replayAttachments resolves a JSON replay's attachment IDs from the accepted
// receipt's original-request evidence, before any retained file is opened, so
// edits or pruning cannot turn an exact replay into an invalid upload
// (TS-03.R99). It reports false when the request has no such evidence.
func (s *Server) replayAttachments(agentID string, req *messageRequest) ([]attachment.Descriptor, bool, error) {
	if req.Admit != "" || !validRequestID(req.RequestID) {
		return nil, false, nil
	}
	readReceipt := s.stateStore.AcceptedAttachmentReceipt
	if strings.TrimSpace(req.Text) != "" || len(req.AttachmentIDs) > 0 {
		readReceipt = s.stateStore.ChatMessageReceipt
	}
	rec, err := readReceipt(agentID, req.RequestID)
	if errors.Is(err, state.ErrNotFound) {
		return nil, false, nil
	}
	if errors.Is(err, errRequestContentConflict) {
		return nil, false, err
	}
	if err != nil {
		return nil, false, errMessageReceiptRead
	}
	if rec.OriginalJSON == "" {
		return nil, false, nil
	}
	var original originalRequest
	if err := json.Unmarshal([]byte(rec.OriginalJSON), &original); err != nil {
		return nil, false, nil
	}
	if len(original.Attachments) != len(req.AttachmentIDs) {
		return nil, false, errRequestContentConflict
	}
	for i, d := range original.Attachments {
		if d.ID != req.AttachmentIDs[i] {
			return nil, false, errRequestContentConflict
		}
	}
	return original.Attachments, true, nil
}

// Admission covers parsing and acceptance, limiting both temporary storage and
// concurrent retries before any request bytes are consumed.
func (s *Server) claimAttachmentUpload(id string) bool {
	s.attachmentMu.Lock()
	defer s.attachmentMu.Unlock()
	if s.attachmentBusy[id] || len(s.attachmentBusy) >= 4 {
		return false
	}
	if s.attachmentBusy == nil {
		s.attachmentBusy = map[string]bool{}
	}
	s.attachmentBusy[id] = true
	return true
}
func (s *Server) releaseAttachmentUpload(id string) {
	s.attachmentMu.Lock()
	delete(s.attachmentBusy, id)
	s.attachmentMu.Unlock()
}

func validRequestID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func decodeMessageJSON(r io.Reader, out *messageRequest) error {
	data, err := io.ReadAll(io.LimitReader(r, remoteBodyLimit+1))
	var bodyLimit *http.MaxBytesError
	if errors.As(err, &bodyLimit) || err == nil && len(data) > remoteBodyLimit {
		return errMessageTooLarge
	}
	if err != nil {
		return err
	}
	if !utf8.Valid(data) {
		return fmt.Errorf("invalid or oversized JSON metadata")
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return fmt.Errorf("unexpected message data")
	}
	return nil
}

func attachmentAdmissionError(err error) *runtime.APIError {
	var bodyLimit *http.MaxBytesError
	var pathError *os.PathError
	switch {
	case errors.Is(err, errMessageTooLarge):
		return apiError(runtime.CodeAttachmentLimit, "This message is too large to send. Shorten it and send again.")
	case errors.Is(err, errAttachmentBusy), errors.Is(err, errRequestContentConflict):
		return apiError(runtime.CodeConflict, err.Error())
	case errors.Is(err, errMessageReceiptRead):
		return chatSubmissionLookupError(err)
	case errors.As(err, &bodyLimit), errors.Is(err, attachment.ErrFileTooLarge), errors.Is(err, attachment.ErrTotalTooLarge), errors.Is(err, attachment.ErrTooManyFiles):
		return apiError(runtime.CodeAttachmentLimit, "Choose up to 10 files, at most 10 MiB each and 25 MiB total")
	case errors.Is(err, attachment.ErrInvalidImage):
		return apiError(runtime.CodeAttachmentType, "Image contents do not match a supported PNG, JPEG, WebP or GIF format")
	case errors.As(err, &pathError):
		return apiError(runtime.CodeAttachmentStorage, "Could not retain attachments; check available local storage and retry")
	default:
		return apiError(runtime.CodeValidation, err.Error())
	}
}

// messageAdmissionError names the parse stage that refused a message, so the
// refusal record is typed without the request's text, file names or bytes.
type messageAdmissionError struct {
	stage string
	err   error
}

func (e *messageAdmissionError) Error() string { return e.err.Error() }
func (e *messageAdmissionError) Unwrap() error { return e.err }

// refuseMessage writes one bounded Warn record for a refused message and
// answers with its typed error (INV §22). The stage and code are allowlisted
// words; the request ID is logged only when it is well formed.
func (s *Server) refuseMessage(w http.ResponseWriter, agentID, operation, requestID string, err error) {
	ae := attachmentAdmissionError(err)
	s.logMessageRefusal(agentID, operation, requestID, err, ae.Code)
	writeAPIError(w, ae)
}

func (s *Server) logMessageRefusal(agentID, operation, requestID string, err error, code string) {
	stage := "request"
	var staged *messageAdmissionError
	if errors.As(err, &staged) {
		stage = staged.stage
	}
	attrs := []any{"agent_id", agentID, "operation", operation, "stage", stage, "code", code}
	if validRequestID(requestID) {
		attrs = append(attrs, "request_id", requestID)
	}
	s.log.Warn("message refused", attrs...)
}

// parseMessage streams uploads directly into bounded owned storage. Until a
// receipt accepts them, every created blob is owned by this request's rollback.
func (s *Server) parseMessage(w http.ResponseWriter, r *http.Request, claimed *bool, req *messageRequest) (runtime.Message, []string, error) {
	return s.parseMessageMode(w, r, claimed, req, false)
}

// parseMessageParts parses a queued edit: retained attachment IDs are
// returned unresolved in req for the caller to check against the entry, and
// multipart may combine them with new uploads (TS-03.R99).
func (s *Server) parseMessageParts(w http.ResponseWriter, r *http.Request, req *messageRequest, edit bool) (runtime.Message, []string, error) {
	claimed := true
	return s.parseMessageMode(w, r, &claimed, req, edit)
}

func (s *Server) parseMessageMode(w http.ResponseWriter, r *http.Request, claimed *bool, req *messageRequest, edit bool) (runtime.Message, []string, error) {
	id := r.PathValue("id")
	store := attachment.New(s.configStore.Home())
	msg := runtime.Message{}
	created := []string{}
	stage := "content_type"
	fail := func(err error) (runtime.Message, []string, error) {
		return msg, created, &messageAdmissionError{stage: stage, err: err}
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil && r.Header.Get("Content-Type") != "" {
		return fail(fmt.Errorf("invalid content type"))
	}
	if media == "multipart/form-data" {
		stage = "metadata"
		r.Body = http.MaxBytesReader(w, r.Body, attachmentRequestLimit)
		mr, err := r.MultipartReader()
		if err != nil {
			return fail(fmt.Errorf("invalid multipart body"))
		}
		part, err := mr.NextPart()
		if err != nil || part.FormName() != "message" || part.FileName() != "" {
			return fail(fmt.Errorf("first part must be message metadata"))
		}
		data, err := io.ReadAll(io.LimitReader(part, attachmentMessageLimit+1))
		if err == nil && len(data) > attachmentMessageLimit {
			return fail(fmt.Errorf("%w: message metadata exceeds 64 KiB", errMessageTooLarge))
		}
		if err != nil {
			return fail(fmt.Errorf("message metadata could not be read"))
		}
		if err = decodeMessageJSON(strings.NewReader(string(data)), req); err != nil {
			return fail(fmt.Errorf("invalid message metadata"))
		}
		if len(req.Files) == 0 || len(req.Files) > attachment.MaxFiles || len(req.AttachmentIDs) > 0 && !edit {
			return fail(attachment.ErrTooManyFiles)
		}
		if !validRequestID(req.RequestID) || !utf8.ValidString(req.Text) {
			return fail(fmt.Errorf("invalid request id or text"))
		}
		if !edit && req.Admit == "" {
			if _, err := s.stateStore.ChatMessageReceipt(id, req.RequestID); errors.Is(err, errRequestContentConflict) {
				return fail(err)
			} else if err != nil && !errors.Is(err, state.ErrNotFound) {
				return fail(errMessageReceiptRead)
			}
		}
		seen := map[string]bool{}
		var total int64
		for _, decl := range req.Files {
			stage = "file_part"
			if !validRequestID(decl.Part) || decl.Part == "message" || seen[decl.Part] {
				return fail(fmt.Errorf("duplicate or invalid file part"))
			}
			seen[decl.Part] = true
			part, err = mr.NextPart()
			if err != nil || part.FormName() != decl.Part {
				return fail(fmt.Errorf("missing or out-of-order file part"))
			}
			stage = "file_bytes"
			d, err := store.Put(id, decl.Name, io.LimitReader(part, attachment.MaxTotalBytes-total+1))
			if err != nil {
				return fail(err)
			}
			created = append(created, d.ID)
			total += d.Size
			if total > attachment.MaxTotalBytes {
				return fail(attachment.ErrTotalTooLarge)
			}
			msg.Attachments = append(msg.Attachments, d)
		}
		stage = "trailer"
		if _, err = mr.NextPart(); err != io.EOF {
			return fail(fmt.Errorf("undeclared or incomplete file part"))
		}
	} else {
		stage = "json_body"
		r.Body = http.MaxBytesReader(w, r.Body, remoteBodyLimit)
		if err := decodeMessageJSON(r.Body, req); err != nil {
			if errors.Is(err, errMessageTooLarge) {
				return fail(fmt.Errorf("%w: JSON body exceeds 1 MiB", errMessageTooLarge))
			}
			return fail(fmt.Errorf("invalid JSON body"))
		}
		if len(req.Files) > 0 {
			return fail(fmt.Errorf("files require multipart data"))
		}
		if len(req.AttachmentIDs) > attachment.MaxFiles {
			return fail(attachment.ErrTooManyFiles)
		}
		replayed, isReplay, err := []attachment.Descriptor(nil), false, error(nil)
		if !edit {
			replayed, isReplay, err = s.replayAttachments(id, req)
		}
		if err != nil {
			return fail(err)
		}
		if isReplay {
			msg.Attachments = replayed
		}
		if len(req.AttachmentIDs) > 0 && !*claimed && !isReplay {
			if !s.claimAttachmentUpload(id) {
				return fail(errAttachmentBusy)
			}
			*claimed = true
		}
		stage = "stored_attachment"
		seen := map[string]bool{}
		var total int64
		for _, assetID := range req.AttachmentIDs {
			if isReplay || edit {
				break
			}
			if seen[assetID] {
				return fail(fmt.Errorf("duplicate attachment id"))
			}
			seen[assetID] = true
			f, d, err := store.Open(id, assetID)
			if err != nil {
				return fail(fmt.Errorf("uploaded attachment is unavailable"))
			}
			f.Close()
			total += d.Size
			if total > attachment.MaxTotalBytes {
				return fail(attachment.ErrTotalTooLarge)
			}
			msg.Attachments = append(msg.Attachments, d)
		}
		if len(msg.Attachments) > 0 && !validRequestID(req.RequestID) {
			return fail(fmt.Errorf("attachment request id is required"))
		}
	}
	stage = "message"
	msg.Text = req.Text
	msg.RequestID = req.RequestID
	if msg.RequestID != "" && !validRequestID(msg.RequestID) {
		return fail(fmt.Errorf("invalid request id"))
	}
	if len(msg.Attachments) > 0 {
		encoded, err := json.Marshal(msg)
		if err != nil || len(encoded) > 96<<10 || len(msg.Text) > attachmentMessageLimit {
			return fail(attachment.ErrTotalTooLarge)
		}
	}
	return msg, created, nil
}

func messagePayloadHash(action string, msg runtime.Message) string {
	// Opaque ids differ on a multipart retry; hashes and ordered metadata define
	// the payload. The action prevents reusing Send's receipt for Steer.
	type item struct {
		Name, MIME, Hash, Kind string
		Size                   int64
	}
	files := []item{}
	for _, d := range msg.Attachments {
		files = append(files, item{d.Name, d.MIMEType, d.SHA256, d.Kind, d.Size})
	}
	data, _ := json.Marshal(struct {
		Action, Text string
		Files        []item
	}{action, msg.Text, files})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (s *Server) handleMessageAction(w http.ResponseWriter, r *http.Request, action string) {
	id := r.PathValue("id")
	agent, err := s.stateStore.ReadAgent(id)
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			writeAPIError(w, apiError(runtime.CodeNotFound, "no such agent"))
		} else {
			writeAPIError(w, apiError(runtime.CodeInternal, "cannot read conversation"))
		}
		return
	}
	// An edit owns this conversation's input until its replacement is
	// dispatched; refuse before anything is accepted (TS-01.R51).
	if _, err := s.stateStore.OpenEdit(id); err == nil {
		writeAPIError(w, sessionOpError(runtime.ErrEditInProgress))
		return
	} else if !errors.Is(err, state.ErrNotFound) {
		writeAPIError(w, apiError(runtime.CodeInternal, "cannot read conversation"))
		return
	}
	if agent.Interface != "chat" && isMultipartMessageRoute(r) {
		writeAPIError(w, apiError(runtime.CodeConflict, "attachments and prompts require a chat agent"))
		return
	}
	// A draft-tracked Send names its request ID before the body, so a proven
	// oversize refusal can be recorded against that exact decision
	// (TS-03.R99, TS-08.R186).
	draftID := r.Header.Get(draftSendHeader)
	if draftID != "" && (action != "prompt" || agent.Interface != "chat" || !validRequestID(draftID)) {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid draft Send ID"))
		return
	}
	claimed := false
	if isMultipartMessageRoute(r) && !s.claimAttachmentUpload(id) {
		writeAPIError(w, apiError(runtime.CodeConflict, "another message is being prepared; retry shortly"))
		return
	}
	claimed = isMultipartMessageRoute(r)
	defer func() {
		if claimed {
			s.releaseAttachmentUpload(id)
		}
	}()
	var req messageRequest
	msg, created, err := s.parseMessage(w, r, &claimed, &req)
	owned := false
	defer func() {
		if !owned {
			for _, assetID := range created {
				_ = attachment.New(s.configStore.Home()).Remove(id, assetID)
			}
		}
	}()
	if err != nil {
		if draftID != "" && errors.Is(err, errMessageTooLarge) {
			// A replay of an accepted Send answers with that acceptance; a
			// recorded refusal falls through to the logged refusal below.
			if s.recordDraftRefusal(w, id, draftID, "message_too_large") {
				return
			}
		}
		requestID := req.RequestID
		if draftID != "" {
			requestID = draftID
		}
		s.refuseMessage(w, id, action, requestID, err)
		return
	}
	if draftID != "" && (msg.RequestID != draftID || !req.TrackDraftAdmission) || draftID == "" && req.TrackDraftAdmission {
		writeAPIError(w, apiError(runtime.CodeValidation, "a draft-tracked Send carries the same request ID in its header and body"))
		return
	}
	if action == "prompt" && req.Admit == "" && strings.TrimSpace(msg.Text) == "" && len(msg.Attachments) == 0 {
		writeAPIError(w, apiError(runtime.CodeValidation, "text or attachments are required"))
		return
	}
	promoting := action == "steer" && strings.TrimSpace(msg.Text) == "" && len(msg.Attachments) == 0
	if req.RecoveryRequestID != "" && (action != "prompt" || !validRequestID(req.RecoveryRequestID) || msg.RequestID == "" || req.RecoveryRequestID == msg.RequestID) {
		writeAPIError(w, apiError(runtime.CodeValidation, "recovery Send requires distinct source and command request IDs"))
		return
	}
	if req.Admit != "" {
		if action != "prompt" || req.Admit != "head" || msg.Text != "" || len(msg.Attachments) > 0 || req.RecoveryRequestID != "" || req.TrackDraftAdmission ||
			!validRequestID(msg.RequestID) || !validRequestID(req.HeldID) || req.ExpectedRevision <= 0 {
			writeAPIError(w, apiError(runtime.CodeValidation, "Send now takes only request_id, held_id, expected_revision and admit"))
			return
		}
		s.handleSendNow(w, r, id, msg.RequestID, req.HeldID, req.ExpectedRevision)
		return
	}
	if req.HeldID != "" && (!promoting || !validRequestID(req.HeldID)) {
		writeAPIError(w, apiError(runtime.CodeValidation, "held id requires empty Steer"))
		return
	}
	if req.ExpectedRevision < 0 || req.ExpectedRevision > 0 && req.HeldID == "" {
		writeAPIError(w, apiError(runtime.CodeValidation, "expected revision requires held id"))
		return
	}
	retainFiles := func() {
		if err := attachment.New(s.configStore.Home()).Retain(id, created); err != nil {
			s.log.Error("retain accepted attachment markers", "agent", id, "err", err)
		}
	}
	if action == "prompt" {
		op := sendSubmission{
			store: s.stateStore, log: s.log, attachmentStartupErr: s.attachmentStartupErr,
			admitConversation: s.admitConversationInput, continueQueuedInput: s.continueQueuedInput,
			expireHandoffs: s.publishExpiredChatHandoffs, notifyRecoveryChanged: s.publishInputRecoveryChanged,
			sendMessage: s.registry.SendMessageOrHold, wake: s.wakeAgent,
		}
		result, ae := op.submit(r.Context(), id, msg, req.RecoveryRequestID, req.TrackDraftAdmission, func() {
			owned = true
			retainFiles()
		})
		owned = result.filesTransferred
		switch {
		case ae != nil:
			writeAPIError(w, ae)
		case result.replay:
			s.writeAttachmentReplay(w, result.receipt)
		default:
			s.writeAttachmentAcceptance(w, result.receipt)
		}
		return
	}
	op := steerReceiptOperation{store: s.stateStore, attachmentStartupErr: s.attachmentStartupErr}
	if promoting {
		promotion := promotionSubmission{
			receipts: op, heldMessage: s.registry.HeldMessage, steerMessage: s.registry.SteerMessage,
		}
		result, ae := promotion.submit(r.Context(), id, msg, req.HeldID, req.ExpectedRevision)
		s.writeSteerSubmission(w, id, result, ae)
		return
	}

	steer := typedSteerSubmission{receipts: op, steerMessage: s.registry.SteerMessage}
	result, ae := steer.submit(r.Context(), id, msg, func() {
		owned = true
		retainFiles()
	})
	owned = result.filesTransferred
	s.writeSteerSubmission(w, id, result, ae)
}

func (s *Server) writeSteerSubmission(w http.ResponseWriter, id string, result steerSubmissionResult, ae *runtime.APIError) {
	switch {
	case ae != nil:
		writeAPIError(w, ae)
	case result.replay:
		s.writeAttachmentReplay(w, result.receipt)
	case result.receipt.RequestID != "":
		s.writeAttachmentAcceptance(w, result.receipt)
	default:
		writeJSON(w, http.StatusAccepted, map[string]any{"accepted": true, "agent_id": id, "outcome": string(result.outcome)})
	}
}

// Outcomes of a chat-input receipt read after its sender lost the result.
const (
	inputAccepted  = "accepted"  // the conversation or its assignment owns it
	inputUncertain = "uncertain" // it may have reached the provider; never replayed
	inputRefused   = "refused"   // refused before any effect; a deliberate resend is safe
)

// acceptedInputOutcome is the one recovery rule for a durable chat-input
// receipt found through AcceptedAttachmentReceipt, so input since moved to
// its assignment's new owner still counts as accepted (TS-09.R69). Input
// retained for or claimed by an assignment continuation reads as queued,
// as writeAttachmentAcceptance reports it.
func acceptedInputOutcome(in state.AttachmentReceipt) (outcome, delivery string) {
	switch {
	case in.Delivery == "failed":
		return inputRefused, ""
	case in.Delivery == "prepared" && (in.AssignmentTaskID != "" || in.ClaimedTaskID != ""):
		return inputAccepted, "queued"
	case in.Delivery == "unknown" || in.Delivery == "prepared":
		return inputUncertain, ""
	default:
		return inputAccepted, receiptDelivery(in.Delivery)
	}
}

// receiptDelivery reports only a submitted receipt as sent; an uncertain,
// released or failed receipt keeps its own name so no caller reads it as sent.
func receiptDelivery(delivery string) string {
	switch delivery {
	case "claimed", "writing", "submitted":
		// Admitted to a provider turn; never a claim of consumption (TS-03.R99).
		return "sent"
	case "withdrawing":
		return "released"
	}
	return delivery
}

// steerRefusalText keeps the adapter's own reason without the runtime's
// retained-bytes marker joined to it.
func steerRefusalText(err error) string {
	reason := ""
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, e := range joined.Unwrap() {
			if !errors.Is(e, runtime.ErrMessageAccepted) {
				reason = e.Error()
			}
		}
	}
	if reason == "" && err != nil && !errors.Is(err, runtime.ErrMessageAccepted) {
		reason = err.Error()
	}
	text := "The agent refused this steered message; nothing was delivered."
	if reason != "" {
		text += " " + reason
	}
	return text
}

// writeAttachmentReplay answers a repeated request with the receipt an earlier
// request created. Use it only when this request admitted nothing itself.
func (s *Server) writeAttachmentReplay(w http.ResponseWriter, rec state.AttachmentReceipt) {
	if control, ok := w.(*quotaControlResponse); ok {
		control.replay = true
	}
	s.writeAttachmentAcceptance(w, rec)
}

func (s *Server) writeAttachmentAcceptance(w http.ResponseWriter, rec state.AttachmentReceipt) {
	if rec.Delivery == "prepared" && (rec.AssignmentTaskID != "" || rec.ClaimedTaskID != "") {
		// Accepted and retained, not yet delivered: its assignment's
		// continuation will carry it, or has claimed it and not yet recorded
		// it, which the prompt snapshot also shows as queued (FS-14.R100,
		// TS-09.R69, FS-03.R118).
		rec.Delivery = "queued"
	}
	if rec.Delivery == "prepared" {
		rec.Delivery = "unknown"
	}
	if rec.Delivery == "unknown" && !rec.QuotaPending {
		err := apiError(runtime.CodeDeliveryUncertain, "This message may already have reached the agent. Inspect history; recover it only with a deliberate new Send.")
		err.Details = map[string]any{"agent_id": rec.AgentID, "request_id": rec.RequestID, "recovery": "/api/sessions/" + rec.AgentID + "/prompt"}
		writeAPIError(w, err)
		return
	}
	if rec.Delivery == "failed" {
		if rec.Action == "steer" {
			writeAPIError(w, apiError(runtime.CodeInternal, steerRefusalText(nil)))
		} else {
			writeAPIError(w, apiError(runtime.CodeConflict, "The message was refused and was not delivered; send it again deliberately."))
		}
		return
	}
	var msg runtime.Message
	_ = json.Unmarshal([]byte(rec.MessageJSON), &msg)
	attachments := append([]attachment.Descriptor{}, msg.Attachments...)
	after := int64(0)
	heldID := ""
	if rec.Delivery == "held" {
		after, heldID = rec.AfterSeq, rec.QueueEntryID
	}
	body := map[string]any{"accepted": true, "agent_id": rec.AgentID, "request_id": rec.RequestID, "attachments": attachments, "attachment_delivery": rec.Delivery, "delivery": receiptDelivery(rec.Delivery), "after_seq": after, "held_id": heldID}
	if rec.QuotaPending {
		body["delivery"] = "quota_pending"
	}
	if rec.Revision > 0 {
		body["revision"] = rec.Revision
	}
	if rec.Action == "steer" {
		body["outcome"] = rec.Outcome
	}
	writeJSON(w, http.StatusAccepted, body)
}
