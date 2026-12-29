package followups

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

func PayloadHash(v any) string {
	raw, _ := json.Marshal(v)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

type Validation struct{ Message string }

func (e Validation) Error() string { return e.Message }

func Invalid(format string, args ...any) error {
	return Validation{fmt.Sprintf(format, args...)}
}
