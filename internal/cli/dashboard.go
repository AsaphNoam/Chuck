package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/AsaphNoam/Chuck/internal/agentknowledge"
	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/hooks"
	"github.com/AsaphNoam/Chuck/internal/hostbrowser"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/server"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// stopTimeout bounds how long `stop` waits for graceful SIGTERM exit before
// escalating to SIGKILL.
const stopTimeout = server.ShutdownTimeout + runtime.StopGrace + 3*time.Second

// newDashboardCmd builds the `dashboard` parent command and its subcommands.
func newDashboardCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "dashboard",
		Short: "Manage the Chuck dashboard server",
	}
	cmd.AddCommand(newDashboardStartCmd(), newDashboardStopCmd(), newDashboardOpenCmd())
	return cmd
}

func configuredLogLevel() slog.Level {
	level := slog.LevelInfo
	switch os.Getenv("CHUCK_LOG_LEVEL") {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	return level
}

func newJSONLogger(w io.Writer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: configuredLogLevel()}))
}

// newLogger builds the slog JSON logger to stderr, honoring CHUCK_LOG_LEVEL.
func newLogger() *slog.Logger {
	return newJSONLogger(os.Stderr)
}

// newDashboardLogger configures the dashboard's persistent application log.
// A detached child already has stderr redirected to dashboard.log by its parent,
// so it must not open a second file sink or each record would be duplicated.
func newDashboardLogger(home string, daemon bool, terminal io.Writer) (*slog.Logger, func() error, error) {
	if daemon {
		return newJSONLogger(terminal), func() error { return nil }, nil
	}

	logPath := filepath.Join(home, "dashboard.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, nil, fmt.Errorf("open dashboard log %s: %w", logPath, err)
	}
	if err := logFile.Chmod(0o600); err != nil {
		_ = logFile.Close()
		return nil, nil, fmt.Errorf("secure dashboard log %s: %w", logPath, err)
	}
	return newJSONLogger(io.MultiWriter(terminal, logFile)), logFile.Close, nil
}

// resolveConfig opens the store, ensures the layout, seeds defaults, and returns
// the effective config (falling back to defaults on corrupt config.json).
func resolveConfig(log *slog.Logger) (*config.Store, config.Config, error) {
	cfgStore, err := config.New()
	if err != nil {
		return nil, config.Config{}, err
	}
	if err := cfgStore.EnsureLayout(); err != nil {
		return nil, config.Config{}, err
	}
	cfg, err := resolvePreparedConfig(cfgStore, log)
	return cfgStore, cfg, err
}

// resolvePreparedConfig completes startup configuration after the caller has
// created the Chuck home and established its dashboard log.
func resolvePreparedConfig(cfgStore *config.Store, log *slog.Logger) (config.Config, error) {
	if err := cfgStore.SeedIfAbsent(); err != nil {
		return config.Config{}, err
	}
	// Import configured provider models into opted-in backends: the Codex CLI
	// model cache (FS-09.R28) and user-level Claude settings (FS-09.R45).
	// Best-effort: a sync/persist hiccup must not block startup.
	if err := cfgStore.AutoSyncBackends(); err != nil {
		log.Warn("model autosync", "err", err)
	}
	// (Re)install the hook scripts so they always match this binary (techspec §4.1).
	if err := hooks.Install(cfgStore.Home()); err != nil {
		log.Warn("install hooks", "err", err)
	}
	cfg, err := cfgStore.ReadConfig()
	if err != nil {
		// Corrupt/missing config → default (do not rewrite the corrupt file).
		log.Warn("config unreadable; using default", "err", err)
		cfg = config.DefaultConfig()
		return cfg, nil
	}
	if cfg, err = cfgStore.PrepareDefaultPersonaUpgrade(cfg); err != nil {
		return config.Config{}, err
	}
	return cfg, nil
}

func prepareAgentKnowledge(cfgStore *config.Store, log *slog.Logger) agentknowledge.Installation {
	knowledge, err := agentknowledge.Install(cfgStore.Home())
	if err != nil {
		log.Warn("install Chuck operator skill; continuing without it", "err", err)
		return knowledge
	}
	if _, err := cfgStore.MigrateSupersededRolePrompts(); err != nil {
		log.Warn("migrate superseded seed role prompts", "err", err)
	}
	return knowledge
}

func newDashboardStartCmd() *cobra.Command {
	var port int
	var detach bool
	var daemon bool // hidden: set on the re-exec'd child

	cmd := &cobra.Command{
		Use:   "start",
		Short: "Start the dashboard server",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfgStore, err := config.New()
			if err != nil {
				return err
			}
			// Refuse to start if a live instance already holds the pidfile,
			// before this release's startup writes replace the hooks and
			// catalogs that instance is using. Skipped for the re-exec'd daemon
			// child: its parent intentionally launched it and pre-wrote the
			// pidfile with this child's own PID, so the liveness check would
			// otherwise match the child itself and make it exit immediately
			// ("already running" against itself).
			if !daemon {
				if running, err := reportRunning(cmd.Context(), cfgStore); running || err != nil {
					return err
				}
			}
			if err := cfgStore.EnsureLayout(); err != nil {
				return err
			}
			log, closeLog, err := newDashboardLogger(cfgStore.Home(), daemon, os.Stderr)
			if err != nil {
				return err
			}
			defer closeLog()

			previousDefault := slog.Default()
			slog.SetDefault(log)
			defer slog.SetDefault(previousDefault)

			cfg, err := resolvePreparedConfig(cfgStore, log)
			if err != nil {
				return err
			}
			if port > 0 {
				cfg.Port = port // per-run override; not persisted
			}

			// Detached parent: re-exec self as a daemon child and exit.
			if detach && !daemon {
				return startDetached(cmd.Context(), cfgStore, cfg.Port)
			}

			knowledge := prepareAgentKnowledge(cfgStore, log)

			stateStore, err := state.Open(cfgStore.Home())
			if err != nil {
				return err
			}
			defer stateStore.Close()

			// Reconcile stale running rows left by a crashed prior run (§8.5).
			if _, err := runtime.ReconcileStale(stateStore); err != nil {
				log.Warn("reconcile stale sessions", "err", err)
			}
			registry := runtime.NewRegistry(stateStore)

			ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()

			if err := writePidfile(cfgStore.Home(), pidInfo{PID: os.Getpid(), Port: cfg.Port}); err != nil {
				return err
			}
			defer removePidfile(cfgStore.Home())

			srv := server.New(cfgStore, stateStore, registry, cfg, log, knowledge)
			return srv.Start(ctx)
		},
	}
	cmd.Flags().IntVar(&port, "port", 0, "override config port for this run")
	cmd.Flags().BoolVar(&detach, "detach", false, "run the server in the background")
	cmd.Flags().BoolVar(&daemon, "__daemon", false, "internal: marks the detached child process")
	_ = cmd.Flags().MarkHidden("__daemon")
	return cmd
}

// startDetached re-execs the current binary as a background daemon, redirecting
// stdio to {home}/dashboard.log, records the child PID in the pidfile, and prints
// a confirmation. The parent then returns (exits 0).
func startDetached(ctx context.Context, cfgStore *config.Store, port int) error {
	// Refuse again before spawning: another start may have recorded itself while
	// this one prepared the home. Without this the
	// detach parent would overwrite the live server's pidfile with a doomed
	// child's PID; the child then dies on "address already in use" and its
	// `defer removePidfile` deletes the pidfile entirely, leaving stop/open/
	// reindex's sole-writer gate reporting "not running" while the original
	// server still runs (techspec §5.3/§7).
	if running, err := reportRunning(ctx, cfgStore); running || err != nil {
		return err
	}
	pid, err := spawnDashboard(cfgStore.Home(), port)
	if err != nil {
		return err
	}
	fmt.Printf("started pid=%d http://127.0.0.1:%d\n", pid, port)
	return nil
}

// reportRunning says where a dashboard already recorded for this home is. It
// only reads. On Ubuntu one that does not answer as Chuck is an error, never an
// address: its process and port may belong to something else by now (TS-06.R43).
func reportRunning(ctx context.Context, cfgStore *config.Store) (bool, error) {
	info, ok, _ := readPidfile(cfgStore.Home())
	if !ok || !processAlive(info.PID) {
		return false, nil
	}
	if err := confirmDashboard(ctx, cfgStore.Home(), info); err != nil {
		return false, err
	}
	fmt.Printf("already running pid=%d http://127.0.0.1:%d\n", info.PID, info.Port)
	return true, nil
}

// confirmDashboard checks that the recorded dashboard answers as Chuck on
// Ubuntu. The Mac keeps its released behavior.
func confirmDashboard(ctx context.Context, home string, info pidInfo) error {
	if goruntime.GOOS != "linux" {
		return nil
	}
	if _, err := waitForDashboard(ctx, info.Port, "", dashboardProbeTimeout, func() bool { return processAlive(info.PID) }); err != nil {
		return fmt.Errorf("a dashboard is recorded as process %d on port %d and did not answer as Chuck (%w). If it is still starting, retry shortly. If that process is not Chuck, remove %s. Log: %s",
			info.PID, info.Port, err, pidfilePath(home), filepath.Join(home, "dashboard.log"))
	}
	return nil
}

// spawnDashboard starts the daemon child, records it and confirms it survived
// the start grace. The caller has already ruled out a live recorded dashboard.
func spawnDashboard(home string, port int) (int, error) {
	logPath := filepath.Join(home, "dashboard.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return 0, err
	}
	defer logFile.Close()

	args := []string{"dashboard", "start", "--__daemon", "--port", strconv.Itoa(port)}
	child := exec.Command(os.Args[0], args...)
	child.Stdout = logFile
	child.Stderr = logFile
	child.Stdin = nil
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // detach from controlling terminal

	if err := child.Start(); err != nil {
		return 0, err
	}
	// Capture the PID before Release(): on Unix, Process.Release() sets Pid to
	// -1, so reading it afterwards would record/print -1.
	pid := child.Process.Pid
	if err := writePidfile(home, pidInfo{PID: pid, Port: port}); err != nil {
		return 0, err
	}
	// Release the child so it keeps running after the parent exits.
	_ = child.Process.Release()

	// Verify the child is still alive before reporting success: if the port was
	// already taken (by a non-chuck process, say) the child exits almost
	// immediately and its `defer removePidfile` clears the pidfile, so a "started"
	// message would be a lie. Give it a brief grace window, then confirm.
	time.Sleep(startConfirmGrace)
	if !processAlive(pid) {
		return 0, fmt.Errorf("dashboard failed to start; see %s", logPath)
	}
	return pid, nil
}

// startConfirmGrace is how long the detach parent waits for the child to bind
// the port (or fail) before confirming it actually started.
const startConfirmGrace = 300 * time.Millisecond

func newDashboardStopCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stop",
		Short: "Stop the dashboard server",
		RunE: func(_ *cobra.Command, _ []string) error {
			cfgStore, err := config.New()
			if err != nil {
				return err
			}
			info, ok, err := readPidfile(cfgStore.Home())
			if err != nil {
				return err
			}
			if !ok {
				fmt.Println("not running")
				return nil
			}
			if !processAlive(info.PID) {
				_ = removePidfile(cfgStore.Home())
				fmt.Println("not running (removed stale pidfile)")
				return nil
			}

			// Graceful SIGTERM, then poll, then SIGKILL fallback.
			_ = syscall.Kill(info.PID, syscall.SIGTERM)
			deadline := time.Now().Add(stopTimeout)
			for time.Now().Before(deadline) {
				if !processAlive(info.PID) {
					_ = removePidfile(cfgStore.Home())
					fmt.Printf("stopped pid=%d\n", info.PID)
					return nil
				}
				time.Sleep(100 * time.Millisecond)
			}
			_ = syscall.Kill(info.PID, syscall.SIGKILL)
			_ = removePidfile(cfgStore.Home())
			fmt.Printf("killed pid=%d (did not exit gracefully)\n", info.PID)
			return nil
		},
	}
}

func newDashboardOpenCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "open",
		Short: "Open the dashboard UI in the default browser",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfgStore, err := config.New()
			if err != nil {
				return err
			}
			info, err := recordedDashboard(cfgStore)
			if err != nil {
				return err
			}
			port := info.Port
			if err := confirmDashboard(cmd.Context(), cfgStore.Home(), info); err != nil {
				return err
			}
			url := fmt.Sprintf("http://127.0.0.1:%d/", port)
			if err := hostbrowser.Open(url); err != nil {
				if goruntime.GOOS == "linux" {
					return fmt.Errorf("%w\n%s", err, strings.TrimSuffix(reachDashboard(port), "\n"))
				}
				return fmt.Errorf("open %s: %w", url, err)
			}
			fmt.Printf("opening %s\n", url)
			return nil
		},
	}
}
