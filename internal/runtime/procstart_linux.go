package runtime

import (
	"bytes"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// ProcessStat is a live process's kernel identity within one boot.
type ProcessStat struct {
	// StartTicks counts clock ticks from boot to the process's start. Unlike a
	// wall-clock birth, it does not move when the computer's clock is corrected.
	StartTicks int64
	// Exited marks a process that ended and only waits to be reaped.
	Exited bool
}

// ReadProcessStat reads pid's identity from the kernel.
func ReadProcessStat(pid int) (ProcessStat, error) {
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return ProcessStat{}, err
	}
	// Fields after the parenthesized command name; starttime is field 22.
	end := bytes.LastIndexByte(stat, ')')
	if end < 0 {
		return ProcessStat{}, errProcessStartUnknown
	}
	fields := strings.Fields(string(stat[end+1:]))
	if len(fields) < 20 {
		return ProcessStat{}, errProcessStartUnknown
	}
	ticks, err := strconv.ParseInt(fields[19], 10, 64)
	if err != nil {
		return ProcessStat{}, errProcessStartUnknown
	}
	return ProcessStat{StartTicks: ticks, Exited: fields[0] == "Z" || fields[0] == "X"}, nil
}

// BootID names the running kernel's boot, which scopes StartTicks.
func BootID() (string, error) {
	raw, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(raw))
	if !ValidBootID(id) {
		return "", errProcessStartUnknown
	}
	return id, nil
}

// ProcessStartTime uses the same kernel evidence as the dashboard owner.
// A WSL clock correction can change /proc/stat btime during a single boot.
func ProcessStartTime(pid int) (state.ProcessProof, error) {
	stat, err := ReadProcessStat(pid)
	if err != nil {
		return state.ProcessProof{}, err
	}
	if stat.StartTicks <= 0 {
		return state.ProcessProof{}, errProcessStartUnknown
	}
	boot, err := BootID()
	if err != nil {
		return state.ProcessProof{}, err
	}
	return state.ProcessProof{BootID: boot, StartTicks: stat.StartTicks}, nil
}
