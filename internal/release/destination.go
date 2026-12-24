package release

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// rootEntries are the names a Chuck application root may hold. Anything else
// means the directory belongs to something else.
var rootEntries = map[string]bool{
	"admissions": true, "bin": true, "current": true, "install.lock": true, "previous": true,
	"release-state": true, "staging": true, "versions": true,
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
		if !rootEntries[e.Name()] && !strings.HasPrefix(e.Name(), ".pointer-") {
			return refuse("it contains " + e.Name() + ", which is not part of a Chuck installation")
		}
	}
	versions, err := os.ReadDir(l.VersionsDir())
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, e := range versions {
		if versionFromName(e.Name()) == "" {
			return refuse("it holds " + e.Name() + ", which is not a " + hostTarget.ID + " release")
		}
	}
	return nil
}

func contains(parent, path string) bool {
	rel, err := filepath.Rel(parent, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
