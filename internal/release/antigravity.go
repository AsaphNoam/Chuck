package release

import (
	"debug/macho"
	"fmt"
	"os"
	"path/filepath"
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
