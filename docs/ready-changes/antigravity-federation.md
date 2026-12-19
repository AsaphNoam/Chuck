# Connect native Antigravity configuration

**State:** Waiting to start

**Why:** Complete the operator-requested Antigravity expansion.

**Relevant requirements:** [FS-09.R98/A66](../specs/features/FS-09-backends.md#expanded-antigravity-support),
[TS-04.R136](../specs/tech/TS-04-integration-protocols.md#antigravity-integration-by-operation),
FS-08.R1–R15, FS-09.R87–R88, TS-07. INV §§1, 3, 7, 12, 14.

## Outcome

A person can explicitly preview, bind, refresh, override and unlink native Antigravity setup through
the existing configuration-source controls. Show source provenance, scope and stale/unsupported
fields. Personal sign-in remains provider-owned and plain opt-in chat continues to work with no
binding.

## Included work

Implement the bounded reader and source inventory, then integrate existing preview/bind controls and
native-vs-explicit model selection. Verify source precedence separately for user-only and project
launches.

Implementation touches internal/configsource, internal/config/sources.go, the config-source API,
ConfigSourcePanel and the onboarding source step.

## Dependencies

May proceed using a manually configured Antigravity entry. Shares effective model selection with
setup.

## How we will know it works

Bind with a real isolated user/project fixture and test precedence against the CLI. Exercise
preview/change-before-bind, trust boundary, escaping symlink, malformed/gone source, stale launch,
concurrent refresh and unlink. Assert original native files are unchanged and test serialized
local/phone results for redaction. Check one installed signed-in launch and resume with inherited
and overridden models.
