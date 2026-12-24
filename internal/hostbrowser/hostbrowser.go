// Package hostbrowser asks the machine Chuck runs on to show a page. It
// separates "the browser was asked" from "the page is reachable", so a server
// without a desktop or a stuck opener never blocks the caller (TS-06.R43).
package hostbrowser

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"time"

	"github.com/pkg/browser"
)

var (
	// ErrNoDesktop means this session has no desktop to open a browser on.
	ErrNoDesktop = errors.New("no desktop browser is available in this session")
	// ErrUnconfirmed means the opener was started but had not finished in time.
	// It may be a browser running in the foreground, so it is left alone.
	ErrUnconfirmed = errors.New("the browser did not confirm that it opened")
)

// openTimeout bounds how long a caller waits for the desktop's opener.
const openTimeout = 5 * time.Second

// Open shows url in the default browser.
func Open(url string) error {
	if runtime.GOOS != "linux" {
		return browser.OpenURL(url)
	}
	return openDesktop(url, openTimeout)
}

func openDesktop(url string, timeout time.Duration) error {
	// A forwarded X display would run the browser here, not where the person is.
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" || os.Getenv("SSH_CONNECTION") != "" {
		return ErrNoDesktop
	}
	for _, name := range []string{"xdg-open", "x-www-browser"} {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		cmd := exec.Command(path, url)
		// Its own session: closing this terminal must not close the browser.
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			return err
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case err := <-done:
			return err
		case <-time.After(timeout):
			return ErrUnconfirmed
		}
	}
	return ErrNoDesktop
}
