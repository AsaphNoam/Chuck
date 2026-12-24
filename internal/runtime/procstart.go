package runtime

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"syscall"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

var errProcessStartUnknown = errors.New("runtime: process start time unavailable")

// ErrProcessUnverified marks a live PID whose identity as the recorded owned
// process cannot be proved, so no destructive action may target it (FS-01.R54).
var ErrProcessUnverified = errors.New("runtime: process identity is unverifiable")

// ProcessUnverifiedError is the actionable refusal for an unproved live PID.
type ProcessUnverifiedError struct {
	PID int
	// Leaderless: the recorded leader is gone but its group still has members.
	Leaderless bool
	// StopStarted means a signal was delivered before proof became unavailable.
	StopStarted bool
}

func (e *ProcessUnverifiedError) Error() string {
	if e.Leaderless {
		return fmt.Sprintf("process group %d lost its leader but still has running members that cannot be verified as this agent's; stop them manually (kill -- -%d), then retry", e.PID, e.PID)
	}
	return fmt.Sprintf("process %d is still running but cannot be verified as this agent's; stop it manually, then retry", e.PID)
}

func (e *ProcessUnverifiedError) Unwrap() error { return ErrProcessUnverified }

// ProcessStopRefused reports an ownership refusal before any Stop signal.
func ProcessStopRefused(err error) bool {
	var refusal *ProcessUnverifiedError
	return errors.As(err, &refusal) && !refusal.StopStarted
}

// ProcessState classifies a recorded owned process against the live OS.
type ProcessState int

const (
	// ProcessExited: no live process carries the recorded identity.
	ProcessExited ProcessState = iota
	// ProcessOwned: the recorded group leader is alive with its exact birth.
	ProcessOwned
	// ProcessUnverified: a live PID whose identity cannot be proved (unknown
	// legacy proof or unreadable birth). It is retained, never signaled.
	ProcessUnverified
)

// ClassifyProcess compares a recorded leader PID and kernel birth with the
// live process table (TS-02.R54, INV §9). Proof formats must agree before a
// mismatch can establish PID reuse. Legacy Linux wall times prove neither.
func ClassifyProcess(pid int, birth state.ProcessProof) ProcessState {
	if !PidAlive(pid) {
		return ProcessExited
	}
	if birth.IsZero() {
		return ProcessUnverified
	}
	started, err := ProcessStartTime(pid)
	if err != nil {
		// A child can be reaped between the liveness and birth reads.
		if !PidAlive(pid) {
			return ProcessExited
		}
		return ProcessUnverified
	}
	return compareProcessProof(started, birth)
}

// A truncated boot ID cannot prove a restart. The kernel writes a UUID
// in lowercase hexadecimal at /proc/sys/kernel/random/boot_id.
var bootIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// ValidBootID accepts only a complete kernel boot identifier.
func ValidBootID(id string) bool { return bootIDPattern.MatchString(id) }

func compareProcessProof(live, recorded state.ProcessProof) ProcessState {
	if live.BootID != "" {
		if !ValidBootID(recorded.BootID) || recorded.StartTicks <= 0 || recorded.UnixUS != 0 {
			return ProcessUnverified
		}
	} else if recorded.UnixUS <= 0 || recorded.BootID != "" || recorded.StartTicks != 0 {
		return ProcessUnverified
	}
	if live != recorded {
		return ProcessExited
	}
	return ProcessOwned
}

// LeaderlessGroup reports that the recorded leader PID is gone while a process
// group with that ID still has members. Their continuity with the recorded
// group cannot be proved once the leader is gone, so callers retain the record
// and refuse cleanup rather than signal a possibly reused group (FS-01.R54).
func LeaderlessGroup(pid int) bool {
	if pid <= 0 || PidAlive(pid) {
		return false
	}
	err := syscall.Kill(-pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// ProcessBirth captures a freshly spawned child's kernel birth while the
// caller still holds it unreaped, so the PID cannot have been reused. Zero
// means the platform cannot report it, which later refuses destruction.
func ProcessBirth(pid int) state.ProcessProof {
	if pid <= 0 {
		return state.ProcessProof{}
	}
	t, err := ProcessStartTime(pid)
	if err != nil {
		return state.ProcessProof{}
	}
	return t
}

// groupDrainBound limits the wait for a leaderless group's members to vanish
// after the final SIGKILL, and an owned command's wait for its inherited
// output pipes after termination (TS-12.R11).
const groupDrainBound = time.Second

// StopGrace is how long an agent receives to exit after SIGTERM.
const StopGrace = 5 * time.Second

// stopAndReap sends TERM, waits for the leader, and sweeps the owned group.
// A recorded process supplies a signal function that rechecks its ownership.
func stopAndReap(pid int, grace time.Duration, signal func(syscall.Signal) error, wait func(time.Duration) bool) error {
	if err := signal(syscall.SIGTERM); err != nil {
		return err
	}
	if !wait(grace) {
		if err := signal(syscall.SIGKILL); err != nil {
			return err
		}
		wait(groupDrainBound)
	}
	if PidAlive(pid) {
		// The leader has not exited, or its PID now names a later process.
		return nil
	}
	// A group ID is not reassigned while any member remains. Sweep descendants
	// even when TERM was sufficient to stop the leader.
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	for end := time.Now().Add(groupDrainBound); time.Now().Before(end) && LeaderlessGroup(pid); {
		time.Sleep(20 * time.Millisecond)
	}
	return nil
}

// ContainCommand gives an exec.CommandContext child a dedicated process group
// whose whole membership is SIGKILLed when the context ends, and bounds the
// wait for output pipes held open by descendants (TS-01.R41, TS-12.R11). The
// unreaped leader's PID names the group, so the signal cannot reach a reused PID.
func ContainCommand(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	cmd.Cancel = func() error {
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			return err
		}
		return os.ErrProcessDone
	}
	cmd.WaitDelay = groupDrainBound
}

// StopRecordedProcess ends a recorded owned process group whose leader this
// server does not hold (FS-01.R21/R54). Identity is re-proved immediately
// before each signal; there is no atomic identity-and-signal primitive on
// Darwin. It returns nil once the leader is gone and the dedicated group has
// been swept, and a ProcessUnverifiedError without signaling an unproved PID
// or a group whose leader was already gone before this call.
func StopRecordedProcess(pid int, birth state.ProcessProof, grace time.Duration) error {
	switch ClassifyProcess(pid, birth) {
	case ProcessExited:
		if LeaderlessGroup(pid) {
			return &ProcessUnverifiedError{PID: pid, Leaderless: true}
		}
		return nil
	case ProcessUnverified:
		return &ProcessUnverifiedError{PID: pid}
	}
	stopStarted := false
	return stopAndReap(pid, grace, func(sig syscall.Signal) error {
		switch ClassifyProcess(pid, birth) {
		case ProcessOwned:
			if syscall.Kill(-pid, sig) == nil {
				stopStarted = true
			}
		case ProcessUnverified:
			return &ProcessUnverifiedError{PID: pid, StopStarted: stopStarted}
		}
		return nil
	}, func(bound time.Duration) bool {
		for deadline := time.Now().Add(bound); time.Now().Before(deadline) && ClassifyProcess(pid, birth) == ProcessOwned; {
			time.Sleep(50 * time.Millisecond)
		}
		return ClassifyProcess(pid, birth) == ProcessExited
	})
}
