package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBootstrapLatestReleaseDenial(t *testing.T) {
	for _, tc := range []struct {
		name, status, remaining, reset, want string
	}{
		{"quota with reset", "403", "0", "4102444800", "retry after 2100-01-01 00:00:00 UTC"},
		{"quota without reset", "429", "0", "", "retry later"},
		{"quota with invalid reset", "403", "0", "4102444800 junk", "retry later"},
		{"redirect quota headers", "403", "1", "", "retry the installer"},
		{"transport failure", "", "", "", "check your network and retry"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			installer, bin := bootstrapFor(t, "Darwin", "arm64", "")
			writeBootstrapCommand(t, bin, "curl", `
printf '%s\n' "$*" >> "$CHUCK_TEST_CURL_LOG"
headers=""
while [ "$#" -gt 0 ]; do
  case "$1" in -D) headers="$2"; shift ;; esac
  shift
done
[ -n "$CHUCK_TEST_STATUS" ] || exit 6
if [ -n "$headers" ]; then
  printf 'HTTP/1.1 302 Found\r\nX-RateLimit-Remaining: 0\r\nX-RateLimit-Reset: 4102444800\r\n\r\n' > "$headers"
  printf 'HTTP/2 %s\r\nx-ratelimit-remaining: %s\r\nx-ratelimit-reset: %s\r\n\r\n' \
    "$CHUCK_TEST_STATUS" "$CHUCK_TEST_REMAINING" "$CHUCK_TEST_RESET" >> "$headers"
fi
printf 'private response body\n' >&2
exit 22
`)
			dir := t.TempDir()
			log := filepath.Join(dir, "curl.log")
			app := filepath.Join(dir, "app")
			cmd := exec.Command("bash", installer, "--non-interactive")
			cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "HOME="+dir, "TMPDIR="+dir,
				"CHUCK_APP_ROOT="+app, "CHUCK_HOME=", "CHUCK_INSTALL_LOCK_HELD=", "CHUCK_VERSION=",
				"CHUCK_TEST_CURL_LOG="+log, "CHUCK_TEST_STATUS="+tc.status,
				"CHUCK_TEST_REMAINING="+tc.remaining, "CHUCK_TEST_RESET="+tc.reset)
			out, err := cmd.CombinedOutput()
			message := string(out)
			if err == nil || !strings.Contains(message, tc.want) || !strings.Contains(message, "--version") ||
				strings.Contains(message, "private response body") ||
				strings.Contains(message, "quota exhausted") != (tc.remaining == "0") ||
				(tc.status != "" && !strings.Contains(message, "HTTP "+tc.status)) {
				t.Errorf("unexpected installer result: %v\n%s", err, out)
			}
			calls, err := os.ReadFile(log)
			if err != nil || strings.Count(string(calls), "\n") != 1 || !strings.Contains(string(calls), "/releases/latest") {
				t.Fatalf("unexpected requests: %q, %v", calls, err)
			}
			if dirs, err := filepath.Glob(filepath.Join(dir, "chuck-latest.*")); err != nil || len(dirs) != 0 {
				t.Fatalf("latest release scratch files: %v, %v", dirs, err)
			}
		})
	}
}
