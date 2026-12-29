package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strconv"
)

// QuotaSelectionKey fingerprints a check selection so a later continuation
// can prove it still targets the quota that was checked.
func QuotaSelectionKey(spec QuotaCheckSpec) string {
	env := append([]string(nil), spec.Env...)
	sort.Strings(env)
	h := sha256.New()
	for _, part := range append([]string{spec.BackendType, spec.ModelID, spec.Effort, strconv.FormatBool(spec.Fast), spec.SourceCwd, spec.Routing}, env...) {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}
