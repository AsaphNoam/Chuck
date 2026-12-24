package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"
)

// dashboardOwner is what the record of a home's dashboard proves (TS-01.R55).
type dashboardOwner int

const (
	ownerNone     dashboardOwner = iota // nothing is recorded
	ownerLive                           // the recorded process is running
	ownerExited                         // the recorded process has ended
	ownerUnproved                       // a process may be running and cannot be identified
)

var (
	// errDashboardChanged refuses a request whose recorded dashboard ended or
	// was replaced before anything was sent to it.
	errDashboardChanged = errors.New("this Chuck home's dashboard stopped or was replaced; nothing was sent to the program now using its port")
	// errDashboardBusy means another process holds this home's dashboard claim.
	errDashboardBusy = errors.New("another dashboard or reindex is starting, running or stopping for this Chuck home; wait a moment, then retry")
)

// unprovedDashboard explains a record that authorizes neither a signal nor a
// replacement.
func unprovedDashboard(home string, reason error) error {
	return fmt.Errorf("cannot verify the dashboard recorded in %s: %w. Check whether that dashboard is still running and close it where it was started, then retry. If none is using this home, see \"Recover a dashboard record\" in Chuck's docs/configuration.md",
		pidfilePath(home), reason)
}

// inspectDashboard reads the home's record and classifies its process. A
// non-nil error always accompanies ownerUnproved and is ready to show.
func inspectDashboard(home string) (pidInfo, dashboardOwner, error) {
	info, ok, err := readPidfile(home)
	if err != nil {
		return pidInfo{}, ownerUnproved, unprovedDashboard(home, fmt.Errorf("the record is unreadable (%w)", err))
	}
	if !ok {
		return pidInfo{}, ownerNone, nil
	}
	owner, reason := classifyRecord(home, info)
	if owner == ownerUnproved {
		return info, owner, unprovedDashboard(home, reason)
	}
	return info, owner, nil
}

// dashboardTarget addresses one recorded dashboard. A cached port alone never
// authorizes a request: its connections prove the owner again.
type dashboardTarget struct {
	home string
	info pidInfo
}

func (t dashboardTarget) url(path string) string {
	return "http://" + loopbackAddress(t.info.Port) + path
}

// verify reports whether the same dashboard still owns the record.
func (t dashboardTarget) verify() error {
	info, owner, err := inspectDashboard(t.home)
	if err != nil || owner != ownerLive || info != t.info {
		return errDashboardChanged
	}
	return nil
}

// client returns the HTTP client for this dashboard. On Linux every connection,
// including a redial, is checked after it opens and before any request byte.
// The owner withdraws its record before it releases the listener, so a record
// still in place then means the connection reached that owner.
func (t dashboardTarget) client(timeout time.Duration) *http.Client {
	if !provesDashboard {
		return &http.Client{Timeout: timeout}
	}
	return &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		// A preflight response can outlive the home's record. Make every
		// subsequent request pass through the post-connect check as well.
		Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			conn, err := (&net.Dialer{}).DialContext(ctx, "tcp4", loopbackAddress(t.info.Port))
			if err != nil {
				return nil, err
			}
			if err := t.verify(); err != nil {
				conn.Close()
				return nil, err
			}
			return conn, nil
		}},
	}
}

// publish records the calling process as the home's dashboard.
func (c *dashboardClaim) publish(port int) error {
	info, err := c.ownPidInfo(port)
	if err != nil {
		return err
	}
	if err := writePidfile(c.home, info); err != nil {
		c.revokeRoute()
		return err
	}
	c.published = &info
	if provesDashboard {
		// The file is synced before rename. Sync the directory entry too
		// before acknowledging startup. Withdraw on failure before the
		// server releases its listener.
		dir, err := os.Open(c.home)
		if err == nil {
			err = dir.Sync()
			_ = dir.Close()
		}
		if err != nil {
			return errors.Join(fmt.Errorf("sync dashboard record directory: %w", err), c.withdraw())
		}
	}
	return nil
}

// Revoke routing even if the record cannot be removed. Retain failed
// withdrawals for a final attempt when releasing the home.
func (c *dashboardClaim) withdraw() error {
	c.revokeRoute()
	if c.published == nil {
		return nil
	}
	current, ok, err := readPidfile(c.home)
	if err == nil && ok && current == *c.published {
		err = removePidfile(c.home)
	}
	if err != nil {
		return fmt.Errorf("withdraw dashboard record: %w", err)
	}
	c.published = nil
	return nil
}
