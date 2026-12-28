### Fix Tino deployment retention after release updates

- Queue the retention oneshot from the release updater after it commits the manifest and releases the shared deployment lock. The gateway startup hook raced with that commit, so the v0.6.3 update produced `unexpected ExecStart` and skipped cleanup.
- Select the two previous runnable binary files before considering archive copies for missing versions. A newly written archive can otherwise displace a standalone rollback binary by mtime.
- Keep the existing seven-day and minimum-three-valid-SQLite-snapshot rules. This is a Tino operations fix; it does not claim upstream `decolua/9router` API parity.
