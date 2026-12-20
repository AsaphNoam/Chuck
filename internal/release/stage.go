package release

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// StageArchive verifies a downloaded archive against its release manifest,
// extracts it into a same-filesystem staging area, verifies the extracted layout
// and internal manifest, then moves the version directory into versions/ with a
// single rename. It returns the version directory name; the caller Activates it.
//
// Every failure path preserves the current and previous runtimes and cleans up
// staging, so an interrupted, corrupt, or mislabeled download never reaches the
// stable command (FS-10.R8, TS-06.R17, TS-05.R12). Re-staging a version already
// present is idempotent: immutable version directories are reused, never
// overwritten, so a re-run cannot disturb a runtime a process is executing from.
func (l *Layout) StageArchive(archivePath string, m ReleaseManifest) (string, error) {
	if err := l.EnsureLayout(); err != nil {
		return "", err
	}
	if err := VerifyArchive(archivePath, m); err != nil {
		return "", fmt.Errorf("verify archive: %w", err)
	}

	if err := ensureReleaseDir(l.StagingDir()); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(l.StagingDir(), "stage-*")
	if err != nil {
		return "", err
	}
	// Best-effort cleanup: on success the version dir has been renamed out of tmp,
	// so only scratch remains; on failure this removes the partial extraction.
	defer os.RemoveAll(tmp)

	top, err := ExtractArchive(archivePath, tmp)
	if err != nil {
		return "", fmt.Errorf("extract archive: %w", err)
	}
	name := VersionDirName(m.Version)
	if top != name {
		return "", fmt.Errorf("archive top-level %q does not match expected %q", top, name)
	}
	extracted := filepath.Join(tmp, top)
	incoming, err := inspectRelease(extracted, m.Version)
	if err != nil {
		return "", err
	}
	incoming.Archive = strings.ToLower(m.SHA256)

	dest := l.VersionDir(name)
	recorded, readErr := l.readAdmission(name)
	if readErr == nil && recorded.Archive != "" && recorded != incoming {
		return "", fmt.Errorf("release %s conflicts with its previously verified archive", name)
	}
	if readErr != nil && !os.IsNotExist(readErr) {
		return "", readErr
	}
	if _, statErr := os.Lstat(dest); statErr == nil {
		actual, err := inspectRelease(dest, m.Version)
		actual.Archive = incoming.Archive
		if err != nil || actual != incoming {
			return "", fmt.Errorf("existing release %s differs from the verified archive; preserve the directory and use a separate application root", name)
		}
		if readErr == nil && recorded == incoming {
			return name, nil
		}
	} else if !os.IsNotExist(statErr) {
		return "", statErr
	} else {
		if readErr == nil {
			return "", fmt.Errorf("retained release %s is missing; use a separate application root", name)
		}
		if err := filepath.WalkDir(extracted, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && entry.IsDir() {
				err = fsyncDir(path)
			}
			return err
		}); err != nil {
			return "", err
		}
		if err := os.Rename(extracted, dest); err != nil {
			return "", fmt.Errorf("install version %s: %w", name, err)
		}
		if err := fsyncDir(l.VersionsDir()); err != nil {
			return "", err
		}
	}
	if err := writeReleaseRecord(l.admissionPath(name), incoming); err != nil {
		return "", err
	}
	return name, nil
}
