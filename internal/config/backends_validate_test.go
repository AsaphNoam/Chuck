package config

import "testing"

func baseBackends() BackendsConfig {
	return BackendsConfig{
		Version: 2,
		Backends: map[string]Backend{
			"claude": {
				Name:         "Claude",
				Type:         "claude-acp",
				Default:      true,
				DefaultModel: "default",
				Models: map[string]Model{
					"default": {Name: "Default", Model: "claude-sonnet-4-6"},
				},
			},
		},
	}
}

// FS-09.A1: valid backend catalogs are accepted without losing their type/model union.
func TestValidateBackendsConfig_Valid(t *testing.T) {
	b := baseBackends()
	if ve := ValidateBackendsConfig(&b); ve != nil {
		t.Errorf("valid config failed: %v", ve.Errors)
	}
}

func TestValidateBackendsConfig_UnsupportedVersion(t *testing.T) {
	b := baseBackends()
	b.Version = 1
	ve := ValidateBackendsConfig(&b)
	if ve == nil {
		t.Fatal("expected error")
	}
	if !backendsHasCode(ve, "unsupported_version") {
		t.Errorf("expected unsupported_version, got %v", ve.Errors)
	}
}

func TestValidateBackendsConfig_AutoPromoteDefaultBackend(t *testing.T) {
	b := BackendsConfig{
		Version: 2,
		Backends: map[string]Backend{
			"claude": {
				Name:         "Claude",
				Type:         "claude-acp",
				Default:      false, // no default set
				DefaultModel: "default",
				Models: map[string]Model{
					"default": {Name: "D", Model: "m"},
				},
			},
		},
	}
	if ve := ValidateBackendsConfig(&b); ve != nil {
		t.Fatalf("auto-promote failed: %v", ve.Errors)
	}
	if !b.Backends["claude"].Default {
		t.Error("expected claude to be auto-promoted to default")
	}
}

func TestValidateBackendsConfig_MultipleDefaultBackends(t *testing.T) {
	b := BackendsConfig{
		Version: 2,
		Backends: map[string]Backend{
			"a": {Type: "claude-acp", Default: true, DefaultModel: "m", Models: map[string]Model{"m": {Model: "x"}}},
			"b": {Type: "codex-acp", Default: true, DefaultModel: "m", Models: map[string]Model{"m": {Model: "x"}}},
		},
	}
	ve := ValidateBackendsConfig(&b)
	if ve == nil {
		t.Fatal("expected error")
	}
	if !backendsHasCode(ve, "multiple_default_backends") {
		t.Errorf("expected multiple_default_backends, got %v", ve.Errors)
	}
}

func TestValidateBackendsConfig_UnknownDefaultModel(t *testing.T) {
	b := BackendsConfig{
		Version: 2,
		Backends: map[string]Backend{
			"claude": {
				Type:         "claude-acp",
				Default:      true,
				DefaultModel: "nonexistent",
				Models:       map[string]Model{"default": {Model: "m"}},
			},
		},
	}
	ve := ValidateBackendsConfig(&b)
	if ve == nil {
		t.Fatal("expected error")
	}
	if !backendsHasCode(ve, "unknown_default_model") {
		t.Errorf("expected unknown_default_model, got %v", ve.Errors)
	}
}

func TestValidateBackendsConfig_AutoPromoteDefaultModel(t *testing.T) {
	b := BackendsConfig{
		Version: 2,
		Backends: map[string]Backend{
			"claude": {
				Type:         "claude-acp",
				Default:      true,
				DefaultModel: "", // missing
				Models:       map[string]Model{"alpha": {Model: "m"}, "beta": {Model: "n"}},
			},
		},
	}
	if ve := ValidateBackendsConfig(&b); ve != nil {
		t.Fatalf("auto-promote default model failed: %v", ve.Errors)
	}
	// Should be promoted to lexicographically first: "alpha"
	if b.Backends["claude"].DefaultModel != "alpha" {
		t.Errorf("DefaultModel = %q, want alpha", b.Backends["claude"].DefaultModel)
	}
}

func TestValidateBackendsConfig_BackendWithoutModels(t *testing.T) {
	b := BackendsConfig{
		Version: 2,
		Backends: map[string]Backend{
			"claude": {Type: "claude-acp", Default: true, Models: map[string]Model{}},
		},
	}
	ve := ValidateBackendsConfig(&b)
	if ve == nil {
		t.Fatal("expected error")
	}
	if !backendsHasCode(ve, "backend_without_models") {
		t.Errorf("expected backend_without_models, got %v", ve.Errors)
	}
}

func TestValidateBackendsConfig_UnknownBackendType(t *testing.T) {
	// The removed OpenHands type takes the ordinary unknown-type path (FS-09.R86).
	for _, typ := range []string{"openai-direct", "openhands-acp"} {
		b := BackendsConfig{
			Version: 2,
			Backends: map[string]Backend{
				"x": {Type: typ, Default: true, DefaultModel: "m", Models: map[string]Model{"m": {Model: "gpt"}}},
			},
		}
		ve := ValidateBackendsConfig(&b)
		if ve == nil {
			t.Fatalf("%s: expected error", typ)
		}
		if !backendsHasCode(ve, "unknown_backend_type") {
			t.Errorf("%s: expected unknown_backend_type, got %v", typ, ve.Errors)
		}
	}
}

func TestValidateBackendsConfig_NewBackendTypesAccepted(t *testing.T) {
	// The Phase 7 backend is part of the type union; a document using it must
	// validate (so a seeded opencode survives a Settings save).
	for _, typ := range []string{"opencode-acp"} {
		b := BackendsConfig{
			Version: 2,
			Backends: map[string]Backend{
				"x": {Type: typ, Default: true, DefaultModel: "m", Models: map[string]Model{"m": {Model: "prov/model"}}},
			},
		}
		if ve := ValidateBackendsConfig(&b); ve != nil {
			t.Fatalf("%s should validate, got %v", typ, ve.Errors)
		}
	}
}

func TestValidateBackendsConfig_EmptyModelField(t *testing.T) {
	b := BackendsConfig{
		Version: 2,
		Backends: map[string]Backend{
			"claude": {
				Type:         "claude-acp",
				Default:      true,
				DefaultModel: "default",
				Models:       map[string]Model{"default": {Name: "X", Model: ""}}, // empty model field
			},
		},
	}
	ve := ValidateBackendsConfig(&b)
	if ve == nil {
		t.Fatal("expected error")
	}
	if !backendsHasCode(ve, "required") {
		t.Errorf("expected required, got %v", ve.Errors)
	}
}

func TestValidateBackendsConfig_Efforts(t *testing.T) {
	b := baseBackends()
	bk := b.Backends["claude"]
	m := bk.Models["default"]
	m.Efforts = []string{"low", "high"}
	m.DefaultEffort = "high"
	bk.Models["default"] = m
	b.Backends["claude"] = bk
	if got := ValidateBackendsConfig(&b); got != nil {
		t.Fatalf("valid effort capability rejected: %v", got.Errors)
	}
	if err := ValidateModelEffort(bk, m, "low"); err != nil {
		t.Fatalf("declared effort rejected: %v", err)
	}
	if err := ValidateModelEffort(bk, m, "max"); err == nil {
		t.Fatal("undeclared effort was accepted")
	}
}

func TestValidateModelEffortUsesAdapterDelivery(t *testing.T) {
	for _, tt := range []struct {
		backendType string
		allowed     bool
	}{
		{backendType: "claude-acp", allowed: true},
		{backendType: "codex-acp", allowed: true},
		{backendType: "opencode-acp", allowed: false},
	} {
		t.Run(tt.backendType, func(t *testing.T) {
			err := ValidateModelEffort(Backend{Type: tt.backendType}, Model{Efforts: []string{"high"}}, "high")
			if (err == nil) != tt.allowed {
				t.Fatalf("ValidateModelEffort(%q) error = %v, allowed = %v", tt.backendType, err, tt.allowed)
			}
		})
	}
}

func TestValidateModelFastUsesCatalogAndAdapterCapability(t *testing.T) {
	capable := Model{Model: "gpt-5", Fast: true}
	if err := ValidateModelFast(Backend{Type: "codex-acp"}, capable, true); err != nil {
		t.Fatalf("declared Codex fast capability rejected: %v", err)
	}
	if err := ValidateModelFast(Backend{Type: "opencode-acp"}, capable, true); err == nil {
		t.Fatal("unsupported OpenCode fast capability was accepted")
	}
	if err := ValidateModelFast(Backend{Type: "codex-acp"}, Model{Model: "gpt-5"}, true); err == nil {
		t.Fatal("undeclared model fast capability was accepted")
	}
	if err := ValidateModelFast(Backend{Type: "claude-acp"}, Model{}, false); err != nil {
		t.Fatalf("disabled fast mode should not require capability: %v", err)
	}
}

func TestValidateBackendsConfig_RejectsInvalidEffortDeclarations(t *testing.T) {
	tests := []struct {
		name  string
		model Model
	}{
		{"blank", Model{Model: "claude", Efforts: []string{""}}},
		{"duplicate", Model{Model: "claude", Efforts: []string{"low", "low"}}},
		{"bad default", Model{Model: "claude", Efforts: []string{"low"}, DefaultEffort: "high"}},
		{"default without levels", Model{Model: "claude", DefaultEffort: "high"}},
		{"suffix", Model{Model: "claude[high]"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := baseBackends()
			bk := b.Backends["claude"]
			bk.Models["default"] = tt.model
			b.Backends["claude"] = bk
			if got := ValidateBackendsConfig(&b); got == nil {
				t.Fatal("invalid effort declaration was accepted")
			}
		})
	}
}

func backendsHasCode(ve *ValidationErrors, code string) bool {
	for _, e := range ve.Errors {
		if e.Code == code {
			return true
		}
	}
	return false
}

// TS-04.R148 accepts old installed selections and rejects a bundle request.
func TestValidateBackendsConfig_ProviderMode(t *testing.T) {
	for _, tc := range []struct {
		typ, mode, code string
	}{
		{"claude-acp", "", ""},
		{"claude-acp", "installed", ""},
		{"claude-acp", "bundled", "unsupported"},
		{"codex-acp", "bundled", "unsupported"},
		{"antigravity-acp", "bundled", "unsupported"},
		{"opencode-acp", "installed", ""},
		{"opencode-acp", "bundled", "unsupported"},
		{"claude-acp", "local", "invalid"},
	} {
		b := baseBackends()
		bk := b.Backends["claude"]
		bk.Type, bk.ProviderMode = tc.typ, tc.mode
		b.Backends["claude"] = bk
		ve := ValidateBackendsConfig(&b)
		if tc.code == "" {
			if ve != nil {
				t.Errorf("%s/%q rejected: %v", tc.typ, tc.mode, ve.Errors)
			}
			if b.Backends["claude"].ProviderMode != "" {
				t.Errorf("%s/%q retained its source selector", tc.typ, tc.mode)
			}
			continue
		}
		if ve == nil || !backendsHasCode(ve, tc.code) {
			t.Errorf("%s/%q: want %s, got %v", tc.typ, tc.mode, tc.code, ve)
		}
	}
	if (Backend{}).EffectiveProviderMode() != ProviderModeInstalled {
		t.Fatal("omitted mode must mean installed")
	}
}
