//go:build darwin || linux

package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// TS-16.R11. New Revisit reads project configuration after the selection
// snapshot and before SQLite admission. Hold that read while another caller
// commits an edit, then exercise the real receipt conflict and HTTP writer.
func TestR82SelectionConcurrentEditHTTPConflict(t *testing.T) {
	s, c := r82SelectionFixture(t)
	first := r82Item(t, s, c, "first", state.FollowUp{Title: "First item"})
	second := r82Item(t, s, c, "second", state.FollowUp{Title: "Second item"})
	in := r82Input("concurrent-new", "new", "", first, second)
	in.Launch = &launchRequest{Role: "reviewer"}
	raw, err := json.Marshal(in)
	r82Must(t, err)

	projectPath := filepath.Join(s.configStore.Home(), "projects", "alpha.json")
	projectJSON, err := os.ReadFile(projectPath)
	r82Must(t, err)
	r82Must(t, os.Remove(projectPath))
	r82Must(t, unix.Mkfifo(projectPath, 0600))

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/follow-ups/revisits", bytes.NewReader(raw))
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.handleRevisitFollowUps(rec, req)
	}()

	gate := r82AwaitProjectRead(t, projectPath, done, rec)
	defer gate.Close()
	title := "Second item edited while Revisit waited"
	edited, _, err := s.UpdateFollowUp(followUpCaller{}, second.ItemID, followUpUpdateInput{
		RequestID: "concurrent-edit", ExpectedRevision: second.Revision, Title: &title,
	})
	r82Must(t, err)
	if edited.Revision != second.Revision+1 {
		t.Fatalf("edit revision = %d, want %d", edited.Revision, second.Revision+1)
	}
	if n, err := gate.Write(projectJSON); err != nil || n != len(projectJSON) {
		t.Fatalf("release project read: wrote %d of %d bytes, %v", n, len(projectJSON), err)
	}
	r82Must(t, gate.Close())

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Revisit did not return after releasing the project read")
	}
	var reply r82WireError
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil ||
		rec.Code != http.StatusConflict || reply.Error.Details.Code != "revision_conflict" {
		t.Fatalf("transaction conflict = %d %s (%v)", rec.Code, rec.Body, err)
	}
	items := reply.Error.Details.Items
	if len(items) != 2 || items[0].ItemID != first.ItemID || items[0].Revision != first.Revision ||
		items[1].ItemID != second.ItemID || items[1].Revision != edited.Revision || items[1].Title != title {
		t.Fatalf("conflict did not return current items in submitted order: %+v", items)
	}
	r82ReceiptCount(t, s, 0)
}

func r82AwaitProjectRead(t *testing.T, path string, done <-chan struct{}, rec *httptest.ResponseRecorder) *os.File {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	retry := time.NewTicker(time.Millisecond)
	defer retry.Stop()
	for {
		// A nonblocking write open succeeds only once the handler opens the
		// read end. The ticker limits retries but does not order the edit.
		fd, err := unix.Open(path, unix.O_WRONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err == nil {
			return os.NewFile(uintptr(fd), path)
		}
		if !errors.Is(err, unix.ENXIO) {
			t.Fatalf("open project gate: %v", err)
		}
		select {
		case <-done:
			t.Fatalf("Revisit returned before the project read: %d %s", rec.Code, rec.Body)
		case <-deadline.C:
			t.Fatal("Revisit did not reach the project read")
		case <-retry.C:
		}
	}
}
