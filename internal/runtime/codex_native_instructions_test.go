package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/backend"
	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
)

// FS-09.R32/A17, TS-04.R14: Codex request capture proves that the overlay's
// developer_instructions replaces the native config.toml value, so adding Chuck
// guidance must carry the native value the child would otherwise load.

func writeCodexTOML(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func codexOverlayInstructions(t *testing.T, env []string) (string, bool) {
	t.Helper()
	raw := envValue(env, "CODEX_CONFIG")
	if raw == "" {
		return "", false
	}
	var overlay map[string]any
	if err := json.Unmarshal([]byte(raw), &overlay); err != nil {
		t.Fatalf("CODEX_CONFIG is not JSON: %v", err)
	}
	value, ok := overlay["developer_instructions"].(string)
	return value, ok
}

func TestCodexNativeDeveloperInstructionsPreserved(t *testing.T) {
	const native = "Keep all changes compatible with the supported production schema."
	const prompt = "Chuck project and persona guidance."
	newSpec := func(t *testing.T, config string) (LaunchSpec, string) {
		profile := t.TempDir()
		if config != "" {
			writeCodexTOML(t, filepath.Join(profile, "config.toml"), config)
		}
		return LaunchSpec{
			Cwd:          t.TempDir(),
			BackendType:  "codex-acp",
			SystemPrompt: prompt,
			Env:          []string{"CODEX_HOME=" + profile},
		}, profile
	}
	launch := func(t *testing.T, spec LaunchSpec) []string {
		t.Helper()
		env, err := codexLaunchEnv(spec.Env, spec)
		if err != nil {
			t.Fatalf("codexLaunchEnv: %v", err)
		}
		return env
	}

	t.Run("user config", func(t *testing.T) {
		spec, _ := newSpec(t, "developer_instructions = "+strconv.Quote(native)+"\n")
		got, _ := codexOverlayInstructions(t, launch(t, spec))
		if want := native + "\n\n" + prompt; got != want {
			t.Fatalf("developer_instructions = %q, want %q", got, want)
		}
		resume := spec
		resume.RuntimeSystemPrompt = prompt + "\n\nPrior-turn primer."
		got, _ = codexOverlayInstructions(t, launch(t, resume))
		if want := native + "\n\n" + resume.StartSystemPrompt(); got != want {
			t.Fatalf("resume developer_instructions = %q, want %q", got, want)
		}
	})

	t.Run("active profile then project override", func(t *testing.T) {
		spec, _ := newSpec(t, "developer_instructions = \"user\"\nprofile = \"work\"\n"+
			"[profiles.work]\ndeveloper_instructions = \"profile\"\n")
		got, _ := codexOverlayInstructions(t, launch(t, spec))
		if want := "profile\n\n" + prompt; got != want {
			t.Fatalf("profile developer_instructions = %q, want %q", got, want)
		}
		writeCodexTOML(t, filepath.Join(spec.Cwd, ".codex", "config.toml"), "developer_instructions = \"project\"\n")
		got, _ = codexOverlayInstructions(t, launch(t, spec))
		if want := "project\n\n" + prompt; got != want {
			t.Fatalf("project developer_instructions = %q, want %q", got, want)
		}
	})

	t.Run("environment overlay takes precedence", func(t *testing.T) {
		spec, _ := newSpec(t, "developer_instructions = "+strconv.Quote(native)+"\n")
		spec.Env = append(spec.Env, `CODEX_CONFIG={"developer_instructions":"Overlay."}`)
		got, _ := codexOverlayInstructions(t, launch(t, spec))
		if want := "Overlay.\n\n" + prompt; got != want {
			t.Fatalf("developer_instructions = %q, want %q", got, want)
		}
	})

	t.Run("empty prompt leaves native config alone", func(t *testing.T) {
		spec, _ := newSpec(t, "developer_instructions = "+strconv.Quote(native)+"\n")
		spec.SystemPrompt = ""
		if _, ok := codexOverlayInstructions(t, launch(t, spec)); ok {
			t.Fatal("empty prompt added an overriding developer_instructions")
		}
	})

	t.Run("malformed native config fails closed", func(t *testing.T) {
		for name, config := range map[string]string{
			"malformed TOML":   "developer_instructions = \n",
			"non-string value": "developer_instructions = 3\n",
		} {
			spec, _ := newSpec(t, config)
			if _, err := codexLaunchEnv(spec.Env, spec); err == nil {
				t.Fatalf("%s: launch env succeeded", name)
			}
		}
	})
}

// The merge must read the profile generation published for this child, not
// the stale mirror present when the command was composed.
func TestCodexStartUsesRefreshedNativeInstructions(t *testing.T) {
	personal := filepath.Join(t.TempDir(), "codex")
	writeCodexTOML(t, filepath.Join(personal, "config.toml"), "developer_instructions = \"Fresh native.\"\n")
	t.Setenv("CODEX_HOME", personal)
	profile := filepath.Join(t.TempDir(), "codex")
	writeCodexTOML(t, filepath.Join(profile, "config.toml"), "developer_instructions = \"Stale mirror.\"\n")

	out := filepath.Join(t.TempDir(), "overlay")
	c := NewChatRuntime(nil)
	c.command = "/bin/sh"
	c.cmdArgs = []string{"-c", `printf %s "$CODEX_CONFIG" > "$0"`, out}
	ad, ok := backend.For("codex-acp")
	if !ok {
		t.Fatal("codex adapter missing")
	}
	spec := LaunchSpec{
		Cwd:          t.TempDir(),
		BackendType:  "codex-acp",
		SystemPrompt: "Chuck guidance.",
		Env:          []string{"HOME=/x", "CODEX_HOME=" + profile},
	}
	cmd, err := c.spawnCmd(ad, spec)
	if err != nil {
		t.Fatalf("spawnCmd: %v", err)
	}
	if err := c.startCmd(cmd, &spec); err != nil {
		t.Fatalf("startCmd: %v", err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("wait: %v", err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := codexOverlayInstructions(t, []string{"CODEX_CONFIG=" + string(raw)})
	if want := "Fresh native.\n\nChuck guidance."; got != want {
		t.Fatalf("child developer_instructions = %q, want %q", got, want)
	}
	if strings.Contains(got, "Stale") {
		t.Fatal("child received the stale mirrored instructions")
	}
}

// TS-04.R101: root markers selected by the child's runtime overlay locate the
// ancestor project layer, as native Codex resolves them.
func TestCodexOverlayRootMarkersPreserveAncestorInstructions(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	writeCodexTOML(t, filepath.Join(root, "MARK"), "")
	writeCodexTOML(t, filepath.Join(root, ".codex", "config.toml"), "developer_instructions = 'ANCESTOR_SENTINEL'\n")
	cwd := filepath.Join(root, "nested")
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	spec := LaunchSpec{BackendType: "codex-acp", Cwd: cwd, SystemPrompt: "Chuck persona"}
	env, err := codexLaunchEnv([]string{"CODEX_HOME=" + home, `CODEX_CONFIG={"project_root_markers":["MARK"]}`}, spec)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := codexOverlayInstructions(t, env); got != "ANCESTOR_SENTINEL\n\nChuck persona" {
		t.Fatalf("developer_instructions = %q", got)
	}
}

// TS-04.R121, FS-09.R90 — a fresh start on the verified managed Codex artifact
// sends the composed Chuck prompt once as a standard systemPrompt append and
// leaves CODEX_CONFIG's instruction baseline untouched; the adapter appends to
// that baseline itself. A peer without the advertisement fails before any
// session exists, and a restore keeps the overlay.
func TestCodexManagedFreshSessionAppendsSystemPrompt(t *testing.T) {
	const prompt = "Chuck project and persona guidance."
	t.Setenv("CODEX_HOME", t.TempDir())
	setup := func(t *testing.T, env ...string) (*ChatRuntime, LaunchSpec, string) {
		c, spec := newChatTest(t, "stream_text")
		c.managedCodexProof = func(backend.BackendAdapter) bool { return true }
		spec.BackendType, spec.ModelID, spec.SystemPrompt = "codex-acp", "gpt-5.4-mini", prompt
		dump := filepath.Join(t.TempDir(), "new.json")
		spec.Env = append(spec.Env, append([]string{"CODEX_HOME=" + t.TempDir(), "FAKEACP_NEW_RAW_DUMP=" + dump,
			`CODEX_CONFIG={"developer_instructions":"User baseline.","model_reasoning_summary":"auto"}`}, env...)...)
		return c, spec, dump
	}

	for _, route := range []struct {
		name   string
		resume bool
		staged bool
	}{
		{name: "start"},
		{name: "switch to fresh context", resume: true},
		{name: "edit in fresh context", resume: true, staged: true},
	} {
		t.Run(route.name, func(t *testing.T) {
			for _, advertised := range []bool{true, false} {
				name := "missing advertisement"
				if advertised {
					name = "additive delivery"
				}
				t.Run(name, func(t *testing.T) {
					var env []string
					if advertised {
						env = []string{"FAKEACP_SYSTEM_PROMPT_CAP=1"}
					}
					c, spec, dump := setup(t, env...)
					spec.EditStaged = route.staged
					var h *Handle
					var err error
					if route.resume {
						spec.HistoryPrimer = "Frozen conversation context."
						h, err = c.Resume(t.Context(), spec, "")
					} else {
						h, err = c.Start(t.Context(), spec)
					}
					if h != nil {
						t.Cleanup(func() { c.Stop(context.Background(), h.AgentID) })
					}
					if !advertised {
						if err == nil || !strings.Contains(err.Error(), "system prompt delivery") {
							t.Fatalf("start error = %v, want a missing system prompt delivery failure", err)
						}
						if _, err := os.Stat(dump); !errors.Is(err, os.ErrNotExist) {
							t.Fatal("session/new ran without the advertised delivery")
						}
						return
					}
					if err != nil {
						t.Fatal(err)
					}
					raw, err := os.ReadFile(dump)
					if err != nil {
						t.Fatal(err)
					}
					var params struct {
						SystemPrompt struct {
							Mode    string
							Content []struct{ Type, Text string }
						}
					}
					if err := json.Unmarshal(raw, &params); err != nil {
						t.Fatal(err)
					}
					appendPrompt := params.SystemPrompt
					if appendPrompt.Mode != "append" || len(appendPrompt.Content) != 1 ||
						appendPrompt.Content[0].Type != "text" || appendPrompt.Content[0].Text != spec.StartSystemPrompt() {
						t.Fatalf("session/new systemPrompt = %+v", appendPrompt)
					}
					overlay, err := os.ReadFile(dump + ".codex_config")
					if err != nil {
						t.Fatal(err)
					}
					if string(overlay) != `{"developer_instructions":"User baseline.","model_reasoning_summary":"auto"}` {
						t.Fatalf("CODEX_CONFIG = %s, want the user's overlay unchanged", overlay)
					}
				})
			}
		})
	}

	t.Run("restore keeps the overlay", func(t *testing.T) {
		c, spec, _ := setup(t, "FAKEACP_SYSTEM_PROMPT_CAP=1")
		loadDump := filepath.Join(t.TempDir(), "load.json")
		spec.Env = append(spec.Env, "FAKEACP_LOAD_DUMP="+loadDump)
		spec.LastSessionID = "prior-session-id"
		h, err := c.Resume(context.Background(), spec, "prior-session-id")
		if err != nil {
			t.Fatalf("Resume: %v", err)
		}
		t.Cleanup(func() { c.Stop(context.Background(), h.AgentID) })
		if raw, _ := os.ReadFile(loadDump); strings.Contains(string(raw), "systemPrompt") {
			t.Fatalf("session/load carried systemPrompt: %s", raw)
		}
		overlay, _ := os.ReadFile(loadDump + ".codex_config")
		if got, _ := codexOverlayInstructions(t, []string{"CODEX_CONFIG=" + string(overlay)}); got != "User baseline.\n\n"+spec.StartSystemPrompt() {
			t.Fatalf("restored developer_instructions = %q", got)
		}
	})
}

// TS-04.R121 — only a fresh start with Chuck text on the verified managed Codex
// artifact takes the append route; everything else keeps the overlay.
func TestCodexAppendDeliveryChoice(t *testing.T) {
	codex, _ := backend.For("codex-acp")
	claude, _ := backend.For("claude-acp")
	fresh := LaunchSpec{BackendType: "codex-acp", SystemPrompt: "Chuck."}
	resume, fork, empty := fresh, fresh, fresh
	resume.LastSessionID = "s0"
	fork.Fork = &ForkPlan{SourceSessionID: "s0"}
	empty.SystemPrompt = ""
	verified := NewChatRuntime(nil)
	verified.managedCodexProof = func(backend.BackendAdapter) bool { return true }
	t.Setenv(providerexec.RuntimeRootEnv, t.TempDir()) // no managed entrypoint: unverified
	for _, tc := range []struct {
		name string
		c    *ChatRuntime
		ad   backend.BackendAdapter
		spec LaunchSpec
		want bool
	}{
		{"verified fresh start", verified, codex, fresh, true},
		{"restore", verified, codex, resume, false},
		{"fork", verified, codex, fork, false},
		{"no Chuck text", verified, codex, empty, false},
		{"other adapter", verified, claude, fresh, false},
		{"unverified managed artifact", NewChatRuntime(nil), codex, fresh, false},
	} {
		if got := tc.c.codexAppendDelivery(tc.ad, tc.spec); got != tc.want {
			t.Errorf("%s: append = %v, want %v", tc.name, got, tc.want)
		}
	}
}
