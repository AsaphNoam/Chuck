package runtime

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
)

// TS-06.R52. Only the release check opts into running a real CLI. No prompts.
func TestInstalledAntigravityModel(t *testing.T) {
	bin := os.Getenv("CHUCK_TEST_AGY")
	if bin == "" {
		t.Skip("set CHUCK_TEST_AGY to an absolute agy path")
	}
	if !filepath.IsAbs(bin) {
		t.Fatal("expected absolute agy path")
	}
	home := t.TempDir()
	dir := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"modelProvider":"gemini","authMethod":"gemini-api-key"}`), 0600); err != nil {
		t.Fatal(err)
	}
	env := []string{
		"HOME=" + home, "XDG_CONFIG_HOME=" + home, "TMPDIR=" + home,
		"PATH=/usr/bin:/bin", "GEMINI_API_KEY=placeholder", "AGY_CLI_DISABLE_AUTO_UPDATE=true",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	// First execution of a freshly extracted Mac binary can exceed the
	// two-second version probe. Verify its identity before timing discovery.
	cmd := exec.CommandContext(ctx, bin, "--version")
	cmd.Env, cmd.Dir = env, home
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	sel := providerexec.Selection{Path: bin, State: providerexec.StateAvailable}
	version := providerexec.ProbeSelectedVersion(ctx, sel, env)
	if expected := os.Getenv("CHUCK_TEST_AGY_VERSION"); version == "" || (expected != "" && version != expected) {
		t.Fatalf("unexpected agy version %q (expected %q)", version, expected)
	}
	ids, format, outcome := providerexec.AntigravityModels(ctx, sel, env)
	t.Logf("agy %s: %d models (%s, %s)", version, len(ids), format, outcome)
	c, spec := newChatTestWithCommand(t, "", "")
	spec.BackendType, spec.ProviderExecutable, spec.Env = antigravityBackendType, bin, env
	spec.ModelID = ""
	for _, id := range ids {
		if strings.HasSuffix(id, "-medium") {
			spec.ModelID = id
			break
		}
	}
	if spec.ModelID == "" {
		t.Fatal("no medium model to verify")
	}
	var session string
	for _, stage := range []string{"launch", "resume"} {
		var h *Handle
		var err error
		if stage == "launch" {
			h, err = c.Start(ctx, spec)
		} else {
			spec.Generation = "g_resume"
			h, err = c.Resume(ctx, spec, session)
		}
		if err != nil {
			t.Fatalf("%s: %v", stage, err)
		}
		as, err := c.lookup(h.AgentID)
		if err != nil {
			t.Fatal(err)
		}
		as.mu.Lock()
		model, level := as.configOptions["model"], as.configOptions["thought_level"]
		as.mu.Unlock()
		if err := c.Stop(ctx, h.AgentID); err != nil {
			t.Fatal(err)
		}
		if h.SessionID == "" || (session != "" && session != h.SessionID) ||
			model != strings.TrimSuffix(spec.ModelID, "-medium") || level != "medium" {
			t.Fatalf("%s: expected same conversation and %s, got %s / %s", stage, spec.ModelID, model, level)
		}
		session = h.SessionID
		t.Logf("%s confirmed %s / %s", stage, model, level)
	}
}
