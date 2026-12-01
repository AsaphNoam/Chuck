package runtime

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

const settingMarker = "private_marker_9d2"

// captureLogs routes slog to a buffer for one test.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &logs
}

// assertRedactedRefusal checks the person-facing error carries bounded repair
// text and the diagnostic carries the correlation, neither the peer's text.
func assertRedactedRefusal(t *testing.T, err error, logs *bytes.Buffer, want []string, diag []string) {
	t.Helper()
	if !errors.Is(err, ErrSettingRejected) {
		t.Fatalf("err = %v, want ErrSettingRejected", err)
	}
	msg := err.Error()
	if strings.Contains(msg, settingMarker) || strings.Contains(msg, "Internal error") {
		t.Fatalf("err = %q leaks the peer's message or data", msg)
	}
	for _, w := range want {
		if !strings.Contains(msg, w) {
			t.Errorf("err = %q, want %q", msg, w)
		}
	}
	line := logs.String()
	if strings.Contains(line, settingMarker) {
		t.Fatalf("diagnostic leaked the peer's text: %s", line)
	}
	for _, w := range append([]string{"provider refused setting", "rpc_code=-32603", "data_keys=[details]"}, diag...) {
		if !strings.Contains(line, w) {
			t.Errorf("diagnostic = %q, want %q", line, w)
		}
	}
}

// STARTUP-CONFIG-ERROR-1 (TS-04.R12/R47, INV §8): a Claude or Codex model or
// effort refusal at start, at resume and on a live change reaches the caller as
// bounded repair text; the peer's message and data reach only one correlated
// diagnostic.
func TestSettingRefusalsAreRedacted(t *testing.T) {
	reject := "FAKEACP_REJECT_MESSAGE=Internal error: " + settingMarker
	data := `{"details":"` + settingMarker + `"}`

	for _, path := range []string{"start", "resume"} {
		t.Run("model refused on "+path, func(t *testing.T) {
			logs := captureLogs(t)
			c, spec := newChatTest(t, "stream_text")
			spec.ModelID = "claude-opus-5-5"
			spec.Env = append(spec.Env, reject, "FAKEACP_MODEL_REJECT_DATA="+data)
			var err error
			if path == "start" {
				_, err = c.Start(context.Background(), spec)
			} else {
				_, err = c.Resume(context.Background(), spec, "prior-session-id")
			}
			assertRedactedRefusal(t, err, logs,
				[]string{`model "claude-opus-5-5"`, "Claude refused it at session/set_config_option", "choose a value this provider offers"},
				[]string{"agent=" + spec.Agent.AgentID, "backend=claude-acp", "path=session_start", "option=model"})
		})
	}

	t.Run("codex effort refused on start", func(t *testing.T) {
		logs := captureLogs(t)
		c, spec := newChatTest(t, "stream_text")
		spec.BackendType, spec.Effort = "codex-acp", "high"
		spec.Env = append(spec.Env, reject, "FAKEACP_CONFIG_REJECT_DATA="+data)
		_, err := c.Start(context.Background(), spec)
		assertRedactedRefusal(t, err, logs,
			[]string{`reasoning_effort "high"`, "Codex refused it"},
			[]string{"backend=codex-acp", "path=session_start", "option=reasoning_effort"})
	})

	t.Run("effort refused on a live change", func(t *testing.T) {
		logs := captureLogs(t)
		c, spec := newChatTest(t, "stream_text")
		spec.Env = append(spec.Env, reject, "FAKEACP_CONFIG_REJECT_DATA="+data)
		h, err := c.Start(context.Background(), spec)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		t.Cleanup(func() { c.Stop(context.Background(), h.AgentID) })
		effort := "high"
		_, err = c.SetSessionConfig(context.Background(), h.AgentID, &effort, nil)
		assertRedactedRefusal(t, err, logs,
			[]string{`effort "high"`, "Claude refused it"},
			[]string{"agent=" + h.AgentID, "path=live", "option=effort"})
	})

	t.Run("mode refused on a live change", func(t *testing.T) {
		logs := captureLogs(t)
		c, spec := newChatTest(t, "stream_text")
		spec.Env = append(spec.Env, reject, "FAKEACP_CONFIG_REJECT_DATA="+data, "FAKEACP_MODE_OPTIONS=default,plan")
		h, err := c.Start(context.Background(), spec)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		t.Cleanup(func() { c.Stop(context.Background(), h.AgentID) })
		_, err = c.SetSessionMode(context.Background(), h.AgentID, "plan")
		assertRedactedRefusal(t, err, logs,
			[]string{`mode "plan"`, "choose another mode"},
			[]string{"agent=" + h.AgentID, "path=live", "option=mode"})
	})
}

// STARTUP-CONFIG-ERROR-1: a start whose setting never answers names the
// backend and stage instead of a Stop and Resume repair for an agent that never
// started; a live change keeps that repair.
func TestStartupSettingTimeoutNamesBackendAndStage(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	// The same deadline covers initialize and session setup. Give the fake
	// provider time to complete both before the intended setting timeout.
	c.startupCallTimeout = time.Second
	spec.Effort = "high"
	spec.Env = append(spec.Env, "FAKEACP_CONFIG_NO_REPLY=1")
	_, err := c.Start(context.Background(), spec)
	if !errors.Is(err, ErrSettingUnconfirmed) {
		t.Fatalf("Start error = %v, want ErrSettingUnconfirmed", err)
	}
	msg := err.Error()
	if !strings.Contains(msg, "Claude session/set_config_option timed out") || strings.Contains(msg, "Stop and Resume") {
		t.Fatalf("Start error = %q, want backend and stage without Stop and Resume", msg)
	}
}
