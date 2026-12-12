# Receipt and release gate

Before tagging run `node scripts/check-architectural-review.mjs --release-tag vX.Y.Z` on the committed candidate. Resolve rejected provenance or open findings before proceeding.

Use one JSON receipt at `docs/archive/reviews/architecture/<previous-tag>-next.json` (or
`initial-next.json` without an earlier release). The gate derives the highest merged `vX.Y.Z` tag,
excluding `--release-tag` itself in tag CI. Keep the original reviewed commit after fixes. Example:

```json
{
  "schema": 1,
  "previous_release": "v0.17.0",
  "reviewed_commit": "<full candidate commit ID>",
  "review_complete": true,
  "reviewer": "<independent reviewer>",
  "coverage": ["Saved work: authority, scenario, evidence and limits; other core areas likewise"],
  "findings": [{"id": "ARCH-1", "severity": "must_fix"}],
  "updates": []
}
```

`previous_release` is `null` for the initial case. `coverage` retains the current capability/owner
map, assessed joins, evidence and limits; the gate checks presence, not semantic quality. Findings
are references, with severity `must_fix` or `worth_fixing`; their full reports/live state stay in
the handoff. All Must-fix entries need verified closure before release.

After `/fix` repairs, the fixer appends an update with `kind: "fix"`, exact full `commits`, the original
`finding_ids`, a `closes` subset, `verified: true`, and concise `evidence` of focused regression and
affected-path checks. Multiple repair commits can share one evidence entry. No architectural
rerun is required to write it. Partial fixes can leave `closes` empty. Unrelated substantive work
uses `kind: "coverage"` with its exact commits and focused independent affected-coverage evidence;
it cannot close findings or be silently admitted as a fix.

Only the receipt directory, live handoff, owed-gates file, and specifically named
release-note/handoff archive files are administrative allowances. Every other post-review commit needs exact verified update coverage.
The gate reads committed candidate files, checks prior-release/review ancestry and rejects open
live Must-fix findings. Committing the receipt or later finding closure does not invalidate itself.
It does not infer fix intent from commit subjects or broadly allow all files a fix happened to touch.

**No review loop:** architectural review → findings → fix/verification → recorded closure → release.
The gate never demands a second architectural review solely because those fixes occurred. A later
release has its own review. Owed native/provider/device gates retain their existing policy and
visibility; an actually failed gate remains a finding. Publishing authorization stays with the operator under [release](../../.agents/skills/release/SKILL.md).
