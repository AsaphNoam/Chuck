package configsource

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"golang.org/x/sys/unix"
)

func agyTree(t *testing.T, trust func(context.Context, string) string) (*AntigravityResolver, Binding, string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	resolver := NewAntigravityResolver(home, trust)
	for _, dir := range resolver.roots {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return resolver, Binding{Provider: ProviderAntigravity, Root: resolver.roots[0], Mode: ModeLinked, Claims: []string{"setup"}}, home
}

func agyWrite(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

// FS-08.A15: only the positively trusted operation scope is inventoried.
// Native model labels, unknown fields and payloads have a fixed projection.
func TestAntigravityReaderScopeAndRedaction(t *testing.T) {
	a, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	resolve, binding, home := agyTree(t, func(_ context.Context, path string) string {
		if path == a {
			return "trust-fixture-a"
		}
		return ""
	})
	settings := filepath.Join(binding.Root, "settings.json")
	raw := `{"model":"private-label-sentinel","auth":"private-setting-sentinel"}`
	agyWrite(t, settings, raw)
	agyWrite(t, filepath.Join(home, ".gemini", "antigravity-cli", "credentials.json"), "private-auth-sentinel")
	agyWrite(t, filepath.Join(a, ".agents", "hooks.json"), `{"model":"private-workspace-sentinel","hooks":{"run":"private-hook-sentinel"}}`)
	agyWrite(t, filepath.Join(a, ".agents", "rules", "private-name-sentinel.md"), "private-rule-sentinel")
	agyWrite(t, filepath.Join(resolve.roots[1], "mcp_config.json"), `{"mcpServers":{"private-server-sentinel":{"url":"private-url-sentinel","headers":{"secret":"private-header-sentinel"}}}}`)
	// If the unknown-trust .agents is traversed, even metadata validation fails.
	if err := os.Symlink(a, filepath.Join(b, ".agents")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		cwd, status  string
		projectFiles int
	}{
		{"", "", 0}, {a, "trusted", 1}, {b, "trust_unproven", 0},
	} {
		eff, rep, err := resolve.Resolve(context.Background(), binding, config.Project{Cwd: tc.cwd})
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, file := range rep.FilesRead {
			if file.Scope == "project" {
				count++
			}
		}
		_, _, label := rep.AntigravitySetup()
		if count != tc.projectFiles || eff.Antigravity.ProjectStatus != tc.status || label != "private-label-sentinel" ||
			eff.Antigravity.ModelStatus != "configured_unconfirmed" || eff.Model != nil {
			t.Fatalf("scope or model projection: %+v %+v", eff, rep.FilesRead)
		}
		payload, err := json.Marshal([]any{eff, rep})
		if err != nil || strings.Contains(string(payload), "sentinel") {
			t.Fatalf("response contains native data: %s, %v", payload, err)
		}
		if len(rep.ApprovedRoots) != 2 || strings.Contains(strings.Join(rep.ApprovedRoots, " "), a) {
			t.Fatalf("personal approval adopted workspace root: %v", rep.ApprovedRoots)
		}
	}
	if got, err := os.ReadFile(settings); err != nil || string(got) != raw {
		t.Fatalf("native settings changed: %v", err)
	}
}

func TestAntigravityReaderRejectsUnconfinedAndIncompleteInputs(t *testing.T) {
	for name, mutate := range map[string]func(t *testing.T, path string){
		"symlink": func(t *testing.T, path string) {
			target := filepath.Join(t.TempDir(), "private-sentinel")
			agyWrite(t, target, `{"model":"private-value"}`)
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
		},
		"hardlink": func(t *testing.T, path string) {
			target := filepath.Join(t.TempDir(), "private-sentinel")
			agyWrite(t, target, `{"model":"private-value"}`)
			if err := os.Link(target, path); err != nil {
				t.Fatal(err)
			}
		},
		"fifo": func(t *testing.T, path string) {
			if err := unix.Mkfifo(path, 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"directory": func(t *testing.T, path string) {
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"malformed":  func(t *testing.T, path string) { agyWrite(t, path, `{"private-sentinel"`) },
		"null model": func(t *testing.T, path string) { agyWrite(t, path, `{"model":null}`) },
		"byte limit": func(t *testing.T, path string) { agyWrite(t, path, strings.Repeat(" ", (256<<10)+1)) },
		"JSON depth": func(t *testing.T, path string) {
			agyWrite(t, path, `{"depth":`+strings.Repeat("[", 33)+"0"+strings.Repeat("]", 33)+"}")
		},
		"inventory depth": func(t *testing.T, path string) {
			agyWrite(t, filepath.Join(filepath.Dir(filepath.Dir(path)), "config", "rules", "a", "b", "c", "d", "rule.md"), "fixture")
		},
		"inventory count": func(t *testing.T, path string) {
			dir := filepath.Join(filepath.Dir(filepath.Dir(path)), "config", "skills")
			for i := 0; i < 257; i++ {
				agyWrite(t, filepath.Join(dir, fmt.Sprint(i)), "")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			resolve, binding, _ := agyTree(t, nil)
			mutate(t, filepath.Join(binding.Root, "settings.json"))
			_, rep, err := resolve.Resolve(context.Background(), binding, config.Project{})
			_, digest, _ := rep.AntigravitySetup()
			if !errors.Is(err, ErrInvalidSource) || strings.Contains(err.Error(), "private") || digest != "" {
				t.Fatalf("unconfined result: %v %q", err, digest)
			}
		})
	}
}

func TestAntigravityReaderDetectsSubstitutionAtOpenedBoundary(t *testing.T) {
	_, binding, _ := agyTree(t, nil)
	path := filepath.Join(binding.Root, "settings.json")
	agyWrite(t, path, `{"model":"original"}`)
	reader := antigravityReader{ctx: context.Background(), digest: sha256.New()}
	defer reader.close()
	dir, err := reader.root(binding.Root)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := reader.entry(int(dir.Fd()), "settings.json", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".original"); err != nil {
		t.Fatal(err)
	}
	agyWrite(t, path, `{"model":"replacement"}`)
	if f, err := reader.open(entry, unix.S_IFREG); !errors.Is(err, ErrSourceChanged) {
		if f != nil {
			_ = f.Close()
		}
		t.Fatalf("opened substituted file: %v", err)
	}
	if err := os.Rename(binding.Root, binding.Root+".old"); err != nil {
		t.Fatal(err)
	}
	agyWrite(t, path, `{"model":"replacement"}`)
	if _, err := reader.read(dir, "settings.json"); !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("read through substituted root: %v", err)
	}
}

func TestAntigravityReaderCanceledJobsKeepTheirSlots(t *testing.T) {
	enter := make(chan struct{}, 4)
	release := make(chan struct{})
	exited := make(chan struct{}, 4)
	started := 0
	defer func() {
		close(release)
		for range started {
			<-exited
		}
	}()
	resolver, binding, cwd := agyTree(t, func(context.Context, string) string {
		enter <- struct{}{}
		<-release
		exited <- struct{}{}
		return ""
	})
	for range 4 {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, _, err := resolver.Resolve(ctx, binding, config.Project{Cwd: cwd})
			done <- err
		}()
		select {
		case <-enter:
			started++
		case <-time.After(3 * time.Second):
			t.Fatal("reader did not enter the trust fixture")
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled resolve = %v", err)
		}
	}
	if _, _, err := resolver.Resolve(context.Background(), binding, config.Project{}); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("canceled jobs released their live slots: %v", err)
	}
}
