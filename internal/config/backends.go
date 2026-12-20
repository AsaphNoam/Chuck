package config

import (
	"fmt"
	"maps"
)

// AntigravityBundleMarker is reserved for the schema-2 storage projection.
const AntigravityBundleMarker = "CHUCK_ANTIGRAVITY_BUNDLE_SELECTION"

// Backends single-file object: backends.json.

// ReadBackends reads and validates backends.json. Returns ErrNotFound if absent
// and ErrCorrupt if it cannot be parsed or is structurally incomplete; callers
// (handlers, dashboard start) fall back to defaults.
func (s *Store) ReadBackends() (BackendsConfig, error) {
	var b BackendsConfig
	path := s.backendsPath()
	if err := readJSON(path, &b); err != nil {
		return b, err
	}
	// A missing `backends` field decodes to nil, which is distinct from an
	// intentionally empty map. Treat it as corrupt rather than serializing it as
	// JSON null for the UI to iterate (INV §11).
	if b.Backends == nil {
		return b, fmt.Errorf("%s: %w: missing backends collection", path, ErrCorrupt)
	}
	dropRemovedBackends(&b)
	for id, row := range b.Backends {
		if row.Type == "antigravity-acp" {
			marker, exists := row.Env[AntigravityBundleMarker]
			if exists || row.ProviderMode == ProviderModeBundled {
				row.ProviderMode = ProviderModeBundled
				if marker != "v1:"+id {
					row.antigravityBundleMarker = &marker
				}
			}
		}
		b.Backends[id] = cleanBackendEnv(row)
	}
	if err := ValidateBackendsConfig(&b); err != nil {
		return b, fmt.Errorf("%s: %w: %v", path, ErrCorrupt, err)
	}
	return b, nil
}

// removedBackendType is the type of a stored row Chuck no longer runs. v0.27.0
// and earlier seeded an OpenHands row into every catalog, used or not.
const removedBackendType = "openhands-acp"

// dropRemovedBackends ignores rows of the removed OpenHands type so a stored
// catalog keeps its supported backends instead of being rejected as corrupt
// and replaced by defaults (FS-09.R86). The next catalog write omits them;
// other unknown types still fail validation. Validation then promotes a new
// default if the dropped row held it (R3).
func dropRemovedBackends(b *BackendsConfig) {
	for id, bk := range b.Backends {
		if bk.Type == removedBackendType {
			delete(b.Backends, id)
		}
	}
}

// WriteBackends atomically writes backends.json.
func (s *Store) WriteBackends(b BackendsConfig) error {
	return writeJSONAtomicSynced(s.backendsPath(), b.StorageProjection())
}

func withoutBundleMarker(env map[string]string) map[string]string {
	if _, exists := env[AntigravityBundleMarker]; !exists {
		return env
	}
	env = maps.Clone(env)
	delete(env, AntigravityBundleMarker)
	return env
}

func cleanBackendEnv(row Backend) Backend {
	row.Env = withoutBundleMarker(row.Env)
	for id, model := range row.Models {
		if _, exists := model.Env[AntigravityBundleMarker]; !exists {
			continue
		}
		row.Models = maps.Clone(row.Models)
		model.Env = withoutBundleMarker(model.Env)
		row.Models[id] = model
	}
	return row
}

// StorageProjection is also the complete revision checked by catalog writers.
func (b BackendsConfig) StorageProjection() BackendsConfig {
	b.Backends = maps.Clone(b.Backends)
	for id, row := range b.Backends {
		row = cleanBackendEnv(row)
		if row.Type == "antigravity-acp" && row.ProviderMode == ProviderModeBundled {
			row.ProviderMode = ""
			row.Env = maps.Clone(row.Env)
			if row.Env == nil {
				row.Env = make(map[string]string)
			}
			marker := "v1:" + id
			if row.antigravityBundleMarker != nil {
				marker = *row.antigravityBundleMarker
			}
			row.Env[AntigravityBundleMarker] = marker
		}
		b.Backends[id] = row
	}
	return b
}

// RetainAntigravitySelections merges a Settings replacement with the
// catalog it was based on, after its revision check under the catalog lock.
func (b *BackendsConfig) RetainAntigravitySelections(previous BackendsConfig) {
	for id, row := range b.Backends {
		old := previous.Backends[id]
		if row.Type == "antigravity-acp" && old.Type == row.Type {
			if row.ProviderMode == "" {
				row.ProviderMode = old.ProviderMode
			}
			if row.ProviderMode == ProviderModeBundled {
				row.antigravityBundleMarker = old.antigravityBundleMarker
			}
		}
		b.Backends[id] = cleanBackendEnv(row)
	}
}
