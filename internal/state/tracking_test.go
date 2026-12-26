package state

import (
	"context"
	"errors"
	"testing"
)

func TestTrackedHistoryReadsHonorCancellation(t *testing.T) {
	store, _ := newTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if files, err := store.ListTrackedFiles(ctx, "a_tracked"); !errors.Is(err, context.Canceled) || files != nil {
		t.Fatalf("cancelled files read = %v, %v", files, err)
	}
	if commands, err := store.ListTrackedCommands(ctx, "a_tracked"); !errors.Is(err, context.Canceled) || commands != nil {
		t.Fatalf("cancelled commands read = %v, %v", commands, err)
	}
}
