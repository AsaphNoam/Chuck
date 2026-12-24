package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/hostbrowser"
	"github.com/AsaphNoam/Chuck/internal/version"
	"github.com/AsaphNoam/Chuck/internal/wsl"
)

// dashboardReadyTimeout bounds the wait for a newly started dashboard's health
// response; an existing one only needs to answer.
const (
	dashboardReadyTimeout = 20 * time.Second
	dashboardProbeTimeout = 3 * time.Second
)

// newReleaseLaunchCmd is the bootstrap's last step on Ubuntu (TS-06.R43). The
// bootstrap runs it from the version it just activated, so a later update
// cannot change which release starts. Installation has already succeeded:
// every dashboard outcome is reported and none of them is an install failure.
func newReleaseLaunchCmd() *cobra.Command {
	var command string
	cmd := &cobra.Command{
		Use:   "launch",
		Short: "Start the installed dashboard and show how to reach it",
		RunE: func(cmd *cobra.Command, _ []string) error {
			// Only read here. A dashboard from an earlier release may be live, and
			// seeding, model import and hook installation belong to the release
			// that starts: the new process does them itself (INV §15).
			cfgStore, err := config.New()
			if err != nil {
				return err
			}
			cfg, err := cfgStore.ReadConfig()
			if err != nil {
				cfg = config.DefaultConfig()
			}
			launchInstalledDashboard(cmd.Context(), cmd.OutOrStdout(), cfgStore, cfg.Port, command)
			return nil
		},
	}
	cmd.Flags().StringVar(&command, "command", "", "stable Chuck command to show in guidance")
	_ = cmd.MarkFlagRequired("command")
	return cmd
}

func launchInstalledDashboard(ctx context.Context, out io.Writer, cfgStore *config.Store, port int, command string) {
	home := cfgStore.Home()
	quoted := strconv.Quote(command)
	retry := func(reason string) {
		fmt.Fprintf(out, "Chuck is installed, but %s.\nRetry with: %s dashboard start --detach\nLog: %s\n",
			reason, quoted, filepath.Join(home, "dashboard.log"))
	}

	info, owner, err := inspectDashboard(home)
	if err != nil {
		retry("its dashboard was not started: " + err.Error())
		return
	}
	if owner == ownerLive {
		running, err := waitForDashboard(ctx, dashboardTarget{home, info}, "", dashboardProbeTimeout)
		if err != nil {
			retry(fmt.Sprintf("a dashboard is recorded as process %d on port %d and did not answer as Chuck (%v)", info.PID, info.Port, err))
			fmt.Fprintf(out, "If that process is Chuck, stop it first with: %s dashboard stop\n", quoted)
			return
		}
		fmt.Fprintf(out, "A dashboard was already running: Chuck %s on port %d.\n", running, info.Port)
		if running != version.Version {
			start := quoted + " dashboard start --detach"
			if info.Port != port {
				start += " --port " + strconv.Itoa(info.Port)
			}
			fmt.Fprintf(out, "It and its agents stay on that release. When you are ready to use Chuck %s, restart it:\n  %s dashboard stop\n  %s\n",
				version.Version, quoted, start)
		}
		showDashboard(out, info.Port)
		return
	}

	// Without this check another program on the port could answer for a
	// dashboard that is still failing to bind.
	if conn, err := net.DialTimeout("tcp", loopbackAddress(port), time.Second); err == nil {
		conn.Close()
		retry(fmt.Sprintf("the dashboard was not started because another program is using port %d. Add --port with a free port", port))
		return
	}
	err = cfgStore.EnsureLayout() // the log's directory
	var target dashboardTarget
	if err == nil {
		target, err = spawnDashboard(home, port)
	}
	if err != nil {
		retry("the dashboard did not start (" + err.Error() + ")")
		return
	}
	if _, err := waitForDashboard(ctx, target, version.Version, dashboardReadyTimeout); err != nil {
		retry("the dashboard is not confirmed ready (" + err.Error() + ")")
		return
	}
	fmt.Fprintf(out, "The Chuck %s dashboard is running on port %d.\n", version.Version, port)
	showDashboard(out, port)
}

func loopbackAddress(port int) string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) }

// showDashboard opens a confirmed dashboard, or explains how to reach its
// loopback address from the person's own computer. The listener stays local.
func showDashboard(out io.Writer, port int) {
	if showWindowsDashboard(out, port) {
		return
	}
	url := "http://" + loopbackAddress(port) + "/"
	err := hostbrowser.Open(url)
	if err == nil {
		fmt.Fprintf(out, "Opening %s in your browser.\n", url)
		return
	}
	if !errors.Is(err, hostbrowser.ErrNoDesktop) {
		fmt.Fprintf(out, "Could not confirm that a browser opened: %v.\n", err)
	}
	fmt.Fprint(out, reachDashboard(port))
}

// WSLg can supply a display even when the operator wants a Windows browser.
// Only call after confirming the dashboard inside Ubuntu (TS-06.R46).
func showWindowsDashboard(out io.Writer, port int) bool {
	if !wsl.Active() {
		return false
	}
	fmt.Fprintf(out, "Dashboard ready in Ubuntu. Open http://%s/ in your Windows browser.\n"+
		"Run 'chuck dashboard open' in the same distribution to check the address again.\n"+
		"If Windows cannot reach it, check localhost forwarding and Windows port conflicts. "+
		"Use --port with a free port on the next dashboard start.\n", loopbackAddress(port))
	return true
}

func reachDashboard(port int) string {
	addr := loopbackAddress(port)
	return fmt.Sprintf(`Open http://%s/ in a browser on this computer.
From another computer, forward the port over SSH, then open the same address there:
  ssh -N -L %s:%s <user>@<this-host>
`, addr, addr, addr)
}

// waitForDashboard polls Chuck's health response on the actual loopback port
// and returns the version that answered. A live PID is not enough: the port may
// belong to something else, so a redirect, another service or another version
// never counts as ready.
func waitForDashboard(ctx context.Context, target dashboardTarget, want string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client := target.client(2 * time.Second)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for {
		if target.verify() != nil {
			return "", errors.New("its process exited")
		}
		got, err := dashboardHealth(ctx, client, target)
		if err == nil && (want == "" || got == want) {
			return got, nil
		}
		if err == nil {
			err = fmt.Errorf("port %d is served by Chuck %s", target.info.Port, got)
		}
		select {
		case <-ctx.Done():
			return "", err
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func dashboardHealth(ctx context.Context, client *http.Client, target dashboardTarget) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.url("/api/health"), nil)
	if err != nil {
		return "", err
	}
	req.Close = true // each probe asks the port again
	resp, err := client.Do(req)
	if err != nil {
		return "", errors.New("no health response")
	}
	defer resp.Body.Close()
	var health struct {
		Status  string `json:"status"`
		Version string `json:"version"`
	}
	if resp.StatusCode != http.StatusOK ||
		json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&health) != nil ||
		health.Status != "ok" || health.Version == "" {
		return "", errors.New("the port did not answer as Chuck")
	}
	return health.Version, nil
}
