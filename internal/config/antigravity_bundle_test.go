package config

import (
	"bytes"
	"errors"
	"os"
	"testing"
)

func TestReadBackendsLeavesUnsupportedAntigravityCatalogIntact(t *testing.T) {
	store := NewWithHome(t.TempDir())
	data := []byte(`{"version":2,"backends":{"fixture":{"type":"antigravity-acp","name":"Local fixture","default":true,"default_model":"default","models":{"default":{"model":"auto"}},"env":{"CHUCK_ANTIGRAVITY_BUNDLE_SELECTION":"v1:fixture","KEEP":"original"}}}}`)
	if err := os.WriteFile(store.backendsPath(), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReadBackends(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("former bundle catalog: %v", err)
	}
	after, err := os.ReadFile(store.backendsPath())
	if err != nil || !bytes.Equal(after, data) {
		t.Fatalf("former bundle catalog changed: %s, %v", after, err)
	}
}
