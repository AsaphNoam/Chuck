package config

import "fmt"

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
	return writeJSONAtomic(s.backendsPath(), b)
}
