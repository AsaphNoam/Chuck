package release

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErrRecovered distinguishes a recovery-only installer invocation from an
// activation. The outer installer must propagate its exit status.
var ErrRecovered = errors.New("release recovery completed")

type releaseSelection struct {
	Name string `json:"name"`
	Tree string `json:"tree"`
}

type releasePair struct {
	Current  releaseSelection `json:"current"`
	Previous releaseSelection `json:"previous"`
}

type releaseIntent struct {
	Before releasePair `json:"before"`
	After  releasePair `json:"after"`
}

func (l *Layout) stateDir() string             { return filepath.Join(l.root, "release-state") }
func (l *Layout) statePath(name string) string { return filepath.Join(l.stateDir(), name) }

// Converted reports whether the cutover seed was sealed. A malformed seed
// still owns the root and must be repaired without importing legacy pointers.
func (l *Layout) Converted() bool {
	_, err := os.Lstat(l.statePath("seed.json"))
	return !os.IsNotExist(err)
}

// checkCutover refuses a root whose sealed seed is gone although a cutover
// happened. Such a root looks like a fresh one, and seeding it again would
// replace the live selection with the legacy pointers, or with nothing
// (TS-06.R39). An installation interrupted before sealing leaves none of this
// evidence: it has no intent, no stable command, and has only ever selected
// the legacy releases it was importing.
func (l *Layout) checkCutover() error {
	if l.Converted() {
		return nil
	}
	evidence := ""
	if l.PendingRecovery() {
		evidence = "a release change is pending"
	} else if l.isStableShim() {
		evidence = "the stable Chuck command is installed"
	}
	var names []string
	for _, which := range []string{"current", "previous"} {
		name, err := readReleasePointer(l.statePath(which), "../versions/")
		if err != nil {
			evidence = "its " + which + " selection is unreadable"
		}
		names = append(names, name)
	}
	var pair releasePair
	if err := readReleaseRecord(l.statePath("pair.json"), &pair); err == nil {
		names = append(names, pair.Current.Name, pair.Previous.Name)
	} else if !os.IsNotExist(err) {
		evidence = "its recorded release pair is unreadable"
	}
	for _, name := range names {
		if name == "" {
			continue
		}
		if a, err := l.readAdmission(name); err != nil || !a.Legacy {
			evidence = "it selects " + name
			break
		}
	}
	// A writer may have sealed its seed while this one was looking.
	if evidence == "" || l.Converted() {
		return nil
	}
	return fmt.Errorf("the installation record %s is missing, although %s; nothing was changed. "+
		"Restore that file from a backup, or install into a separate application root by setting CHUCK_APP_ROOT",
		l.statePath("seed.json"), evidence)
}

func readReleasePointer(path, prefix string) (string, error) {
	raw, err := os.Readlink(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	name := strings.TrimPrefix(raw, prefix)
	if raw != prefix+name || versionFromName(name) == "" {
		return "", fmt.Errorf("unexpected release pointer %s", path)
	}
	return name, nil
}

func (l *Layout) rawPair() (string, string, error) {
	cur, err := readReleasePointer(l.statePath("current"), "../versions/")
	if err != nil {
		return "", "", err
	}
	prev, err := readReleasePointer(l.statePath("previous"), "../versions/")
	return cur, prev, err
}

func (l *Layout) checkedSelection(name string) (releaseSelection, error) {
	if name == "" {
		return releaseSelection{}, nil
	}
	a, err := l.verifyAdmission(name)
	if err != nil {
		return releaseSelection{}, fmt.Errorf("verify %s: %w", name, err)
	}
	return releaseSelection{Name: name, Tree: a.Tree}, nil
}

func (l *Layout) checkedPair(current, previous string) (releasePair, error) {
	if previous != "" && (previous == current || current == "") {
		return releasePair{}, fmt.Errorf("invalid release pair")
	}
	cur, err := l.checkedSelection(current)
	if err != nil {
		return releasePair{}, err
	}
	prev, err := l.checkedSelection(previous)
	return releasePair{Current: cur, Previous: prev}, err
}

func (l *Layout) seedCutover(current, previous string, writer writerSelection) error {
	if previous != "" && (previous == current || current == "") {
		return fmt.Errorf("invalid legacy release pair")
	}
	for _, name := range []string{current, previous} {
		if name == "" {
			continue
		}
		a, err := inspectRelease(l.VersionDir(name), versionFromName(name))
		if err != nil {
			return err
		}
		if !a.Legacy {
			return fmt.Errorf("legacy pointer selects a supporting release: %s", name)
		}
		if existing, err := l.readAdmission(name); err == nil {
			a.Archive = existing.Archive
			if a != existing {
				return fmt.Errorf("legacy release identity changed: %s", name)
			}
		} else if !os.IsNotExist(err) {
			return err
		} else if err := writeReleaseRecord(l.admissionPath(name), a); err != nil {
			return err
		}
	}
	pair, err := l.checkedPair(current, previous)
	if err != nil {
		return err
	}
	if err := l.publishWriter(writer); err != nil {
		return err
	}
	if err := l.publishEffectivePointer("current", current); err != nil {
		return err
	}
	if err := l.publishEffectivePointer("previous", previous); err != nil {
		return err
	}
	if err := writeReleaseRecord(l.statePath("pair.json"), pair); err != nil {
		return err
	}
	return writeReleaseRecord(l.statePath("seed.json"), pair)
}

func (l *Layout) publishEffectivePointer(which, name string) error {
	path := l.statePath(which)
	if name != "" {
		return replacePointer(path, "../versions/"+name)
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return fsyncDir(l.stateDir())
}

func (l *Layout) readIntent() (releaseIntent, error) {
	var intent releaseIntent
	err := readReleaseRecord(l.statePath("intent.json"), &intent)
	return intent, err
}

// PendingRecovery is read-only, including when a record is malformed.
func (l *Layout) PendingRecovery() bool {
	_, err := os.Lstat(l.statePath("intent.json"))
	return !os.IsNotExist(err)
}

// PendingRecoveryReport describes pending recovery without consulting any
// release manifest, so a corrupt or unreadable selection still reports the raw
// pointers, the recorded intent and the repair action (TS-06.R39). It is
// read-only. The effective selection is labeled unverified when its admitted
// identity no longer checks.
func (l *Layout) PendingRecoveryReport() string {
	var b strings.Builder
	b.WriteString("Chuck has pending release recovery.")
	// Each pointer is read on its own, so one unreadable pointer cannot hide
	// the other.
	label := func(which string) string {
		name, err := readReleasePointer(l.statePath(which), "../versions/")
		if err != nil {
			return "unreadable (" + err.Error() + ")"
		}
		if _, err := l.checkedSelection(name); err != nil {
			return selectionLabel(name) + " (unverified: " + err.Error() + ")"
		}
		return selectionLabel(name)
	}
	fmt.Fprintf(&b, "\nEffective selection: current %s, previous %s.", label("current"), label("previous"))
	if intent, err := l.readIntent(); err != nil {
		fmt.Fprintf(&b, "\nPending intent: unreadable (%v).", err)
	} else {
		fmt.Fprintf(&b, "\nPending intent: current %s, previous %s -> current %s, previous %s.",
			selectionLabel(intent.Before.Current.Name), selectionLabel(intent.Before.Previous.Name),
			selectionLabel(intent.After.Current.Name), selectionLabel(intent.After.Previous.Name))
	}
	b.WriteString("\nRun 'chuck update' or the supporting Chuck installer to settle it, or use a separate application root if recovery cannot complete.")
	return b.String()
}

func (l *Layout) recoveryError(err error) error {
	current, _, _ := l.rawPair()
	return fmt.Errorf("release recovery for %s: %w; retry with the supporting Chuck installer or use a separate application root", selectionLabel(current), err)
}

func selectionLabel(name string) string {
	if name == "" {
		return "(none)"
	}
	return versionFromName(name)
}

func (l *Layout) validateCutover() error {
	var seed releasePair
	if err := readReleaseRecord(l.statePath("seed.json"), &seed); err != nil {
		return l.recoveryError(err)
	}
	for _, selection := range []releaseSelection{seed.Current, seed.Previous} {
		if selection != (releaseSelection{}) && (versionFromName(selection.Name) == "" || !validDigest(selection.Tree)) {
			return l.recoveryError(fmt.Errorf("invalid cutover seed"))
		}
	}
	if seed.Previous.Name != "" && (seed.Current.Name == "" || seed.Current.Name == seed.Previous.Name) {
		return l.recoveryError(fmt.Errorf("invalid cutover seed pair"))
	}
	return nil
}

func (l *Layout) committedPair() (releasePair, error) {
	var recorded releasePair
	if err := readReleaseRecord(l.statePath("pair.json"), &recorded); err != nil {
		return releasePair{}, l.recoveryError(err)
	}
	current, previous, err := l.rawPair()
	if err != nil {
		return releasePair{}, l.recoveryError(err)
	}
	pair, err := l.checkedPair(current, previous)
	if err != nil {
		return releasePair{}, l.recoveryError(err)
	}
	if pair != recorded {
		return releasePair{}, l.recoveryError(fmt.Errorf("release pointers differ from the committed pair"))
	}
	return pair, nil
}

// Recover settles an interrupted pair publication under the install lock.
// A nonempty report means the caller must finish without another transition.
func (l *Layout) Recover() (string, error) {
	if !l.Converted() {
		return "", nil
	}
	if err := l.validateCutover(); err != nil {
		return "", err
	}
	intent, err := l.readIntent()
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", l.recoveryError(err)
	}
	before, after := intent.Before, intent.After
	if after.Current.Name == "" || after.Previous != before.Current || after.Current.Name == before.Current.Name {
		return "", l.recoveryError(fmt.Errorf("invalid pointer intent"))
	}
	var committed releasePair
	if err := readReleaseRecord(l.statePath("pair.json"), &committed); err != nil {
		return "", l.recoveryError(err)
	}
	for _, pair := range []releasePair{before, after} {
		verified, err := l.checkedPair(pair.Current.Name, pair.Previous.Name)
		if err != nil || verified != pair {
			return "", l.recoveryError(fmt.Errorf("pointer intent identity no longer matches: %v", err))
		}
	}
	cur, prev, err := l.rawPair()
	if err != nil {
		return "", l.recoveryError(err)
	}
	var settled releasePair
	switch {
	case cur == before.Current.Name && prev == before.Previous.Name:
		settled = before
	case cur == after.Current.Name && (prev == before.Previous.Name || prev == after.Previous.Name):
		settled = after
	default:
		return "", l.recoveryError(fmt.Errorf("raw release pointers do not match the pending intent"))
	}
	if committed != before && committed != settled {
		return "", l.recoveryError(fmt.Errorf("pointer intent does not match the committed pair"))
	}
	if err := l.settlePair(settled); err != nil {
		return "", l.recoveryError(err)
	}
	return pairReport(settled.Current.Name, settled.Previous.Name), nil
}

func pairReport(current, previous string) string {
	return fmt.Sprintf("current %s, previous %s; retry the requested operation if still needed",
		selectionLabel(current), selectionLabel(previous))
}

func (l *Layout) settlePair(pair releasePair) error {
	if err := l.publishEffectivePointer("previous", pair.Previous.Name); err != nil {
		return err
	}
	current, previous, err := l.rawPair()
	if err != nil || current != pair.Current.Name || previous != pair.Previous.Name {
		return fmt.Errorf("pointer readback failed: %v", err)
	}
	if err := writeReleaseRecord(l.statePath("pair.json"), pair); err != nil {
		return err
	}
	if err := os.Remove(l.statePath("intent.json")); err != nil {
		return err
	}
	return fsyncDir(l.stateDir())
}

func (l *Layout) transition(before releasePair, next releaseSelection) error {
	if before.Current == next {
		return nil
	}
	proposed := releasePair{Current: next, Previous: before.Current}
	intent := releaseIntent{Before: before, After: proposed}
	if err := writeReleaseRecord(l.statePath("intent.json"), intent); err != nil {
		return l.recoveryError(err)
	}
	if err := l.publishEffectivePointer("current", next.Name); err != nil {
		return l.recoveryError(err)
	}
	if err := l.settlePair(proposed); err != nil {
		return l.recoveryError(err)
	}
	return nil
}
