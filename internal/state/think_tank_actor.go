package state

import (
	"crypto/sha256"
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
