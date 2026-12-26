package server

import (
	"encoding/json"
	"errors"
	"fmt"

	persistindex "github.com/AsaphNoam/Chuck/internal/index"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// persistQuotaNotice appends through the current transcript writer (or claims
// the inactive conversation) and acknowledges the receipt with its index counters.
func (s *Server) persistQuotaNotice(q state.QuotaIntent) error {
	key := q.NoticeKey
	data := runtime.NoticeData{
		Severity: "info", Title: runtime.QuotaContinuationNoticeTitle,
		Origin: "chuck", ContinuationAttempt: key,
	}
	ev, found, err := findQuotaNotice(s.configStore.Home(), q.AgentID, key)
	if err != nil {
		return err
	}
	indexed := false
	if !found {
		if s.registry != nil {
			ev, err = s.registry.AppendQuotaNoticeAndSync(q.AgentID, q.ContinuedGeneration, q.ContinuedTurn, data)
		} else {
			err = runtime.ErrNoHandle
		}
		if err != nil {
			if s.registry != nil && s.registry.Owns(q.AgentID) {
				return err // never race a failed active writer
			}
			ev, err = s.appendStoppedQuotaNotice(q, data)
			if err != nil {
				return err
			}
			indexed = true
		}
	} else if s.registry == nil || s.registry.Generation(q.AgentID) == "" {
		// A stopped repair may find a notice indexed by an older live writer
		// before its receipt was acknowledged. Reconcile from the transcript.
		ev, err = s.appendStoppedQuotaNotice(q, data)
		if err != nil {
			return err
		}
		indexed = true
	}
	if !indexed && s.indexer == nil {
		return fmt.Errorf("quota notice index is unavailable")
	}
	if !indexed {
		return s.indexer.OnQuotaNotice(q, ev)
	}
	return nil
}

func findQuotaNotice(home, agentID, key string) (runtime.Event, bool, error) {
	var found runtime.Event
	matched := false
	err := transcript.ForEachFile(home, agentID, transcript.ReadOptions{Raw: true}, func(ev runtime.Event) error {
		if ev.Type != runtime.EvNotice {
			return nil
		}
		var notice runtime.NoticeData
		if json.Unmarshal(ev.Data, &notice) == nil && notice.Origin == "chuck" && notice.ContinuationAttempt == key {
			found, matched = ev, true
			return errQuotaNoticeFound
		}
		return nil
	})
	if errors.Is(err, errQuotaNoticeFound) {
		err = nil
	}
	return found, matched, err
}

var errQuotaNoticeFound = errors.New("quota notice found")

func (s *Server) appendStoppedQuotaNotice(q state.QuotaIntent, data runtime.NoticeData) (runtime.Event, error) {
	if s.registry != nil && s.registry.Generation(q.AgentID) != "" {
		return runtime.Event{}, fmt.Errorf("quota notice writer is still active")
	}
	if !s.claimLifecycle(q.AgentID) {
		return runtime.Event{}, fmt.Errorf("quota notice lifecycle is busy")
	}
	defer s.releaseLifecycle(q.AgentID)
	if s.registry != nil && s.registry.Generation(q.AgentID) != "" {
		return runtime.Event{}, fmt.Errorf("quota notice writer became active")
	}
	if _, err := s.stateStore.ReadRunning(q.AgentID); err == nil {
		return runtime.Event{}, fmt.Errorf("quota notice agent is marked running without an owned writer")
	} else if !errors.Is(err, state.ErrNotFound) {
		return runtime.Event{}, err
	}
	if s.indexer == nil {
		return runtime.Event{}, fmt.Errorf("quota notice index is unavailable")
	}
	// Recheck while holding the lifecycle claim in case the earlier check raced
	// the tail of a provider append.
	ev, found, err := findQuotaNotice(s.configStore.Home(), q.AgentID, data.ContinuationAttempt)
	if err != nil {
		return runtime.Event{}, err
	}
	if !found {
		raw, err := json.Marshal(data)
		if err != nil {
			return runtime.Event{}, err
		}
		if s.registry == nil {
			return runtime.Event{}, fmt.Errorf("quota notice journal is unavailable")
		}
		// The receipt transaction below indexes it with the transcript counters.
		obs, err := s.registry.CommitInactive(q.AgentID, runtime.CommitRequest{
			Event:           runtime.Event{Generation: q.ContinuedGeneration, TurnID: q.ContinuedTurn, Type: runtime.EvNotice, Data: raw},
			IndexedByCaller: true,
		})
		if err != nil {
			return runtime.Event{}, err
		}
		ev = obs.Event
	}
	counters, err := quotaTranscriptCounters(s.configStore.Home(), q.AgentID)
	if err != nil {
		return runtime.Event{}, err
	}
	if err := s.indexer.ReconcileQuotaNotice(q, ev, counters); err != nil {
		return runtime.Event{}, err
	}
	return ev, nil
}

func quotaTranscriptCounters(home, agentID string) (persistindex.TranscriptCounters, error) {
	var counters persistindex.TranscriptCounters
	err := transcript.ForEachFile(home, agentID, transcript.ReadOptions{}, func(ev runtime.Event) error {
		if ev.Seq > 0 {
			counters.EventCount++
		}
		if ev.Seq > counters.LastSeq {
			counters.LastSeq = ev.Seq
		}
		if ev.Ts > counters.UpdatedAt {
			counters.UpdatedAt = ev.Ts
		}
		return nil
	})
	return counters, err
}
