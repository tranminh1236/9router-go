# 9Router Go release and isolated systemd rehearsal

This candidate started from Go `main` at `32e80230ca41613c8e18d0f94b203a93dbdbad61` and was rebased onto the verified `main` at `7a1860cf1201e2dad2e65283123ac2a244543bb0` after PR #13 merged. Orca items 16 and 111 govern the Node reference and the rehearsal. Obtain PM coordination before handing the tino rehearsal to DevOps. Use a new Go service account, a fresh SQLite database, and a dedicated loopback port for the entire rehearsal.

## Release approval and identity

1. Merge the pipeline infrastructure PR separately. A release PR adds or changes `.github/go-release.json`. Use [the rehearsal declaration](../../scripts/go-release/rehearsal.json) as the schema. In the release PR set the reviewed Node tag and peeled commit SHA, summarize the accepted compatibility scope and its evidence, and supply release notes. Update the P0 harness pins in the release PR if the accepted Node baseline changed. The declaration and harness pins must agree.
2. The first Go release for an accepted Node milestone uses that Node tag in the **Go** repository. Set `revision` to zero. Go-only fixes on the same milestone increment it, producing, for example, `v0.6.1-go.1`. The Go tag identifies the exact Go commit. The Go application's separate `VERSION` (currently `1.9.19-exp.1` on the base) identifies the application build displayed by the existing API. Build SHA distinguishes commits even if that version stays the same. The updater orders by the numeric Node milestone and revision after an explicit bootstrap from the approved legacy Go binary digest. It accepts the approved SHA for a given tag once and refuses older tags.
3. Default branch workflow completion starts the release gate. The gate uses GitHub's push run SHA, verifies main ancestry and an associated merged PR whose merge SHA equals the tested SHA, checks that the PR changed the declaration, and requires successful push runs of both Core CI and P0 parity on that SHA. Prefer a merge commit or squash merge for release PRs so GitHub exposes the merged SHA and declaration change in a single commit. PR checks and direct pushes cannot open the gate. When the first of the two workflows completes, the gate waits for the second completion event.
4. The build job checks out exactly that SHA and packages pure-Go Linux `amd64` (GOAMD64 v1) and `arm64` (GOARM64 v8.0) binaries with the built dashboard. It resolves the upstream Node tag, sets the Go build SHA and release tag at link time, and emits `SHA256SUMS`, `provenance.json` with CI run IDs, and release notes. `workflow_dispatch` on main always uses the rehearsal declaration and only uploads a downloadable Actions bundle marked `dry_run`.
5. For a later authorized live release, protect `main` and the `go-release` environment with release reviewers, enable repository-level immutable releases in GitHub, add a dedicated repository-scoped fine-grained token with only Administration read as environment secret `GO_RELEASE_SETTINGS_READ_TOKEN`, and set the repository variable `GO_RELEASE_PUBLISH_ENABLED=true`. The secret runs only the settings preflight. The publisher uses the job's separate `contents: write` token. Keep the variable unset during rehearsal. The test repo currently reports immutable releases disabled.
6. The publisher serializes by repository. Before calling the release API, it verifies both Linux files against the full checksum list and checks that provenance matches their digests, the gated SHA and the two CI run IDs. Publisher and updater share the Python 3.11+ bundle validator. Revision and live CI run IDs must be JSON integers. It validates the draft and creates or verifies a lightweight tag at the Go SHA before marking the release immutable. If an upload fails, it reads the draft again, preserves uploaded assets with matching digests, and retries at most once. It deletes only a matching empty `starter` asset from that verified draft. Rerun a failed publish job with its original build artifact while it is retained. An immutable release with matching SHA, assets and notes requires no writes on rerun. Investigate conflicting tags, drafts or digests before retrying. A slot displaced from GitHub's pending concurrency slot can be retried from the same successful Core or P0 workflow. Use the next revision for a reviewed change. [Workflow trigger](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#workflow_run) · [Release asset API](https://docs.github.com/en/rest/releases/assets#upload-a-release-asset) · [Immutable releases and attestations](https://docs.github.com/en/code-security/concepts/supply-chain-security/immutable-releases)

`sqlite_keep_from` lists exact immediately previous **Go** SHAs for which QA verified the previous binary can read and write the candidate database after candidate migrations. Keep that array empty unless compatibility is proven. On failed candidate health, the updater restores the previous binary and the DB snapshot by default. It keeps candidate writes only for an allowlisted previous SHA and a DB that passes SQLite quick check. The snapshot is retained in both cases.

GitHub may show an `untagged-…` name for a draft before publication. The publisher adopts such a draft only when its title, notes and source SHA identify the intended release uniquely. It uses the release ID for uploads and explicitly sets the intended tag when publishing. The Git ref is verified separately at the expected Go commit. Investigate ambiguous drafts before retrying.

GitHub signs the **release attestation** when an immutable release is published. The updater verifies it and checks each downloaded asset. `provenance.json` is release metadata bound by the asset digest. A separate **SLSA build attestation** would bind each binary to its build workflow. The current Go workflow does not generate that attestation. If required for rollout, add generation and verification together and prove the build event's source SHA matches the packaged Go SHA. Pin the full signer workflow with `--signer-workflow`, the expected source ref and SHA, and GitHub-hosted execution. GitHub CLI treats `--signer-repo` and `--signer-workflow` as mutually exclusive. [GitHub CLI attestation verification](https://cli.github.com/manual/gh_attestation_verify)

## Isolated Linux verification

Requirements are Linux with Bash 5, Git, jq, GNU coreutils, Python 3.11+, and the Go, Node and Bun versions in `docs/parity/harness/versions.env`. For the fixture test, run from the checkout root on a disposable Linux container or VM.

```bash
cd deploy/systemd
python3 -m unittest -v test_update
```

The fixture uses local HTTP, real SQLite, a real Linux executable, and a systemctl adapter. It covers a read-only preflight, successful upgrade and rerun, altered checksum and provenance before service stop, invalid configuration, concurrent runs, interrupted-update recovery, and health failures with DB restore or retention.

From the checkout root, run the publisher mock with `python3 scripts/go-release/test_publish.py -v`.

Create the actual rehearsal artifact from the candidate checkout. Set `BUNDLE` to a new directory outside the source tree. Verify its provenance and native ELF assets.

```bash
GO_RELEASE_SHA=$(git rev-parse HEAD) scripts/go-release/package.sh scripts/go-release/rehearsal.json "$BUNDLE"
(cd "$BUNDLE" && sha256sum -c SHA256SUMS && file 9router-go-linux-*)
jq . "$BUNDLE/provenance.json"
```

## QA and DevOps handoff for tino

- Coordinate the rehearsal window and exact SHA with PM. Verify `uname -m`, systemd, Python 3.11+, local disk space, and a free loopback port such as 22130. Check the Node service status and its listener before and after the rehearsal. Leave its unit, ports, data, proxy and DNS alone. Keep the Go test listener out of the public reverse proxy.
- Create system account and group `router-go-rehearsal` with no login. Install `update.py` and a verified baseline Go binary for the same architecture at `/opt/9router-go-rehearsal/{update.py,9router-go}`, root-owned with directory mode 0755 and binary mode 0755. Record the baseline checksum and version. Use a fresh known Go build for this baseline, preferably from the pinned base SHA, with no production files. Keep the install tree free of `.env` files. Place the three unit files in `/etc/systemd/system`, root-owned mode 0644.
- Create root-owned `/etc/9router-go-rehearsal` (0755) and install `config.json` from the example (0644), with the approved artifact's `tag` and `go_sha`, baseline version and SHA256, and the dedicated port. The gateway unit fixes loopback bind, workdir, home, and database path. Its only data directory is `/var/lib/9router-go-rehearsal`. Systemd creates it, and Go initializes the SQLite database there. Never copy the live SQLite DB, settings, provider secrets, or Node credentials. For meaningful data checks, populate a harmless test fixture via the test Go instance.
- For the approved local fixture rehearsal, create root-owned `/var/lib/9router-go-rehearsal-updater` and `fixture` subdirectory (0700 each). Put the architecture-specific binary, `SHA256SUMS` and `provenance.json` there (0600). Set `fixture_provenance_sha256` to the expected digest from the trusted bundle supplied by QA. This path verifies the bundle under the recorded digest and only accepts `dry_run: true`. Leave the timer disabled. For an authorized GitHub pull rehearsal after a release exists, use `fixture_provenance_sha256: null`, install a GitHub CLI with `release verify` and `release verify-asset`, and install a repo-scoped read-only GitHub token in root-only `/etc/9router-go-rehearsal/github-token` (0600). The updater verifies the immutable release attestation, asset attestations, tag SHA, provenance and checksum before modifying the service.
- Run `systemd-analyze verify` on the installed units. Run `systemctl daemon-reload` and `systemctl start 9router-go-rehearsal.service`. Verify its separate `MainPID`, `/health` and `/api/version` on loopback. Then run the commands below as root.

```bash
python3 /opt/9router-go-rehearsal/update.py dry-run
systemctl start 9router-go-rehearsal-update.service
curl -fsS http://127.0.0.1:22130/health
curl -fsS http://127.0.0.1:22130/api/version
systemctl start 9router-go-rehearsal-update.service
journalctl -u 9router-go-rehearsal-update.service -u 9router-go-rehearsal.service --no-pager
```

The updater checks version, build SHA and tag after start. Dry-run takes a shared lock on the update state directory and stages downloads in a temporary directory. It leaves the gateway, SQLite and update state unchanged. Apply takes an exclusive lock, stops Go, creates and verifies a SQLite snapshot, records its checksum in the journal, and atomically replaces the executable. Recovery verifies the previous binary digest, recorded snapshot digest and SQLite integrity before stopping the gateway or changing its files. Invalid backups leave the current service state, binary, DB, sidecars and journal intact. Preserve the backup directories and service logs as evidence. Routine reruns should report the release already healthy without a restart. For an approved retry after diagnosis, invoke `update.py apply --retry-failed` as root with the same config and verified artifact.

## Post-health retention

The Tino source-sync timer only fetches code. For the isolated rehearsal, DevOps
calls `update.py apply` through the update systemd unit after artifact approval;
its post-health hook runs automatically after the candidate PID, health endpoint,
version, SHA and tag have been verified. To inspect cleanup without changing
anything, run as root after a successful rehearsal deploy:

```sh
python3 /opt/9router-go-rehearsal/update.py retention-dry-run
```

The command checks the live binary digest, live health, every archive binary
digest, SQLite snapshot digest and SQLite integrity before proposing deletion.
It retains the running binary and two distinct previous binary versions, and
retains all valid DB snapshots from the last seven days plus at least the three
newest valid snapshots. An archive needed for either rule remains whole so its
journal, binary and DB rollback references stay together. Identical binary
copies do not consume a version slot. Verified obsolete archives and abandoned
download staging directories are removed; the log states bytes freed. A symlink,
unexpected state entry, incomplete archive, checksum failure, or pending
transaction blocks all deletion. Failed deploys archive rollback evidence and
do not invoke retention. A healthy rerun applies the same policy idempotently.
The updater does not touch the Node service or production paths.

Stop the update timer and wait for any active updater before replacing the script from an older rehearsal. If rollback fails, retain the journal and backup, resolve the failure, then run apply again. Pending snapshots created by older updaters without a recorded checksum require manual verification and recovery. Coordinate manual restore with PM. Hold an exclusive `flock` on `/var/lib/9router-go-rehearsal-updater`, stop the Go test unit, and verify the chosen backup's journal, binary digest, SQLite checksum and integrity. Restore the previous binary under root ownership. Before replacing the stopped DB and removing its sidecars, keep a forensic snapshot of the current data. Restore `previous.sqlite` with service user ownership and mode 0600. Reconcile `installed.json` with the journal's prior identity, or remove that state file for the original bootstrap. Verify the previous build and DB contents after startup. Leave the tino timer disabled pending separate approval.
