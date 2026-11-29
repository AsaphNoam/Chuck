// Package backend holds the per-backend adapter that encapsulates everything
// that differs between the ACP backends (claude-acp, codex-acp): the launch
// binary/argv, the env keys that must be stripped before spawn, the native
// resume mechanism, the hook event-name map, and the model-on-resume capability
// flag (techspec §6.3). The chat runtime stays generic and consults an adapter
// rather than branching on backend type inline.
package backend

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// BackendAdapter abstracts one ACP backend type. Implementations are pure data +
// logic (no process or runtime imports) so the runtime can import this package
// without a cycle.
type BackendAdapter interface {
	// Type is the backends.json type string this adapter handles
	// ("claude-acp" | "codex-acp").
	Type() string

	// Binary is the default CLI adapter binary to exec. Tests may override the
	// command on the runtime; production uses this.
	Binary() string

	// LaunchArgs are the default adapter args (empty for both ACP backends today).
	LaunchArgs() []string

	// StripEnvKeys lists env keys to drop from the spawned process env. The
	// claude-agent-acp adapter refuses a "nested" session when CLAUDECODE is set,
	// so claude strips it; codex strips nothing.
	StripEnvKeys() []string

	// ResolveResumeID returns the native session id to resume with, given the
	// previous native session id and whether the backend is unchanged across the
	// (re)launch. A cross-backend swap (sameBackend == false) has no compatible
	// native session, so it returns "" — the caller then drives the history-primer
	// path (techspec §5.3, wired in 6.5). Same-backend returns prevSessionID.
	ResolveResumeID(prevSessionID string, sameBackend bool) string

	// CanSwitchModelOnResume reports whether the backend keeps its native session
	// when only the model arg changes on resume. Drives §5.3's native-resume vs
	// primer decision for same-backend model swaps.
	CanSwitchModelOnResume() bool

	// SupportsHistoryPrimer reports whether Chuck has verified delivery of the
	// runtime system prompt used to carry conversation history into a fresh chat
	// session. False means an unverified integration, not a provider failure.
	SupportsHistoryPrimer() bool

	// HookMap maps a Chuck lifecycle event (SessionStart, UserPromptSubmit,
	// PreToolUse, PostToolUse, Stop) to the CLI's own hook key for registration
	// (techspec §2.3, §6.3). Events the backend cannot emit are absent from the
	// map; UnsupportedHookEvents lists them so the terminal runtime knows which
	// states to backfill from the ACP/notification channel.
	HookMap() map[string]string

	// UnsupportedHookEvents lists Chuck lifecycle events this backend has no
	// hook for (sorted). Empty when every event maps.
	UnsupportedHookEvents() []string

	// HookLaunchArgs are the adapter args that point the CLI at the composed
	// per-agent hook settings file at launch (techspec §2.3). Claude Code reads a
	// settings JSON via `--settings <path>`. Returns nil when the backend has no
	// settings-file mechanism (or it is not yet confirmed for that backend).
	HookLaunchArgs(settingsPath string) []string

	// EffortDelivery declares how an effort level reaches this adapter for the
	// given Chuck interface. The identifier is a session option id or argv
	// flag as appropriate; an empty mode means the backend has no mechanism.
	EffortDelivery(agentInterface string) (mode, identifier string)

	// SessionConfigIDs declares post-session option identifiers. Empty values
	// mean the adapter does not support that setting through live ACP config.
	SessionConfigIDs() (model, effort, fast string)

	// Implements declares whether Chuck has a verified integration for the
	// given interface ("chat" | "terminal") on this backend. It is the only
	// evidence of interface support: a hook map or installed executable is not.
	Implements(agentInterface string) bool
}

// Interfaces lists the Chuck agent interfaces launch support reports on.
var Interfaces = []string{"chat", "terminal"}

// LaunchSupport is Chuck's static integration support for one backend type
// and interface (TS-01.R36). It is not a live session capability, executable
// probe, or model declaration.
type LaunchSupport struct {
	Available bool `json:"available"`
	Effort    bool `json:"effort"`
	Fast      bool `json:"fast"`
}

// Support derives launch support from the adapter's interface declaration and
// its existing effort/fast delivery contracts. Unknown types or interfaces, and
// interfaces the adapter does not implement, yield all false.
func Support(backendType, agentInterface string) LaunchSupport {
	adapter, ok := For(backendType)
	if !ok || !adapter.Implements(agentInterface) {
		return LaunchSupport{}
	}
	mode, _ := adapter.EffortDelivery(agentInterface)
	_, _, fast := adapter.SessionConfigIDs()
	return LaunchSupport{
		Available: true,
		Effort:    mode != EffortNone,
		Fast:      agentInterface == "chat" && fast != "",
	}
}

const (
	EffortNone        = ""
	EffortModelSuffix = "model_suffix"
	EffortPostSession = "post_session"
	EffortArgv        = "argv"
)

// ExtraEnvProvider is an optional interface a BackendAdapter may implement to
// contribute launch-derived environment variables ("K=V"), given the resolved
// model id and the effective skip-permissions flag (techspec §2.2, §2.3).
// OpenHands carries its model in LLM_MODEL and OpenCode injects a yolo
// permission block via OPENCODE_CONFIG_CONTENT — neither fits the ACP
// session/new params, so they ride the process env. Adapters that don't
// implement this contribute nothing. The runtime applies these AFTER
// StripEnvKeys, so every key an ExtraEnv value sets MUST also appear in
// StripEnvKeys to guarantee a single, authoritative dashboard-owned value.
type ExtraEnvProvider interface {
	ExtraEnv(modelID string, skipPerms bool) []string
}

// chuckHookEvents is the canonical Chuck lifecycle event set (techspec §4.2).
var chuckHookEvents = []string{
	"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "Stop",
}

// registry is the one list of shipped adapters. Lookup and enumeration both read
// it so a caller that needs "every backend type" does not maintain a second copy
// of the union (INV §2).
var registry = []BackendAdapter{claudeACP{}, codexACP{}, opencodeACP{}, openhandsACP{}, antigravityACP{}}

// DirArgsProvider is an optional interface for an adapter that receives the
// composed additional directories as process arguments (TS-04.R116).
type DirArgsProvider interface {
	DirArgs(dirs []string) []string
}

// For returns the adapter for a backends.json type, or (nil, false) if unknown.
func For(backendType string) (BackendAdapter, bool) {
	for _, adapter := range registry {
		if adapter.Type() == backendType {
			return adapter, true
		}
	}
	return nil, false
}

// Types lists every registered backend type. A contract check enumerates the
// registry through this instead of restating the union it is checking (INV §17).
func Types() []string {
	types := make([]string, 0, len(registry))
	for _, adapter := range registry {
		types = append(types, adapter.Type())
	}
	return types
}

// SupportsEffort reports catalog effort capability: effort on any implemented
// interface, derived from Support rather than a second backend-type allowlist.
func SupportsEffort(backendType string) bool {
	for _, agentInterface := range Interfaces {
		if Support(backendType, agentInterface).Effort {
			return true
		}
	}
	return false
}

func SupportsFast(backendType, agentInterface string) bool {
	return Support(backendType, agentInterface).Fast
}

// SupportsTerminal reports whether Chuck can launch, resume or switch this
// backend type under the terminal interface.
func SupportsTerminal(backendType string) bool {
	return Support(backendType, "terminal").Available
}

// claudeACP is the adapter for the official claude-agent-acp package.
type claudeACP struct{}

func (claudeACP) Type() string         { return "claude-acp" }
func (claudeACP) Binary() string       { return "claude-agent-acp" }
func (claudeACP) LaunchArgs() []string { return nil }
func (claudeACP) StripEnvKeys() []string {
	// The adapter refuses a nested session when CLAUDECODE is set (true when
	// Chuck itself is launched from a Claude Code terminal); Chuck spawns
	// independent agents, so the nested-session guard must never apply.
	return []string{"CLAUDECODE"}
}

func (claudeACP) ResolveResumeID(prevSessionID string, sameBackend bool) string {
	if !sameBackend {
		return ""
	}
	return prevSessionID
}

func (claudeACP) CanSwitchModelOnResume() bool { return true }
func (claudeACP) SupportsHistoryPrimer() bool  { return true }

// Claude is the only backend with a verified interactive-CLI hook-registration
// path, so it alone implements the terminal interface (FS-09.R13).
func (claudeACP) Implements(agentInterface string) bool {
	return agentInterface == "chat" || agentInterface == "terminal"
}

func (claudeACP) HookMap() map[string]string {
	// Claude Code exposes a 1:1 hook for every Chuck lifecycle event.
	return map[string]string{
		"SessionStart":     "SessionStart",
		"UserPromptSubmit": "UserPromptSubmit",
		"PreToolUse":       "PreToolUse",
		"PostToolUse":      "PostToolUse",
		"Stop":             "Stop",
	}
}

func (claudeACP) UnsupportedHookEvents() []string { return unsupported(claudeACP{}.HookMap()) }

func (claudeACP) HookLaunchArgs(settingsPath string) []string {
	if settingsPath == "" {
		return nil
	}
	return []string{"--settings", settingsPath}
}

func (claudeACP) EffortDelivery(agentInterface string) (string, string) {
	if agentInterface == "terminal" {
		return EffortArgv, "--effort"
	}
	return EffortPostSession, "effort"
}
func (claudeACP) SessionConfigIDs() (string, string, string) { return "model", "effort", "fast" }

// codexACP is the adapter for the codex-acp backend. It speaks ACP over stdio
// like claude-acp, so it reuses the chat runtime transport; only the binary,
// env, resume mechanism and hook map differ (techspec §2.4, §6).
type codexACP struct{}

func (codexACP) Type() string         { return "codex-acp" }
func (codexACP) Binary() string       { return "codex-acp" }
func (codexACP) LaunchArgs() []string { return nil }
func (codexACP) StripEnvKeys() []string {
	// Codex has no nested-session guard; nothing to strip.
	return nil
}

func (codexACP) ResolveResumeID(prevSessionID string, sameBackend bool) string {
	// Codex resumes via its CODEX_HOME-backed session store keyed by the native
	// session id; same shape as claude for resolve purposes. Cross-backend → "".
	if !sameBackend {
		return ""
	}
	return prevSessionID
}

func (codexACP) CanSwitchModelOnResume() bool          { return true }
func (codexACP) SupportsHistoryPrimer() bool           { return true }
func (codexACP) Implements(agentInterface string) bool { return agentInterface == "chat" }

func (codexACP) HookMap() map[string]string {
	// NOTE (gated): the real codex-acp hook surface has not been confirmed against
	// a credentialed live CLI, same class as the Phase 1 real-CLI acceptance. We
	// target the same lifecycle keys Claude exposes; if a live Codex rejects any,
	// remove it here (it then lands in UnsupportedHookEvents and the terminal
	// runtime backfills that state from the ACP stream).
	return map[string]string{
		"SessionStart":     "SessionStart",
		"UserPromptSubmit": "UserPromptSubmit",
		"PreToolUse":       "PreToolUse",
		"PostToolUse":      "PostToolUse",
		"Stop":             "Stop",
	}
}

func (codexACP) UnsupportedHookEvents() []string { return unsupported(codexACP{}.HookMap()) }

func (codexACP) HookLaunchArgs(settingsPath string) []string {
	// GATED: the codex-acp hook settings mechanism is unconfirmed (no credentialed
	// CLI). Until verified, codex registers no settings file — the terminal runtime
	// backfills its status from the ACP stream. To enable: return the correct args.
	return nil
}

func (codexACP) EffortDelivery(string) (string, string) { return EffortPostSession, "reasoning_effort" }
func (codexACP) SessionConfigIDs() (string, string, string) {
	return "model", "reasoning_effort", "fast-mode"
}

// opencodeACP is the adapter for the OpenCode CLI (`opencode acp`). It speaks
// ACP over stdio like the other backends, so the chat runtime is unchanged; the
// binary/argv, env hygiene, and yolo-via-env differ (techspec §2.1, §2.3).
type opencodeACP struct{}

func (opencodeACP) Type() string         { return "opencode-acp" }
func (opencodeACP) Binary() string       { return "opencode" }
func (opencodeACP) LaunchArgs() []string { return []string{"acp"} }
func (opencodeACP) StripEnvKeys() []string {
	// CLAUDECODE: shared nested-session guard. OPENCODE_CONFIG / _CONTENT: strip
	// any shell-level config override so a user's ambient config never leaks into
	// a dashboard-managed agent — the adapter sets OPENCODE_CONFIG_CONTENT itself
	// for skip=true (ExtraEnv), and that value must be the only one.
	return []string{"CLAUDECODE", "OPENCODE_CONFIG", "OPENCODE_CONFIG_CONTENT"}
}

func (opencodeACP) ResolveResumeID(prevSessionID string, sameBackend bool) string {
	// GATED (7.4): attempt native ACP session/load with the prior id. Cross-backend
	// swaps have no compatible native session → "" drives the Phase 6 primer. If
	// 7.4 finds session/load unsupported, return "" unconditionally (primer floor).
	if !sameBackend {
		return ""
	}
	return prevSessionID
}

// Chuck has not verified model replacement on load or runtime system-prompt
// consumption for this provider. Keep native identity-preserving resume, but
// do not advertise either continuity mechanism for a switch that needs it.
func (opencodeACP) CanSwitchModelOnResume() bool          { return false }
func (opencodeACP) SupportsHistoryPrimer() bool           { return false }
func (opencodeACP) Implements(agentInterface string) bool { return agentInterface == "chat" }

// OpenCode has no Chuck hook surface; chat status derives from the ACP
// stream like every chat agent.
func (opencodeACP) HookMap() map[string]string                 { return nil }
func (opencodeACP) UnsupportedHookEvents() []string            { return unsupported(nil) }
func (opencodeACP) HookLaunchArgs(string) []string             { return nil }
func (opencodeACP) EffortDelivery(string) (string, string)     { return EffortNone, "" }
func (opencodeACP) SessionConfigIDs() (string, string, string) { return "", "", "" }

// ExtraEnv injects the yolo permission config for skip=true (techspec §2.3):
// OPENCODE_CONFIG_CONTENT carries a full config JSON so the CLI auto-allows
// edit/bash/webfetch without raising ACP permission requests. Env-only — nothing
// on disk, torn down with the process. skip=false injects nothing (the CLI then
// raises requests, handled by the runtime permission gate). GATED: the exact key
// set is re-verified in 7.4. (The runtime gate also auto-approves as a backstop.)
func (opencodeACP) ExtraEnv(modelID string, skipPerms bool) []string {
	if !skipPerms {
		return nil
	}
	return []string{`OPENCODE_CONFIG_CONTENT={"permission":{"edit":"allow","bash":"allow","webfetch":"allow"}}`}
}

// openhandsACP is the adapter for the OpenHands CLI (`openhands acp`). Its one
// distinguishing trait is that model selection rides the LLM_MODEL env var
// rather than the ACP session param (techspec §2.2).
type openhandsACP struct{}

func (openhandsACP) Type() string         { return "openhands-acp" }
func (openhandsACP) Binary() string       { return "openhands" }
func (openhandsACP) LaunchArgs() []string { return []string{"acp"} }
func (openhandsACP) StripEnvKeys() []string {
	// CLAUDECODE: shared nested-session guard. LLM_MODEL: never inherit the shell's
	// model — the adapter sets it authoritatively from backend config (ExtraEnv).
	return []string{"CLAUDECODE", "LLM_MODEL"}
}

func (openhandsACP) ResolveResumeID(prevSessionID string, sameBackend bool) string {
	// GATED (7.4): same posture as OpenCode — native session/load attempt, primer
	// floor on cross-backend or a failed 7.4 verdict.
	if !sameBackend {
		return ""
	}
	return prevSessionID
}

// LLM_MODEL reaches the spawned process; that alone does not prove it replaces
// a loaded session's model. Runtime system-prompt consumption is also unverified.
func (openhandsACP) CanSwitchModelOnResume() bool          { return false }
func (openhandsACP) SupportsHistoryPrimer() bool           { return false }
func (openhandsACP) Implements(agentInterface string) bool { return agentInterface == "chat" }

func (openhandsACP) HookMap() map[string]string                 { return nil }
func (openhandsACP) UnsupportedHookEvents() []string            { return unsupported(nil) }
func (openhandsACP) HookLaunchArgs(string) []string             { return nil }
func (openhandsACP) EffortDelivery(string) (string, string)     { return EffortNone, "" }
func (openhandsACP) SessionConfigIDs() (string, string, string) { return "", "", "" }

// ExtraEnv sets LLM_MODEL from the resolved model id (OpenHands selects the
// model via env, not the ACP session param — techspec §2.2).
//
// skip=true (yolo) is deliberately NOT injected here: OpenHands exposes yolo as
// an ACP session permission mode / TUI flag (§2.3), but the session-mode arm
// would require a change to the shared sessionNewParams (forbidden by §1's
// "no runtime changes" rule, and claude's path doesn't select a mode), and the
// CLI's ACP always-approve flag is unverified. Meanwhile the shared runtime
// permission gate already auto-approves every request when SkipPerms is true
// (permission.go — backend-agnostic), so skip is functionally honored today.
// The CLI-side always-approve arm is GATED to 7.4 (its first question).
func (openhandsACP) ExtraEnv(modelID string, skipPerms bool) []string {
	if modelID == "" {
		return nil
	}
	return []string{"LLM_MODEL=" + modelID}
}

// antigravityACP is the installed Google Antigravity CLI (`agy acp`) under the
// operator's own sign-in (FS-09.R87, TS-04.R115). Chuck launches the resolved
// executable directly; it is the ACP adapter and the provider at once.
type antigravityACP struct{}

func (antigravityACP) Type() string   { return "antigravity-acp" }
func (antigravityACP) Binary() string { return "agy" }

// --process-per-session gives each Chuck agent its own session worker, so
// Stop and crash cleanup of the shared process group reach both processes.
func (antigravityACP) LaunchArgs() []string   { return []string{"acp", "--process-per-session"} }
func (antigravityACP) StripEnvKeys() []string { return []string{"CLAUDECODE"} }

func (antigravityACP) ResolveResumeID(prevSessionID string, sameBackend bool) string {
	if !sameBackend {
		return ""
	}
	return prevSessionID
}

// A loaded session reverts to the provider default, so the runtime reapplies
// and reads back the saved model on every start (TS-04.R116). The composed
// prompt, including a history primer, rides the advertised append capability.
func (antigravityACP) CanSwitchModelOnResume() bool          { return true }
func (antigravityACP) SupportsHistoryPrimer() bool           { return true }
func (antigravityACP) Implements(agentInterface string) bool { return agentInterface == "chat" }

func (antigravityACP) HookMap() map[string]string             { return nil }
func (antigravityACP) UnsupportedHookEvents() []string        { return unsupported(nil) }
func (antigravityACP) HookLaunchArgs(string) []string         { return nil }
func (antigravityACP) EffortDelivery(string) (string, string) { return EffortNone, "" }

// Only the model is applied: thought level and mode lack a verified Chuck
// contract for this adapter (TS-04.R115).
func (antigravityACP) SessionConfigIDs() (string, string, string) { return "model", "", "" }

func (antigravityACP) DirArgs(dirs []string) []string {
	args := make([]string, 0, 2*len(dirs))
	for _, dir := range dirs {
		args = append(args, "--add-dir", dir)
	}
	return args
}

// unsupported returns the Chuck lifecycle events absent from hookMap, sorted.
func unsupported(hookMap map[string]string) []string {
	var out []string
	for _, ev := range chuckHookEvents {
		if _, ok := hookMap[ev]; !ok {
			out = append(out, ev)
		}
	}
	sort.Strings(out)
	return out
}

// managedEntrypoints are the pinned ACP adapter entrypoints below a release's
// managed runtime root (TS-06.R30). Release layout verification requires the
// same paths (INV §2).
var managedEntrypoints = map[string]string{
	"claude-acp": "node_modules/@agentclientprotocol/claude-agent-acp/dist/index.js",
	"codex-acp":  "node_modules/@agentclientprotocol/codex-acp/dist/index.js",
}

// ManagedEntrypoint returns an adapter's entrypoint relative to the managed
// runtime root, or "" for adapters a release does not ship.
func ManagedEntrypoint(backendType string) string { return managedEntrypoints[backendType] }

// LaunchCommand is the executable and argv for an adapter process. With a
// managed runtime root, the release's private Node runs the pinned entrypoint
// by absolute path, so neither user PATH nor a user Node can substitute the
// adapter. Source builds (no root) use the documented adapter installation on
// PATH. Other adapters are unchanged.
func LaunchCommand(ad BackendAdapter, managedRoot string) (string, []string) {
	if rel := managedEntrypoints[ad.Type()]; rel != "" && managedRoot != "" {
		return managedRoot + "/node/bin/node", append([]string{managedRoot + "/" + rel}, ad.LaunchArgs()...)
	}
	return ad.Binary(), ad.LaunchArgs()
}

// CodexACPPatchedSHA256 is the SHA-256 of the managed Codex ACP entrypoint after
// the release's version-locked patches (`promptRequired` steering, then the
// `_chuck/quota/read` passthrough, then the complete-turn fork proof). It must equal
// CODEX_ACP_PATCHED_SHA256 in scripts/release/assemble.sh (checked by test).
const CodexACPPatchedSHA256 = "e9186503c0bbbaff2edb63c0e2a4a0816a8c5727025eb59401853c1d69447891"

// SteerArtifactVerified reports whether the adapter artifact that LaunchCommand
// selects is proven to honour `idleBehavior:promptRequired` (TS-04.R101). Codex
// is proven only when the managed runtime's entrypoint hashes to the release's
// patched artifact: a PATH `codex-acp` advertises steering but starts a detached
// turn when idle. Other adapters carry no such dependency here.
func SteerArtifactVerified(ad BackendAdapter, managedRoot string) bool {
	return SteerDigestVerified(ad, ManagedArtifactDigest(ad, managedRoot))
}

// SteerDigestVerified is SteerArtifactVerified for an already computed
// ManagedArtifactDigest.
func SteerDigestVerified(ad BackendAdapter, digest string) bool {
	return ad.Type() != "codex-acp" || digest == CodexACPPatchedSHA256
}

// ManagedArtifactDigest is the SHA-256 of the managed entrypoint LaunchCommand
// runs, or "" when the adapter comes from PATH or cannot be read (unknown).
func ManagedArtifactDigest(ad BackendAdapter, managedRoot string) string {
	rel := managedEntrypoints[ad.Type()]
	if managedRoot == "" || rel == "" {
		return ""
	}
	f, err := os.Open(filepath.Join(managedRoot, rel))
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}
