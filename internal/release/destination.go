package release

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// rootDirs and rootEntries are the names a Chuck application root may hold.
// Anything else means the directory belongs to something else.
var (
	rootDirs    = []string{"admissions", "bin", "release-state", "staging", "versions"}
	rootEntries = map[string]bool{"current": true, "install.lock": true, "previous": true}
)

// Preflight decides whether this host and application root may be installed
// into, updated or rolled back. Every mutation calls it before it creates,
// locks or recovers anything (TS-06.R40, R42).
func (l *Layout) Preflight(chuckHome string) error {
	if err := CheckHost(); err != nil {
		return err
	}
	if err := l.CheckDestination(chuckHome); err != nil {
		return err
	}
	return l.checkCutover()
}

// CheckDestination refuses an Ubuntu application root that overlaps the Chuck
// home, belongs to something else or holds another target's releases, before
// anything in it changes (TS-06.R42). The bootstrap applies the same rules
// before it can run this binary. Mac roots keep their released behavior.
func (l *Layout) CheckDestination(chuckHome string) error {
	if hostTarget.GOOS != "linux" {
		return nil
	}
	refuse := func(reason string) error {
		return fmt.Errorf("cannot install in %s: %s; choose another CHUCK_APP_ROOT", l.root, reason)
	}
	home := NewLayout(chuckHome).root
	if contains(l.root, home) || contains(home, l.root) {
		return refuse("it overlaps the Chuck home " + home)
	}
	if user, err := os.UserHomeDir(); err != nil {
		return err
	} else if contains(l.root, NewLayout(user).root) {
		return refuse("it contains your home directory")
	}
	info, err := os.Lstat(l.root)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return refuse("it is not a directory")
	}
	if int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return refuse("another user owns it")
	}
	entries, err := os.ReadDir(l.root)
	if err != nil {
		return err
	}
	for _, e := range entries {
		// Interrupted pointer publications leave .pointer-* links behind.
		if !rootEntries[e.Name()] && !isRootDir(e.Name()) && !strings.HasPrefix(e.Name(), ".pointer-") {
			return refuse("it contains " + e.Name() + ", which is not part of a Chuck installation")
		}
		if isRootDir(e.Name()) && !e.IsDir() {
			return refuse("its " + e.Name() + " is not a directory")
		}
	}

	// Familiar names prove nothing. Chuck creates its empty lock file before it
	// puts anything into a root, and seals a seed before it writes the command.
	lock, err := os.Lstat(l.LockPath())
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err == nil && (!lock.Mode().IsRegular() || lock.Size() != 0) {
		return refuse("its install.lock was not created by Chuck")
	}
	if os.IsNotExist(err) && !l.Converted() {
		for _, e := range entries {
			if !isRootDir(e.Name()) {
				return refuse("it contains " + e.Name() + ", but Chuck has not installed anything there")
			}
			if inside, err := readDirNames(filepath.Join(l.root, e.Name())); err != nil {
				return err
			} else if len(inside) != 0 {
				return refuse("it contains " + e.Name() + "/" + inside[0] + ", but Chuck has not installed anything there")
			}
		}
	}
	if _, err := os.Lstat(l.ShimPath()); err == nil && !l.Converted() && !l.isStableShim() {
		return refuse("its bin/chuck was not installed by Chuck")
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	staged, err := readDirNames(l.StagingDir())
	if err != nil {
		return err
	}
	for _, name := range staged {
		if !l.ownsStaging(name) {
			return refuse("it contains staging/" + name + ", which Chuck did not create")
		}
	}
	versions, err := readDirNames(l.VersionsDir())
	if err != nil {
		return err
	}
	for _, name := range versions {
		if versionFromName(name) == "" {
			return refuse("it holds " + name + ", which is not a " + hostTarget.ID + " release")
		}
	}
	return nil
}

// ownsStaging reports whether an interrupted run left this staging entry. The
// bootstrap clears its own download directories, so one may hold nothing, at
// any depth, but the files it downloads and extracts; partial cleanup still
// leaves only those names.
func (l *Layout) ownsStaging(name string) bool {
	if strings.HasPrefix(name, "stage-") {
		return true
	}
	dir := filepath.Join(l.StagingDir(), name)
	if len(name) != len("bootstrap.")+6 || !strings.HasPrefix(name, "bootstrap.") {
		return false
	}
	err := filepath.WalkDir(dir, func(path string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		build, rest, _ := strings.Cut(filepath.ToSlash(rel), "/")
		file := false
		switch {
		case rel == "." || versionFromName(build) != "" && (rest == "" || rest == "libexec"):
		case rel == hostTarget.Manifest,
			rest == "" && strings.HasSuffix(build, ".tar.gz") && versionFromName(strings.TrimSuffix(build, ".tar.gz")) != "",
			versionFromName(build) != "" && rest == "libexec/chuck":
			file = true
		default:
			return errNotOurs
		}
		if file && !e.Type().IsRegular() || !file && !e.IsDir() {
			return errNotOurs
		}
		return nil
	})
	return err == nil
}

var errNotOurs = errors.New("not created by Chuck")

func isRootDir(name string) bool {
	return slices.Contains(rootDirs, name)
}

// readDirNames lists a directory. One that is absent, including because its
// owner just finished with it, is empty.
func readDirNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names, nil
}

func contains(parent, path string) bool {
	rel, err := filepath.Rel(parent, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
