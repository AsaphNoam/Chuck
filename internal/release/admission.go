package release

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type admission struct {
	Tree       string `json:"tree"`
	Manifest   string `json:"manifest"`
	Executable string `json:"executable"`
	Archive    string `json:"archive,omitempty"`
	Legacy     bool   `json:"legacy"`
}

func requirePhysicalPath(path string) error {
	actual, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if actual != filepath.Clean(path) {
		return fmt.Errorf("release path is linked: %s", path)
	}
	return nil
}

func validDigest(s string) bool {
	_, err := hex.DecodeString(s)
	return len(s) == sha256.Size*2 && err == nil && s == strings.ToLower(s)
}

func versionFromName(name string) string {
	version := strings.TrimSuffix(strings.TrimPrefix(name, "chuck-"), "-"+hostTarget.ID)
	if !releaseVersion.MatchString(version) || name != VersionDirName(version) {
		return ""
	}
	return version
}

func inspectRelease(dir, version string) (admission, error) {
	if err := requirePhysicalPath(dir); err != nil {
		return admission{}, err
	}
	if err := VerifyLayout(dir); err != nil {
		return admission{}, err
	}
	if err := verifyInternalManifest(dir, version); err != nil {
		return admission{}, err
	}
	name, err := manifestName(dir)
	if err != nil {
		return admission{}, err
	}
	var result admission
	result.Legacy = name == legacyManifestName
	tree := sha256.New()
	for _, entrypoint := range []string{"bin/chuck", "libexec/chuck"} {
		info, err := os.Lstat(filepath.Join(dir, entrypoint))
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
			return admission{}, fmt.Errorf("release entrypoint is not a regular executable: %s", entrypoint)
		}
	}
	err = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("release entry is not a regular file: %s", rel)
		}
		digest, err := ChecksumFile(path)
		if err != nil {
			return err
		}
		fmt.Fprintf(tree, "%q %o %s\n", rel, info.Mode().Perm(), digest)
		switch rel {
		case name:
			result.Manifest = digest
		case "libexec/chuck":
			result.Executable = digest
		}
		return nil
	})
	if err != nil {
		return admission{}, err
	}
	result.Tree = hex.EncodeToString(tree.Sum(nil))
	return result, nil
}

func (l *Layout) admissionPath(name string) string {
	return filepath.Join(l.root, "admissions", name+".json")
}

func (l *Layout) readAdmission(name string) (admission, error) {
	var a admission
	if versionFromName(name) == "" {
		return a, fmt.Errorf("invalid release directory %q", name)
	}
	if err := readReleaseRecord(l.admissionPath(name), &a); err != nil {
		return a, err
	}
	if !validDigest(a.Tree) || !validDigest(a.Manifest) || !validDigest(a.Executable) ||
		!(validDigest(a.Archive) || (a.Legacy && a.Archive == "")) {
		return a, fmt.Errorf("invalid admission for %s", name)
	}
	return a, nil
}

func (l *Layout) verifyAdmission(name string) (admission, error) {
	recorded, err := l.readAdmission(name)
	if err != nil {
		return admission{}, err
	}
	actual, err := inspectRelease(l.VersionDir(name), versionFromName(name))
	if err != nil {
		return admission{}, err
	}
	actual.Archive = recorded.Archive
	if actual != recorded {
		return admission{}, fmt.Errorf("release %s no longer matches its admitted identity", name)
	}
	return recorded, nil
}

func readReleaseRecord(path string, record any) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > 16<<10 {
		return fmt.Errorf("invalid release record %s", path)
	}
	if err := requirePhysicalPath(path); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	dec := json.NewDecoder(io.LimitReader(f, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(record); err != nil {
		return fmt.Errorf("invalid release record %s: %w", path, err)
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return fmt.Errorf("invalid trailing data in release record %s", path)
	}
	return nil
}

func writeReleaseRecord(path string, record any) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return publishFile(path, 0o600, func(w io.Writer) error {
		_, err := w.Write(append(data, '\n'))
		return err
	})
}

func ensureReleaseDir(dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return err
	}
	if err := requirePhysicalPath(dir); err != nil {
		return err
	}
	return fsyncDir(filepath.Dir(dir))
}

func publishFile(path string, mode os.FileMode, write func(io.Writer) error) error {
	dir := filepath.Dir(path)
	if err := ensureReleaseDir(dir); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".publish-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := tmp.Chmod(mode); err != nil {
		return err
	}
	if err := write(tmp); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	return fsyncDir(dir)
}
