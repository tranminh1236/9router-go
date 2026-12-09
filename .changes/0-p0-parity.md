### Fixed

- Preserve eligible sibling models when an upstream 429 applies to one model or one request. Keep account cooldown and Retry-After for account exhaustion.
- Return Node-compatible errors for unresolved models and preserve Node SQLite key policy through backup and restore.
- Route dashboard administration through operator credentials, and end a committed stream in its client protocol after transport failure.

- Require deployment-supplied credentials for the affected OAuth clients, AutoClaw and the Edge voice catalog. Leave binary update sources unset until configured.

### Tests

- Verify 9Router Node v0.5.128 contracts and SQLite rollback with pinned inputs and a loopback-only parity suite.
