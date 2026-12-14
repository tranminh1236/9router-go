# Go v0.6.1 release declaration

This proposes the first Go repository tag, `v0.6.1`, at revision zero. The Node reference is `decolua/9router` tag `v0.6.1`, commit `2fb8f56fc8c3ea1a6c583e13a6dd46f8788563ce`. The Go tag will point to the eventual release PR merge commit if publication is approved and the release gate passes. Linux build provenance and the version API identify that Go commit separately from the application's existing `VERSION`, `1.9.19-exp.1`. The legacy `version.json` feeds the existing updater channel and is unchanged. [Node ref](https://github.com/decolua/9router/tree/2fb8f56fc8c3ea1a6c583e13a6dd46f8788563ce) · [Go backend PR](https://github.com/tranminh1236/9router-go/pull/13)

## Accepted backend scope

The reviewed backend includes Codex streaming bootstrap, schema handling and fallback, MiniMax catalog discovery and cache handling, speech routes, and API-key note, expiry, quotas and lifetime usage attribution. The independently accepted Go commit `3d9b38c6b3fcacfb111d22d87410675eb6ff4d2e` is an ancestor of PR #13's merge commit `7a1860cf1201e2dad2e65283123ac2a244543bb0` and the release PR base `22c605a1b2760fddaabcdd4d592a0503f5e34783`. Node v0.6.2 remains a separate review.

## Evidence and limits

- Local acceptance paired Node v0.6.1 with Go `3d9b38c6`. Review recorded 96 Node and 126 Go assertions, 32 P0 observations with zero parity breaks, 29/29 SQLite T-006 checks, 218 race cases, and 60 integration cases. SQLite and PostgreSQL 15 were covered for the reviewed lifecycle cases.
- The last successful GitHub P0 run on the base used **Node v0.5.128** at `1f3117cd4102fa576654301a7d7f7b207361492b`. This declaration promotes the existing v0.6.1 harness profile and root lock to the active pin, as the release package contract requires. A new green run is required for the new pin. Draft PR CI applies to its tested checkout. The publication gate requires Core CI and P0 push checks on the exact release merge SHA. [Base P0](https://github.com/tranminh1236/9router-go/actions/runs/49232981998)
- Browser and UI parity, live providers and a full regression suite were outside backend acceptance. PostgreSQL dump restore was untested, PostgreSQL 17.12 bootstrap remains a rollout blocker, and the Headroom failure was reproduced on both upstream baselines. [Detailed backend scope](v0.6.1.md)

## Rollback and outstanding approvals

The compatibility allowlist is empty. The systemd updater restores the verified previous binary and SQLite snapshot by default on failed health. A cutover back to Node requires a verified pre-cutover SQLite snapshot. Drain and stop writers, checkpoint WAL and record the snapshot hash. Node JSON export/import has four known compatibility differences and does not replace that snapshot. Reconcile legacy usage before cutover.

Publication requires a separate decision on repository immutable releases, the protected `go-release` environment and the publish flag and settings-read credential. The updater verifies GitHub release and asset attestations. Any separate signed SLSA build provenance requirement needs its own decision and validation. Deployment on tino needs separate approval and an isolated Go rehearsal with synthetic SQLite, architecture and port checks, Node service isolation, and a rollback test. [Systemd runbook](../../../deploy/systemd/README.md)
