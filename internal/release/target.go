package release

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// ReleaseTarget is the one definition of a supported release platform
// (TS-06.R40). Assembly inputs, package names, required layout, bundled
// provider paths, verification and release lookup all derive from it.
type ReleaseTarget struct {
	ID       string // names archives and version directories
	GOOS     string
	GOARCH   string
	Platform string // Node distribution and npm platform package suffix
	Manifest string // public manifest asset on a GitHub Release
	// CodexTriple is the vendor directory inside the pinned Codex platform
	// package, read from the published payload.
	CodexTriple string
}

var releaseTargets = []ReleaseTarget{
	{ID: "darwin-arm64", GOOS: "darwin", GOARCH: "arm64", Platform: "darwin-arm64",
		Manifest: "manifest.json", CodexTriple: "aarch64-apple-darwin"},
	{ID: "linux-amd64", GOOS: "linux", GOARCH: "amd64", Platform: "linux-x64",
		Manifest: "manifest-linux-amd64.json", CodexTriple: "x86_64-unknown-linux-musl"},
	{ID: "linux-arm64", GOOS: "linux", GOARCH: "arm64", Platform: "linux-arm64",
		Manifest: "manifest-linux-arm64.json", CodexTriple: "aarch64-unknown-linux-musl"},
}

// ubuntuReleases are the supported Ubuntu LTS versions (FS-10.R30).
var ubuntuReleases = []string{"24.04", "26.04"}

// Targets lists every supported release platform.
func Targets() []ReleaseTarget { return slices.Clone(releaseTargets) }

func targetFor(goos, goarch string) (ReleaseTarget, bool) {
	for _, t := range releaseTargets {
		if t.GOOS == goos && t.GOARCH == goarch {
			return t, true
		}
	}
	return ReleaseTarget{}, false
}

// hostTarget is this executable's target. An unsupported platform keeps an
// unpublished ID, so no manifest, directory or pointer can match it. Tests
// substitute it to exercise every target's layout on one machine.
var hostTarget = func() ReleaseTarget {
	if t, ok := targetFor(runtime.GOOS, runtime.GOARCH); ok {
		return t
	}
	return ReleaseTarget{ID: runtime.GOOS + "-" + runtime.GOARCH, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH}
}()

// HostTarget returns the target this executable was built for.
func HostTarget() ReleaseTarget { return hostTarget }

// ArchiveName is the published archive filename for a version.
func (t ReleaseTarget) ArchiveName(version string) string {
	return t.versionDirName(version) + ".tar.gz"
}

func (t ReleaseTarget) versionDirName(version string) string {
	return fmt.Sprintf("chuck-%s-%s", version, t.ID)
}

// bundledRelPath is the fixed provider executable below the runtime root.
func (t ReleaseTarget) bundledRelPath(providerID string) string {
	switch {
	case t.Platform == "":
		return ""
	case providerID == "claude":
		return filepath.Join("node_modules", "@anthropic-ai", "claude-agent-sdk-"+t.Platform, "claude")
	case providerID == "codex":
		return filepath.Join("node_modules", "@openai", "codex-"+t.Platform, "vendor", t.CodexTriple, "bin", "codex")
	case providerID == "antigravity" && t.GOOS == "darwin":
		return antigravityRuntimePath
	}
	return ""
}

// osReleasePath identifies the Linux distribution. Tests substitute it.
var osReleasePath = "/etc/os-release"

// CheckHost refuses release installation and updates on a host no published
// archive supports (FS-10.R30). Source builds never call it.
func CheckHost() error {
	if hostTarget.Platform == "" {
		return fmt.Errorf("Chuck releases do not support %s", hostTarget.ID)
	}
	if hostTarget.GOOS != "linux" {
		return nil
	}
	id, version, err := readOSRelease(osReleasePath)
	if err != nil {
		return fmt.Errorf("identify this Linux distribution: %w", err)
	}
	if id != "ubuntu" || !slices.Contains(ubuntuReleases, version) {
		return fmt.Errorf("Chuck releases support Ubuntu %s LTS; detected %s %s",
			strings.Join(ubuntuReleases, " and "), id, version)
	}
	return nil
}

// readOSRelease requires exactly one ID and VERSION_ID. The bootstrap applies
// the same rule before any download.
func readOSRelease(path string) (id, version string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	seen := map[string]string{}
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		key, value, ok := strings.Cut(scan.Text(), "=")
		if !ok || key != "ID" && key != "VERSION_ID" {
			continue
		}
		if _, dup := seen[key]; dup {
			return "", "", fmt.Errorf("%s has more than one %s", path, key)
		}
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		seen[key] = value
	}
	if err := scan.Err(); err != nil {
		return "", "", err
	}
	if seen["ID"] == "" || seen["VERSION_ID"] == "" {
		return "", "", fmt.Errorf("%s does not name one ID and VERSION_ID", path)
	}
	return seen["ID"], seen["VERSION_ID"], nil
}
