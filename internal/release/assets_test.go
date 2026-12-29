package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The executables' first bytes, written from the ELF and Mach-O formats.
var machineHeads = map[string]string{
	"darwin-arm64": "\xcf\xfa\xed\xfe\x0c\x00\x00\x01" + strings.Repeat("\x00", 12),
	"linux-amd64":  "\x7fELF\x02\x01\x01" + strings.Repeat("\x00", 9) + "\x02\x00\x3e\x00",
	"linux-arm64":  "\x7fELF\x02\x01\x01" + strings.Repeat("\x00", 9) + "\x02\x00\xb7\x00",
}

// assetBuilder makes release-shaped assets around real Go executables, whose
// build settings and revision come from the toolchain rather than the test.
type assetBuilder struct {
	t    *testing.T
	repo string
}

func newAssetBuilder(t *testing.T) *assetBuilder {
	t.Helper()
	b := &assetBuilder{t: t, repo: t.TempDir()}
	for name, body := range map[string]string{"go.mod": "module fixture\n\ngo 1.24\n", "main.go": "package main\n\nfunc main() {}\n"} {
		if err := os.WriteFile(filepath.Join(b.repo, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	b.run(nil, "git", "init", "-q")
	b.commit()
	return b
}

func (b *assetBuilder) run(env []string, name string, args ...string) string {
	b.t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = b.repo, append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		b.t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (b *assetBuilder) commit() string {
	b.t.Helper()
	b.run(nil, "git", "add", ".")
	b.run(nil, "git", "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "x")
	return b.run(nil, "git", "rev-parse", "HEAD")
}

func (b *assetBuilder) binary(target ReleaseTarget, tags string) []byte {
	b.t.Helper()
	out := filepath.Join(b.t.TempDir(), "chuck")
	b.run([]string{"GOOS=" + target.GOOS, "GOARCH=" + target.GOARCH, "CGO_ENABLED=1", "GOFLAGS="},
		"go", "build", "-buildvcs=true", "-tags", tags, "-o", out, ".")
	data, err := os.ReadFile(out)
	if err != nil {
		b.t.Fatal(err)
	}
	return data
}

// add writes one target's archive and manifest. files replaces members of the
// valid layout.
func (b *assetBuilder) add(dir, id, version string, chuck []byte, files map[string]string) {
	b.t.Helper()
	withTarget(b.t, id)
	stage := buildFakeVersion(b.t, b.t.TempDir(), version)
	for _, scope := range []string{"@anthropic-ai", "@openai"} {
		if err := os.RemoveAll(filepath.Join(stage, "runtime", "node_modules", scope)); err != nil {
			b.t.Fatal(err)
		}
	}
	components := testComponents(version)
	delete(components, "claude")
	delete(components, "codex")
	if err := WriteInternalManifest(stage, InternalManifest{
		Layout: "installed-providers-v1", Version: version, Target: id, Components: components,
	}); err != nil {
		b.t.Fatal(err)
	}
	contents := map[string]string{
		"libexec/chuck": string(chuck), "runtime/node/bin/node": machineHeads[id],
	}
	for rel, body := range files {
		contents[rel] = body
	}
	for rel, body := range contents {
		if err := os.WriteFile(filepath.Join(stage, rel), []byte(body), 0o755); err != nil {
			b.t.Fatal(err)
		}
	}
	if _, err := PackageRelease(stage, dir, version); err != nil {
		b.t.Fatal(err)
	}
}

// TS-06.R44: only one complete set, built from one revision for the right
// platforms, may be published.
func TestVerifyAssetsAcceptsOnlyOneCompleteMatchingSet(t *testing.T) {
	b := newAssetBuilder(t)
	revision := b.run(nil, "git", "rev-parse", "HEAD")
	built := map[string][]byte{}
	for _, target := range releaseTargets {
		built[target.ID] = b.binary(target, "sqlite_fts5")
	}
	amd64, _ := targetFor("linux", "amd64")
	untagged := b.binary(amd64, "other")
	b.commit()
	otherRevision := b.binary(amd64, "sqlite_fts5")

	set := func(t *testing.T) string {
		dir := t.TempDir()
		for _, target := range releaseTargets {
			b.add(dir, target.ID, "1.2.3", built[target.ID], nil)
		}
		if err := os.WriteFile(filepath.Join(dir, "install.sh"), []byte("#!/usr/bin/env bash\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, want string
		break_     func(t *testing.T, dir string)
	}{
		{"complete", "", func(*testing.T, string) {}},
		{"missing manifest", "found", func(t *testing.T, dir string) { must(t, os.Remove(filepath.Join(dir, "manifest-linux-arm64.json"))) }},
		{"missing installer", "found", func(t *testing.T, dir string) { must(t, os.Remove(filepath.Join(dir, "install.sh"))) }},
		{"second version", "found", func(t *testing.T, dir string) {
			must(t, os.WriteFile(filepath.Join(dir, "chuck-1.2.2-linux-amd64.tar.gz"), nil, 0o600))
		}},
		{"linked archive", "not a regular file", func(t *testing.T, dir string) {
			archive := filepath.Join(dir, "chuck-1.2.3-linux-amd64.tar.gz")
			moved := filepath.Join(t.TempDir(), "a")
			must(t, os.Rename(archive, moved))
			must(t, os.Symlink(moved, archive))
		}},
		{"crossed manifests", "target", func(t *testing.T, dir string) {
			a, c := filepath.Join(dir, "manifest-linux-amd64.json"), filepath.Join(dir, "manifest-linux-arm64.json")
			must(t, os.Rename(a, a+".x"))
			must(t, os.Rename(c, a))
			must(t, os.Rename(a+".x", c))
		}},
		{"duplicate target", "more than once", func(t *testing.T, dir string) {
			path := filepath.Join(dir, "manifest-linux-amd64.json")
			data, err := os.ReadFile(path)
			must(t, err)
			must(t, os.WriteFile(path, []byte(strings.Replace(string(data), "{", `{"target":"linux-arm64",`, 1)), 0o600))
		}},
		{"changed bytes", "checksum", func(t *testing.T, dir string) {
			path := filepath.Join(dir, "chuck-1.2.3-darwin-arm64.tar.gz")
			data, err := os.ReadFile(path)
			must(t, err)
			data[len(data)/2] ^= 1
			must(t, os.WriteFile(path, data, 0o600))
		}},
		{"another CPU's private Node", "is built for linux/arm64", func(t *testing.T, dir string) {
			b.add(dir, "linux-amd64", "1.2.3", built["linux-amd64"],
				map[string]string{"runtime/node/bin/node": machineHeads["linux-arm64"]})
		}},
		{"another CPU's Chuck", "is built for linux/arm64", func(t *testing.T, dir string) {
			b.add(dir, "linux-amd64", "1.2.3", built["linux-arm64"], nil)
		}},
		{"no full-text search", "sqlite_fts5", func(t *testing.T, dir string) { b.add(dir, "linux-amd64", "1.2.3", untagged, nil) }},
		{"another revision", "built from", func(t *testing.T, dir string) { b.add(dir, "linux-amd64", "1.2.3", otherRevision, nil) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := set(t)
			tc.break_(t, dir)
			for _, expected := range []string{revision, ""} {
				err := VerifyAssets(dir, "1.2.3", expected, Targets())
				if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
					t.Errorf("revision %q: error = %v, want %q", expected, err, tc.want)
				}
			}
		})
	}
	if err := VerifyAssets(set(t), "1.2.3", strings.Repeat("0", 40), Targets()); err == nil || !strings.Contains(err.Error(), "built from") {
		t.Errorf("assets from an unexpected revision passed: %v", err)
	}
}
