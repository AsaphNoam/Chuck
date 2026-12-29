package release

import (
	"fmt"
	"os"
	"path/filepath"
)

// CanInstallProviderFreeWithLock identifies the one case where the verified
// installer binary can take over from a selected writer that requires bundles.
// The caller holds the install lock through this check and InstallWithLock.
func (l *Layout) CanInstallProviderFreeWithLock(archive string, m ReleaseManifest) (bool, error) {
	writer, err := l.readWriter()
	if err != nil {
		return false, l.recoveryError(err)
	}
	if !newerWriter(m.Version, writer.Version) {
		return false, nil
	}
	if err := l.verifyWriter(writer); err != nil {
		return false, l.recoveryError(err)
	}
	name := VersionDirName(writer.Version)
	a, err := l.readAdmission(name)
	if err != nil {
		return false, l.recoveryError(err)
	}
	selectedDir := l.VersionDir(name)
	selectedPath := filepath.Join(selectedDir, internalManifestName)
	if err := requirePhysicalPath(selectedPath); err != nil {
		return false, l.recoveryError(err)
	}
	sum, err := ChecksumFile(selectedPath)
	if err != nil || sum != a.Manifest {
		return false, l.recoveryError(fmt.Errorf("selected writer manifest does not match its admission"))
	}
	selected, err := ReadInternalManifest(selectedDir)
	if err != nil {
		return false, l.recoveryError(err)
	}
	if selected.Layout != "" {
		return false, nil
	}

	if err := VerifyArchive(archive, m); err != nil {
		return false, err
	}
	if err := ensureReleaseDir(l.StagingDir()); err != nil {
		return false, err
	}
	scratch, err := os.MkdirTemp(l.StagingDir(), "stage-layout-*")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(scratch)
	top, err := ExtractArchive(archive, scratch)
	if err != nil {
		return false, err
	}
	if top != VersionDirName(m.Version) {
		return false, fmt.Errorf("archive top-level %q does not match expected %q", top, VersionDirName(m.Version))
	}
	dir := filepath.Join(scratch, top)
	candidate, err := ReadInternalManifest(dir)
	if err != nil || candidate.Layout != InstalledProvidersLayout {
		return false, err
	}
	incoming, err := inspectRelease(dir, m.Version)
	if err != nil {
		return false, err
	}
	exe, err := executablePath()
	if err != nil {
		return false, err
	}
	digest, err := ChecksumFile(exe)
	if err != nil {
		return false, err
	}
	if digest != incoming.Executable {
		return false, fmt.Errorf("the first provider-free install must run the verified candidate executable")
	}
	return true, nil
}
