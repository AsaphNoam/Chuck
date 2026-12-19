# Set up Antigravity and select models

**State:** Awaiting review for the installed setup slice. Provider qualification remains open.

Installed setup, selected-item readiness, add-only import and model selection have fixture
coverage. The packaged sign-in and candidate evidence remain in
[ACCEPTANCE-GATES.md](../features/ACCEPTANCE-GATES.md). Effort and Fast require demonstrated ACP
delivery before the shared launch support can expose them.

**Why:** Complete the operator-requested Antigravity expansion.

**Relevant requirements:** [FS-09.R92/A60](../specs/features/FS-09-backends.md#expanded-antigravity-support),
[TS-04.R130](../specs/tech/TS-04-integration-protocols.md#antigravity-integration-by-operation),
FS-04, FS-09.R87–R88, FS-10, TS-03, TS-04.R115–R116. INV §§2, 3, 8, 12.

## Outcome

First chat and Settings offer explicit Antigravity creation, terminal-attached Google sign-in,
readiness recheck and add-only discovery of selectable model IDs. Installed remains the default
source. Existing catalog entries, selections, aliases and drafts survive failed checks and upgrades.
A signed-in provider can still refuse a particular model. Effort, Fast and permission mode use the
choices the selected model and interface can honor.

## Included work

Start with installed-only selection and status. Then connect first-run creation and import to the
selected item and extend setting delivery on qualifying builds. Close the applicable model/persona
parts of the existing packaged acceptance.

Implementation touches internal/backend/{providerexec,providerauth,credcheck},
internal/config/modelautosync.go, internal/server/provider_refresh.go, internal/cli/auth.go and the
onboarding and Settings forms.

## Dependencies

Works with the installed CLI independently of native configuration binding and release bundling.

## How we will know it works

On a fresh Mac home select only Antigravity, sign in, choose a non-default model and launch. Repeat
on an upgraded home with a custom backend ID, aliases and another default. Using recorded provider
replies test missing binary, unknown auth, refused settings, timeout, catalog edit during discovery,
repeat import and model readback after resume. Exercise the first-chat repair path and Settings with
keyboard focus.
