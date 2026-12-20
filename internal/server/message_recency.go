package server

import (
	"context"
	"encoding/json"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// conversationMessageTime is shared by live delivery and folded history.
func conversationMessageTime(ev runtime.Event) int64 {
	if ev.ActivityID != "" {
		return 0
	}
	switch ev.Type {
	case runtime.EvUserPrompt:
		var prompt runtime.UserPromptData
		if json.Unmarshal(ev.Data, &prompt) != nil || prompt.SteerPending {
			return 0
		}
	case runtime.EvSteerResolution:
		var resolution runtime.SteerResolutionData
		if json.Unmarshal(ev.Data, &resolution) != nil || resolution.Outcome != "accepted" {
			return 0
		}
	case runtime.EvAssistantText:
		var text runtime.AssistantTextData
		if json.Unmarshal(ev.Data, &text) != nil || text.Delta == "" {
			return 0
		}
	case runtime.EvAssistantImage:
	default:
		return 0
	}
	at, err := time.Parse(time.RFC3339Nano, ev.Ts)
	if err != nil {
		return 0
	}
	return at.UnixMilli()
}

func (s *Server) historyRecency(ctx context.Context, agentID string) *int64 {
	var latest int64
	err := transcript.ForEachFileContext(ctx, s.configStore.Home(), agentID, transcript.ReadOptions{}, func(ev runtime.Event) error {
		latest = max(latest, conversationMessageTime(ev))
		return ctx.Err()
	})
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("read conversation recency", "agent", agentID, "err", err)
		}
		return nil
	}
	return &latest
}

// The SSE loop owns latestLive and uses the job identity to discard history
// read before a revision, removal, or change in visibility.
type recencyJob struct {
	agentID    string
	latestLive int64
}

type recencyResult struct {
	job *recencyJob
	at  *int64
}

func (s *Server) readRecency(ctx context.Context, jobs <-chan *recencyJob, results chan<- recencyResult) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-jobs:
			select {
			case <-ctx.Done():
				return
			case s.recencyScan <- struct{}{}:
			}
			at := s.historyRecency(ctx, job.agentID)
			<-s.recencyScan
			select {
			case <-ctx.Done():
				return
			case results <- recencyResult{job: job, at: at}:
			}
		}
	}
}
