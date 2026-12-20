package release

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

type writerSelection struct{ Digest, Version string }

func (l *Layout) writerPath(s writerSelection) string {
	return l.statePath("writer-" + s.Digest)
}

func (l *Layout) readWriter() (writerSelection, error) {
	path := l.statePath("writer")
	info, err := os.Lstat(path)
	if err != nil {
		return writerSelection{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > 256 {
		return writerSelection{}, fmt.Errorf("invalid writer selection")
	}
	if err := requirePhysicalPath(path); err != nil {
		return writerSelection{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return writerSelection{}, err
	}
	digest, version, ok := strings.Cut(strings.TrimSuffix(string(data), "\n"), " ")
	if !ok || !validDigest(digest) || !releaseVersion.MatchString(version) {
		return writerSelection{}, fmt.Errorf("invalid writer selection")
	}
	return writerSelection{Digest: digest, Version: version}, nil
}

func (l *Layout) verifyWriter(s writerSelection) error {
	a, err := l.readAdmission(VersionDirName(s.Version))
	if err != nil || a.Legacy || a.Executable != s.Digest {
		return fmt.Errorf("writer selection does not match a supporting archive admission")
	}
	path := l.writerPath(s)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 ||
		info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return fmt.Errorf("missing or invalid stable release writer")
	}
	if err := requirePhysicalPath(path); err != nil {
		return err
	}
	actual, err := ChecksumFile(path)
	if err != nil || actual != s.Digest {
		return fmt.Errorf("stable release writer digest changed")
	}
	return nil
}

// SelectedWriter verifies the writer's record and physical executable. The
// caller rechecks this identity under the install lock before any mutation.
func (l *Layout) SelectedWriter() (string, error) {
	s, err := l.readWriter()
	if err == nil {
		err = l.verifyWriter(s)
	}
	if err != nil {
		return "", l.recoveryError(err)
	}
	return l.writerPath(s), nil
}

func (l *Layout) copyWriter(s writerSelection) error {
	source := filepath.Join(l.VersionDir(VersionDirName(s.Version)), "libexec", "chuck")
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := publishFile(l.writerPath(s), 0o700, func(out io.Writer) error {
		_, err := io.Copy(out, in)
		return err
	}); err != nil {
		return err
	}
	return l.verifyWriter(s)
}

func (l *Layout) publishWriter(s writerSelection) error {
	if l.verifyWriter(s) != nil {
		if err := l.copyWriter(s); err != nil {
			return err
		}
	}
	return publishFile(l.statePath("writer"), 0o600, func(w io.Writer) error {
		_, err := fmt.Fprintln(w, s.Digest, s.Version)
		return err
	})
}

// RunningWriter checks the executing file path, rather than trusting a
// caller-controlled environment marker to identify the dispatched writer.
func (l *Layout) RunningWriter() (bool, error) {
	exe, err := executablePath()
	if err != nil {
		return false, err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return false, err
	}
	if filepath.Dir(exe) != l.stateDir() || !strings.HasPrefix(filepath.Base(exe), "writer-") {
		return false, nil
	}
	path, err := l.SelectedWriter()
	if err != nil {
		return false, err
	}
	if exe != path {
		return false, fmt.Errorf("the release writer changed; retry the command")
	}
	return true, nil
}

func newerWriter(candidate, selected string) bool {
	core := func(v string) (string, string) {
		v, _, _ = strings.Cut(v, "+")
		numeric, pre, _ := strings.Cut(v, "-")
		return numeric, pre
	}
	a, aPre := core(candidate)
	b, bPre := core(selected)
	aParts, bParts := strings.Split(a, "."), strings.Split(b, ".")
	for i := range aParts {
		x, e1 := strconv.ParseUint(aParts[i], 10, 64)
		y, e2 := strconv.ParseUint(bParts[i], 10, 64)
		if e1 != nil || e2 != nil {
			return false
		}
		if x != y {
			return x > y
		}
	}
	if aPre == "" || bPre == "" {
		return aPre == "" && bPre != ""
	}
	aParts, bParts = strings.Split(aPre, "."), strings.Split(bPre, ".")
	for i := 0; i < min(len(aParts), len(bParts)); i++ {
		if aParts[i] == bParts[i] {
			continue
		}
		x, e1 := strconv.ParseUint(aParts[i], 10, 64)
		y, e2 := strconv.ParseUint(bParts[i], 10, 64)
		switch {
		case e1 == nil && e2 == nil:
			return x > y
		case e1 != nil && e2 != nil:
			return aParts[i] > bParts[i]
		default:
			return e1 != nil
		}
	}
	return len(aParts) > len(bParts)
}
