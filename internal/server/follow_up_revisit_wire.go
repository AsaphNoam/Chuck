package server

import (
	"encoding/json"
	"strings"

	"github.com/AsaphNoam/Chuck/internal/followups"
)

type followUpRevisitInput struct {
	RequestID    string                  `json:"request_id"`
	CollectionID string                  `json:"collection_id,omitempty"`
	Items        []followups.RevisitItem `json:"items,omitempty"`
	Instructions string                  `json:"instructions,omitempty"`
	Target       struct {
		Kind    string `json:"kind"` // source | agent | new
		AgentID string `json:"agent_id,omitempty"`
	} `json:"target"`
	Launch *launchRequest `json:"launch,omitempty"`
	// Resume continues an existing receipt by request id alone: the reopened
	// composer retries the recorded command without restating it.
	Resume bool `json:"resume,omitempty"`
}

func (in followUpRevisitInput) decision() followups.RevisitInput {
	input := followups.RevisitInput{
		RequestID: in.RequestID, CollectionID: in.CollectionID, Items: in.Items,
		Instructions: in.Instructions, Target: in.Target, Resume: in.Resume,
	}
	if in.Launch != nil {
		launch := *in.Launch
		input.LaunchRole = launch.Role
		input.FreezeLaunch = func(project string) (string, string) {
			frozen := launch
			frozen.Project, frozen.Interface, frozen.Driver = project, "chat", ""
			raw, _ := json.Marshal(frozen)
			return string(raw), strings.TrimSpace(frozen.Name)
		}
	}
	return input
}
