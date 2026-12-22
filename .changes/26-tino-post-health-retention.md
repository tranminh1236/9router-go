### Changed

- The isolated Tino Go rehearsal updater now prunes only verified rollback archives after successful health checks, retaining the running binary, two prior binary versions, and SQLite snapshots for seven days with at least three valid snapshots. It reports freed bytes and offers a read-only retention preview.
- The versioned Tino user systemd unit can run a configured post-health hook that verifies direct `ExecStart`, MainPID executable, build SHA and backup contents before pruning; the hook refuses uncertain state and has a dry run. Native Linux fixtures run in CI.
- The startup drop-in queues retention in a separate oneshot with no start timeout, so slow health, hashing and SQLite validation cannot hold gateway startup or interrupt cleanup at the previous timeout.
- Deploy and rollback writers now update a versioned private manifest through the same root lock as cleanup. Cleanup cancels stale plans and repeats proof under the lock, preserving newly referenced backups during concurrent updates.
- One-time bootstrap and every candidate commit validate the active runtime, complete binary and archive inventory, digests, SQLite integrity and rollback links under the shared lock; invalid candidates leave the manifest unchanged.
