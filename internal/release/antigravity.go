package release

import (
	"debug/macho"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
)

const antigravityRuntimePath = "providers/antigravity/agy"
const antigravityComponentPath = "runtime/" + antigravityRuntimePath

// AntigravityComponent describes the single pinned optional executable.
type AntigravityComponent struct {
	Version string `json:"version"`
	Build   string `json:"build"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
}

func verifyAntigravity(dir string, component *AntigravityComponent) error {
	path := filepath.Join(dir, antigravityComponentPath)
	if component != nil && hostTarget.GOOS != "darwin" {
		return fmt.Errorf("release layout: %s releases do not include Antigravity", hostTarget.ID)
	}
	if component == nil {
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("release layout: undeclared Antigravity payload")
	}
	return verifyAntigravityFile(path, *component)
}

func verifyAntigravityFile(path string, component AntigravityComponent) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("release layout: Antigravity payload: %w", err)
	}
	if component.Path != antigravityComponentPath || component.Version == "" || component.Build == "" ||
		!info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 ||
		info.Size() != component.Size || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return fmt.Errorf("release layout: invalid Antigravity component identity")
	}
	if err := requirePhysicalPath(path); err != nil {
		return err
	}
	binary, err := macho.Open(path)
	if err != nil {
		return fmt.Errorf("release layout: Antigravity executable header: %w", err)
	}
	defer binary.Close()
	if binary.Cpu != macho.CpuArm64 || binary.Magic != macho.Magic64 || binary.Type != macho.TypeExec {
		return fmt.Errorf("release layout: Antigravity executable must be a darwin-arm64 Mach-O")
	}
	digest, err := ChecksumFile(path)
	if err != nil || digest != component.SHA256 {
		return fmt.Errorf("release layout: Antigravity executable digest changed")
	}
	if !approvedAntigravityArtifact(component) {
		return fmt.Errorf("release layout: Antigravity artifact lacks redistribution approval")
	}
	return nil
}

// StageAntigravity copies only a pinned, approved executable into the private
// assembly tree. Manifest creation and packaging recheck the copied bytes.
func StageAntigravity(dir, source string, component AntigravityComponent) error {
	if !approvedAntigravityArtifact(component) {
		return fmt.Errorf("release layout: Antigravity artifact lacks redistribution approval")
	}
	source, err := filepath.Abs(source)
	if err != nil {
		return err
	}
	if err := verifyAntigravityFile(source, component); err != nil {
		return err
	}
	dest := filepath.Join(dir, antigravityComponentPath)
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		return fmt.Errorf("Antigravity assembly destination already exists or is unreadable")
	}
	for _, dir := range []string{filepath.Dir(filepath.Dir(dest)), filepath.Dir(dest)} {
		if err := ensureReleaseDir(dir); err != nil {
			return err
		}
	}
	f, err := os.Open(source)
	if err != nil {
		return err
	}
	defer f.Close()
	return publishFile(dest, 0o755, func(w io.Writer) error {
		_, err := io.CopyN(w, f, component.Size)
		return err
	})
}

// SelectedAntigravity verifies the physical release and its archive admission.
// A caller may pass an expected digest to recheck a frozen process selection.
func SelectedAntigravity(runtimeRoot, expectedDigest string) (AntigravityComponent, []string, error) {
	refuse := fmt.Errorf("Bundled Antigravity is unavailable. Choose Installed in Settings or use a supporting Chuck release.")
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" || !filepath.IsAbs(runtimeRoot) ||
		filepath.Base(runtimeRoot) != "runtime" || requirePhysicalPath(runtimeRoot) != nil {
		return AntigravityComponent{}, nil, refuse
	}
	dir := filepath.Dir(runtimeRoot)
	exe, err := os.Executable()
	if err != nil {
		return AntigravityComponent{}, nil, refuse
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil || exe != filepath.Join(dir, "libexec", "chuck") || filepath.Base(filepath.Dir(dir)) != "versions" {
		return AntigravityComponent{}, nil, refuse
	}
	l := NewLayout(filepath.Dir(filepath.Dir(dir)))
	a, err := l.readAdmission(filepath.Base(dir))
	if err != nil || a.Legacy || !validDigest(a.Archive) {
		return AntigravityComponent{}, nil, refuse
	}
	manifest := filepath.Join(dir, internalManifestName)
	sum, err := ChecksumFile(manifest)
	if err != nil || sum != a.Manifest || requirePhysicalPath(manifest) != nil {
		return AntigravityComponent{}, nil, refuse
	}
	m, err := ReadInternalManifest(dir)
	if err != nil || m.Version != versionFromName(filepath.Base(dir)) || m.Target != hostTarget.ID ||
		m.Antigravity == nil || expectedDigest != "" && expectedDigest != m.Antigravity.SHA256 {
		return AntigravityComponent{}, nil, refuse
	}
	component := *m.Antigravity
	protection := antigravityProtection(component, l.Root())
	if len(protection) == 0 || verifyAntigravity(dir, &component) != nil {
		return AntigravityComponent{}, nil, refuse
	}
	return component, protection, nil
}
