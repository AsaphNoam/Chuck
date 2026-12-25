package runtime

import (
	"bytes"
	"encoding/json"
	"strings"
)

const (
	questionDeliveryAsync = "async"
	QuestionModeSteer     = "steer"
	QuestionModeFollowUp  = "follow_up"
)

// The pinned adapter offers string choices or text, with note links carried
// on the note property. Inspect its complete shape before calling the shared
// form normalizer, which also accepts other providers' blocking shapes.
func normalizeAsyncQuestion(params json.RawMessage) (QuestionRequestData, string) {
	var form struct {
		Mode      string `json:"mode"`
		SessionID string `json:"sessionId"`
		Message   string `json:"message"`
		Meta      struct {
			Codex struct {
				Delivery string `json:"delivery"`
			} `json:"codex"`
		} `json:"_meta"`
		RequestedSchema struct {
			Type       string          `json:"type"`
			Properties json.RawMessage `json:"properties"`
			Required   []string        `json:"required"`
		} `json:"requestedSchema"`
	}
	dec := json.NewDecoder(bytes.NewReader(params))
	dec.DisallowUnknownFields()
	if dec.Decode(&form) != nil || form.RequestedSchema.Type != "object" || form.Meta.Codex.Delivery != questionDeliveryAsync {
		return QuestionRequestData{}, "unsupported async form"
	}
	data, reason := normalizeQuestion(params)
	if reason != "" {
		return QuestionRequestData{}, "unsupported async field"
	}
	if len(data.Fields) == 0 {
		return QuestionRequestData{}, "empty async form"
	}
	_, props, _ := orderedProperties(form.RequestedSchema.Properties)
	choices := make(map[string]bool)
	notes := make(map[string]bool)
	for i, f := range data.Fields {
		var property struct {
			Type        string      `json:"type"`
			Title       string      `json:"title"`
			Description string      `json:"description"`
			OneOf       []rawOption `json:"oneOf"`
			Enum        []string    `json:"enum"`
			MinLength   *int64      `json:"minLength"`
			MaxLength   *int64      `json:"maxLength"`
			Meta        struct {
				Codex struct {
					IsOther    json.RawMessage `json:"isOther"`
					IsSecret   json.RawMessage `json:"isSecret"`
					Role       json.RawMessage `json:"role"`
					QuestionID json.RawMessage `json:"questionId"`
				} `json:"codex"`
				LegacyCustomAnswer *bool `json:"_askUserQuestionCustomAnswer"`
				JetBrains          *struct {
					Air struct {
						Version      int  `json:"version"`
						CustomAnswer bool `json:"customAnswer"`
					} `json:"air"`
				} `json:"jetbrains"`
			} `json:"_meta"`
		}
		dec := json.NewDecoder(bytes.NewReader(props[f.Key]))
		dec.DisallowUnknownFields()
		if dec.Decode(&property) != nil || property.Type != "string" {
			return QuestionRequestData{}, "unsupported async field"
		}
		meta := property.Meta.Codex
		if f.Secret || (len(meta.IsSecret) > 0 && string(meta.IsSecret) != "false") {
			return QuestionRequestData{}, "secret async field"
		}
		if len(meta.IsOther) > 0 && string(meta.IsOther) != "true" && string(meta.IsOther) != "false" {
			return QuestionRequestData{}, "invalid async choice metadata"
		}
		f.Required = false
		if f.Kind == QuestionKindSingle {
			choices[f.Key] = true
		}
		if len(meta.Role) != 0 || len(meta.QuestionID) != 0 {
			if f.Kind != QuestionKindText || string(meta.Role) != `"user_note"` ||
				json.Unmarshal(meta.QuestionID, &f.NoteFor) != nil || f.NoteFor == "" || notes[f.NoteFor] {
				return QuestionRequestData{}, "invalid async note link"
			}
			notes[f.NoteFor] = true
		}
		if legacy, jetbrains := property.Meta.LegacyCustomAnswer, property.Meta.JetBrains; legacy != nil || jetbrains != nil {
			if f.NoteFor == "" || legacy == nil || !*legacy || jetbrains == nil || jetbrains.Air.Version != 1 || !jetbrains.Air.CustomAnswer {
				return QuestionRequestData{}, "invalid async note metadata"
			}
		}
		data.Fields[i] = f
	}
	for key := range notes {
		if !choices[key] {
			return QuestionRequestData{}, "invalid async note target"
		}
	}
	data.Delivery = questionDeliveryAsync
	return data, ""
}

type asyncQuestionAnswer struct {
	Question string `json:"question"`
	Answer   string `json:"answer,omitempty"`
	Note     string `json:"note,omitempty"`
}

func encodeAsyncQuestionAnswer(fields []QuestionField, answers map[string]json.RawMessage) (string, map[string]any, *InvalidAnswerError) {
	values, _, invalid := validateAnswers(fields, answers)
	if invalid != nil {
		return "", nil, invalid
	}
	notes := map[string]string{}
	for _, field := range fields {
		text, _ := values[field.Key].(string)
		if field.Kind == QuestionKindText && strings.TrimSpace(text) == "" {
			delete(values, field.Key)
		}
		if field.NoteFor != "" && strings.TrimSpace(text) != "" {
			notes[field.NoteFor] = text
		}
	}
	var pairs []asyncQuestionAnswer
	for _, field := range fields {
		if field.NoteFor != "" {
			continue
		}
		text, _ := values[field.Key].(string)
		note := notes[field.Key]
		if text == "" && note == "" {
			continue
		}
		label := field.Title
		if label == "" {
			label = field.Key
		}
		pairs = append(pairs, asyncQuestionAnswer{Question: label, Answer: text, Note: note})
	}
	if len(pairs) == 0 {
		return "", nil, &InvalidAnswerError{Field: "answers", Reason: "answer at least one question"}
	}
	raw, _ := json.Marshal(pairs)
	const label = "Answer to your questions:\n"
	if len(raw)+len(label) > 16<<10 {
		return "", nil, &InvalidAnswerError{Field: "answers", Reason: "answer is too long"}
	}
	return label + string(raw), values, nil
}
