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
The release updater's [`ExecStartPost` drop-in](retention-post-health.conf.example)
queues that oneshot with `systemctl --user start --no-block` only after the updater
has committed the new manifest and released the deployment lock. Queuing from
the gateway unit would race with that commit and refuse the new `ExecStart`.
Manual deploy and rollback writers queue retention after their own commit.
The drop-in does not wait for health, hashing, SQLite checks or deletion.
`After=` starts retention after the gateway unit is active. The retention unit has no start timeout, so
systemd will not kill it between deleting files and updating its private
manifest. A failed health check, rollback restart using a different binary,
or absent evidence refuses all deletion. The leading `-` on the queue command
keeps a cleanup scheduling failure from failing the updater; DevOps must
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

For an existing deployment with no manifest, create a **complete** private
candidate from the actual binary and every archive already on disk, with
`manifest_version: 0`. Bootstrap it once as the service user after the
gateway is healthy:

```sh
python3 ~/.local/lib/9router-go/post_health.py bootstrap \
  --root /ABSOLUTE/DEPLOY/ROOT \
  --config ~/.config/9router-go-test/retention.json \
  --candidate /path/to/private/bootstrap-v0.json
```

Bootstrap refuses to overwrite any existing manifest. It holds the root lock
and verifies the runtime, links, full binary and backup inventory, all digests,
SQLite integrity and rollback references before exclusive creation. A rejected
candidate leaves the old manifest untouched, or leaves no manifest on first
bootstrap. Cleanup requires the manifest, so an unbootstrapped or unsynchronized
deployment is never pruned.

Refresh the private manifest **before every deploy and rollback restart** with
`update-manifest`. Every deploy, rollback or cleanup writer must use this
command and the same deployment root lock; do not edit, copy or atomically
replace `retention.json` directly. Read its current `manifest_version`, build
a complete private candidate with the next integer version, and record the
candidate or rollback binary name, full SHA256, SHA prefix or full commit, and
current inventories. Hash every archived SQLite, binary, unit and env file;
include new backups, staging and rollback references. Then run:

```sh
python3 ~/.local/lib/9router-go/post_health.py update-manifest \
  --config ~/.config/9router-go-test/retention.json \
  --candidate /path/to/private/next-retention.json --expected-version CURRENT_VERSION
```

The writer locks the root, checks the expected version and complete candidate
inventory, active runtime, links, digests, SQLite integrity and references, then
replaces the manifest atomically. A stale writer refuses without overwriting
newer data. Cleanup first validates health and files without holding the lock,
then takes it, compares the exact manifest bytes and repeats runtime, reference,
inventory, hash and SQLite checks under the lock before deletion. A manifest
change during verification cancels that cleanup plan without deleting anything.
The lock stays held through deletion and manifest replacement. The hook removes
pruned entries and increments `manifest_version` only when cleanup changes the
inventory. An interrupted cleanup with a stale manifest blocks the next run
until DevOps reconciles disk and manifest with `update-manifest`.

Check the actual unit and loopback URLs again, and run `dry-run` after updating
the manifest. A deploy or rollback writer that cannot obtain the shared lock
must retry from the latest manifest and disk state, not replay a stale candidate.

For a deploy or rollback that mutates files, use `with-lock` around the **entire**
writer script, including binary/backup creation, unit and env replacement, and
candidate manifest preparation. The script writes a complete candidate file at
the private `--candidate` path but must not replace `retention.json` itself.
The wrapper checks the version before executing it, holds the same root lock
through the script, validates the candidate and commits it before unlocking:

```sh
python3 ~/.local/lib/9router-go/post_health.py with-lock \
  --config ~/.config/9router-go-test/retention.json \
  --candidate /path/to/private/next-retention.json --expected-version CURRENT_VERSION \
  --writer-script /path/to/private/deploy-or-rollback-script
systemctl --user start --no-block 9router-go-retention.service
```

The explicit retention start runs **only after** the writer exits successfully
and releases the lock. It is needed if the writer restarted
the gateway while holding the lock: its automatic oneshot will refuse a busy
lock, while the gateway continues running. A writer failure leaves the manifest
unchanged; reconcile any partial files before another cleanup. `update-manifest`
is for metadata-only updates such as adding a rollback reference when no files
change. Do not run retention after a failed deploy or rollback. The rollback
writer must restore the old binary, unit, env and database under the same lock,
then commit a validated candidate for that restored state before any cleanup.

Run the preview as the service user **after a healthy deploy**:

```sh
python3 ~/.local/lib/9router-go/post_health.py dry-run --config ~/.config/9router-go-test/retention.json
```

On a sandbox fixture, install the script, fill the config, install the retention
oneshot under the user systemd directory and copy the drop-in to the release
updater unit's `.service.d/` directory. Run `systemctl --user daemon-reload` and
`systemd-analyze --user verify 9router-go-test.service
9router-go-release-update.service 9router-go-retention.service`. Run the synthetic
updater against an already healthy gateway, then inspect
`journalctl --user -u 9router-go-retention.service` for bytes freed. A second
updater run should report zero. In the real deploy,
install the drop-in only after independent QA approves the sandbox result and
the unit/URL details. Do not use the source-sync timer as a deploy trigger.

```sh
install -d -m 700 ~/.local/lib/9router-go ~/.config/9router-go-test
install -m 755 deploy/tino/post_health.py ~/.local/lib/9router-go/post_health.py
# Run the one-time bootstrap command above before enabling the drop-in.
install -m 644 deploy/tino/9router-go-retention.service.example ~/.config/systemd/user/9router-go-retention.service
install -d -m 755 ~/.config/systemd/user/9router-go-release-update.service.d
install -m 644 deploy/tino/retention-post-health.conf.example ~/.config/systemd/user/9router-go-release-update.service.d/retention.conf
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
