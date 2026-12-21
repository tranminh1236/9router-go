### Changed

- The isolated Tino Go rehearsal updater now prunes only verified rollback archives after successful health checks, retaining the running binary, two prior binary versions, and SQLite snapshots for seven days with at least three valid snapshots. It reports freed bytes and offers a read-only retention preview.
