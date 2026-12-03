# Chuck — settled handoff through 2026-12-03

What v0.28.0 settled. Not a live queue.

## v0.27.0 publication

[v0.27.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.27.0) was published on 2026-11-28
at `da1c4640` ([notes](RELEASE-v0.27.0-notes.md)).
[Release CI](https://github.com/AsaphNoam/Chuck/actions/runs/46193808761) passed; the downloaded
archive's size and SHA-256 matched the manifest, and the installer was attached. **Mobile
conversation recency**, shipped before review by operator authorization, was later reviewed
(`b65d30f0`) and fixed (`49cb87d1`).

## v0.28.0 preparation

Candidate `55f258ec` was prepared on 2026-12-03 and the operator confirmed the version. The
operating guide now documents that agent questions are skipped after five minutes. README claims
and release component pins were unchanged. The §18 review of `55f258ec` recorded ARCH-POST027-1
to -8. Repairs `25d5586f`, `80efb85e`, `85d01e3f`, `b3b4dd57` and `827262f2` closed -2 to -8
in the [receipt](../reviews/architecture/v0.27.0-next.json). ARCH-POST027-1 shipped open under
the operator's 2026-12-03 TS-06.R36 exception (`1b50361a`, `c3145683`, `fa53a61f`).
