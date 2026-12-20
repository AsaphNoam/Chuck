package config

// Config file data structures persisted under ~/.chuck/. JSON tags match
// master PRD §3 exactly. Pointers are used for nullable/override fields so JSON
// null (inherit) is distinguishable from an explicit value.

// ---- Role: roles/{role}.json (PRD §3.2) ----

// Role is a reusable persona. SkipPermissions is a pointer so null (inherit the
// global config), true, and false are all distinguishable on disk and over the API.
type Role struct {
	Title        string `json:"title"`
	SystemPrompt string `json:"system_prompt"`
	// ChuckAware is nullable for backwards-compatible role files. An omitted
	// value resolves to true; an explicit false opts the persona out.
	ChuckAware      *bool `json:"chuck_aware,omitempty"`
	SkipPermissions *bool `json:"skip_permissions"` // null = inherit global; true/false = override
}

// IsChuckAware resolves the legacy omitted/null value to the shipped default.
func (r Role) IsChuckAware() bool { return r.ChuckAware == nil || *r.ChuckAware }

// ---- Project: projects/{project}.json (PRD §3.3) ----

// Project is a workspace definition. Cwd may contain a leading "~" which callers
// expand via ExpandTilde; the store itself stores paths verbatim.
type Project struct {
	Title         string   `json:"title"`
	Color         [3]int   `json:"color"`    // RGB display accent, e.g. [100,180,255]
	Cwd           string   `json:"cwd"`      // "~/Projects/my-app"
	AddDirs       []string `json:"add_dirs"` // extra accessible directories
	ContextPrompt string   `json:"context_prompt"`
	Archived      bool     `json:"archived"`
	// BaseBranch names the branch new independent work derives from (FS-04.R45,
	// FS-19.R2). Empty means the repository's default branch, auto-detected at
	// use time — it is never resolved and frozen here.
	BaseBranch string `json:"base_branch,omitempty"`
	// SetupCommand is the non-interactive bootstrap Chuck runs inside a
	// freshly created or recreated worktree checkout (FS-19.R3/R7). It never runs
	// at agent launch, so launch composition timing is unchanged.
	SetupCommand string `json:"setup_command,omitempty"`
	// FollowUpToken is the incarnation token binding this definition to its
	// retained follow-up collection (TS-16.R1). The server mints it on first
	// use; edits preserve it, and a recreated definition never inherits one.
	FollowUpToken string `json:"follow_up_token,omitempty"`
}

// ---- Backend config: backends.json (PRD §3.4), version 2 ----

// BackendsConfig is the single backends.json file. Version is the schema
// version (== 2 in Phase 0).
type BackendsConfig struct {
	Version  int                `json:"version"`  // == 2
	Backends map[string]Backend `json:"backends"` // keyed by backend id ("claude","codex")
}

// Backend is one provider entry. Exactly one backend should have Default == true.
type Backend struct {
	Name         string            `json:"name"`
	Type         string            `json:"type"`              // "claude-acp" | "codex-acp" | "opencode-acp" | "antigravity-acp"
	Default      bool              `json:"default,omitempty"` // exactly one backend default
	DefaultModel string            `json:"default_model"`
	Models       map[string]Model  `json:"models"`        // keyed by model id
	Env          map[string]string `json:"env,omitempty"` // backend-level env, applies to all models
	// AutoSyncModels opts a backend into startup model import: a codex-acp backend
	// syncs from the Codex CLI's local cache (FS-09.R28) and a claude-acp backend
	// imports configured user-level Claude settings (FS-09.R45). Ignored for other
	// backend types.
	AutoSyncModels bool `json:"autosync_models,omitempty"`
	// ProviderMode selects which Claude, Codex or Antigravity executable future processes use:
	// the user's installed CLI (empty or "installed", the default) or the single
	// provider bundled with the running release ("bundled") (FS-09.R75,
	// TS-03.R54). Other backend types may only omit it or say "installed".
	ProviderMode            string `json:"provider_mode,omitempty"`
	antigravityBundleMarker *string
}

// InvalidAntigravityBundleSelection reports an unreadable compatibility marker.
func (b Backend) InvalidAntigravityBundleSelection() bool {
	return b.Type == "antigravity-acp" && b.antigravityBundleMarker != nil
}

const (
	ProviderModeInstalled = "installed"
	ProviderModeBundled   = "bundled"
)

// EffectiveProviderMode resolves the omitted default.
func (b Backend) EffectiveProviderMode() string {
	if b.ProviderMode == "" {
		return ProviderModeInstalled
	}
	return b.ProviderMode
}

// Model is one model under a backend. Per-model Env overrides backend-level Env.
type Model struct {
	Name          string            `json:"name"`
	Model         string            `json:"model"`                    // provider model string ("claude-sonnet-4-6")
	Env           map[string]string `json:"env,omitempty"`            // per-model env; overrides backend env
	Efforts       []string          `json:"efforts"`                  // provider-declared reasoning levels
	DefaultEffort string            `json:"default_effort,omitempty"` // one of Efforts
	Fast          bool              `json:"fast"`
}

// SupportsEffort reports whether effort is one of the model's declared provider
// levels. Empty means that no effort is requested/resolved.
func (m Model) SupportsEffort(effort string) bool {
	if effort == "" {
		return true
	}
	for _, level := range m.Efforts {
		if level == effort {
			return true
		}
	}
	return false
}

// ---- Layout: layout.json (PRD §3.5) ----

// Layout is the dashboard card arrangement.
type Layout struct {
	Order   []string               `json:"order"` // agent_id card order
	Density Density                `json:"density"`
	Groups  map[string]GroupLayout `json:"groups,omitempty"`
	// ProjectGroups overrides Groups per project; a missing entry falls back to
	// Groups (FS-02.R82).
	ProjectGroups map[string]map[string]GroupLayout `json:"project_groups,omitempty"`
	Expanded      []string                          `json:"expanded,omitempty"` // expanded chat pane agent ids
}

// Density controls card grid spacing.
type Density struct {
	CardsPerRow int `json:"cards_per_row"`
	Gap         int `json:"gap"` // px
}

type GroupLayout struct {
	Collapsed bool `json:"collapsed"`
}

// ---- Config: config.json (PRD §3.5 + phase-0 §3) ----

// Config is the top-level config.json. Version is the schema version (== 1).
type Config struct {
	Version            int                 `json:"version"`         // == 1
	Port               int                 `json:"port"`            // 4317
	DefaultProject     string              `json:"default_project"` // "" until a first project is chosen
	DefaultRole        string              `json:"default_role"`    // "implementer"
	AppearanceSkin     string              `json:"appearance_skin,omitempty"`
	SkipPermissions    bool                `json:"skip_permissions"`    // true on fresh installs
	AutoContinue       bool                `json:"auto_continue"`       // true when absent
	OnboardingComplete bool                `json:"onboarding_complete"` // set after first launch
	FirstChatEligible  bool                `json:"first_chat_eligible,omitempty"`
	Notifications      NotificationsConfig `json:"notifications"`
	Switch             SwitchConfig        `json:"switch"`
	// TaskConcurrency is how many agent runtimes dependent work may bring up at
	// once, install-wide. It never counts agents a person launched or resumed
	// (FS-04.R43, FS-16.R21).
	TaskConcurrency      int `json:"task_concurrency"`
	MessageBudgetPerTurn int `json:"message_budget_per_turn,omitempty"`
	// RemoteEnabled and KeepAwake are the remote-control preferences; absent
	// means off (FS-20.R1/R22, TS-02.R37).
	RemoteEnabled bool `json:"remote_enabled,omitempty"`
	KeepAwake     bool `json:"keep_awake,omitempty"`
}

type NotificationsConfig struct {
	DesktopEnabled bool            `json:"desktop_enabled"`
	Muted          map[string]bool `json:"muted"`
}

type SwitchConfig struct {
	PrimerTokenBudget int `json:"primer_token_budget"`
}
