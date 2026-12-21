# Tino source checkout

This user systemd timer fetches `main` and tags from `https://github.com/tranminh1236/9router-go.git` at 04:15 Asia/Ho_Chi_Minh daily. It uses `%h/.local/share/9router-go-source`, separate from the running service and binary. The script rejects a dirty checkout, wrong origin or branch, and a diverged local `main`. `flock` prevents overlap. A failed run leaves the checkout untouched except for fetched refs and tags.

Install as the Tino service user:

```sh
git clone https://github.com/tranminh1236/9router-go.git ~/.local/share/9router-go-source
install -m 755 scripts/tino-source-sync.sh ~/.local/bin/9router-go-source-sync
install -m 644 deploy/tino/9router-go-source-sync.service deploy/tino/9router-go-source-sync.timer ~/.config/systemd/user/
systemctl --user daemon-reload
systemctl --user enable --now 9router-go-source-sync.timer
systemctl --user start 9router-go-source-sync.service
```

View the schedule and logs with `systemctl --user list-timers 9router-go-source-sync.timer` and `journalctl --user -u 9router-go-source-sync.service -n 50 --no-pager`. Disable with `systemctl --user disable --now 9router-go-source-sync.timer`. The timer needs user lingering to run when logged out (`loginctl show-user "$USER" -p Linger`).

## Versioned Tino deploy retention

Source sync does not activate a binary. The existing Tino deploy flow transfers
an approved `9router-go-<sha>` binary, archives the previous binary, unit,
environment file and `data-prestart.sqlite` under `backup-deploy-<sha>`, changes
the user unit's direct `ExecStart`, reloads systemd and restarts it. The
`post_health.py` hook is attached to that **existing user unit** through
[`retention-post-health.conf.example`](retention-post-health.conf.example).
`ExecStartPost` runs automatically on restart, waits for configured loopback
health and version proof, checks the unit's MainPID and `/proc/<pid>/exe`, then
applies retention. A failed health check, rollback restart using a different
binary, or absent evidence refuses all deletion. The leading `-` on the
drop-in command keeps a cleanup refusal from stopping the gateway; DevOps must
inspect its journal result. The hook never changes `ExecStart` or publishes.

Before enabling the drop-in, DevOps must install the script and a private
`retention.json` based on [the example](retention.example.json). Set the exact
deployment root, user unit, approved SHA (8 or 40 hex characters), active
binary SHA256, verified loopback `/health` and `/api/version` URLs, and complete
inventories of versioned binaries, backup directories and staging directories.
Each backup entry must supply SHA256 for `data-prestart.sqlite` and the exact
old binary, unit and env filenames. Include any additional rollback file paths
in `rollback_refs`. The hook refuses unknown archives, missing files, changed
digests and links outside the root. Do not put private host values or env
contents in Git.

Run the preview as the service user **after a healthy deploy**:

```sh
python3 ~/.local/lib/9router-go/post_health.py dry-run --config ~/.config/9router-go-test/retention.json
```

On a sandbox fixture, install the script, fill the config and copy the example
drop-in to the actual user unit's `.service.d/` directory, then run
`systemctl --user daemon-reload`, `systemd-analyze --user verify
9router-go-test.service`, and restart the synthetic unit. Confirm journal output
reports bytes freed and a second restart reports zero. In the real deploy,
install the drop-in only after independent QA approves the sandbox result and
the unit/URL details. Do not use the source-sync timer as a deploy trigger.

Retention keeps the running binary and two distinct previous binary versions.
It keeps all valid SQLite snapshots younger than seven days and at least the
three newest valid snapshots. It keeps an archive whole if a binary or DB rule,
`current` link or configured rollback reference needs it. Duplicate binary
copies do not consume version slots. Verified obsolete binaries, archives and
staging files are removed and byte totals are logged. A health failure or
pending transaction performs no cleanup. A healthy rerun is idempotent.

The isolated rehearsal updater and its separate paths are described in
[the systemd runbook](../systemd/README.md#post-health-retention).
