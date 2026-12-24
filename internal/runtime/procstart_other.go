//go:build !darwin && !linux

package runtime

import "github.com/AsaphNoam/Chuck/internal/state"

// ProcessStartTime is unavailable here, so callers treat identity as
// unverifiable and refuse destructive action (INV §9).
func ProcessStartTime(int) (state.ProcessProof, error) {
	return state.ProcessProof{}, errProcessStartUnknown
}
