package release

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/AsaphNoam/Chuck/internal/backend"
)

// internalManifestName is the manifest that travels inside the archive/version
// directory and records the runtime's identity (TS-06.R15).
const (
	internalManifestName     = "runtime-manifest.json"
	legacyManifestName       = "manifest.json"
	InstalledProvidersLayout = "installed-providers-v1"
)

var releaseVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:[-+][A-Za-z0-9.-]+)?$`)

// requiredLayout is the exact set of files an extracted version directory must
// contain before it may be activated (TS-06.R15). Kept in one place so assembly,
// verification, and tests agree (INV §2): adapter entrypoints come from the
// backend launch table and bundled providers from the shared resolver
// (TS-06.R30), so the layout cannot name a path launch does not use.
func commonLayout() []string {
	return []string{
		"bin/chuck",             // wrapper
		"libexec/chuck",         // FTS5 Go binary
		"runtime/node/bin/node", // private Node runtime
		filepath.Join("runtime", backend.ManagedEntrypoint("claude-acp")), // official Claude ACP adapter
		filepath.Join("runtime", backend.ManagedEntrypoint("codex-acp")),  // official Codex ACP adapter
	}
}

func requiredLayout() []string {
	return append(commonLayout(),
		filepath.Join("runtime", hostTarget.bundledRelPath("claude")),
		filepath.Join("runtime", hostTarget.bundledRelPath("codex")),
	)
}

// providerPayload matches assembly paths, including npm's nested dependencies.
func providerPayload(rel string) bool {
	if rel == "runtime/providers/antigravity" || strings.HasPrefix(rel, "runtime/providers/antigravity/") {
		return true
	}
	parts := strings.Split(rel, "/")
	for i := 0; i+2 < len(parts); i++ {
		if parts[i] != "node_modules" {
			continue
		}
		scope, name := parts[i+1], parts[i+2]
		if scope == "@openai" && (name == "codex" || strings.HasPrefix(name, "codex-")) ||
			scope == "@anthropic-ai" && (name == "claude-code" || strings.HasPrefix(name, "claude-agent-sdk-")) ||
			scope == ".bin" && (name == "claude" || name == "codex" || name == "agy") {
			return true
		}
	}
	return false
}

// ReleaseManifest is the small, machine-readable file published alongside the
// archive on a GitHub Release. It tells the updater exactly what to download and
// how to verify it before unpacking (TS-06.R17).
type ReleaseManifest struct {
	Version string `json:"version"`
	Target  string `json:"target"`  // a ReleaseTarget ID
	Archive string `json:"archive"` // archive filename on the release
	Size    int64  `json:"size"`    // archive size in bytes
	SHA256  string `json:"sha256"`  // lowercase hex SHA-256 of the archive
}

// InternalManifest is the internal archive manifest: the runtime's own record
// of its version, target, and pinned component versions (TS-06.R14/R15).
type InternalManifest struct {
	Layout      string                `json:"layout,omitempty"`
	Version     string                `json:"version"`
	Target      string                `json:"target"`
	Components  map[string]string     `json:"components"` // node, claude-agent-acp, codex-acp, claude, codex, chuck
	Antigravity *AntigravityComponent `json:"antigravity,omitempty"`
}

// Validate reports whether a release manifest is internally coherent and targets
// this host's platform. The archive name is canonical, so a crossed or
// relabeled manifest cannot select another target's bytes (TS-06.R40).
func (m ReleaseManifest) Validate() error { return m.validateFor(hostTarget) }

func (m ReleaseManifest) validateFor(t ReleaseTarget) error {
	if !releaseVersion.MatchString(m.Version) {
		return fmt.Errorf("release manifest: invalid version")
	}
	if m.Target != t.ID {
		return fmt.Errorf("release manifest: target %q is not %q", m.Target, t.ID)
	}
	if want := t.ArchiveName(m.Version); m.Archive != want {
		return fmt.Errorf("release manifest: archive %q is not %q", m.Archive, want)
	}
	if m.Size <= 0 {
		return fmt.Errorf("release manifest: non-positive size %d", m.Size)
	}
	if !validDigest(m.SHA256) {
		return fmt.Errorf("release manifest: sha256 must be 64 lowercase hex characters")
	}
	return nil
}

// ReadReleaseManifest reads a downloaded public manifest for this host.
func ReadReleaseManifest(path string) (ReleaseManifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return ReleaseManifest{}, err
	}
	return parseReleaseManifest(data, hostTarget)
}

func parseReleaseManifest(data []byte, t ReleaseTarget) (ReleaseManifest, error) {
	var m ReleaseManifest
	if err := decodeMetadata(data, &m); err != nil {
		return ReleaseManifest{}, fmt.Errorf("parse release manifest: %w", err)
	}
	return m, m.validateFor(t)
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
	if err := decodeMetadata(data, &m); err != nil {
		return InternalManifest{}, fmt.Errorf("parse internal manifest: %w", err)
	}
	if name == legacyManifestName && (m.Layout != "" || m.Antigravity != nil) {
		return InternalManifest{}, fmt.Errorf("legacy manifest declares a modern layout or Antigravity component")
	}
	return m, nil
}

func manifestName(dir string) (string, error) {
	_, modernErr := os.Lstat(filepath.Join(dir, internalManifestName))
	_, legacyErr := os.Lstat(filepath.Join(dir, legacyManifestName))
	switch {
	case modernErr == nil && os.IsNotExist(legacyErr):
		return internalManifestName, nil
	// Only the Mac release has predecessors with the legacy layout (TS-06.R40).
	case legacyErr == nil && os.IsNotExist(modernErr) && hostTarget.GOOS == "darwin":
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
	m, err := ReadInternalManifest(dir)
	if err != nil {
		return err
	}
	return verifyLayout(dir, m)
}

func verifyLayout(dir string, m InternalManifest) error {
	if err := m.verifyComponents(); err != nil {
		return err
	}
	required := requiredLayout()
	if m.Layout == InstalledProvidersLayout {
		required = commonLayout()
	}
	for _, rel := range required {
		p := filepath.Join(dir, rel)
		if _, err := os.Stat(p); err != nil {
			return fmt.Errorf("release layout: missing %s: %w", rel, err)
		}
	}
	if m.Layout == InstalledProvidersLayout {
		return filepath.WalkDir(filepath.Join(dir, "runtime"), func(path string, _ os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(dir, path)
			if err != nil {
				return err
			}
			if providerPayload(filepath.ToSlash(rel)) {
				return fmt.Errorf("release layout: unexpected provider payload %s", rel)
			}
			return nil
		})
	}
	return verifyAntigravity(dir, m.Antigravity)
}

// BundledRelPath is the fixed provider path under a managed runtime root, or
// empty on a platform no release packages.
func BundledRelPath(providerID, goos, goarch string) string {
	t, _ := targetFor(goos, goarch)
	return t.bundledRelPath(providerID)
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
	if m.Target != hostTarget.ID {
		return fmt.Errorf("internal manifest target %q is not %q", m.Target, hostTarget.ID)
	}
	if !releaseVersion.MatchString(m.Version) {
		return fmt.Errorf("internal manifest has an invalid version")
	}
	if wantVersion != "" && m.Version != wantVersion {
		return fmt.Errorf("internal manifest version %q does not match release %q", m.Version, wantVersion)
	}
	return m.verifyComponents()
}

func (m InternalManifest) verifyComponents() error {
	required := []string{"node", "claude-agent-acp", "codex-acp", "chuck"}
	switch m.Layout {
	case "":
		required = append(required, "claude", "codex")
	case InstalledProvidersLayout:
		if len(m.Components) != len(required) || m.Antigravity != nil {
			return fmt.Errorf("internal manifest declares an unexpected component for %s", m.Layout)
		}
	default:
		return fmt.Errorf("internal manifest has unknown layout %q", m.Layout)
	}
	for _, component := range required {
		if m.Components[component] == "" {
			return fmt.Errorf("internal manifest is missing %s component version", component)
		}
	}
	return nil
}
