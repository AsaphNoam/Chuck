package server

import (
	"context"
	"encoding/json"
	"strings"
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

// lastUserMessageLimit bounds the text a card shows (TS-03.R101).
const lastUserMessageLimit = 240

// lastUserMessage is the text a person sent in ev, or empty. An accepted Steer
// carries its text on the resolution; Status requests and answers to questions
// are not messages a card names (FS-02.R91).
func lastUserMessage(ev runtime.Event) string {
	if ev.ActivityID != "" {
		return ""
	}
	var prompt *runtime.UserPromptData
	switch ev.Type {
	case runtime.EvUserPrompt:
		// Retained pre-redesign Status requests remain readable but are not work.
		var legacy struct {
			StatusCheck bool `json:"status_check"`
		}
		if json.Unmarshal(ev.Data, &legacy) != nil || legacy.StatusCheck {
			return ""
		}
		if json.Unmarshal(ev.Data, &prompt) != nil {
			return ""
		}
	case runtime.EvSteerResolution:
		var resolution runtime.SteerResolutionData
		if json.Unmarshal(ev.Data, &resolution) != nil || resolution.Outcome != "accepted" {
			return ""
		}
		prompt = resolution.Prompt
	}
	if prompt == nil || prompt.SteerPending || prompt.QuestionID != "" {
		return ""
	}
	text := []rune(strings.Join(strings.Fields(prompt.Text), " "))
	return string(text[:min(len(text), lastUserMessageLimit)])
}

func (s *Server) historyRecency(ctx context.Context, agentID string) (*int64, string) {
	var latest int64
	var text string
	err := transcript.ForEachFileContext(ctx, s.configStore.Home(), agentID, transcript.ReadOptions{}, func(ev runtime.Event) error {
		latest = max(latest, conversationMessageTime(ev))
		if sent := lastUserMessage(ev); sent != "" {
			text = sent
		}
		return ctx.Err()
	})
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("read conversation recency", "agent", agentID, "err", err)
		}
		return nil, ""
	}
	return &latest, text
}

// The SSE loop owns latestLive and uses the job identity to discard history
// read before a revision, removal, or change in visibility.
type recencyJob struct {
	agentID    string
	latestLive int64
	latestText string
}

type recencyResult struct {
	job  *recencyJob
	at   *int64
	text string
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
			at, text := s.historyRecency(ctx, job.agentID)
			<-s.recencyScan
			select {
			case <-ctx.Done():
				return
			case results <- recencyResult{job: job, at: at, text: text}:
			}
		}
	}
}
