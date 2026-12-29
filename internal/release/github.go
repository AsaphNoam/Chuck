package release

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// DefaultRepo is the GitHub owner/repo the updater reads releases from. The Go
// module path is unrelated; releases are published from this repository.
const DefaultRepo = "AsaphNoam/Chuck"

// GitHub endpoints. Release fixtures substitute them at link time.
var (
	githubAPI = "https://api.github.com"
	githubWeb = "https://github.com"
)

// ErrNoPlatformRelease means the release exists but publishes nothing for this
// target. It is never reported as "up to date" (TS-06.R40).
var ErrNoPlatformRelease = errors.New("no Chuck build for this platform")

var errNotFound = errors.New("404 Not Found")

// GitHubFetcher resolves and downloads releases from GitHub. It performs network
// I/O only when explicitly invoked by `chuck update`; there is no background
// polling, telemetry, or auto-update (FS-10.R7, TS-06.R19).
type GitHubFetcher struct {
	Repo   string
	Client *http.Client
}

// NewGitHubFetcher returns a fetcher for repo (default DefaultRepo) with a
// bounded HTTP client.
func NewGitHubFetcher(repo string) *GitHubFetcher {
	if repo == "" {
		repo = DefaultRepo
	}
	return &GitHubFetcher{Repo: repo, Client: &http.Client{Timeout: 60 * time.Second}}
}

// Latest resolves the newest release's tag, then downloads and parses its
// published manifest for this target (TS-06.R17, R40).
func (g *GitHubFetcher) Latest(ctx context.Context) (ReleaseManifest, error) {
	var rel struct {
		TagName string `json:"tag_name"`
	}
	apiURL := fmt.Sprintf("%s/repos/%s/releases/latest", githubAPI, g.Repo)
	latest, err := g.getMetadata(ctx, apiURL)
	if err != nil {
		var status *releaseHTTPError
		if errors.As(err, &status) && status.quotaExhausted {
			retry := "retry the update command later"
			if status.reset.After(time.Now()) {
				retry = "retry the update command after " + status.reset.UTC().Format("2006-01-02 15:04:05 UTC")
			}
			return ReleaseManifest{}, fmt.Errorf("resolve latest release: %w; GitHub API quota exhausted; %s", err, retry)
		}
		return ReleaseManifest{}, fmt.Errorf("resolve latest release: %w; retry the update command", err)
	}
	if err := decodeMetadata(latest, &rel); err != nil {
		return ReleaseManifest{}, fmt.Errorf("resolve latest release: %w; retry the update command", err)
	}
	if rel.TagName == "" {
		return ReleaseManifest{}, fmt.Errorf("latest release has no tag; retry the update command")
	}
	manifestURL := fmt.Sprintf("%s/%s/releases/download/%s/%s", githubWeb, g.Repo, rel.TagName, hostTarget.Manifest)
	data, err := g.getMetadata(ctx, manifestURL)
	if errors.Is(err, errNotFound) {
		return ReleaseManifest{}, g.noPlatformRelease(rel.TagName, hostTarget.Manifest)
	} else if err != nil {
		return ReleaseManifest{}, fmt.Errorf("fetch release manifest: %w", err)
	}
	m, err := parseReleaseManifest(data, hostTarget)
	if err != nil {
		return ReleaseManifest{}, err
	}
	if "v"+m.Version != rel.TagName {
		return ReleaseManifest{}, fmt.Errorf("release %s publishes a manifest for version %s", rel.TagName, m.Version)
	}
	return m, nil
}

// noPlatformRelease explains a release that lacks one of this target's assets,
// which retrying cannot fix (FS-10.R14, R30).
func (g *GitHubFetcher) noPlatformRelease(tag, asset string) error {
	return fmt.Errorf("%w: release %s has no %s for %s; your installation is unchanged. Choose a version that lists it at %s/%s/releases and install it with the installer's --version option",
		ErrNoPlatformRelease, tag, asset, hostTarget.ID, githubWeb, g.Repo)
}

// Download fetches the archive named by the manifest into destDir.
func (g *GitHubFetcher) Download(ctx context.Context, m ReleaseManifest, destDir string) (string, error) {
	tag := "v" + strings.TrimPrefix(m.Version, "v")
	archiveURL := fmt.Sprintf("%s/%s/releases/download/%s/%s", githubWeb, g.Repo, tag, m.Archive)
	dest := filepath.Join(destDir, m.Archive)
	if err := g.getFile(ctx, archiveURL, dest); errors.Is(err, errNotFound) {
		return "", g.noPlatformRelease(tag, m.Archive)
	} else if err != nil {
		return "", fmt.Errorf("download %s: %w", m.Archive, err)
	}
	return dest, nil
}

func (g *GitHubFetcher) getMetadata(ctx context.Context, url string) ([]byte, error) {
	body, err := g.get(ctx, url)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	return readMetadata(body, 1<<20)
}

func (g *GitHubFetcher) getFile(ctx context.Context, url, dest string) error {
	body, err := g.get(ctx, url)
	if err != nil {
		return err
	}
	defer body.Close()
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, io.LimitReader(body, maxArchiveBytes)); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

type releaseHTTPError struct {
	url            string
	code           int
	quotaExhausted bool
	reset          time.Time
}

func (e *releaseHTTPError) Error() string {
	return fmt.Sprintf("GET %s: %d %s", e.url, e.code, http.StatusText(e.code))
}

func (g *GitHubFetcher) get(ctx context.Context, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/octet-stream, application/json")
	resp, err := g.Client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return nil, fmt.Errorf("GET %s: %w", url, errNotFound)
		}
		status := &releaseHTTPError{url: url, code: resp.StatusCode}
		remaining := resp.Header.Values("X-RateLimit-Remaining")
		if (status.code == http.StatusForbidden || status.code == http.StatusTooManyRequests) &&
			len(remaining) == 1 && remaining[0] == "0" {
			status.quotaExhausted = true
			reset := resp.Header.Values("X-RateLimit-Reset")
			if len(reset) == 1 && len(reset[0]) <= 12 {
				seconds, err := strconv.ParseUint(reset[0], 10, 64)
				if err == nil && seconds <= 253402300799 { // Last second of year 9999.
					status.reset = time.Unix(int64(seconds), 0)
				}
			}
		}
		return nil, status
	}
	return resp.Body, nil
}
