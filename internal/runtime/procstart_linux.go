package runtime

import (
	"bytes"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// linuxClockTicks is USER_HZ, fixed at 100 on every supported Linux ABI.
const linuxClockTicks = 100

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
	if id == "" {
		return "", errProcessStartUnknown
	}
	return id, nil
}

// ProcessStartTime reports when the live process pid started, so a caller can
// tell a recorded process from a later one that reused its PID (INV §9).
func ProcessStartTime(pid int) (time.Time, error) {
	stat, err := ReadProcessStat(pid)
	if err != nil {
		return time.Time{}, err
	}
	boot, err := linuxBootTime()
	if err != nil {
		return time.Time{}, err
	}
	return boot.Add(time.Duration(stat.StartTicks) * time.Second / linuxClockTicks), nil
}

func linuxBootTime() (time.Time, error) {
	raw, err := os.ReadFile("/proc/stat")
	if err != nil {
		return time.Time{}, err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if v, ok := strings.CutPrefix(line, "btime "); ok {
			sec, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			if err != nil {
				break
			}
			return time.Unix(sec, 0), nil
		}
	}
	return time.Time{}, errProcessStartUnknown
}
