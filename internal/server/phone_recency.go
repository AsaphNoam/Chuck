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

func (s *Server) phoneHistoryRecency(ctx context.Context, agentID string) *int64 {
	var latest int64
	err := transcript.ForEachFileContext(ctx, s.configStore.Home(), agentID, transcript.ReadOptions{}, func(ev runtime.Event) error {
		latest = max(latest, conversationMessageTime(ev))
		return ctx.Err()
	})
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("read phone conversation recency", "agent", agentID, "err", err)
		}
		return nil
	}
	return &latest
}

// The SSE loop owns latestLive and uses the job identity to discard history
// read before a revision, removal, or change in visibility.
type phoneRecencyJob struct {
	agentID    string
	latestLive int64
}

type phoneRecencyResult struct {
	job *phoneRecencyJob
	at  *int64
}

func (s *Server) readPhoneRecency(ctx context.Context, jobs <-chan *phoneRecencyJob, results chan<- phoneRecencyResult) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-jobs:
			select {
			case <-ctx.Done():
				return
			case s.phoneRecencyScan <- struct{}{}:
			}
			at := s.phoneHistoryRecency(ctx, job.agentID)
			<-s.phoneRecencyScan
			select {
			case <-ctx.Done():
				return
			case results <- phoneRecencyResult{job: job, at: at}:
			}
		}
	}
}
