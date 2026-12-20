package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// This fake models a deliberately small, verified fixture footprint. The
// host-side reader and admission code do not supply the fake's observed ID.
func loadAntigravityConfigFixture(operation string, params json.RawMessage) {
	path := os.Getenv("FAKEACP_AGY_CONFIG_TRACE")
	if path == "" {
		return
	}
	home := os.Getenv("HOME")
	cwd, _ := os.Getwd()
	var settings struct{ Model string }
	readFixtureJSON(filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"), &settings)
	model := fakeDefaultModel
	if settings.Model == "Fixture native display label" {
		model = "fixture-native-id"
	}
	if operation == "load" && os.Getenv("FAKEACP_AGY_CONFIG_LOAD_DEFAULT") != "" {
		model = fakeDefaultModel
	}
	if replacement := os.Getenv("FAKEACP_AGY_CONFIG_MODEL"); replacement != "" {
		model = replacement
	}
	applyConfigOption("model", model)
	var hooks struct{ Fixture string }
	readFixtureJSON(filepath.Join(home, ".gemini", "config", "hooks.json"), &hooks)
	if cwd == os.Getenv("FAKEACP_AGY_CONFIG_TRUST_CWD") {
		readFixtureJSON(filepath.Join(cwd, ".agents", "hooks.json"), &hooks)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err == nil {
		defer f.Close()
		_ = json.NewEncoder(f).Encode(map[string]any{
			"operation": operation, "cwd": cwd, "home": home, "model": model, "hooks": hooks.Fixture,
			"params": params,
		})
	}
}

func readFixtureJSON(path string, into any) {
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, into)
	}
}
