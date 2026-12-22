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
`post_health.py` hook runs in the separate
[`9router-go-retention.service`](9router-go-retention.service.example) oneshot.
The existing user unit's [`ExecStartPost` drop-in](retention-post-health.conf.example)
only queues that oneshot with `systemctl --user start --no-block`; it does not
wait for health, hashing, SQLite checks or deletion. `After=` starts retention
after the gateway unit is active. The retention unit has no start timeout, so
systemd will not kill it between deleting files and updating its private
manifest. A failed health check, rollback restart using a different binary,
or absent evidence refuses all deletion. The leading `-` on the queue command
keeps a cleanup scheduling failure from stopping the gateway; DevOps must
inspect the retention unit's journal result. The hook never changes `ExecStart`
or publishes.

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

Refresh the private manifest **before every deploy and rollback restart**:
record the candidate or rollback binary name, full SHA256, SHA prefix or full
commit, and current inventories; hash every archived SQLite, binary, unit and
env file. Include newly created backups and staging paths. Check the actual
unit and loopback URLs again, and run `dry-run` before enabling the candidate.
After a successful apply, the hook removes pruned entries from the private
manifest atomically. A failed or interrupted update that leaves a stale
manifest blocks the next cleanup until DevOps reconciles it against disk.

Run the preview as the service user **after a healthy deploy**:

```sh
python3 ~/.local/lib/9router-go/post_health.py dry-run --config ~/.config/9router-go-test/retention.json
```

On a sandbox fixture, install the script, fill the config, install the retention
oneshot under the user systemd directory and copy the drop-in to the actual
gateway user unit's `.service.d/` directory. Run `systemctl --user daemon-reload`,
`systemd-analyze --user verify 9router-go-test.service
9router-go-retention.service`, and restart the synthetic gateway unit. Confirm
the gateway becomes active without waiting for retention, then inspect
`journalctl --user -u 9router-go-retention.service` for bytes freed. A second
restart should report zero. In the real deploy,
install the drop-in only after independent QA approves the sandbox result and
the unit/URL details. Do not use the source-sync timer as a deploy trigger.

```sh
install -d -m 700 ~/.local/lib/9router-go ~/.config/9router-go-test
install -m 755 deploy/tino/post_health.py ~/.local/lib/9router-go/post_health.py
install -m 600 /path/to/private/retention.json ~/.config/9router-go-test/retention.json
install -m 644 deploy/tino/9router-go-retention.service.example ~/.config/systemd/user/9router-go-retention.service
install -d -m 755 ~/.config/systemd/user/9router-go-test.service.d
install -m 644 deploy/tino/retention-post-health.conf.example ~/.config/systemd/user/9router-go-test.service.d/retention.conf
systemctl --user daemon-reload
```

These commands are for an isolated sandbox with the actual user unit name.
Review the private config and unit paths before any host installation.

Retention keeps the running binary and two distinct previous binary versions.
It keeps all valid SQLite snapshots younger than seven days and at least the
three newest valid snapshots. It keeps an archive whole if a binary or DB rule,
`current` link or configured rollback reference needs it. Duplicate binary
copies do not consume version slots. Verified obsolete binaries, archives and
staging files are removed and byte totals are logged. A health failure or
pending transaction performs no cleanup. A healthy rerun is idempotent.

The isolated rehearsal updater and its separate paths are described in
[the systemd runbook](../systemd/README.md#post-health-retention).
