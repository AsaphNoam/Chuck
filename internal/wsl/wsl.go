// Package wsl identifies the local Linux environment. It cannot establish
// the Windows version or whether a Windows browser can reach a listener.
package wsl

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

var microsoftKernel = sync.OnceValue(func() bool {
	release, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	return strings.Contains(strings.ToLower(string(release)), "microsoft")
})

// Active uses host markers only, never a backend's environment overrides.
func Active() bool {
	return runtime.GOOS == "linux" && (os.Getenv("WSL_DISTRO_NAME") != "" ||
		os.Getenv("WSL_INTEROP") != "" || microsoftKernel())
}

// Drives is a snapshot for one lookup. A nil snapshot disables WSL filtering.
type Drives []string

func WindowsDrives() (Drives, error) {
	if !Active() {
		return nil, nil
	}
	return readDrives(os.ReadFile)
}

func readDrives(read func(string) ([]byte, error)) (Drives, error) {
	data, err := read("/proc/self/mounts")
	if err != nil {
		return nil, err
	}
	return driveMounts(string(data)), nil
}

// Also cover custom automount roots and bind mounts of Windows drives.
func driveMounts(table string) Drives {
	mounts := Drives{}
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	for line := range strings.SplitSeq(table, "\n") {
		f := strings.Fields(line)
		if len(f) >= 4 && (f[2] == "drvfs" || f[2] == "9p" && strings.Contains(f[3], "aname=drvfs")) {
			mounts = append(mounts, unescape.Replace(f[1]))
		}
	}
	return mounts
}

func letter(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// Reject reports Windows command syntax or a location on a Windows drive.
// Check both the configured spelling and the resolved file.
func (d Drives) Reject(path string) bool {
	if d == nil {
		return false
	}
	path = filepath.Clean(path)
	if strings.Contains(path, `\`) || len(path) >= 2 && letter(path[0]) && path[1] == ':' {
		return true
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".exe", ".bat", ".cmd", ".com", ".ps1":
		return true
	}
	if rest, ok := strings.CutPrefix(path, "/mnt/"); ok {
		if drive, _, _ := strings.Cut(rest, "/"); len(drive) == 1 && letter(drive[0]) {
			return true
		}
	}
	for _, mount := range d {
		if path == mount || strings.HasPrefix(path, mount+"/") {
			return true
		}
	}
	return false
}
