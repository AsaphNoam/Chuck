# Completion checks

Run the applicable closure once after the final relevant edit (TS-06.R5). Run `git diff --check` for all changes.

| Changed inputs | Completion |
|---|---|
| Go product, dependencies or build | `make test` (both Go variants, includes spec checks) and `make build`. Include affected UI checks and focused race checks for concurrency changes. |
| UI only | `make check-specs`, then `cd ui && npm test && npm run build`. Add focused Go integration evidence for a changed Go-facing contract. |
| Docs, workflow or verification tooling | `make check-specs` and relevant link, syntax or focused tooling/claim checks. |

`make dist` rebuilds UI, embedded assets and binary; omit the superseded build steps. Generated embed changes alone do not trigger Go suites. For focused UI tests use `npm test -- <filter>`. Capture verbose logs to a temporary file and inspect the summary or failure.

Reuse a passing check across work, fix and release only when source, dependencies, flags and environment still match. Record command, result and revision or scope in the verifying commit. CI still checks a clean clone. Keep a failing lifecycle, concurrency or recovery test open in the live findings until its cause is explained and repaired; a passing rerun cannot close it.
