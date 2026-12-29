package state

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"strings"
)

const (
	ThinkTankActorHuman    = "human"
	ThinkTankActorAgent    = "agent"
	ThinkTankActorPipeline = "pipeline"
)

// ThinkTankActor is a trusted snapshot from the caller boundary. It carries
// attribution only. The transport owns authorization and generation fencing.
type ThinkTankActor struct {
	Kind string `json:"kind"`
	ID   string `json:"id,omitempty"`
	Name string `json:"name"`
}

// ThinkTankBriefRef points to the immutable source of an unchanged brief.
// Exactly one of a zero-based participant row and the judge is named.
type ThinkTankBriefRef struct {
	TemplateID string `json:"template_id"`
	Row        *int   `json:"row,omitempty"`
	Judge      bool   `json:"judge,omitempty"`
}

func HumanThinkTankActor() ThinkTankActor {
	return ThinkTankActor{Kind: ThinkTankActorHuman, Name: "You"}
}

func standaloneThinkTankActor(actor ThinkTankActor) (ThinkTankActor, error) {
	switch {
	case actor == (ThinkTankActor{}), actor == HumanThinkTankActor():
		return HumanThinkTankActor(), nil
	case actor.Kind == ThinkTankActorAgent && actor.ID != "" && strings.TrimSpace(actor.Name) != "":
		return actor, nil
	default:
		return ThinkTankActor{}, thinkTankInvalid("invalid room actor")
	}
}

func thinkTankAgentCommandKey(actor ThinkTankActor, operation, requestID string) (string, error) {
	if strings.TrimSpace(requestID) == "" || len(requestID) > 128 {
		return "", thinkTankInvalid("invalid agent request id")
	}
	// Field boundaries are explicit, even when a caller's ID or request
	// includes punctuation. The display snapshot is deliberately excluded.
	raw, _ := json.Marshal([3]string{actor.ID, operation, requestID})
	return thinkTankDigest(raw), nil
}

func thinkTankDigest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func resolveThinkTankBrief(tx *sql.Tx, text string, ref *ThinkTankBriefRef, judge bool, writer ThinkTankActor) (*ThinkTankActor, error) {
	if text == "" {
		return nil, nil
	}
	if ref == nil {
		return &writer, nil
	}
	if ref.TemplateID == "" || ref.Judge != judge || (ref.Row == nil) != judge {
		return nil, thinkTankInvalid("invalid template brief reference")
	}
	t, err := readThinkTankTemplate(tx, ref.TemplateID)
	if err != nil {
		return nil, err
	}
	if judge {
		if t.Setup.Judge == nil {
			return nil, thinkTankInvalid("the source template has no judge")
		}
		if t.Setup.JudgeInstructions == text {
			return briefActorOr(t.Setup.JudgeBriefActor, t.Actor), nil
		}
	} else {
		index := *ref.Row
		if index < 0 || index >= len(t.Setup.Participants) {
			return nil, thinkTankInvalid("invalid template brief row")
		}
		p := t.Setup.Participants[index]
		if p.Instructions == text {
			return briefActorOr(p.BriefActor, t.Actor), nil
		}
	}
	return &writer, nil
}

func briefActorOr(actor *ThinkTankActor, fallback ThinkTankActor) *ThinkTankActor {
	if actor != nil {
		return actor
	}
	return &fallback
}
