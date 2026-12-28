### Fix Go release metadata and duplicate triggers

- Align the Go release manifest and default P0 harness with the reviewed Node v0.6.5 tag and exact upstream SHA. Pull request packaging now checks the newest parity record, so stale metadata fails before merge.
- Elect the later successful Core CI or P0 completion as the only release trigger. A focused fixture covers both completion orders, a timestamp tie, and a failed peer.
- Keep the existing upstream tag SHA, committed manifest, CI pin, provenance, checksum, and release identity checks for Go v0.6.3.
