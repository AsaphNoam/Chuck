package release

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"

	"github.com/AsaphNoam/Chuck/internal/backend"
)

// internalManifestName is the manifest that travels inside the archive/version
// directory and records the runtime's identity (TS-06.R15).
const (
	internalManifestName = "runtime-manifest.json"
	legacyManifestName   = "manifest.json"
)

var releaseVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:[-+][A-Za-z0-9.-]+)?$`)

// requiredLayout is the exact set of files an extracted version directory must
// contain before it may be activated (TS-06.R15). Kept in one place so assembly,
// verification, and tests agree (INV §2): adapter entrypoints come from the
// backend launch table and bundled providers from the shared resolver
// (TS-06.R30), so the layout cannot name a path launch does not use.
var requiredLayout = []string{
	"bin/chuck",             // wrapper
	"libexec/chuck",         // FTS5 Go binary
	"runtime/node/bin/node", // private Node runtime
	filepath.Join("runtime", backend.ManagedEntrypoint("claude-acp")), // official Claude ACP adapter
	filepath.Join("runtime", backend.ManagedEntrypoint("codex-acp")),  // official Codex ACP adapter
	filepath.Join("runtime", BundledRelPath("claude", "darwin", "arm64")),
	filepath.Join("runtime", BundledRelPath("codex", "darwin", "arm64")),
}

// ReleaseManifest is the small, machine-readable file published alongside the
// archive on a GitHub Release. It tells the updater exactly what to download and
// how to verify it before unpacking (TS-06.R17).
type ReleaseManifest struct {
	Version string `json:"version"`
	Target  string `json:"target"`  // always "darwin-arm64" for the MVP
	Archive string `json:"archive"` // archive filename on the release
	Size    int64  `json:"size"`    // archive size in bytes
	SHA256  string `json:"sha256"`  // lowercase hex SHA-256 of the archive
}

// InternalManifest is the internal archive manifest: the runtime's own record
// of its version, target, and pinned component versions (TS-06.R14/R15).
type InternalManifest struct {
	Version     string                `json:"version"`
	Target      string                `json:"target"`
	Components  map[string]string     `json:"components"` // node, claude-agent-acp, codex-acp, claude, codex, chuck
	Antigravity *AntigravityComponent `json:"antigravity,omitempty"`
}

// Validate reports whether a release manifest is internally coherent and targets
// this MVP's platform.
func (m ReleaseManifest) Validate() error {
	if !releaseVersion.MatchString(m.Version) {
		return fmt.Errorf("release manifest: invalid version")
	}
	if m.Target != Target {
		return fmt.Errorf("release manifest: target %q is not %q (this MVP is macOS arm64 only)", m.Target, Target)
	}
	if m.Archive == "" || filepath.Base(m.Archive) != m.Archive || m.Archive == "." || m.Archive == ".." {
		return fmt.Errorf("release manifest: invalid archive filename")
	}
	if m.Size <= 0 {
		return fmt.Errorf("release manifest: non-positive size %d", m.Size)
	}
	if !validDigest(m.SHA256) {
		return fmt.Errorf("release manifest: sha256 must be 64 lowercase hex characters")
	}
	return nil
}

// ReadInternalManifest reads either supported layout's manifest.
func ReadInternalManifest(dir string) (InternalManifest, error) {
	name, err := manifestName(dir)
	if err != nil {
		return InternalManifest{}, err
	}
	path := filepath.Join(dir, name)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 16<<10 {
		return InternalManifest{}, fmt.Errorf("release layout: invalid internal manifest file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return InternalManifest{}, fmt.Errorf("read internal manifest: %w", err)
	}
	var m InternalManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return InternalManifest{}, fmt.Errorf("parse internal manifest: %w", err)
	}
	if name == legacyManifestName && m.Antigravity != nil {
		return InternalManifest{}, fmt.Errorf("legacy manifest declares an Antigravity component")
	}
	return m, nil
}

func manifestName(dir string) (string, error) {
	_, modernErr := os.Lstat(filepath.Join(dir, internalManifestName))
	_, legacyErr := os.Lstat(filepath.Join(dir, legacyManifestName))
	switch {
	case modernErr == nil && os.IsNotExist(legacyErr):
		return internalManifestName, nil
	case legacyErr == nil && os.IsNotExist(modernErr):
		return legacyManifestName, nil
	default:
		return "", fmt.Errorf("release layout: expected exactly one internal runtime manifest")
	}
}

// WriteInternalManifest writes the supporting manifest into a version directory being
// assembled. Used by release assembly and tests (INV §2).
func WriteInternalManifest(dir string, m InternalManifest) error {
	if err := verifyAntigravity(dir, m.Antigravity); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(filepath.Join(dir, internalManifestName), data, 0o600)
}

// VerifyLayout checks that an extracted version directory contains every required
// component before it may become current (TS-06.R15, R17).
func VerifyLayout(dir string) error {
	for _, rel := range requiredLayout {
		p := filepath.Join(dir, rel)
		if _, err := os.Stat(p); err != nil {
			return fmt.Errorf("release layout: missing %s: %w", rel, err)
		}
	}
	m, err := ReadInternalManifest(dir)
	if err != nil {
		return err
	}
	return verifyAntigravity(dir, m.Antigravity)
}

// BundledRelPath is the fixed provider path under a managed runtime root.
func BundledRelPath(providerID, goos, goarch string) string {
	if goos != "darwin" {
		return ""
	}
	var npmArch, triple string
	switch goarch {
	case "arm64":
		npmArch, triple = "arm64", "aarch64-apple-darwin"
	case "amd64":
		npmArch, triple = "x64", "x86_64-apple-darwin"
	default:
		return ""
	}
	switch providerID {
	case "claude":
		return filepath.Join("node_modules", "@anthropic-ai", "claude-agent-sdk-darwin-"+npmArch, "claude")
	case "codex":
		return filepath.Join("node_modules", "@openai", "codex-darwin-"+npmArch, "vendor", triple, "bin", "codex")
	case "antigravity":
		if goarch == "arm64" {
			return antigravityRuntimePath
		}
	}
	return ""
}

// BundledPath resolves the fixed provider path for this process's platform.
func BundledPath(root, providerID string) string {
	rel := BundledRelPath(providerID, runtime.GOOS, runtime.GOARCH)
	if root == "" || rel == "" {
		return ""
	}
	return filepath.Join(root, rel)
}

// verifyInternalManifest confirms the extracted runtime's own manifest matches
// the expected version and this platform. A mismatch means a corrupt or
// mislabeled archive; the caller preserves the current runtime (TS-06.R17).
func verifyInternalManifest(dir, wantVersion string) error {
	m, err := ReadInternalManifest(dir)
	if err != nil {
		return err
	}
	if m.Target != Target {
		return fmt.Errorf("internal manifest target %q is not %q", m.Target, Target)
	}
	if !releaseVersion.MatchString(m.Version) {
		return fmt.Errorf("internal manifest has an invalid version")
	}
	if wantVersion != "" && m.Version != wantVersion {
		return fmt.Errorf("internal manifest version %q does not match release %q", m.Version, wantVersion)
	}
	for _, component := range []string{"node", "claude-agent-acp", "codex-acp", "claude", "codex", "chuck"} {
		if m.Components[component] == "" {
			return fmt.Errorf("internal manifest is missing %s component version", component)
		}
	}
	return nil
}
