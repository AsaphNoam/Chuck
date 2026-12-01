package server

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// sharedFileSearchTimeout bounds the shared-folder walk behind one `@` query
// (TS-03.R96); R93's entry, byte and depth limits still apply.
const sharedFileSearchTimeout = time.Second

// sharedFile is one `shared_files` row of the file-search response (TS-03.R96):
// the absolute path and the slash-separated path under the project's shared root.
type sharedFile struct {
	Path string `json:"path"`
	Rel  string `json:"rel"`
}

// searchSharedFiles lists regular files in the project's shared folder for the
// composer `@` picker (FS-03.R123, TS-03.R96). It takes one of R93's scan slots
// without waiting and walks by no-follow descriptor, reading metadata only. Every
// refusal — busy slot, missing or unusable root, invalid project — yields an empty
// list so file search keeps its status. Entries inside the canonical working
// directory are omitted because the working-directory results already offer
// them. Names are never logged and nothing is cached.
func (s *Server) searchSharedFiles(ctx context.Context, projectID, cwd, query string, limit int) []sharedFile {
	out := []sharedFile{}
	if projectID == "" {
		return out
	}
	select {
	case resourceScans <- struct{}{}:
		defer func() { <-resourceScans }()
	default:
		return out
	}
	leaf, err := s.configStore.ProjectResourcesPath(projectID)
	if err != nil {
		return out
	}
	root, apiErr, err := s.openProjectResourceRoot(projectID)
	if apiErr != nil || err != nil {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, sharedFileSearchTimeout)
	defer cancel()
	scan := resourceScan{ctx: ctx}
	scan.walk(root, "", 0)

	canonicalRoot := leaf
	if resolved, rerr := filepath.EvalSymlinks(leaf); rerr == nil {
		canonicalRoot = resolved
	}
	canonicalCwd := ""
	if cwd != "" {
		if resolved, rerr := filepath.EvalSymlinks(cwd); rerr == nil {
			canonicalCwd = resolved
		}
	}
	q := strings.ToLower(strings.TrimSpace(query))
	type scored struct {
		entry resourceEntry
		score int
	}
	matches := make([]scored, 0, len(scan.entries))
	for _, e := range scan.entries {
		if e.Kind != "file" {
			continue
		}
		if canonicalCwd != "" && pathWithin(canonicalCwd, filepath.Join(canonicalRoot, filepath.FromSlash(e.Path))) {
			continue
		}
		score := scoreFile(e.Path, q)
		if score < 0 {
			continue
		}
		matches = append(matches, scored{entry: e, score: score})
	}
	sort.SliceStable(matches, func(i, j int) bool {
		a, b := matches[i], matches[j]
		switch {
		case a.score != b.score:
			return a.score > b.score
		case a.entry.modNanos != b.entry.modNanos:
			return a.entry.modNanos > b.entry.modNanos
		default:
			return a.entry.Path < b.entry.Path
		}
	})
	if limit <= 0 {
		limit = fileSearchResultCap
	}
	for _, m := range matches {
		if len(out) >= limit {
			break
		}
		out = append(out, sharedFile{Path: filepath.Join(leaf, filepath.FromSlash(m.entry.Path)), Rel: m.entry.Path})
	}
	return out
}

// pathWithin reports whether target is dir itself or lies beneath it; both are
// cleaned absolute paths.
func pathWithin(dir, target string) bool {
	rel, err := filepath.Rel(dir, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
