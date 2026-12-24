package runtime

import (
	"github.com/AsaphNoam/Chuck/internal/state"

	"golang.org/x/sys/unix"
)

// ProcessStartTime reports when the live process pid started, so a caller can
// tell a recorded process from a later one that reused its PID (INV §9).
func ProcessStartTime(pid int) (state.ProcessProof, error) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return state.ProcessProof{}, err
	}
	tv := kp.Proc.P_starttime
	if tv.Sec == 0 {
		return state.ProcessProof{}, errProcessStartUnknown
	}
	return state.ProcessProof{UnixUS: int64(tv.Sec)*1_000_000 + int64(tv.Usec)}, nil
}
