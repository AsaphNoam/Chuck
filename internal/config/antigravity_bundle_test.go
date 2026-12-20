package config

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestAntigravitySelectionStorageCompatibility(t *testing.T) {
	store := NewWithHome(t.TempDir())
	catalog := DefaultBackends()
	row := Backend{Type: "antigravity-acp", Name: "Local fixture", ProviderMode: "bundled",
		DefaultModel: "default", Models: map[string]Model{"default": {Model: "auto"}},
		Env: map[string]string{"KEEP": "original"}}
	catalog.Backends["fixture"] = row
	if err := store.WriteBackends(catalog); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(store.backendsPath())
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	var rows map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw["backends"], &rows); err != nil {
		t.Fatal(err)
	}
	if got := string(rows["fixture"]); strings.Contains(got, "provider_mode") || !strings.Contains(got, `"CHUCK_ANTIGRAVITY_BUNDLE_SELECTION": "v1:fixture"`) {
		t.Fatalf("predecessor-facing row: %s", got)
	}
	// A predecessor save keeps the marker through an unrelated edit. A
	// copied marker on a different ID must give repair without enabling it.
	edited := strings.Replace(string(data), `"KEEP": "original"`, `"KEEP": "edited"`, 1)
	edited = strings.Replace(edited, "v1:fixture", "v1:different", 1)
	if err := os.WriteFile(store.backendsPath(), []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	saved, err := store.ReadBackends()
	if err != nil {
		t.Fatal(err)
	}
	got := saved.Backends["fixture"]
	if got.ProviderMode != "bundled" || !got.InvalidAntigravityBundleSelection() ||
		got.Env["KEEP"] != "edited" || got.Env[AntigravityBundleMarker] != "" {
		t.Fatalf("decoded row: %+v", got)
	}
	row.ProviderMode = ""
	catalog.Backends["fixture"] = row
	catalog.RetainAntigravitySelections(saved)
	if !catalog.Backends["fixture"].InvalidAntigravityBundleSelection() {
		t.Fatal("omission discarded repair state")
	}
	row.ProviderMode = "installed"
	catalog.Backends["fixture"] = row
	catalog.RetainAntigravitySelections(saved)
	if err := store.WriteBackends(catalog); err != nil {
		t.Fatal(err)
	}
	saved, err = store.ReadBackends()
	if err != nil || saved.Backends["fixture"].EffectiveProviderMode() != "installed" ||
		saved.Backends["fixture"].InvalidAntigravityBundleSelection() {
		t.Fatalf("explicit Installed did not clear marker: %v %+v", err, saved.Backends["fixture"])
	}
}
