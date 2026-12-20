package configsource

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
)

// A timed-out job keeps its slot until all filesystem work has returned.
var antigravityReadSlots = make(chan struct{}, 4)

type AntigravityResolver struct {
	home  string
	roots []string
	// A nonempty result proves trust for the exact cwd. Production supplies
	// no trust reader until an operation-qualified route has one.
	trust func(context.Context, string) string
}

func NewAntigravityResolver(home string, trust func(context.Context, string) string) *AntigravityResolver {
	if home != "" {
		if canonical, err := filepath.EvalSymlinks(home); err == nil {
			home = canonical
		}
	}
	return &AntigravityResolver{
		home: home, trust: trust,
		roots: []string{filepath.Join(home, ".gemini", "antigravity-cli"), filepath.Join(home, ".gemini", "config")},
	}
}

func (a *AntigravityResolver) Discover(_ context.Context, _ config.Project) []Candidate {
	if !filepath.IsAbs(a.home) || a.home == "/" {
		return nil
	}
	info, err := os.Lstat(a.roots[0])
	found := err == nil && info.IsDir()
	return []Candidate{{Provider: ProviderAntigravity, Root: a.roots[0], Found: found, Health: "unknown", Warnings: []string{}}}
}

func (a *AntigravityResolver) Preview(ctx context.Context, binding Binding, project config.Project) (Effective, Report, error) {
	return a.Resolve(ctx, binding, project)
}

func (a *AntigravityResolver) Resolve(ctx context.Context, binding Binding, project config.Project) (Effective, Report, error) {
	if binding.Root != a.roots[0] || !filepath.IsAbs(a.home) || a.home == "/" ||
		binding.Mode != ModeLinked || binding.Profile != "" || binding.Overrides.Effort != nil ||
		(len(binding.Approved) != 0 && !slices.Equal(binding.Approved, a.roots)) {
		return Effective{}, Report{}, invalidAntigravity("choose the standard personal configuration")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	select {
	case antigravityReadSlots <- struct{}{}:
	default:
		return Effective{}, Report{}, invalidAntigravity("native configuration reads are busy; retry")
	}
	type result struct {
		eff Effective
		rep Report
		err error
	}
	done := make(chan result, 1)
	go func() {
		defer func() { <-antigravityReadSlots }()
		eff, rep, err := a.resolve(ctx, binding, project)
		done <- result{eff, rep, err}
	}()
	select {
	case got := <-done:
		if ctx.Err() == nil {
			return got.eff, got.rep, got.err
		}
	case <-ctx.Done():
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return Effective{}, Report{}, context.Canceled
	}
	return Effective{}, Report{}, invalidAntigravity("native configuration read timed out; retry")
}

func invalidAntigravity(reason string) error {
	return fmt.Errorf("%w: %s", ErrInvalidSource, reason)
}

func (a *AntigravityResolver) resolve(ctx context.Context, binding Binding, project config.Project) (Effective, Report, error) {
	if strings.HasPrefix(project.Cwd, "~/") {
		project.Cwd = filepath.Join(a.home, project.Cwd[2:])
	}
	eff, rep := emptyEffective(), emptyReport()
	eff.Antigravity = &AntigravityView{ModelStatus: "unset"}
	eff.Model = binding.Overrides.Model
	if eff.Model != nil {
		eff.Provenance["model"] = FieldProvenance{Scope: "override", Key: "model"}
	}
	rep.ApprovedRoots = slices.Clone(a.roots)
	rep.antigravity = &antigravityProof{home: a.home}
	r := antigravityReader{ctx: ctx, digest: sha256.New()}
	defer r.close()
	dir, err := r.root(a.roots[0])
	if err != nil {
		return Effective{}, Report{}, err
	}
	if dir == nil {
		return Effective{}, Report{}, invalidAntigravity("personal Antigravity setup directory is missing")
	}
	rep.antigravity.watches = append(rep.antigravity.watches, a.roots[0], filepath.Dir(a.roots[0]))
	if err := readAntigravitySettings(&r, dir, &eff, &rep); err != nil {
		return Effective{}, Report{}, err
	}
	dir, err = r.root(a.roots[1])
	if err != nil {
		return Effective{}, Report{}, err
	}
	if dir != nil {
		if err := readAntigravityCustomizations(&r, dir, a.roots[1], "personal", &eff, &rep); err != nil {
			return Effective{}, Report{}, err
		}
	}
	fmt.Fprintf(r.digest, "cwd:%q;project:%q;directories:%q;", project.Cwd, project.FollowUpToken, project.AddDirs)
	if project.Cwd != "" {
		if err := a.readProject(&r, project, &eff, &rep); err != nil {
			return Effective{}, Report{}, err
		}
	}
	if err := r.verify(); err != nil {
		return Effective{}, Report{}, err
	}
	rep.antigravity.digest = hex.EncodeToString(r.digest.Sum(nil))
	// Used by preview revalidation. The public representation never includes
	// the internal roots or byte-derived fingerprint.
	return eff, rep, nil
}

func (a *AntigravityResolver) readProject(r *antigravityReader, project config.Project, eff *Effective, rep *Report) error {
	if len(project.AddDirs) != 0 {
		rep.Skipped = append(rep.Skipped, SkippedPath{Path: "project", Reason: "extra_discovery_unproven"})
	}
	root, err := r.root(project.Cwd)
	if err != nil {
		return err
	}
	if root == nil {
		return invalidAntigravity("project scope is missing")
	}
	var trust string
	if a.trust != nil {
		trust = a.trust(r.ctx, project.Cwd)
	}
	fmt.Fprintf(r.digest, "trust:%q;", trust)
	if trust == "" {
		eff.Antigravity.ProjectStatus = "trust_unproven"
		rep.Skipped = append(rep.Skipped, SkippedPath{Path: ".agents", Reason: "trust_unproven"})
		return nil
	}
	dir, err := r.directory(int(root.Fd()), ".agents", false)
	if err != nil {
		return err
	}
	eff.Antigravity.ProjectStatus = "trusted"
	rep.antigravity.watches = append(rep.antigravity.watches, project.Cwd)
	if dir == nil {
		return nil
	}
	return readAntigravityCustomizations(r, dir, filepath.Join(project.Cwd, ".agents"), "project", eff, rep)
}

func readAntigravitySettings(r *antigravityReader, dir *os.File, eff *Effective, rep *Report) error {
	fields, err := readAntigravityJSON(r, dir, "settings.json")
	if err != nil || fields == nil {
		return err
	}
	rep.FilesRead = append(rep.FilesRead, SourceFile{Path: "settings.json", Scope: "personal", Kind: "settings"})
	if raw, present := fields["model"]; present {
		var label *string
		if json.Unmarshal(raw, &label) != nil || label == nil {
			return invalidAntigravity("native model setting must be a string")
		}
		rep.antigravity.modelLabel = *label
		if *label != "" {
			eff.Antigravity.ModelStatus = "configured_unconfirmed"
		}
		delete(fields, "model")
	}
	if len(fields) != 0 {
		rep.Skipped = append(rep.Skipped, SkippedPath{Path: "settings.json", Reason: "native_passthrough"})
	}
	return nil
}

func readAntigravityCustomizations(r *antigravityReader, dir *os.File, path, scope string, eff *Effective, rep *Report) error {
	rep.antigravity.watches = append(rep.antigravity.watches, path)
	for _, name := range []string{"hooks.json", "mcp_config.json"} {
		fields, err := readAntigravityJSON(r, dir, name)
		if err != nil {
			return err
		}
		if fields == nil {
			continue
		}
		kind := "hooks"
		if name == "mcp_config.json" {
			kind = "mcp"
			if servers, ok := fields["mcpServers"]; ok {
				var entries map[string]json.RawMessage
				if json.Unmarshal(servers, &entries) != nil || entries == nil {
					return invalidAntigravity("native MCP declarations are malformed")
				}
				_, reserved := entries["chuck-messaging"]
				eff.Antigravity.ReservedMCP = eff.Antigravity.ReservedMCP || reserved
			}
		}
		rep.FilesRead = append(rep.FilesRead, SourceFile{Path: name, Scope: scope, Kind: kind})
		eff.Assets = append(eff.Assets, Asset{Kind: kind, Path: name, Scope: scope, Detachability: "reference_only", Status: "native_passthrough"})
	}
	for _, name := range []string{"rules", "skills"} {
		child, err := r.directory(int(dir.Fd()), name, true)
		if err != nil {
			return err
		}
		if child == nil {
			continue
		}
		count, err := r.inventory(child, 0)
		if err != nil {
			return err
		}
		rep.antigravity.watches = append(rep.antigravity.watches, filepath.Join(path, name))
		eff.Assets = append(eff.Assets, Asset{Kind: name, Path: name, Scope: scope, Count: count, Detachability: "reference_only", Status: "native_passthrough"})
	}
	return nil
}

func readAntigravityJSON(r *antigravityReader, dir *os.File, name string) (map[string]json.RawMessage, error) {
	raw, err := r.read(dir, name)
	if err != nil || raw == nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	depth := 0
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, invalidAntigravity("native configuration JSON is malformed")
		}
		switch token {
		case json.Delim('{'), json.Delim('['):
			depth++
			if depth > 32 {
				return nil, invalidAntigravity("native configuration JSON nesting limit exceeded")
			}
		case json.Delim('}'), json.Delim(']'):
			depth--
		}
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, invalidAntigravity("native configuration must be a JSON object")
	}
	return fields, nil
}
