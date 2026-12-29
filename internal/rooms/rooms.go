package rooms

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"github.com/AsaphNoam/Chuck/internal/state"
)

const thinkTankProgressBatch = 4

// Owner holds capture and admission over the same store and bounds dispatch.
type Owner struct {
	*roomTurnService
	roomProgression
	kick        func()
	roomMu      sync.Mutex
	slots       chan struct{}
	activeRooms map[string]struct{}
	missed      bool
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
		slots:       make(chan struct{}, thinkTankProgressBatch),
		activeRooms: make(map[string]struct{}),
	}
}

// DispatchInFlight reports whether a pass has room workers still in flight.
func (s *Owner) DispatchInFlight() bool {
	s.roomMu.Lock()
	defer s.roomMu.Unlock()
	return len(s.activeRooms) != 0
}

// Dispatch starts progression for each active room not already in
// flight, at most thinkTankProgressBatch at once. A room skipped because it
// is in flight or no slot is free is retried when a slot is released.
func (s *Owner) Dispatch(ctx context.Context) func() {
	var wg sync.WaitGroup
	s.RetryFailures()
	ids, err := s.roomProgression.store.ListActiveThinkTankRooms()
	if err != nil {
		s.roomProgression.log.Debug("list think tanks", "err", err)
		return wg.Wait
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		if !s.claimThinkTankRoom(id) {
			continue
		}
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			defer s.releaseThinkTankRoom(id)
			s.ProgressRoom(ctx, id)
		}(id)
	}
	return wg.Wait
}

func (s *Owner) claimThinkTankRoom(roomID string) bool {
	s.roomMu.Lock()
	defer s.roomMu.Unlock()
	if _, busy := s.activeRooms[roomID]; busy {
		s.missed = true
		return false
	}
	select {
	case s.slots <- struct{}{}:
	default:
		s.missed = true
		return false
	}
	s.activeRooms[roomID] = struct{}{}
	return true
}

func (s *Owner) releaseThinkTankRoom(roomID string) {
	s.roomMu.Lock()
	delete(s.activeRooms, roomID)
	<-s.slots
	missed := s.missed
	s.missed = false
	s.roomMu.Unlock()
	if missed {
		s.kick()
	}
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
