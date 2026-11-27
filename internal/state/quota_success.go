package state

import "errors"

// ResolveQuota clears active quota presentation only for a successful turn in
// the source generation or the exact admitted continuation tuple. The latest
// bounded receipt remains stored until conversation deletion. Only the
// admitted continuation's success settles the chain's interrupted input; a
// person's manual turn leaves that input's recovery to the person. It returns
// the request IDs whose recovery offer was withdrawn.
func (s *Store) ResolveQuota(agentID, generation, turn string) ([]string, error) {
	q, err := s.GetQuota(agentID)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	continuation := q.ProviderStarted && q.ContinuedGeneration == generation && q.ContinuedTurn == turn
	if (q.SourceGeneration != generation || q.ExecutingTurn != turn) &&
		(q.ContinuedGeneration != generation || q.ContinuedTurn != turn) &&
		(q.ManualGeneration != generation || q.ManualTurn != turn) {
		return nil, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE quota_intents SET state='continued', revision=revision+1, due_at=NULL, updated_at=?
WHERE agent_id=? AND episode_id=? AND revision=?`, formatTime(timeNow()), agentID, q.EpisodeID, q.Revision)
	if err := quotaCASResult(res, err); err != nil {
		return nil, err
	}
	if q.Owner.Kind == "room" {
		if err := releaseQuotaRoomHoldTx(tx, q.Owner.RoomID); err != nil {
			return nil, err
		}
	}
	var settled []string
	if continuation {
		if settled, err = settleQuotaInputTx(tx, agentID, q.ChainID); err != nil {
			return nil, err
		}
	}
	return settled, tx.Commit()
}
