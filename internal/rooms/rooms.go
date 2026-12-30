package rooms

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"

	"github.com/AsaphNoam/Chuck/internal/state"
)

const thinkTankProgressBatch = 4

// Owner holds capture and admission over the same store and bounds dispatch.
type Owner struct {
	*roomTurnService
	roomProgression
	kick func()

	roomMu      sync.Mutex
	activeRooms map[string]struct{}
	// pending holds rooms still owed a visit, oldest request first.
	pending []string
}

type Dependencies struct {
	Store           *state.Store
	Log             *slog.Logger
	ToolNames       []string
	PublishActivity func(state.ThinkTankActivity)
	Kick            func()
	Effects         Effects
}

func New(d Dependencies) *Owner {
	turns := newRoomTurnService(d.Store, d.Log, d.ToolNames, d.PublishActivity, d.Effects.PublishUpdate)
	return &Owner{
		roomTurnService: turns,
		roomProgression: roomProgression{
			store: d.Store, log: d.Log, turns: turns, effects: d.Effects,
			openingSlots: make(chan struct{}, thinkTankOpeningStartsTotal),
		},
		kick:        d.Kick,
		activeRooms: make(map[string]struct{}),
	}
}

// DispatchInFlight reports whether a pass has room workers still in flight.
func (s *Owner) DispatchInFlight() bool {
	s.roomMu.Lock()
	defer s.roomMu.Unlock()
	return len(s.activeRooms) != 0
}

// Dispatch owes each active room one visit and runs at most
// thinkTankProgressBatch workers at once. Workers drain the owed visits in
// order, so rooms with nothing to do neither starve later ones nor cause
// another pass. A room already in flight is visited again after its release.
func (s *Owner) Dispatch(ctx context.Context) func() {
	var wg sync.WaitGroup
	s.RetryFailures()
	ids, err := s.roomProgression.store.ListActiveThinkTankRooms()
	if err != nil {
		s.roomProgression.log.Debug("list think tanks", "err", err)
		return wg.Wait
	}
	s.requestVisits(ids)
	for ctx.Err() == nil {
		id, ok := s.claimThinkTankRoom()
		if !ok {
			break
		}
		wg.Go(func() {
			for ok := true; ok; id, ok = s.claimThinkTankRoom() {
				s.visitThinkTankRoom(ctx, id)
				if ctx.Err() != nil {
					return
				}
			}
		})
	}
	return wg.Wait
}

func (s *Owner) visitThinkTankRoom(ctx context.Context, id string) {
	defer s.releaseThinkTankRoom(id)
	s.ProgressRoom(ctx, id)
}

// requestVisits appends each room not already owed a visit.
func (s *Owner) requestVisits(ids []string) {
	s.roomMu.Lock()
	defer s.roomMu.Unlock()
	owed := make(map[string]struct{}, len(s.pending)+len(ids))
	for _, id := range s.pending {
		owed[id] = struct{}{}
	}
	for _, id := range ids {
		if _, ok := owed[id]; !ok {
			s.pending = append(s.pending, id)
		}
	}
}

// claimThinkTankRoom takes the oldest owed room that is not in flight, while a
// worker slot is free. The worker holding an in-flight room claims again after
// releasing it, so a visit owed to that room is never left behind.
func (s *Owner) claimThinkTankRoom() (string, bool) {
	s.roomMu.Lock()
	defer s.roomMu.Unlock()
	if len(s.activeRooms) >= thinkTankProgressBatch {
		return "", false
	}
	for i, id := range s.pending {
		if _, busy := s.activeRooms[id]; busy {
			continue
		}
		s.pending = slices.Delete(s.pending, i, i+1)
		s.activeRooms[id] = struct{}{}
		return id, true
	}
	return "", false
}

func (s *Owner) releaseThinkTankRoom(roomID string) {
	s.roomMu.Lock()
	defer s.roomMu.Unlock()
	delete(s.activeRooms, roomID)
}

// ProgressRoom reads the latest room state and runs one progression pass.
func (s *Owner) ProgressRoom(ctx context.Context, roomID string) {
	d, err := s.roomProgression.store.ReadThinkTank(roomID)
	if err != nil {
		if !errors.Is(err, state.ErrNotFound) {
			s.roomProgression.log.Debug("read think tank", "room", roomID, "err", err)
		}
		return
	}
	if s.Progress(ctx, d) {
		s.kick()
	}
}
