# Go auto release runbook

The release workflow runs only after a merged PR reaches `main` and both Core CI and P0 parity pass on that exact SHA. A direct push cannot open its gate. `workflow_dispatch` produces a rehearsal artifact only. The next stable Go tag receives a patch increment unless `.github/go-release.json` declares a higher `go_version` such as `v0.7.0`. The Node tag in that file describes compatibility only.

To activate publication after the updater and QA are complete, protect `main` and the `go-release` environment, provide the environment secret `GO_RELEASE_SETTINGS_READ_TOKEN` with repository Administration read access, and set repository variable `GO_RELEASE_PUBLISH_ENABLED=true`. GitHub immutable releases must stay enabled. A release job uses `contents: write` only after the gate and build; PR jobs have no write token. To disable publication, set `GO_RELEASE_PUBLISH_ENABLED=false` or remove it. Do not enable Tino auto update until its separate private configuration and end-to-end fixture are reviewed.

Inspect the `provenance.json` asset, `SHA256SUMS`, Core CI and P0 run links, and release tag target SHA before deployment. A failed partial publish should be rerun with the same build artifact. A conflicting tag, draft, SHA or digest must be reviewed manually. The publisher intentionally refuses a stale main SHA.
