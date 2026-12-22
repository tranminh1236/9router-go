# Go auto release runbook

The release workflow runs only after a merged PR reaches `main` and both Core CI and P0 parity pass on that exact SHA. A direct push cannot open its gate. `workflow_dispatch` produces a rehearsal artifact only. The next stable Go tag receives a patch increment unless `.github/go-release.json` declares a higher `go_version` such as `v0.7.0`. The Node tag in that file describes compatibility only.

To activate publication after QA is complete, protect `main` and the `go-release` environment, provide the environment secret `GO_RELEASE_SETTINGS_READ_TOKEN` with repository Administration read access, and set repository variable `GO_RELEASE_PUBLISH_ENABLED=true`. GitHub immutable releases must stay enabled. The environment currently has `required_reviewers` and a custom `branch_policy`; these remain in force. Fully unattended publication requires an owner to change those policies deliberately, including allowing `main`, or to retain manual review and accept a paused release job. This PR does not change either policy. A release job uses `contents: write` only after the gate and build; PR jobs have no write token. To disable publication, set `GO_RELEASE_PUBLISH_ENABLED=false` or remove it.

Inspect the `provenance.json` asset, `SHA256SUMS`, Core CI and P0 run links, and release tag target SHA before deployment. A failed partial publish should be rerun with the same build artifact. A conflicting tag, draft, SHA or digest must be reviewed manually. The publisher intentionally refuses a stale main SHA.
The publisher reads GitHub's `main` ref again before creating a draft, before creating a tag, and immediately before publishing a draft. A moved or unreadable ref leaves the draft unpublished. Rerun only after resolving the conflict; do not repoint an existing tag.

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

## Isolated systemd QA

Use a disposable Linux amd64 VM and a dedicated unprivileged user. Create a private root and user unit matching the config example, with a direct versioned `ExecStart`, SQLite at `data/db/data.sqlite`, and a private env file setting `DB_PATH` to that exact file. Keep `/health` and `/api/version` on loopback and require anonymous `/v1/models` to return 401. Bootstrap the retention manifest at version zero using `post_health.py bootstrap`, with complete binary and backup inventories. Use a local fake GitHub API and release asset server in the fixture, or a deliberately scoped test release; never point the QA config at Tino. Exercise success, rerun, older release, checksum failure before stop, health failure after start, rollback with SQLite data verification, simultaneous updater processes, and retention during the root lock. Keep the timer disabled until those checks and the private path review pass.

Notification failures are separate from deploy results. A missing, public, timed out, or failing webhook must emit a secret-free warning while a committed deployment remains committed and a failed deployment retains its original failure. The webhook URL file should have mode 0600 and stay outside the checkout.
