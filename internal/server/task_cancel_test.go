package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// TS-01.R81: both controls wait for a competing start; the agent's masked
// refusal and the operator's cancellation remain distinct.
func TestTaskCancelSerializesWithStartBeforeAgentAuthorization(t *testing.T) {
	srv := testServer(t, true)
	task := newLaunchTask(t, srv, "cancel behind a start")
	handler := srv.routes()
	release := sync.OnceFunc(srv.lockTaskStart(task.TaskID))
	var callers sync.WaitGroup
	defer func() {
		release()
		callers.Wait()
	}()

	agentReply := make(chan error, 1)
	httpReply := make(chan *httptest.ResponseRecorder, 1)
	callers.Go(func() {
		_, err := srv.CancelAgentTask(task.TaskID, "a_peer")
		agentReply <- err
	})
	callers.Go(func() {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, newLocalRequest(http.MethodPost, "/api/tasks/"+task.TaskID+"/cancel", nil))
		httpReply <- rec
	})

	for deadline := time.Now().Add(5 * time.Second); ; {
		srv.taskStartMu.Lock()
		refs := srv.taskStartLocks[task.TaskID].refs
		srv.taskStartMu.Unlock()
		if refs == 3 {
			break
		}
		select {
		case err := <-agentReply:
			t.Fatalf("agent checked authority before the start released: %v", err)
		case rec := <-httpReply:
			t.Fatalf("HTTP cancelled before the start released: %d %s", rec.Code, rec.Body)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("both cancellations did not reach the held start lock")
		}
		time.Sleep(time.Millisecond)
	}
	current, err := srv.stateStore.ReadTask(task.TaskID)
	if err != nil || current.Revision != task.Revision || current.State != state.TaskReady {
		t.Fatalf("task changed during start exclusion: %+v, %v", current, err)
	}

	release()
	var refusal *messaging.ToolError
	if err := <-agentReply; !errors.As(err, &refusal) || refusal.Code != "task_not_found" || refusal.Message != "No such task." {
		t.Fatalf("peer cancel = %v, want masked absence", err)
	}
	rec := <-httpReply
	if rec.Code != http.StatusOK {
		t.Fatalf("HTTP cancel = %d %s", rec.Code, rec.Body)
	}
	cancelled := decodeTask(t, rec.Body.Bytes())
	if cancelled.State != state.TaskFinished || cancelled.Outcome != state.OutcomeCancelled || cancelled.PendingRelease {
		t.Fatalf("HTTP cancel projection = %+v", cancelled)
	}
}
