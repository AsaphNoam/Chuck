package runtime

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// TS-02.R54: wall time cannot identify a live Linux process after WSL sleep.
func TestLinuxAgentBirthUsesKernelBootAndTicks(t *testing.T) {
	cmd, _ := spawnGroup(t, "exec sleep 30")
	pid := cmd.Process.Pid
	raw, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		t.Fatal(err)
	}
	stat, err := ReadProcessStat(pid)
	if err != nil {
		t.Fatal(err)
	}
	want := state.ProcessProof{BootID: strings.TrimSpace(string(raw)), StartTicks: stat.StartTicks}
	if got := ProcessBirth(pid); got != want || ClassifyProcess(pid, got) != ProcessOwned {
		t.Fatalf("birth %+v, want %+v", got, want)
	}
	legacy := state.ProcessProof{UnixUS: time.Now().Add(-time.Second).UnixMicro()}
	if err := StopRecordedProcess(pid, legacy, time.Millisecond); !errors.Is(err, ErrProcessUnverified) || !PidAlive(pid) {
		t.Fatalf("legacy proof should retain the live group: %v", err)
	}
	if err := StopRecordedProcess(pid, want, time.Second); err != nil || PidAlive(pid) {
		t.Fatalf("verified stop: %v", err)
	}
}
