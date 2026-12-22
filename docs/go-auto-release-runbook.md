# Go auto release runbook

The release workflow runs only after a merged PR reaches `main` and both Core CI and P0 parity pass on that exact SHA. A direct push cannot open its gate. `workflow_dispatch` produces a rehearsal artifact only. The next stable Go tag receives a patch increment unless `.github/go-release.json` declares a higher `go_version` such as `v0.7.0`. The Node tag in that file describes compatibility only.

To activate publication after QA is complete, protect `main` and the `go-release` environment, provide the environment secret `GO_RELEASE_SETTINGS_READ_TOKEN` with repository Administration read access, and set repository variable `GO_RELEASE_PUBLISH_ENABLED=true`. GitHub immutable releases must stay enabled. The environment currently has `required_reviewers` and a custom `branch_policy`; these remain in force. Fully unattended publication requires an owner to change those policies deliberately, including allowing `main`, or to retain manual review and accept a paused release job. This PR does not change either policy. A release job uses `contents: write` only after the gate and build; PR jobs have no write token. To disable publication, set `GO_RELEASE_PUBLISH_ENABLED=false` or remove it.

Inspect the `provenance.json` asset, `SHA256SUMS`, Core CI and P0 run links, and release tag target SHA before deployment. A failed partial publish should be rerun with the same build artifact. A conflicting tag, draft, SHA or digest must be reviewed manually. The publisher intentionally refuses a stale main SHA.

## Tino update timer

Install `deploy/tino/update_release.py` beside `post_health.py` as the Tino service user. Copy the release update service and timer examples to the user systemd directory, removing `.example`. Prepare a private `release-update.json` from the example with the actual unit, env, DB and manifest paths. The sample requires loopback `/health`, `/api/version` and anonymous `/v1/models` returning 401. The active unit must directly execute the versioned binary; the gateway must hold the configured SQLite file open and its environment must declare that `DB_PATH`. Bootstrap the PR26 retention manifest at version zero before enabling this timer. Keep the manifest and webhook URL file outside the repository with user-only permissions.

The updater checks GitHub's published immutable releases, tag commit and ancestry against the active Go SHA. It downloads only the correct Linux architecture, enforces size bounds, verifies GitHub asset digests, `SHA256SUMS` and provenance, and never builds on Tino. It takes the same deployment root lock as retention for the entire mutation, snapshots SQLite through its backup API, archives binary/unit/env, changes the user unit, checks health and version, and commits a new retention manifest only after success. On failure after stopping the service, it saves the failed DB and journals in a private `failed-db-<sha>` directory, restores the old unit, env and SQLite snapshot, and checks the old runtime. A rerun of an already installed release does nothing. A local webhook URL file enables minimal success or failure POST events; the URL is never logged. An interrupted host process may leave an uncommitted backup; inspect and reconcile it with the PR26 manifest procedure before retrying.

Install and start only after QA signs off:

```sh
install -m 755 deploy/tino/update_release.py ~/.local/lib/9router-go/update_release.py
install -m 644 deploy/tino/9router-go-release-update.service.example ~/.config/systemd/user/9router-go-release-update.service
install -m 644 deploy/tino/9router-go-release-update.timer.example ~/.config/systemd/user/9router-go-release-update.timer
systemctl --user daemon-reload
systemctl --user enable --now 9router-go-release-update.timer
```

Disable with `systemctl --user disable --now 9router-go-release-update.timer`. The source-sync timer remains separate and does not build or deploy. Run `python3 -m unittest discover -s deploy/tino -p 'test_*.py' -v` on Linux before activation.
