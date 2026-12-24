//go:build !linux

package cli

import (
	"fmt"
	"os"
	"syscall"
	"time"
)

// provesDashboard: outside Linux the released PID-and-port record stands.
const provesDashboard = false

// dashboardClaim only tracks the published record here.
type dashboardClaim struct {
	home      string
	published *pidInfo
}

func claimDashboard(home string) (*dashboardClaim, error) { return &dashboardClaim{home: home}, nil }

func (c *dashboardClaim) release() { c.withdraw() }

func dashboardClaimHeld(string) bool { return false }

func (c *dashboardClaim) revokeRoute() {}

func (c *dashboardClaim) ownPidInfo(port int) (pidInfo, error) {
	return pidInfo{PID: os.Getpid(), Port: port}, nil
}

func classifyRecord(_ string, info pidInfo) (dashboardOwner, error) {
	if processAlive(info.PID) {
		return ownerLive, nil
	}
	return ownerExited, nil
}

func stopDashboard(home string, timeout time.Duration) error {
	info, ok, err := readPidfile(home)
	if err != nil {
		return err
	}
	if !ok {
		fmt.Println("not running")
		return nil
	}
	if !processAlive(info.PID) {
		_ = removePidfile(home)
		fmt.Println("not running (removed stale pidfile)")
		return nil
	}

	// Graceful SIGTERM, then poll, then SIGKILL fallback.
	_ = syscall.Kill(info.PID, syscall.SIGTERM)
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !processAlive(info.PID) {
			_ = removePidfile(home)
			fmt.Printf("stopped pid=%d\n", info.PID)
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = syscall.Kill(info.PID, syscall.SIGKILL)
	_ = removePidfile(home)
	fmt.Printf("killed pid=%d (did not exit gracefully)\n", info.PID)
	return nil
}
