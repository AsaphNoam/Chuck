package release

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// buildFakeVersion assembles a version directory with the full required layout
// and an internal manifest, as release assembly would.
func buildFakeVersion(t *testing.T, parent, version string) string {
	t.Helper()
	name := VersionDirName(version)
	dir := filepath.Join(parent, name)
	for _, rel := range requiredLayout() {
		if rel == internalManifestName {
			continue
		}
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := WriteInternalManifest(dir, InternalManifest{
		Version: version, Target: hostTarget.ID,
		Components: testComponents(version),
	}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func testComponents(version string) map[string]string {
	return map[string]string{
		"node": "22.0.0", "claude-agent-acp": "0.85.1+chuck.1", "codex-acp": "2.1.1+chuck.1",
		"claude": "2.1.286", "codex": "0.159.3", "chuck": version,
	}
}

func TestInstalledProvidersArchiveLayout(t *testing.T) {
	withTarget(t, "linux-amd64")
	const version = "1.2.3"
	for _, tc := range []struct {
		name, layout, extraComponent, payload, missing string
	}{
		{name: "provider-free", layout: "installed-providers-v1"},
		{name: "unknown format", layout: "unrecognized"},
		{name: "mixed inventory", layout: "installed-providers-v1", extraComponent: "codex"},
		{name: "nested provider", layout: "installed-providers-v1", payload: "runtime/node_modules/@agentclientprotocol/codex-acp/node_modules/@openai/codex-linux-x64/bin/codex"},
		{name: "Antigravity payload", layout: "installed-providers-v1", payload: "runtime/providers/antigravity/agy"},
		{name: "missing Node", layout: "installed-providers-v1", missing: "runtime/node/bin/node"},
		{name: "incomplete predecessor", extraComponent: "codex"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "chuck-1.2.3-linux-amd64")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			parts := map[string]string{"node": "22.22.0", "claude-agent-acp": "0.115.1", "codex-acp": "2.13.0", "chuck": version}
			if tc.extraComponent != "" {
				parts[tc.extraComponent] = "1.0.0"
			}
			if tc.layout == "" {
				parts["claude"] = "1.0.0"
			}
			if err := WriteInternalManifest(dir, InternalManifest{Layout: tc.layout, Version: version, Target: "linux-amd64", Components: parts}); err != nil {
				t.Fatal(err)
			}
			for _, rel := range []string{
				"bin/chuck", "libexec/chuck", "runtime/node/bin/node",
				"runtime/node_modules/@agentclientprotocol/claude-agent-acp/dist/index.js",
				"runtime/node_modules/@agentclientprotocol/codex-acp/dist/index.js", tc.payload,
			} {
				if rel == "" || rel == tc.missing {
					continue
				}
				p := filepath.Join(dir, rel)
				if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			archive, manifest := releaseFrom(t, dir, version)
			l := NewLayout(filepath.Join(t.TempDir(), "root"))
			_, err := l.Install(archive, manifest)
			if (err == nil) != (tc.name == "provider-free") {
				t.Fatalf("install: %v", err)
			}
			if _, selected, err := l.Current(); err != nil || selected != (tc.name == "provider-free") {
				t.Fatalf("current selection: %t, %v", selected, err)
			}
		})
	}
}

// Release assembly produces an archive and a public manifest that fully agree
// before either reaches GitHub Releases (TS-06.R17, R21).
func TestPackageRelease(t *testing.T) {
	version := "1.2.3"
	versionDir := buildFakeVersion(t, t.TempDir(), version)
	outDir := t.TempDir()
	m, err := PackageRelease(versionDir, outDir, version)
	if err != nil {
		t.Fatalf("PackageRelease: %v", err)
	}
	if err := VerifyArchive(filepath.Join(outDir, m.Archive), m); err != nil {
		t.Fatalf("packaged archive failed verification: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(outDir, hostTarget.Manifest))
	if err != nil {
		t.Fatal(err)
	}
	var fromDisk ReleaseManifest
	if err := json.Unmarshal(data, &fromDisk); err != nil {
		t.Fatal(err)
	}
	if fromDisk != m {
		t.Fatalf("manifest = %+v, want %+v", fromDisk, m)
	}
}

// releaseFrom packages a built version dir into an archive and returns its path
// and matching release manifest.
func releaseFrom(t *testing.T, srcDir, version string) (string, ReleaseManifest) {
	t.Helper()
	archive := filepath.Join(t.TempDir(), "chuck-"+version+"-"+hostTarget.ID+".tar.gz")
	if err := CreateArchive(srcDir, archive); err != nil {
		t.Fatalf("CreateArchive: %v", err)
	}
	sum, err := ChecksumFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(archive)
	return archive, ReleaseManifest{
		Version: version, Target: hostTarget.ID,
		Archive: filepath.Base(archive), Size: info.Size(), SHA256: sum,
	}
}

// A verified archive stages into versions/ and activates as current (FS-10.A1).
func TestStageAndActivateRoundTrip(t *testing.T) {
	src := buildFakeVersion(t, t.TempDir(), "1.2.3")
	archive, m := releaseFrom(t, src, "1.2.3")

	l := newLayout(t)
	name, err := l.StageArchive(archive, m)
	if err != nil {
		t.Fatalf("StageArchive: %v", err)
	}
	if err := VerifyLayout(l.VersionDir(name)); err != nil {
		t.Fatalf("staged layout invalid: %v", err)
	}
	// Executable bit survives the archive round-trip.
	info, err := os.Stat(filepath.Join(l.VersionDir(name), "libexec/chuck"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o100 == 0 {
		t.Fatalf("libexec/chuck lost its executable bit: %o", info.Mode().Perm())
	}
	if err := l.Activate(name); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	if cur, _, _ := l.Current(); cur != name {
		t.Fatalf("current = %q, want %q", cur, name)
	}
}

// Re-staging the same version is idempotent and does not disturb the dir.
func TestStageSameVersionIsIdempotent(t *testing.T) {
	src := buildFakeVersion(t, t.TempDir(), "1.0.0")
	archive, m := releaseFrom(t, src, "1.0.0")
	l := newLayout(t)
	name, err := l.StageArchive(archive, m)
	if err != nil {
		t.Fatal(err)
	}
	root := l.VersionDir(name)
	before, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.StageArchive(archive, m); err != nil {
		t.Fatalf("second StageArchive: %v", err)
	}
	if after, err := os.Stat(root); err != nil || !os.SameFile(before, after) {
		t.Fatal("re-staging replaced an already-installed immutable version")
	}
	if err := os.WriteFile(filepath.Join(root, "sentinel"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := l.StageArchive(archive, m); err == nil {
		t.Fatal("re-staging accepted an altered version")
	}
}

// A corrupt download is rejected before extraction and leaves nothing staged
// (TS-05.R12).
func TestVerifyArchiveRejectsCorrupt(t *testing.T) {
	src := buildFakeVersion(t, t.TempDir(), "1.0.0")
	archive, m := releaseFrom(t, src, "1.0.0")
	m.SHA256 = strings.Repeat("0", 64) // wrong checksum

	l := newLayout(t)
	if _, err := l.StageArchive(archive, m); err == nil {
		t.Fatal("StageArchive accepted a checksum mismatch")
	}
	if entries, _ := os.ReadDir(l.VersionsDir()); len(entries) != 0 {
		t.Fatalf("failed stage left %d version dirs behind", len(entries))
	}
}

// A size mismatch is caught even if the checksum field is well-formed.
func TestVerifyArchiveRejectsSizeMismatch(t *testing.T) {
	src := buildFakeVersion(t, t.TempDir(), "1.0.0")
	archive, m := releaseFrom(t, src, "1.0.0")
	m.Size += 1
	if err := VerifyArchive(archive, m); err == nil {
		t.Fatal("VerifyArchive accepted a size mismatch")
	}
}

// An archive whose top-level dir disagrees with the manifest version is rejected.
func TestStageRejectsVersionMismatch(t *testing.T) {
	src := buildFakeVersion(t, t.TempDir(), "1.0.0")
	archive, m := releaseFrom(t, src, "1.0.0")
	m.Version = "9.9.9" // manifest claims a different version than the archive holds
	// Recompute checksum/size so only the version disagrees.
	sum, _ := ChecksumFile(archive)
	info, _ := os.Stat(archive)
	m.SHA256, m.Size = sum, info.Size()

	l := newLayout(t)
	if _, err := l.StageArchive(archive, m); err == nil {
		t.Fatal("StageArchive accepted a version/top-level mismatch")
	}
}

// A missing required component fails layout verification (TS-06.R15).
func TestVerifyLayoutMissingComponent(t *testing.T) {
	src := buildFakeVersion(t, t.TempDir(), "1.0.0")
	if err := os.Remove(filepath.Join(src, "runtime/node/bin/node")); err != nil {
		t.Fatal(err)
	}
	if err := VerifyLayout(src); err == nil {
		t.Fatal("VerifyLayout passed with node runtime missing")
	}
}

// Extraction rejects a path-traversal entry (INV §9).
func TestExtractRejectsTraversal(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "evil.tar.gz")
	writeTarGz(t, archive, map[string]string{"../escape": "pwned"})
	if _, err := ExtractArchive(archive, t.TempDir()); err == nil {
		t.Fatal("ExtractArchive honored a traversal entry")
	}
}

// Extraction rejects a symlink entry rather than materializing it.
func TestExtractRejectsSymlink(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "link.tar.gz")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "pkg/link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd", Mode: 0o777})
	tw.Close()
	gz.Close()
	f.Close()
	if _, err := ExtractArchive(archive, t.TempDir()); err == nil {
		t.Fatal("ExtractArchive materialized a symlink entry")
	}
}

// CreateArchive dereferences a symlinked command entry (as the private Node
// runtime and npm-installed adapters ship) into a runnable regular file, keeping
// the archive symlink-free so extraction still accepts it (FS-10.R3, INV §9).
func TestCreateArchiveDereferencesSymlink(t *testing.T) {
	version := "1.2.3"
	src := buildFakeVersion(t, t.TempDir(), version)

	// A real target plus a symlink beside it, mirroring node/bin/npm ->
	// ../lib/.../npm-cli.js. The target is not itself executable; the archived
	// command entry must still be runnable.
	binDir := filepath.Join(src, "runtime", "node", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(binDir, "npm-cli.js")
	if err := os.WriteFile(target, []byte("#!/usr/bin/env node\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("npm-cli.js", filepath.Join(binDir, "npm")); err != nil {
		t.Fatal(err)
	}

	archive, _ := releaseFrom(t, src, version)
	dest := t.TempDir()
	if _, err := ExtractArchive(archive, dest); err != nil {
		t.Fatalf("ExtractArchive rejected a dereferenced runtime: %v", err)
	}

	link := filepath.Join(dest, VersionDirName(version), "runtime", "node", "bin", "npm")
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("npm entry is still a symlink after packaging")
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("dereferenced command entry lost its executable bit: %o", info.Mode().Perm())
	}
	got, err := os.ReadFile(link)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "#!/usr/bin/env node\n" {
		t.Fatalf("dereferenced content = %q, want the target's content", got)
	}
}

// npm exposes package commands through node_modules/.bin symlinks. Packaging
// must keep those commands rooted at the package target so relative imports
// resolve after extraction (FS-10.A2, TS-06.R21).
func TestCreateArchiveKeepsSymlinkedCommandTargetContext(t *testing.T) {
	version := "1.2.3"
	src := buildFakeVersion(t, t.TempDir(), version)
	privateNode := filepath.Join(src, "runtime", "node", "bin", "node")
	if err := os.WriteFile(privateNode, []byte("#!/bin/sh\nexec /bin/sh \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	packageDist := filepath.Join(src, "runtime", "node_modules", "@agentclientprotocol", "claude-agent-acp", "dist")
	entrypoint := filepath.Join(packageDist, "index.js")
	entrypointBody := "#!/bin/sh\ncat \"$(dirname \"$0\")/acp-agent.js\"\n"
	if err := os.WriteFile(entrypoint, []byte(entrypointBody), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packageDist, "acp-agent.js"), []byte("adapter-ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	command := filepath.Join(src, "runtime", "node_modules", ".bin", "claude-agent-acp")
	if err := os.MkdirAll(filepath.Dir(command), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "@agentclientprotocol", "claude-agent-acp", "dist", "index.js"), command); err != nil {
		t.Fatal(err)
	}

	archive, _ := releaseFrom(t, src, version)
	dest := t.TempDir()
	if _, err := ExtractArchive(archive, dest); err != nil {
		t.Fatalf("ExtractArchive: %v", err)
	}

	extractedCommand := filepath.Join(dest, VersionDirName(version), "runtime", "node_modules", ".bin", "claude-agent-acp")
	out, err := exec.Command(extractedCommand).CombinedOutput()
	if err != nil {
		t.Fatalf("packaged command: %v\n%s", err, out)
	}
	if got := string(out); got != "adapter-ok\n" {
		t.Fatalf("packaged command output = %q, want %q", got, "adapter-ok\\n")
	}
}

// Required private npm commands may only launch modules from the packaged
// dependency closure; a staged symlink must not turn the regular launcher into
// an escape from private node_modules (INV §9).
func TestCreateArchiveRejectsRequiredNPMBinTargetOutsideNodeModules(t *testing.T) {
	version := "1.2.3"
	src := buildFakeVersion(t, t.TempDir(), version)
	outside := filepath.Join(src, "outside.js")
	if err := os.WriteFile(outside, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	command := filepath.Join(src, "runtime", "node_modules", ".bin", "claude-agent-acp")
	if err := os.MkdirAll(filepath.Dir(command), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "..", "..", "outside.js"), command); err != nil {
		t.Fatal(err)
	}

	archive := filepath.Join(t.TempDir(), "release.tar.gz")
	err := CreateArchive(src, archive)
	if err == nil || !strings.Contains(err.Error(), "points outside private node_modules") {
		t.Fatalf("CreateArchive error = %v, want private node_modules confinement failure", err)
	}
}

// writeTarGz builds a minimal gzip tar with the given name→content entries.
func writeTarGz(t *testing.T, path string, entries map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for name, body := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	tw.Close()
	gz.Close()
	f.Close()
}
