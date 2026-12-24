package cli

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/AsaphNoam/Chuck/internal/runtime"
)

// provesDashboard: Linux verifies the recorded process before using its record.
const provesDashboard = true

// dashboardClaim is the exclusive right to serve or rebuild one Chuck home. The
// kernel drops it when the process ends, however it ends. The lock file is
// never removed: a second file under the same name would admit a second owner.
type dashboardClaim struct {
	home      string
	lock      *os.File
	route     *os.File
	published *pidInfo
}

func claimPath(home string) string { return filepath.Join(home, "dashboard.lock") }

func claimLock() *unix.Flock_t { return &unix.Flock_t{Type: unix.F_WRLCK, Len: 1} }

// claimDashboard takes the home's claim and settles what an earlier dashboard
// left behind. A record that may still name a running dashboard is refused.
func claimDashboard(home string) (*dashboardClaim, error) {
	// Go opens files close-on-exec, which keeps the claim out of agents.
	f, err := os.OpenFile(claimPath(home), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the dashboard lock: %w", err)
	}
	c := &dashboardClaim{home: home, lock: f}
	if err := unix.FcntlFlock(f.Fd(), unix.F_OFD_SETLK, claimLock()); err != nil {
		f.Close()
		if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EACCES) {
			return nil, errDashboardBusy
		}
		return nil, fmt.Errorf("lock %s: %w; keep the Chuck home on a Linux filesystem", claimPath(home), err)
	}
	held, err := f.Stat()
	onDisk, diskErr := os.Lstat(claimPath(home))
	if err != nil || diskErr != nil || !os.SameFile(held, onDisk) {
		c.release()
		return nil, errDashboardBusy
	}
	info, owner, err := inspectDashboard(home)
	switch owner {
	case ownerUnproved:
		c.release()
		return nil, err
	case ownerLive:
		c.release()
		return nil, unprovedDashboard(home, fmt.Errorf("process %d is running without this home's lock", info.PID))
	case ownerExited:
		if err := removePidfile(home); err != nil {
			c.release()
			return nil, err
		}
	}
	return c, nil
}

// release withdraws the published record, then gives up the claim.
func (c *dashboardClaim) release() {
	c.withdraw()
	_ = c.lock.Close()
}

// dashboardClaimHeld reports whether some process holds the claim. It takes
// nothing, so it cannot make a dashboard that is starting fail.
func dashboardClaimHeld(home string) bool {
	f, err := os.OpenFile(claimPath(home), os.O_RDWR|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	lock := claimLock()
	return unix.FcntlFlock(f.Fd(), unix.F_OFD_GETLK, lock) == nil && lock.Type != unix.F_UNLCK
}

// Byte zero protects the home throughout startup and cleanup. A second
// open file description locks the byte at the published port only while
// serving. Closing it withdraws routing even on a read-only filesystem.
func (c *dashboardClaim) revokeRoute() {
	if c.route != nil {
		_ = c.route.Close()
		c.route = nil
	}
}

func (c *dashboardClaim) ownPidInfo(port int) (pidInfo, error) {
	boot, err := runtime.BootID()
	if err != nil {
		return pidInfo{}, fmt.Errorf("identify this boot: %w", err)
	}
	stat, err := runtime.ReadProcessStat(os.Getpid())
	if err != nil {
		return pidInfo{}, fmt.Errorf("identify this process: %w", err)
	}
	f, err := os.OpenFile(claimPath(c.home), os.O_RDWR|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return pidInfo{}, err
	}
	held, err := c.lock.Stat()
	current, statErr := f.Stat()
	if err != nil || statErr != nil || !os.SameFile(held, current) {
		f.Close()
		return pidInfo{}, errDashboardBusy
	}
	lock := claimLock()
	lock.Start = int64(port)
	if err := unix.FcntlFlock(f.Fd(), unix.F_OFD_SETLK, lock); err != nil {
		f.Close()
		return pidInfo{}, fmt.Errorf("claim dashboard port: %w", err)
	}
	c.route = f
	return pidInfo{PID: os.Getpid(), Port: port, RouteFD: int(f.Fd()), BootID: boot, StartTicks: stat.StartTicks}, nil
}

// A truncated boot ID cannot prove a restart. The kernel writes a UUID
// in lowercase hexadecimal at /proc/sys/kernel/random/boot_id.
var bootIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// F_OFD_GETLK reports no owner PID. Check the kernel's lock entry on
// this process's exact descriptor and the selected home's physical file.
func ownsRoute(home string, info pidInfo) bool {
	if info.RouteFD <= 0 {
		return false
	}
	lock, err := os.Lstat(claimPath(home))
	if err != nil || !lock.Mode().IsRegular() || lock.Sys().(*syscall.Stat_t).Nlink != 1 {
		return false
	}
	held, err := os.Stat(fmt.Sprintf("/proc/%d/fd/%d", info.PID, info.RouteFD))
	if err != nil || !os.SameFile(lock, held) {
		return false
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/fdinfo/%d", info.PID, info.RouteFD))
	if err != nil {
		return false
	}
	port := strconv.Itoa(info.Port)
	for line := range strings.SplitSeq(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) == 9 && f[0] == "lock:" && f[2] == "OFDLCK" && f[4] == "WRITE" && f[7] == port && f[8] == port {
			return true
		}
	}
	return false
}

func classifyRecord(home string, info pidInfo) (dashboardOwner, error) {
	if info.PID <= 0 || info.PID > math.MaxInt32 || info.Port <= 0 || info.Port > 65535 ||
		info.BootID != "" && !bootIDPattern.MatchString(info.BootID) {
		return ownerUnproved, errors.New("the record is damaged")
	}
	gone := func() bool { return errors.Is(syscall.Kill(info.PID, 0), syscall.ESRCH) }
	if gone() {
		return ownerExited, nil
	}
	if info.BootID == "" || info.StartTicks <= 0 {
		return ownerUnproved, fmt.Errorf("process %d is running and the record does not say when its dashboard started", info.PID)
	}
	boot, err := runtime.BootID()
	if err != nil {
		return ownerUnproved, fmt.Errorf("this boot cannot be identified (%w)", err)
	}
	if boot != info.BootID {
		return ownerExited, nil
	}
	stat, err := runtime.ReadProcessStat(info.PID)
	if err != nil {
		if gone() {
			return ownerExited, nil
		}
		return ownerUnproved, fmt.Errorf("process %d cannot be identified (%w)", info.PID, err)
	}
	if stat.Exited || stat.StartTicks != info.StartTicks {
		return ownerExited, nil
	}
	if !ownsRoute(home, info) {
		return ownerUnproved, fmt.Errorf("cannot confirm process %d holds this home's dashboard lock for port %d", info.PID, info.Port)
	}
	return ownerLive, nil
}

// killWait bounds the wait for a killed dashboard to disappear.
const killWait = 5 * time.Second

// stopDashboard ends the home's proven dashboard. The process descriptor is
// opened before the proof, so both signals reach that process or none.
func stopDashboard(home string, timeout time.Duration) error {
	info, ok, err := readPidfile(home)
	if err == nil && !ok {
		if dashboardClaimHeld(home) {
			return errDashboardBusy
		}
		fmt.Println("not running")
		return nil
	}
	pidfd := -1
	if err == nil && info.PID > 0 && info.PID <= math.MaxInt32 {
		fd, openErr := unix.PidfdOpen(info.PID, 0)
		if openErr == nil {
			pidfd = fd
			defer unix.Close(fd)
		} else if !errors.Is(openErr, unix.ESRCH) {
			return unprovedDashboard(home, fmt.Errorf("process %d cannot be held for a safe stop (%w)", info.PID, openErr))
		}
	}
	current, owner, err := inspectDashboard(home)
	switch {
	case owner == ownerUnproved:
		return err
	case owner == ownerNone || current != info:
		return errDashboardChanged
	case owner == ownerExited:
		claim, err := claimDashboard(home) // retires the stale record
		if err != nil {
			return err
		}
		claim.release()
		fmt.Println("not running (removed stale pidfile)")
		return nil
	case pidfd < 0:
		return errDashboardChanged
	}

	if err := signalDashboard(pidfd, info.PID, unix.SIGTERM); err != nil {
		return err
	}
	outcome := "stopped pid=%d\n"
	if !waitPidfd(pidfd, timeout) {
		// The dashboard withdraws its own record while shutting down. Another
		// record means the home moved on without this process.
		if now, ok, err := readPidfile(home); err != nil || ok && now != info {
			return errDashboardChanged
		}
		if err := signalDashboard(pidfd, info.PID, unix.SIGKILL); err != nil {
			return err
		}
		if !waitPidfd(pidfd, killWait) {
			return fmt.Errorf("process %d has not exited; check it before starting another dashboard", info.PID)
		}
		outcome = "killed pid=%d (did not exit gracefully)\n"
	}
	// A replacement may already hold the claim and have retired the record.
	if claim, err := claimDashboard(home); err == nil {
		claim.release()
	}
	fmt.Printf(outcome, info.PID)
	return nil
}

func signalDashboard(pidfd, pid int, sig unix.Signal) error {
	if err := unix.PidfdSendSignal(pidfd, sig, nil, 0); err != nil && !errors.Is(err, unix.ESRCH) {
		return fmt.Errorf("signal process %d: %w", pid, err)
	}
	return nil
}

// waitPidfd reports whether the process ended within timeout.
func waitPidfd(pidfd int, timeout time.Duration) bool {
	for deadline := time.Now().Add(timeout); ; {
		left := max(time.Until(deadline), 0)
		n, err := unix.Poll([]unix.PollFd{{Fd: int32(pidfd), Events: unix.POLLIN}}, int(left.Milliseconds()))
		if n > 0 {
			return true
		}
		if left == 0 || err != nil && !errors.Is(err, unix.EINTR) {
			return false
		}
	}
}
