package cli

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/spf13/cobra"

	"github.com/AsaphNoam/Chuck/internal/release"
)

// newFetcher builds the release fetcher; tests override it to avoid network.
var newFetcher = func(repo string) release.Fetcher { return release.NewGitHubFetcher(repo) }

// newUpdateCmd builds `chuck update`, the only update mechanism. It contacts
// GitHub only when invoked, never in the background (FS-10.R7, TS-06.R19).
func newUpdateCmd() *cobra.Command {
	var check, yes, rollback bool
	var repo string
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Update Chuck to the latest release, or roll back",
		RunE: func(cmd *cobra.Command, _ []string) error {
			layout, err := release.OpenForUpdate()
			if err != nil {
				return err
			}
			if rollback && (check || yes) {
				return errors.New("--rollback cannot be combined with --check or --yes")
			}
			if !check {
				if err := preflightUpdate(layout); err != nil {
					return err
				}
			}
			if layout.Converted() {
				running, err := layout.RunningWriter()
				if err != nil {
					return err
				}
				if !running {
					writer, err := layout.SelectedWriter()
					if err != nil {
						return err
					}
					args := []string{"update", "--repo", repo}
					if check {
						args = append(args, "--check")
					}
					if yes {
						args = append(args, "--yes")
					}
					if rollback {
						args = append(args, "--rollback")
					}
					return runReleaseWriter(cmd, layout, nil, writer, args...)
				}
			}
			if rollback {
				return runRollback(cmd, layout)
			}
			return runUpdate(cmd, layout, newFetcher(repo), check, yes)
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "only report whether an update is available")
	cmd.Flags().BoolVar(&yes, "yes", false, "install without prompting (non-interactive)")
	cmd.Flags().BoolVar(&rollback, "rollback", false, "restore the immediately preceding release")
	cmd.Flags().StringVar(&repo, "repo", release.DefaultRepo, "GitHub owner/repo to fetch releases from")
	_ = cmd.Flags().MarkHidden("repo")
	return cmd
}

var errNotInstalled = errors.New("no Chuck release is installed; run the installer first")

// preflightUpdate refuses an update or rollback on an unsupported host, in a
// root that is not Chuck's, or where nothing is installed, before it takes the
// lock, which creates the root's layout (TS-06.R42).
func preflightUpdate(layout *release.Layout) error {
	if err := preflightRelease(layout); err != nil {
		return err
	}
	if _, ok, err := layout.Current(); err == nil && !ok && !layout.PendingRecovery() {
		return errNotInstalled
	}
	return nil
}

// runReleaseWriter delegates to the root's stable writer. For an install, which
// runs under the caller's lock, the writer continues under that same lock.
func runReleaseWriter(cmd *cobra.Command, layout *release.Layout, lock *release.Lock, writer string, args ...string) error {
	child := exec.CommandContext(cmd.Context(), writer, args...)
	if args[0] == "release" {
		child.Args = append(child.Args, lock.HandOff(child)...)
	}
	child.Env = append(os.Environ(), "CHUCK_APP_ROOT="+layout.Root(), "CHUCK_RUNTIME_ROOT=")
	child.Stdin, child.Stdout, child.Stderr = cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr()
	err := child.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 4 {
		return release.ErrRecovered
	}
	return err
}

// recoverReleaseWriter runs under the same lock as the requested mutation.
func recoverReleaseWriter(cmd *cobra.Command, layout *release.Layout) (bool, error) {
	if !layout.Converted() {
		return false, nil
	}
	running, err := layout.RunningWriter()
	if err != nil {
		return false, err
	}
	if !running {
		return false, errors.New("use the stable Chuck command to update this application root")
	}
	report, err := layout.Recover()
	if report != "" {
		fmt.Fprintln(cmd.OutOrStdout(), "Release recovery completed:", report)
	}
	return report != "", err
}

// runRollback restores the previous release under the install lock (TS-06.R18).
func runRollback(cmd *cobra.Command, layout *release.Layout) error {
	lk, err := layout.Lock()
	if err != nil {
		return err
	}
	defer lk.Release()
	if recovered, err := recoverReleaseWriter(cmd, layout); recovered || err != nil {
		return err
	}

	if layout.PreviousIsLegacy() {
		fmt.Fprintln(cmd.OutOrStdout(), "The rollback target uses Installed Antigravity. Preserve the CHUCK_ANTIGRAVITY_BUNDLE_SELECTION Backend env entry to restore Bundled when you return to a supporting version.")
	}
	if err := layout.Rollback(); err != nil {
		if errors.Is(err, release.ErrNoPrevious) {
			fmt.Fprintln(cmd.OutOrStdout(), "no previous version to roll back to")
			return nil
		}
		return err
	}
	if v, ok, _ := layout.CurrentVersion(); ok {
		fmt.Fprintf(cmd.OutOrStdout(), "rolled back to %s\n", v)
	}
	return nil
}

// runUpdate checks availability and, unless --check, downloads and installs the
// latest release. A failed download or verification leaves the current runtime
// intact because Install stages and verifies before it activates (FS-10.R8).
func runUpdate(cmd *cobra.Command, layout *release.Layout, f release.Fetcher, check, yes bool) error {
	// Claim the install root before even resolving release metadata. Otherwise a
	// second updater can download in parallel and activate after the first one
	// releases Install's former activation-only lock (FS-10.R13, TS-06.R19).
	if !check {
		lk, err := layout.Lock()
		if err != nil {
			return err
		}
		defer lk.Release()
		if recovered, err := recoverReleaseWriter(cmd, layout); recovered || err != nil {
			return err
		}
	}

	out := cmd.OutOrStdout()
	// Pending state is read before any manifest, so an unreadable selection
	// cannot hide the intent and repair action (TS-06.R39).
	if check && layout.PendingRecovery() {
		fmt.Fprintln(out, layout.PendingRecoveryReport())
		return nil
	}
	if check {
		if err := preflightRelease(layout); err != nil {
			return err
		}
	}
	cur, hasCur, err := layout.CurrentVersion()
	if err != nil {
		return err
	}
	if !hasCur {
		return errNotInstalled
	}

	m, err := f.Latest(cmd.Context())
	if err != nil {
		return err
	}
	if !release.UpdateAvailable(cur, m.Version) && !(yes && !check && layout.Converted()) {
		fmt.Fprintf(out, "Chuck is up to date (%s)\n", cur)
		return nil
	}
	if check {
		fmt.Fprintf(out, "update available: %s -> %s\nrun 'chuck update' to install\n", cur, m.Version)
		return nil
	}
	if !yes {
		if !isInteractive(cmd) {
			return fmt.Errorf("update available %s -> %s; re-run with --yes to install non-interactively", cur, m.Version)
		}
		if !confirm(cmd, fmt.Sprintf("Update Chuck %s -> %s?", cur, m.Version)) {
			fmt.Fprintln(out, "update cancelled")
			return nil
		}
	}

	tmp, err := os.MkdirTemp("", "chuck-update-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	fmt.Fprintf(out, "downloading %s...\n", m.Version)
	archive, err := f.Download(cmd.Context(), m, tmp)
	if err != nil {
		return err
	}
	name, err := layout.InstallWithLock(archive, m)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "updated %s -> %s\n", cur, m.Version)
	fmt.Fprintf(out, "command %s\n", layout.ShimPath())
	_ = name
	return nil
}

// isInteractive reports whether the command's input is a terminal, so a bare
// `update` never blocks a script waiting for a prompt that will never be
// answered. Basing this on the command's input (not os.Stdin directly) keeps the
// decision injectable in tests.
func isInteractive(cmd *cobra.Command) bool {
	f, ok := cmd.InOrStdin().(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// confirm prompts for a yes/no answer, defaulting to no.
func confirm(cmd *cobra.Command, prompt string) bool {
	fmt.Fprintf(cmd.OutOrStdout(), "%s [y/N] ", prompt)
	reader := bufio.NewReader(cmd.InOrStdin())
	line, err := reader.ReadString('\n')
	if err != nil {
		return false
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes"
}
