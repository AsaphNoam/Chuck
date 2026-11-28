# Chuck — settled handoff through 2026-11-28

What v0.27.0 settled. Not a live queue.

## v0.26.0 publication

[v0.26.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.26.0) was published on 2026-11-26
at `b4104c25` ([notes](RELEASE-v0.26.0-notes.md)).
[Release CI](https://github.com/AsaphNoam/Chuck/actions/runs/45761027002) passed; the downloaded
archive's size and SHA-256 matched the manifest, and the installer was attached. The operator
authorized shipping with the review queue, ARCH-POST025-2/3/4 and AUTH-TRUST-3 open. AUTH-TRUST
was closed by the operator on 2026-11-27.

## Post-v0.26.0 architecture review

The [receipt](../reviews/architecture/v0.26.0-next.json) reviewed `8f249bed` on 2026-11-28.
Repair `27bcb2d5` closed ARCH-POST026-1/2 (phone stream hydration independent of transcript
reads; TS-06.R32 Claude component version) with the focused and full checks recorded in the
receipt. Later candidate commits were administrative.

## Review units closed in the range

- **Mobile Stop and archive** — closed by `/fix` on 2026-11-28 (FS-20.R36/A34, FS-12.R26);
  MOB-STOP-ARCHIVE-1–4 repaired. Evidence: project resources `mobile-stop-archive-fix-2026-11-28`.
- **Phone skill autocomplete and inline skill names** — closed by `/fix` on 2026-11-28; reviewed
  `b0583683` and `6969efac` at `c4316db6`. SKILL-NAMES-1/2 repaired (TS-08.R180, TS-13.R32).
  Evidence: project resources `skill-names-fix-2026-11-28`.
- **Native-style bottom refresh gesture** — closed by independent `/review` on 2026-11-27;
  implementation `2712dc2a`, reviewed at `07babcf8`, no findings. Evidence: project resources
  `phone-refresh-2026-11-27/results.md` and `phone-refresh-review-2026-11-27/results.md`.
- **Streamlined developer workflows** — closed; see the
  [matched review/fix replay results](../reviews/workflow-skills-2026-11-25.md).
- **Start a first chat with Claude or Codex** — closed; remaining completion/default questions
  are an entry in `docs/ideas.md`.

Paired-device and live-adapter gates for these units remain in
[ACCEPTANCE-GATES.md](../../features/ACCEPTANCE-GATES.md).

## v0.27.0 release

On 2026-11-28 the operator chose a minor version and authorized push. **Mobile conversation
recency** (`769e7464`) was still awaiting review. Nothing agent-facing changed in the range.
[v0.27.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.27.0) was tagged at `da1c4640`
([notes](RELEASE-v0.27.0-notes.md)).
[Release CI](https://github.com/AsaphNoam/Chuck/actions/runs/46193808761) passed; the downloaded
archive (326,054,280 bytes, SHA-256 `f04f43d7…4cf4ce`) matched the manifest, and the installer
was attached.
