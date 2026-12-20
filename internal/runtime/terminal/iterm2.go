package terminal

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// iterm2Driver is the optional macOS-only TerminalDriver (§2.2): it drives real
// iTerm2 windows via AppleScript shelled out to `osascript` (no CGo/ScriptingBridge,
// so the binary stays pure-Go). It is selected only when the capability probe
// advertises it (§3.5); on any other host the server rejects an explicit
// `driver:"iterm2"` request with 422 before a launch reaches here.
//
// GATED: the AppleScript verb surface and object addressing are unverified against
// a live iTerm2 (same credentialed class as all Phase 6 terminal-CLI behavior).
// The escaping/rendering (applescript.go) and the capability gating ARE tested.
type iterm2Driver struct{}

func (iterm2Driver) Name() string { return "iterm2" }

// osascriptTimeout bounds every osascript call so a stuck AppleScript never hangs
// the request (§ error handling: "wrap every osascript call with a timeout").
const osascriptTimeout = 4 * time.Second

// StartTab renders the create-tab AppleScript whose session shell execs the
// owned bootstrap, pipes it to `osascript -`, and reads back
// "tty\twindowID\tsessionID". The launch is accepted only after the
// bootstrap's handshake proves a dedicated foreground group on that TTY
// (TS-04.R102, ASRB-5); argv/env/cwd travel in the private launch record.
// It then best-effort sets the title/color.
func (d iterm2Driver) StartTab(spec TabSpec) (*Tab, error) {
	launch, launchCmd, err := prepareOwnedLaunch(spec)
	if err != nil {
		return nil, err
	}
	defer launch.cleanup()
	script, err := renderTemplate(createTabTmpl, createTabParams{
		TabTitle:      escapeAppleScript(spec.Handle),
		LaunchCommand: escapeAppleScript(launchCmd),
	})
	if err != nil {
		return nil, fmt.Errorf("terminal: render create-tab: %w", err)
	}
	out, err := runOsascript(script)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errViewUncertain, err)
	}
	fields := strings.Split(strings.TrimSpace(out), "\t")
	if len(fields) < 3 {
		return nil, errViewUncertain
	}
	tab := &Tab{
		Driver:         "iterm2",
		TTY:            strings.TrimSpace(fields[0]),
		itermWindowID:  strings.TrimSpace(fields[1]),
		itermSessionID: strings.TrimSpace(fields[2]),
		IDs: map[string]string{
			"iterm_window":  strings.TrimSpace(fields[1]),
			"iterm_session": strings.TrimSpace(fields[2]),
		},
	}
	if spec.View != nil {
		if err := spec.View(tab); err != nil {
			return tab, err
		}
	}
	h, err := launch.await(bootstrapHandshakeWait)
	if err == nil {
		tab.Birth, err = verifyOwnedProcess(h, 0, tab.TTY)
	}
	if err != nil {
		return tab, err
	}
	tab.PGID = h.PID
	if err := spec.admit(launch, tab); err != nil {
		return tab, err
	}
	// Title/color are cosmetic; a failure here must not fail the launch.
	_ = d.applyAppearance(tab, spec)
	return tab, nil
}

// CloseReserved finds the generation mark assigned before iTerm2 replies.
// An absent mark in a running app cannot prove what happened during creation.
func (iterm2Driver) CloseReserved(handle string) error {
	if handle == "" {
		return errViewUncertain
	}
	script := fmt.Sprintf(`if application "iTerm2" is not running then return "closed"
tell application "iTerm2"
  set matches to {}
  repeat with aWindow in windows
    repeat with aTab in tabs of aWindow
      repeat with aSession in sessions of aTab
        if name of aSession is "%s" then set end of matches to contents of aSession
      end repeat
    end repeat
  end repeat
  if count of matches is not 1 then return "unresolved"
  close item 1 of matches
  return "closed"
end tell
`, escapeAppleScript(handle))
	out, err := runOsascript(script)
	if err != nil || strings.TrimSpace(out) != "closed" {
		return errViewUncertain
	}
	return nil
}

// applyAppearance sets the session title and (when the project accent is set) its
// background color. Best-effort — cosmetic only.
func (iterm2Driver) applyAppearance(tab *Tab, spec TabSpec) error {
	hasColor := spec.Color != [3]int{}
	script, err := renderTemplate(setAppearanceTmpl, appearanceParams{
		SessionID: escapeAppleScript(tab.itermSessionID),
		TabTitle:  escapeAppleScript(spec.Title),
		HasColor:  hasColor,
		R:         scaleColor8to16(spec.Color[0]),
		G:         scaleColor8to16(spec.Color[1]),
		B:         scaleColor8to16(spec.Color[2]),
	})
	if err != nil {
		return err
	}
	_, err = runOsascript(script)
	return err
}

// WriteText types the prompt into the session (iTerm2 submits it), delivering a
// SendPrompt over AppleScript.
func (iterm2Driver) WriteText(tab *Tab, text string) error {
	if tab == nil || tab.itermSessionID == "" {
		return fmt.Errorf("terminal: no iterm2 session for tab")
	}
	script, err := renderTemplate(writeTextTmpl, writeTextParams{
		SessionID: escapeAppleScript(tab.itermSessionID),
		Prompt:    escapeAppleScript(text),
	})
	if err != nil {
		return fmt.Errorf("terminal: render write-text: %w", err)
	}
	_, err = runOsascript(script)
	return err
}

// CloseTab closes the iTerm2 window hosting the session. Best-effort: the runtime
// already SIGTERM/SIGKILL'd the process group by Tab.PGID before calling this.
func (iterm2Driver) CloseTab(tab *Tab) error {
	if tab == nil || tab.itermWindowID == "" || tab.itermSessionID == "" {
		return fmt.Errorf("terminal: missing iTerm2 view identity")
	}
	window, err := strconv.ParseInt(tab.itermWindowID, 10, 64)
	if err != nil || window <= 0 {
		return fmt.Errorf("terminal: invalid iTerm2 window identity")
	}
	// Resolve both IDs before closing the session. The window can contain tabs
	// the operator added after launch, and its ID alone may be reused.
	script := fmt.Sprintf(`if application "iTerm2" is not running then return
tell application "iTerm2"
  if exists window id %d then
    tell window id %d
      repeat with aTab in tabs
        repeat with aSession in sessions of aTab
          if id of aSession is "%s" then
            close aSession
            return
          end if
        end repeat
      end repeat
    end tell
  end if
end tell
`, window, window, escapeAppleScript(tab.itermSessionID))
	_, err = runOsascript(script)
	return err
}

// runOsascript pipes the script to `osascript -` (reads the program from stdin,
// avoiding shell-quoting the whole script on the command line) with a bounded
// timeout, returning stdout and mapping failures — including stderr — to an
// actionable error.
func runOsascript(script string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), osascriptTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "osascript", "-")
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.Output()
	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("terminal: iterm2 osascript timed out after %s", osascriptTimeout)
	}
	if err != nil {
		stderr := ""
		if ee, ok := err.(*exec.ExitError); ok {
			stderr = strings.TrimSpace(string(ee.Stderr))
		}
		if stderr != "" {
			return "", fmt.Errorf("terminal: iterm2 osascript failed: %w: %s", err, stderr)
		}
		return "", fmt.Errorf("terminal: iterm2 osascript failed: %w", err)
	}
	return string(out), nil
}
