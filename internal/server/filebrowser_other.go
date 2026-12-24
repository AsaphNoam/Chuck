//go:build !darwin

package server

import (
	"errors"

	"github.com/AsaphNoam/Chuck/internal/hostbrowser"
)

// Other platforms use their system file URL handler. Chuck's default-web-browser
// guarantee applies to its supported macOS host.
func openHTMLInBrowser(path string) error {
	err := hostbrowser.Open(htmlFileURL(path))
	if errors.Is(err, hostbrowser.ErrUnconfirmed) {
		return nil // commonly a browser running in the foreground
	}
	return err
}

// revealSupported reports the Finder reveal capability (TS-03.R94); only the
// supported macOS host reveals files.
const revealSupported = false

func revealInFinder(string) error { return errRevealUnsupported }
