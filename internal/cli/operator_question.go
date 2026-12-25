package cli

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// Agent questions from the operator CLI (FS-22.R14, TS-03.R97). The server
// validator is authoritative; the CLI only types --field values from the
// pending question and refuses a secret on the command line.

type operatorQuestionField struct {
	Key    string `json:"key"`
	Kind   string `json:"kind"`
	Secret bool   `json:"secret"`
}

type operatorQuestion struct {
	QuestionID string                  `json:"question_id"`
	Delivery   string                  `json:"delivery"`
	Fields     []operatorQuestionField `json:"fields"`
}

func newAgentQuestionCmds() []*cobra.Command {
	list := &cobra.Command{Use: "questions <id>", Short: "List the agent's pending questions", Args: cobra.ExactArgs(1)}
	addOperatorFlags(list)
	list.Long = "Lists pending_questions with fields and blocking deadlines or the current asynchronous answer mode."
	list.Example = "chuck agent questions AGENT_ID --json"
	list.RunE = func(c *cobra.Command, args []string) error {
		raw, err := operatorPendingQuestionsRaw(c, args[0])
		if err != nil {
			return err
		}
		data, _ := json.Marshal(map[string]json.RawMessage{"pending_questions": raw})
		return operatorOutput(c, data)
	}

	answer := &cobra.Command{Use: "answer <id>", Short: "Answer a pending question", Args: cobra.ExactArgs(1)}
	addOperatorFlags(answer)
	answer.Flags().String("question-id", "", "exact pending question id")
	answer.Flags().String("answers-file", "", "answers JSON object from a file or - for stdin")
	answer.Flags().Bool("start-follow-up", false, "authorize an asynchronous answer to start a turn when the agent is idle")
	answer.Flags().StringArray("field", nil, "key=value (repeatable; repeat a multiple-choice key per option); refused for secret fields")
	answer.Long = "Answers come from --answers-file (a {key: value} object) or repeated --field key=value. A secret field is accepted only through --answers-file. Exits nonzero when the question is no longer pending (409) or an answer is invalid (422, naming the field)."
	answer.Example = "chuck agent answer AGENT_ID --question-id Q --field choice=a --json"
	answer.RunE = func(c *cobra.Command, args []string) error {
		qid, _ := c.Flags().GetString("question-id")
		if qid == "" {
			return operatorInvalid("--question-id is required")
		}
		question, err := readOperatorQuestion(c, args[0], qid)
		if err != nil {
			return err
		}
		answers, err := operatorQuestionAnswers(c, question.Fields)
		if err != nil {
			return err
		}
		body := map[string]any{"question_id": qid, "action": "answer", "answers": answers}
		followUp, _ := c.Flags().GetBool("start-follow-up")
		if question.Delivery == "async" {
			body["answer_mode"] = "steer"
			if followUp {
				body["answer_mode"] = "follow_up"
			}
		} else if followUp {
			return operatorInvalid("--start-follow-up requires an asynchronous question")
		}
		return operatorRun(c, "POST", "/api/sessions/"+url.PathEscape(args[0])+"/question", body, nil)
	}

	skip := &cobra.Command{Use: "skip-question <id>", Short: "Skip a pending question", Args: cobra.ExactArgs(1)}
	addOperatorFlags(skip)
	skip.Flags().String("question-id", "", "exact pending question id")
	skip.Long = "Tells the agent the person chose not to answer. Exits nonzero when the question is no longer pending."
	skip.Example = "chuck agent skip-question AGENT_ID --question-id Q --json"
	skip.RunE = func(c *cobra.Command, args []string) error {
		qid, _ := c.Flags().GetString("question-id")
		if qid == "" {
			return operatorInvalid("--question-id is required")
		}
		body := map[string]any{"question_id": qid, "action": "skip"}
		return operatorRun(c, "POST", "/api/sessions/"+url.PathEscape(args[0])+"/question", body, nil)
	}
	return []*cobra.Command{list, answer, skip}
}

// operatorPendingQuestionsRaw reads pending_questions from a one-event window.
func operatorPendingQuestionsRaw(c *cobra.Command, id string) (json.RawMessage, error) {
	client, err := commandClient(c)
	if err != nil {
		return nil, err
	}
	ctx, cancel, err := operatorContext(c)
	if err != nil {
		return nil, err
	}
	defer cancel()
	data, err := client.Request(ctx, "GET", "/api/sessions/"+url.PathEscape(id)+"/transcript?limit=1", nil, nil)
	if err != nil {
		return nil, err
	}
	var body struct {
		Pending json.RawMessage `json:"pending_questions"`
	}
	if json.Unmarshal(data, &body) != nil {
		return nil, &operatorError{Code: "invalid_response", Message: "dashboard returned invalid JSON", ExitCode: 1}
	}
	if len(body.Pending) == 0 || string(body.Pending) == "null" {
		body.Pending = json.RawMessage("[]")
	}
	return body.Pending, nil
}

func readOperatorQuestion(c *cobra.Command, id, qid string) (operatorQuestion, error) {
	raw, err := operatorPendingQuestionsRaw(c, id)
	if err != nil {
		return operatorQuestion{}, err
	}
	var pending []operatorQuestion
	if json.Unmarshal(raw, &pending) != nil {
		return operatorQuestion{}, &operatorError{Code: "invalid_response", Message: "dashboard returned invalid questions", ExitCode: 1}
	}
	for _, q := range pending {
		if q.QuestionID == qid {
			return q, nil
		}
	}
	var out struct {
		Question   operatorQuestion `json:"question"`
		Resolution struct {
			Outcome string `json:"outcome"`
		} `json:"resolution"`
	}
	client, err := commandClient(c)
	if err != nil {
		return out.Question, err
	}
	ctx, cancel, err := operatorContext(c)
	if err != nil {
		return out.Question, err
	}
	defer cancel()
	data, err := client.Request(ctx, "GET", "/api/sessions/"+url.PathEscape(id)+"/question?question_id="+url.QueryEscape(qid), nil, nil)
	if err != nil {
		return out.Question, err
	}
	if json.Unmarshal(data, &out) != nil || out.Question.QuestionID != qid {
		return out.Question, &operatorError{Code: "invalid_response", Message: "dashboard returned an invalid question", ExitCode: 1}
	}
	if out.Resolution.Outcome != "" {
		return out.Question, &operatorError{Code: "conflict", Message: "question outcome: " + out.Resolution.Outcome, ExitCode: 1}
	}
	return out.Question, nil
}

func operatorQuestionAnswers(c *cobra.Command, questionFields []operatorQuestionField) (map[string]json.RawMessage, error) {
	answers := map[string]json.RawMessage{}
	if file, _ := c.Flags().GetString("answers-file"); file != "" {
		data, err := operatorReadInput(c, file)
		if err != nil {
			return nil, operatorInputError(err)
		}
		if err := json.Unmarshal(data, &answers); err != nil {
			return nil, operatorInvalid("--answers-file must hold one JSON object")
		}
	}
	pairs, _ := c.Flags().GetStringArray("field")
	if len(pairs) == 0 {
		return answers, nil
	}
	fields := map[string]operatorQuestionField{}
	for _, field := range questionFields {
		fields[field.Key] = field
	}
	multi := map[string][]string{}
	for _, pair := range pairs {
		key, value, ok := strings.Cut(pair, "=")
		if !ok || key == "" {
			return nil, operatorInvalid("--field must be key=value")
		}
		f, known := fields[key]
		if !known {
			return nil, operatorInvalid(fmt.Sprintf("%s: not a field of this question", key))
		}
		if f.Secret {
			return nil, operatorInvalid(fmt.Sprintf("%s is secret; pass it with --answers-file", key))
		}
		if _, dup := answers[key]; dup && f.Kind != "multi" {
			return nil, operatorInvalid(fmt.Sprintf("%s given more than once", key))
		}
		switch f.Kind {
		case "multi":
			multi[key] = append(multi[key], value)
			answers[key], _ = json.Marshal(multi[key])
		case "number", "integer":
			if _, err := strconv.ParseFloat(value, 64); err != nil {
				return nil, operatorInvalid(fmt.Sprintf("%s must be a number", key))
			}
			answers[key] = json.RawMessage(value)
		case "boolean":
			b, err := strconv.ParseBool(value)
			if err != nil {
				return nil, operatorInvalid(fmt.Sprintf("%s must be true or false", key))
			}
			answers[key], _ = json.Marshal(b)
		default:
			answers[key], _ = json.Marshal(value)
		}
	}
	return answers, nil
}
