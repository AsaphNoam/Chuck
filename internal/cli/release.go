package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/release"
)

// newReleaseCmd builds the hidden `release` command group. These are the
// internal boundary the bootstrap installer hands off to after it downloads and
// checksum-verifies an archive; end users drive install via the documented
// bootstrap script and updates via `chuck update` (TS-06.R17–R19).
func newReleaseCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:    "release",
		Short:  "Internal release-runtime operations",
		Hidden: true,
	}
	cmd.AddCommand(newReleaseInstallCmd(), newReleaseLaunchCmd())
	cmd.AddCommand(newReleaseWrapperCmd(), newReleaseManifestCmd(), newReleasePackageCmd())
	cmd.AddCommand(newReleaseTargetCmd(), newReleaseVerifyAssetsCmd())
	return cmd
}

func newReleaseWrapperCmd() *cobra.Command {
	var dir string
	cmd := &cobra.Command{
		Use:   "wrapper",
		Short: "Write a private-runtime wrapper into an assembled version directory",
		RunE: func(_ *cobra.Command, _ []string) error {
			return release.WriteWrapper(dir)
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "assembled version directory")
	_ = cmd.MarkFlagRequired("dir")
	return cmd
}

func newReleaseManifestCmd() *cobra.Command {
	var dir, version, node, claudeACP, codexACP, claudeCLI, codexCLI, antigravity, agyExecutable string
	cmd := &cobra.Command{
		Use:   "manifest",
		Short: "Write the internal identity manifest into an assembled version directory",
		RunE: func(_ *cobra.Command, _ []string) error {
			m := release.InternalManifest{
				Version: version,
				Target:  release.HostTarget().ID,
				Components: map[string]string{
					"node": node, "claude-agent-acp": claudeACP, "codex-acp": codexACP,
					"claude": claudeCLI, "codex": codexCLI, "chuck": version,
				},
			}
			if antigravity != "" {
				data, err := os.ReadFile(antigravity)
				if err != nil {
					return err
				}
				m.Antigravity = new(release.AntigravityComponent)
				if err := json.Unmarshal(data, m.Antigravity); err != nil {
					return err
				}
			}
			if agyExecutable != "" {
				if m.Antigravity == nil {
					return fmt.Errorf("Antigravity assembly requires an artifact identity")
				}
				if err := release.StageAntigravity(dir, agyExecutable, *m.Antigravity); err != nil {
					return err
				}
			}
			return release.WriteInternalManifest(dir, m)
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "assembled version directory")
	cmd.Flags().StringVar(&version, "version", "", "release version")
	cmd.Flags().StringVar(&node, "node", "", "private Node version")
	cmd.Flags().StringVar(&claudeACP, "claude-acp", "", "Claude ACP adapter version")
	cmd.Flags().StringVar(&codexACP, "codex-acp", "", "Codex ACP adapter version")
	cmd.Flags().StringVar(&claudeCLI, "claude", "", "bundled Claude Code version (explicit Bundle choice)")
	cmd.Flags().StringVar(&codexCLI, "codex", "", "bundled Codex CLI version (explicit Bundle choice)")
	cmd.Flags().StringVar(&antigravity, "antigravity-manifest", "", "identity of the approved staged Antigravity component")
	cmd.Flags().StringVar(&agyExecutable, "antigravity-executable", "", "local Antigravity executable to verify and stage")
	for _, flag := range []string{"dir", "version", "node", "claude-acp", "codex-acp", "claude", "codex"} {
		_ = cmd.MarkFlagRequired(flag)
	}
	return cmd
}

func newReleasePackageCmd() *cobra.Command {
	var dir, outputDir, version string
	cmd := &cobra.Command{
		Use:   "package",
		Short: "Verify an assembled runtime and emit its archive and release manifest",
		RunE: func(cmd *cobra.Command, _ []string) error {
			m, err := release.PackageRelease(dir, outputDir, version)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "packaged %s\n", m.Archive)
			return nil
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "assembled version directory")
	cmd.Flags().StringVar(&outputDir, "output-dir", "", "directory for release assets")
	cmd.Flags().StringVar(&version, "version", "", "release version")
	for _, flag := range []string{"dir", "output-dir", "version"} {
		_ = cmd.MarkFlagRequired(flag)
	}
	return cmd
}

// newReleaseTargetCmd prints the names assembly derives its inputs from, so the
// assembly script keeps no second copy of the target table (TS-06.R40).
func newReleaseTargetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "target",
		Short: "Print this build's release target, npm platform and bundled provider paths",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			t := release.HostTarget()
			if t.Platform == "" {
				return fmt.Errorf("Chuck releases do not support %s", t.ID)
			}
			for _, field := range []string{t.ID, t.Platform,
				release.BundledRelPath("claude", t.GOOS, t.GOARCH), release.BundledRelPath("codex", t.GOOS, t.GOARCH)} {
				fmt.Fprintln(cmd.OutOrStdout(), field)
			}
			return nil
		},
	}
}

func newReleaseVerifyAssetsCmd() *cobra.Command {
	var dir, version, revision string
	var hostOnly bool
	cmd := &cobra.Command{
		Use:   "verify-assets",
		Short: "Check that a directory holds one complete, matching set of release assets",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			targets := release.Targets()
			if hostOnly {
				targets = []release.ReleaseTarget{release.HostTarget()}
			}
			if err := release.VerifyAssets(dir, version, revision, targets); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "verified %d release targets for %s\n", len(targets), version)
			return nil
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "directory holding only the release assets")
	cmd.Flags().StringVar(&version, "version", "", "release version")
	cmd.Flags().StringVar(&revision, "revision", "", "source commit every binary must be built from")
	cmd.Flags().BoolVar(&hostOnly, "host-only", false, "expect only this computer's target")
	for _, flag := range []string{"dir", "version"} {
		_ = cmd.MarkFlagRequired(flag)
	}
	return cmd
}

// readReleaseManifest loads and validates a published release manifest file.
func readReleaseManifest(path string) (release.ReleaseManifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return release.ReleaseManifest{}, err
	}
	var m release.ReleaseManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return release.ReleaseManifest{}, fmt.Errorf("parse release manifest: %w", err)
	}
	if err := m.Validate(); err != nil {
		return release.ReleaseManifest{}, err
	}
	return m, nil
}

func newReleaseInstallCmd() *cobra.Command {
	var archive, manifest string
	var lockHeld bool
	var lockFD int
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Verify and activate a downloaded release archive",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := release.CheckHost(); err != nil {
				return err
			}
			m, err := readReleaseManifest(manifest)
			if err != nil {
				return err
			}
			layout, err := release.Open()
			if err != nil {
				return err
			}
			store, err := config.New()
			if err != nil {
				return err
			}
			if err := layout.CheckDestination(store.Home()); err != nil {
				return err
			}
			// The Mac bootstrap holds the lock through lockf and says so with a
			// marker. Elsewhere only a verified descriptor proves it (TS-06.R42).
			var lock *release.Lock
			switch {
			case lockFD > 0:
				lock, err = layout.AdoptLock(lockFD)
			case lockHeld && release.HostTarget().GOOS == "darwin":
			default:
				lock, err = layout.Lock()
			}
			if err != nil {
				return err
			}
			defer lock.Release()
			if layout.Converted() {
				running, err := layout.RunningWriter()
				if err != nil {
					return err
				}
				if writer, err := layout.SelectedWriter(); err == nil && !running {
					return runReleaseWriter(cmd, layout, lock, writer, "release", "install",
						"--archive", archive, "--manifest", manifest)
				}
			}
			name, err := layout.InstallWithLock(archive, m)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "installed %s\n", m.Version)
			fmt.Fprintf(cmd.OutOrStdout(), "runtime %s\n", layout.VersionDir(name))
			fmt.Fprintf(cmd.OutOrStdout(), "command %s\n", layout.ShimPath())
			return nil
		},
	}
	cmd.Flags().StringVar(&archive, "archive", "", "path to the downloaded release archive")
	cmd.Flags().StringVar(&manifest, "manifest", "", "path to the release manifest JSON")
	cmd.Flags().BoolVar(&lockHeld, "lock-held", false, "bootstrap installer already holds the install lock")
	cmd.Flags().IntVar(&lockFD, "lock-fd", 0, "inherited descriptor of the held install lock")
	_ = cmd.MarkFlagRequired("archive")
	_ = cmd.MarkFlagRequired("manifest")
	_ = cmd.Flags().MarkHidden("lock-held")
	_ = cmd.Flags().MarkHidden("lock-fd")
	return cmd
}
