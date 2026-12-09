# Workflow in the public bootstrap

Only Core CI and P0 parity are active. Both check out without persisting credentials, have contents-read permissions, and run the gateway fixtures under a loopback-only network profile. P0 uploads a fixed summary file containing counts, hashes and revisions.

Pages, release, external dispatch and PostgreSQL jobs are absent from the bootstrap tree. Their upstream definitions remain available at the recorded Go maintenance checkpoint. Restore a PostgreSQL gate with read permission and synthetic DB service if the target selects PostgreSQL. Enable publishing separately only after the owner approves destination accounts, artifact verification and per-job permissions.

GitHub Actions must be verified on the published ref before setting required checks. Provider smoke and canary remain separate. See the bootstrap file for source revisions and publication gates.
