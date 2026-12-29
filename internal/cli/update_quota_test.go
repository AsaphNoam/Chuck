package cli

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/release"
)

type latestReleaseTransport func(*http.Request) (*http.Response, error)

func (f latestReleaseTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestUpdateLatestReleaseDenial(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CHUCK_APP_ROOT", root)
	installBase(t, root, "0.31.0")
	for _, tc := range []struct {
		name, status, remaining, reset string
		code                           int
		args                           []string
		quota, timed                   bool
	}{
		{"default quota", "403 Forbidden", "0", "4102444800", 403, nil, true, true},
		{"check quota without reset", "429 Too Many Requests", "0", "", 429, []string{"--check"}, true, false},
		{"yes quota with invalid reset", "403 Forbidden", "0", "4102444800 junk", 403, []string{"--yes"}, true, false},
		{"stale reset", "403 Forbidden", "0", "1", 403, nil, true, false},
		{"ordinary denial", "403 Forbidden", "1", "4102444800", 403, nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fetcher := release.NewGitHubFetcher("")
			calls := 0
			const privateBody = "private response body"
			fetcher.Client.Transport = latestReleaseTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.URL.String() != "https://api.github.com/repos/AsaphNoam/Chuck/releases/latest" || req.Header.Get("Authorization") != "" {
					t.Fatalf("unexpected release request: %s", req.URL)
				}
				headers := make(http.Header)
				headers.Set("X-RateLimit-Remaining", tc.remaining)
				headers.Set("X-RateLimit-Reset", tc.reset)
				return &http.Response{StatusCode: tc.code, Status: tc.status, Header: headers, Body: io.NopCloser(strings.NewReader(privateBody))}, nil
			})
			withFetcher(t, fetcher)
			out, err := runUpdateCmd(t, tc.args...)
			if err == nil {
				t.Fatal("latest release denial succeeded")
			}
			message := err.Error()
			if !strings.Contains(message, tc.status) || !strings.Contains(message, "retry") ||
				strings.Contains(message+out, privateBody) ||
				strings.Contains(message, "quota exhausted") != tc.quota ||
				strings.Contains(message, "2100-01-01 00:00:00 UTC") != tc.timed ||
				(!tc.timed && strings.Contains(message, " UTC")) {
				t.Errorf("unexpected update error: %v\n%s", err, out)
			}
			current, ok, err := release.NewLayout(root).CurrentVersion()
			if err != nil || !ok || current != "0.31.0" || calls != 1 {
				t.Fatalf("current=%q ok=%v err=%v requests=%d", current, ok, err, calls)
			}
		})
	}
}
