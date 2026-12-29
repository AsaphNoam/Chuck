package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"debug/buildinfo"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// InstallerAsset is the bootstrap published beside the archives.
const InstallerAsset = "install.sh"

// VerifyAssets checks release assets collected from separate builders before
// anything is published (TS-06.R44). dir must hold exactly one archive and
// manifest for each target plus the installer. revision, when set, is the
// source commit every binary must have been built from; without it the
// binaries must still agree with each other.
func VerifyAssets(dir, version, revision string, targets []ReleaseTarget) error {
	if !releaseVersion.MatchString(version) {
		return fmt.Errorf("release assets: invalid version %q", version)
	}
	want := []string{InstallerAsset}
	for _, t := range targets {
		want = append(want, t.Manifest, t.ArchiveName(version))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var got []string
	for _, e := range entries {
		if !e.Type().IsRegular() {
			return fmt.Errorf("release assets: %s is not a regular file", e.Name())
		}
		got = append(got, e.Name())
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		return fmt.Errorf("release assets: found %s; want %s", strings.Join(got, ", "), strings.Join(want, ", "))
	}
	for _, t := range targets {
		built, err := verifyTargetAssets(dir, version, t)
		if err != nil {
			return fmt.Errorf("release assets for %s: %w", t.ID, err)
		}
		if revision == "" {
			revision = built
		}
		if built != revision {
			return fmt.Errorf("release assets for %s: built from %s, not %s", t.ID, built, revision)
		}
	}
	return nil
}

func verifyTargetAssets(dir, version string, t ReleaseTarget) (revision string, err error) {
	data, err := os.ReadFile(filepath.Join(dir, t.Manifest))
	if err != nil {
		return "", err
	}
	m, err := parseReleaseManifest(data, t)
	if err != nil {
		return "", fmt.Errorf("%s: %w", t.Manifest, err)
	}
	if m.Version != version {
		return "", fmt.Errorf("%s names version %s, not %s", t.Manifest, m.Version, version)
	}
	archive := filepath.Join(dir, m.Archive)
	if err := verifyArchiveBytes(archive, m); err != nil {
		return "", err
	}
	return inspectArchive(archive, version, t)
}

// inspectArchive reads the executables that decide whether an archive can run
// on its target, without extracting it or running anything.
func inspectArchive(archive, version string, t ReleaseTarget) (revision string, err error) {
	f, err := os.Open(archive)
	if err != nil {
		return "", err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", err
	}
	defer gz.Close()

	const (
		goBinary   = "libexec/chuck"
		nodeBinary = "runtime/node/bin/node"
	)
	root := t.versionDirName(version) + "/"
	found := map[string]bool{internalManifestName: false}
	for _, rel := range commonLayout() {
		found[filepath.ToSlash(rel)] = false
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		rel, ok := strings.CutPrefix(h.Name, root)
		if !ok {
			continue
		}
		if providerPayload(rel) {
			return "", fmt.Errorf("archive contains unexpected provider payload %s", rel)
		}
		if seen, wanted := found[rel]; !wanted {
			continue
		} else if seen {
			return "", fmt.Errorf("archive has more than one %s", rel)
		}
		found[rel] = true
		if h.Typeflag != tar.TypeReg {
			return "", fmt.Errorf("%s is not a regular file", rel)
		}
		if rel == internalManifestName {
			var im InternalManifest
			data, err := readMetadata(tr, 16<<10)
			if err == nil {
				err = decodeMetadata(data, &im)
			}
			if err != nil {
				return "", fmt.Errorf("parse %s: %w", rel, err)
			}
			if im.Target != t.ID || im.Version != version {
				return "", fmt.Errorf("%s names %s for %s", rel, im.Version, im.Target)
			}
			if im.Layout != InstalledProvidersLayout {
				return "", fmt.Errorf("archive does not declare the provider-free layout")
			}
			if err := im.verifyComponents(); err != nil {
				return "", err
			}
			continue
		}
		if rel != goBinary && rel != nodeBinary {
			continue
		}
		if h.FileInfo().Mode()&0o111 == 0 {
			return "", fmt.Errorf("%s is not executable", rel)
		}
		head := make([]byte, 20)
		if _, err := io.ReadFull(tr, head); err != nil {
			return "", fmt.Errorf("read %s: %w", rel, err)
		}
		if got := machine(head); got != t.GOOS+"/"+t.GOARCH {
			return "", fmt.Errorf("%s is built for %s", rel, got)
		}
		if rel != goBinary {
			continue
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			return "", err
		}
		if revision, err = goBuild(append(head, body...), t); err != nil {
			return "", fmt.Errorf("%s: %w", rel, err)
		}
	}
	for rel, seen := range found {
		if !seen {
			return "", fmt.Errorf("archive has no %s", rel)
		}
	}
	return revision, nil
}

// goBuild confirms the build settings a release binary needs and returns the
// source revision it was built from.
func goBuild(binary []byte, t ReleaseTarget) (revision string, err error) {
	info, err := buildinfo.Read(bytes.NewReader(binary))
	if err != nil {
		return "", err
	}
	set := map[string]string{}
	for _, s := range info.Settings {
		set[s.Key] = s.Value
	}
	switch {
	case set["GOOS"] != t.GOOS || set["GOARCH"] != t.GOARCH:
		return "", fmt.Errorf("built for %s/%s", set["GOOS"], set["GOARCH"])
	case set["CGO_ENABLED"] != "1":
		return "", fmt.Errorf("built without cgo, which SQLite needs")
	case !slices.Contains(strings.Split(set["-tags"], ","), "sqlite_fts5"):
		return "", fmt.Errorf("built without sqlite_fts5")
	case set["vcs.revision"] == "":
		return "", fmt.Errorf("does not record its source revision")
	}
	return set["vcs.revision"], nil
}

// machine names the platform in an executable's header as GOOS/GOARCH.
func machine(head []byte) string {
	le := binary.LittleEndian
	switch {
	case bytes.HasPrefix(head, []byte("\x7fELF\x02\x01")): // 64-bit little-endian
		switch le.Uint16(head[18:]) {
		case 62:
			return "linux/amd64"
		case 183:
			return "linux/arm64"
		}
	case le.Uint32(head) == 0xfeedfacf && le.Uint32(head[4:]) == 0x0100000c:
		return "darwin/arm64"
	}
	return "an unsupported platform"
}
