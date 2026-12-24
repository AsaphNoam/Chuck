package release

import "fmt"

// Install is the single staged install/update transaction shared by the
// bootstrap installer and `chuck update` (INV §2). Under the install lock it
// verifies and stages the archive, activates it (recording the outgoing runtime
// as previous), and rewrites the stable shim. It never writes user configuration
// or credentials, and never signals a running dashboard (TS-06.R16–R19).
//
// A failure before commit preserves the current selection. After commit, the
// intent is the authority for settling the outgoing selection on retry.
func (l *Layout) Install(archivePath string, m ReleaseManifest) (string, error) {
	lk, err := l.Lock()
	if err != nil {
		return "", err
	}
	defer lk.Release()
	return l.InstallWithLock(archivePath, m)
}

// InstallWithLock performs the install transaction while the caller holds l's
// install lock. It lets an updater claim the lock before it resolves release
// metadata or downloads an archive, and lets the bootstrap's lockf wrapper hold
// the same claim from its initial release lookup through activation.
//
// Callers must not invoke this without a held Layout lock (TS-06.R19).
func (l *Layout) InstallWithLock(archivePath string, m ReleaseManifest) (string, error) {
	if err := l.checkCutover(); err != nil {
		return "", err
	}
	converted := l.Converted()
	repairedWriter := false
	if converted {
		if err := VerifyArchive(archivePath, m); err != nil {
			return "", err
		}
		if err := l.validateCutover(); err != nil {
			return "", err
		}
		selected, err := l.readWriter()
		if err != nil {
			return "", l.recoveryError(err)
		}
		if err := l.verifyWriter(selected); err != nil {
			if selected.Version != m.Version {
				return "", l.recoveryError(fmt.Errorf("%w; use the installer for Chuck %s", err, selected.Version))
			}
			name, err := l.StageArchive(archivePath, m)
			if err != nil {
				return "", l.recoveryError(err)
			}
			a, err := l.readAdmission(name)
			if err != nil || a.Legacy || a.Executable != selected.Digest {
				return "", l.recoveryError(fmt.Errorf("archive cannot restore the selected writer"))
			}
			if err := l.copyWriter(selected); err != nil {
				return "", l.recoveryError(err)
			}
			repairedWriter = true
		}
		repairedShim := !l.shimMatches()
		if repairedShim {
			// The caller uses a checksum-verified installer to repair the shim.
			if err := l.WriteShim(); err != nil {
				return "", l.recoveryError(err)
			}
		}
		report, err := l.Recover()
		if err != nil {
			return "", err
		}
		if report != "" {
			return "", fmt.Errorf("%w: %s", ErrRecovered, report)
		}
		if repairedShim || repairedWriter {
			pair, err := l.committedPair()
			if err != nil {
				return "", err
			}
			return "", fmt.Errorf("%w: %s", ErrRecovered, pairReport(pair.Current.Name, pair.Previous.Name))
		}
	}

	name, err := l.StageArchive(archivePath, m)
	if err != nil {
		return "", err
	}
	a, err := l.readAdmission(name)
	if err != nil {
		return "", err
	}
	if !converted && a.Legacy {
		if err := l.Activate(name); err != nil {
			return "", err
		}
		return name, l.WriteShim()
	}
	candidate := writerSelection{Digest: a.Executable, Version: m.Version}
	if !converted {
		cur, err := readReleasePointer(l.CurrentLink(), "versions/")
		if err != nil {
			return "", l.recoveryError(err)
		}
		prev, err := readReleasePointer(l.PreviousLink(), "versions/")
		if err != nil {
			return "", l.recoveryError(err)
		}
		if err := l.seedCutover(cur, prev, candidate); err != nil {
			return "", l.recoveryError(err)
		}
		if err := l.WriteShim(); err != nil {
			return "", l.recoveryError(err)
		}
	}
	before, err := l.committedPair()
	if err != nil {
		return "", err
	}
	if err := fsyncDir(l.BinDir()); err != nil {
		return "", l.recoveryError(err)
	}
	if converted && !a.Legacy {
		selected, err := l.readWriter()
		if err != nil {
			return "", l.recoveryError(err)
		}
		if newerWriter(candidate.Version, selected.Version) {
			if err := l.publishWriter(candidate); err != nil {
				return "", l.recoveryError(err)
			}
		}
	}
	return name, l.transition(before, releaseSelection{Name: name, Tree: a.Tree})
}

// PreviousIsLegacy lets rollback disclose the effective provider behavior
// before selecting a predecessor.
func (l *Layout) PreviousIsLegacy() bool {
	if !l.Converted() {
		return false
	}
	name, ok, err := l.Previous()
	if err != nil || !ok {
		return false
	}
	a, err := l.readAdmission(name)
	return err == nil && a.Legacy
}
