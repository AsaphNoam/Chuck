package wsl

import "testing"

// FS-10.A21: a Windows npm shim can be extensionless.
func TestDriveMounts(t *testing.T) {
	drives := driveMounts(`C: /windows\040files 9p rw,aname=drvfs;path=C: 0 0
D: /other drvfs rw 0 0
linux /share 9p rw,aname=linux 0 0`)
	for _, path := range []string{"/windows files/npm/claude", "/other/agy", "/mnt/Z/bin/codex", "/tmp/a.EXE", `C:\cli`} {
		if !drives.Reject(path) || Drives(nil).Reject(path) {
			t.Errorf("expected WSL-only rejection of %q", path)
		}
	}
	for _, path := range []string{"/mnt/cache/codex", "/other-bin/agy", "/share/claude"} {
		if drives.Reject(path) {
			t.Errorf("rejected Linux path %q", path)
		}
	}
}
