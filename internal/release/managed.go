package release

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// executablePath is the running executable. Tests substitute a disposable
// managed path to exercise root binding without installing a binary.
var executablePath = os.Executable

// managedRoot returns the application root that physically contains the
// running executable when it is a version's bootstrap entrypoint
// (<root>/versions/<name>/libexec/chuck) or a stable release writer
// (<root>/release-state/writer-<digest>). Other executables, such as a source
// build or an extracted installer archive, are not bound to a root.
func managedRoot() (string, bool, error) {
	exe, err := executablePath()
	if err != nil {
		return "", false, err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return "", false, err
	}
	dir, base := filepath.Dir(exe), filepath.Base(exe)
	if filepath.Base(dir) == "release-state" && strings.HasPrefix(base, "writer-") &&
		validDigest(strings.TrimPrefix(base, "writer-")) {
		return filepath.Dir(dir), true, nil
	}
	version := filepath.Dir(dir)
	if base == "chuck" && filepath.Base(dir) == "libexec" && versionFromName(filepath.Base(version)) != "" &&
		filepath.Base(filepath.Dir(version)) == "versions" {
		return filepath.Dir(filepath.Dir(version)), true, nil
	}
	return "", false, nil
}

// OpenForUpdate binds a managed update entry to the application root that
// physically contains it (TS-06.R39). A direct version command therefore
// cannot address the default root or an ambient override instead of its own
// installation. An explicit override naming another root is refused rather
// than silently ignored. Unmanaged executables keep AppRoot resolution.
func OpenForUpdate() (*Layout, error) {
	root, managed, err := managedRoot()
	if err != nil {
		return nil, fmt.Errorf("resolve running Chuck executable: %w", err)
	}
	if !managed {
		return Open()
	}
	own := NewLayout(root)
	if v := strings.TrimSpace(os.Getenv(appRootEnv)); v != "" {
		requested, err := AppRoot()
		if err != nil {
			return nil, err
		}
		if NewLayout(requested).Root() != own.Root() {
			return nil, fmt.Errorf("this Chuck executable belongs to application root %s, but %s names %s; unset %s or run the chuck command of that application root",
				own.Root(), appRootEnv, requested, appRootEnv)
		}
	}
	return own, nil
}
