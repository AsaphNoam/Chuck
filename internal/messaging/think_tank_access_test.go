package messaging

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type thinkTankCommitBarrier struct {
	ThinkTankAccess
	staged chan struct{}
	allow  chan struct{}
	done   chan error
}

func (b thinkTankCommitBarrier) SaveAgentThinkTankTemplate(_ SessionIdentity, _ ThinkTankSaveTemplate, claim func(func() error) error) (map[string]any, error) {
	close(b.staged)
	<-b.allow
	err := claim(func() error { return errors.New("retired generation reached the write") })
	b.done <- err
	return nil, err
}

func TestThinkTankSessionReplacementRefusesTheDurableClaim(t *testing.T) {
	srv := New(newStore(t), nil)
	barrier := thinkTankCommitBarrier{staged: make(chan struct{}), allow: make(chan struct{}), done: make(chan error, 1)}
	srv.SetThinkTankAccess(barrier)
	srv.RegisterSession("caller", "agent", "old")
	client := connect(t, srv, "caller")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	type result struct {
		out *mcp.CallToolResult
		err error
	}
	returned := make(chan result, 1)
	go func() {
		out, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "save_think_tank_template",
			Arguments: map[string]any{"request_id": "save", "room_id": "room", "name": "Save"}})
		returned <- result{out, err}
	}()
	select {
	case <-barrier.staged:
	case res := <-returned:
		t.Fatalf("call ended before staging: %+v", res)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	srv.RegisterSession("caller", "agent", "new")
	close(barrier.allow)
	select {
	case err := <-barrier.done:
		if !errors.Is(err, ErrThinkTankSession) {
			t.Fatalf("claim = %v", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	res := <-returned
	if res.err != nil || !res.out.IsError || res.out.StructuredContent.(map[string]any)["error"] != "session_unknown" {
		t.Fatalf("tool result after replacement = %+v", res)
	}
}
