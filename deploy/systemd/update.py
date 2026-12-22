#!/usr/bin/env python3
"""Pull and activate an approved release for the isolated systemd gateway."""

import argparse
import contextlib
import fcntl
import hashlib
import json
import os
from pathlib import Path
import platform
import pwd
import re
import shutil
import sqlite3
import stat
import subprocess
import sys
import tempfile
import time
from urllib.request import ProxyHandler, build_opener


REPO = "tranminh1236/9router-go"
NODE_REPO = "decolua/9router"
UNIT = "9router-go-rehearsal.service"
INSTALL = Path("/opt/9router-go-rehearsal")
DATA = Path("/var/lib/9router-go-rehearsal")
STATE = Path("/var/lib/9router-go-rehearsal-updater")
CONFIG = Path("/etc/9router-go-rehearsal/config.json")
TOKEN = CONFIG.parent / "github-token"
VERSION_PATTERN = r"[0-9]+\.[0-9]+\.[0-9]+(?:[-+][A-Za-z0-9.-]+)?"
NODE_NUMBER = r"(0|[1-9][0-9]{0,5})"
TAG_PATTERN = rf"v{NODE_NUMBER}\.{NODE_NUMBER}\.{NODE_NUMBER}(?:-go\.([1-9][0-9]{{0,5}}))?"
LINUX_ASSETS = ("9router-go-linux-amd64", "9router-go-linux-arm64")
HEALTH_TIMEOUT = 30


class UpdateError(Exception):
    pass


def require(condition, message):
    if not condition:
        raise UpdateError(message)


def matches(value, pattern):
    return isinstance(value, str) and re.fullmatch(pattern, value) is not None


def release_order(tag):
    match = re.fullmatch(TAG_PATTERN, tag)
    require(match, f"Invalid release tag: {tag}")
    return tuple(int(number or "0") for number in match.groups())


def read_json(path):
    with path.open(encoding="utf-8") as stream:
        return json.load(stream)


def digest(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def regular_file(path, owner=None):
    info = path.lstat()
    require(stat.S_ISREG(info.st_mode) and info.st_nlink == 1, f"Expected a regular file: {path}")
    if owner is not None:
        require(info.st_uid == owner and info.st_mode & 0o022 == 0, f"Unsafe ownership or permissions: {path}")
    return info


def private_directory(path, owner):
    info = path.lstat()
    require(path.resolve() == path and stat.S_ISDIR(info.st_mode), f"Unsafe directory: {path}")
    require(info.st_uid == owner and info.st_mode & 0o077 == 0, f"Expected a private directory: {path}")


def load_config():
    regular_file(CONFIG, 0)
    require(CONFIG.resolve() == CONFIG, "Config path must be canonical")
    cfg = read_json(CONFIG)
    require(isinstance(cfg, dict) and set(cfg) == {
        "port", "tag", "go_sha", "bootstrap_version", "bootstrap_sha256", "fixture_provenance_sha256",
    }, "Unexpected configuration keys")
    require(type(cfg["port"]) is int and 20000 <= cfg["port"] <= 65535 and cfg["port"] != 20130,
            "Expected a dedicated loopback port, excluding 20130")
    require(matches(cfg["tag"], TAG_PATTERN), "Invalid approved release tag")
    require(matches(cfg["go_sha"], r"[0-9a-f]{40}"), "An approved Go SHA is required")
    require(matches(cfg["bootstrap_version"], VERSION_PATTERN), "Invalid bootstrap Go version")
    require(matches(cfg["bootstrap_sha256"], r"[0-9a-f]{64}"), "A bootstrap binary checksum is required")
    fixture = cfg["fixture_provenance_sha256"]
    require(fixture is None or matches(fixture, r"[0-9a-f]{64}"), "Invalid fixture provenance checksum")
    return cfg


def run(*args, env=None):
    return subprocess.run(args, check=True, text=True, stdout=subprocess.PIPE, timeout=120, env=env).stdout.strip()


def current_arch():
    arch = {"x86_64": "amd64", "aarch64": "arm64"}.get(platform.machine())
    require(platform.system() == "Linux" and arch, "This updater supports Linux amd64 and arm64")
    return arch


def fetch_github(cfg, dest, asset):
    info = regular_file(TOKEN, 0)
    require(info.st_mode & 0o077 == 0 and TOKEN.resolve() == TOKEN, "Expected a private GitHub token file")
    token = TOKEN.read_text(encoding="ascii").strip()
    require(token and not any(char.isspace() for char in token), "Invalid GitHub token file")
    env = {"PATH": "/usr/local/bin:/usr/bin:/bin", "GH_TOKEN": token, "GH_PROMPT_DISABLED": "1",
           "GH_PAGER": "cat", "HOME": str(dest)}
    tag = cfg["tag"]
    release = json.loads(run("gh", "api", f"repos/{REPO}/releases/tags/{tag}", env=env))
    require(release["tag_name"] == tag and release["draft"] is False and release["prerelease"] is False
            and release.get("immutable") is True, "Expected a published immutable Go release")
    ref = json.loads(run("gh", "api", f"repos/{REPO}/git/ref/tags/{tag}", env=env))["object"]
    require(ref["type"] == "commit" and ref["sha"] == cfg["go_sha"], "Go tag does not resolve to the approved SHA")
    run("gh", "release", "verify", tag, "--repo", REPO, env=env)
    for name in (asset, "SHA256SUMS", "provenance.json"):
        run("gh", "release", "download", tag, "--repo", REPO, "--pattern", name, "--dir", str(dest), env=env)
        regular_file(dest / name)
        run("gh", "release", "verify-asset", tag, str(dest / name), "--repo", REPO, env=env)


def fetch_fixture(cfg, dest, asset):
    root = STATE / "fixture"
    private_directory(root, 0)
    for name in (asset, "SHA256SUMS", "provenance.json"):
        regular_file(root / name, 0)
        shutil.copyfile(root / name, dest / name)
    require(digest(dest / "provenance.json") == cfg["fixture_provenance_sha256"],
            "Fixture provenance checksum mismatch")


def validate_bundle(dest, go_sha, assets, *, fixture=False, tag=None, ci_runs=None):
    release = read_json(dest / "provenance.json")
    require(isinstance(release, dict) and type(release.get("schema")) is int and release["schema"] == 1
            and release.get("repository") == REPO and release.get("node_repository") == NODE_REPO
            and matches(go_sha, r"[0-9a-f]{40}") and release.get("go_sha") == go_sha
            and (tag is None or release.get("release_tag") == tag), "Inconsistent Go provenance")
    node_tag = release.get("node_tag")
    revision = release.get("revision")
    expected_tag = "v" + release.get("go_version", "") if matches(release.get("go_version"), VERSION_PATTERN) else None
    legacy_tag = f"{node_tag}-go.{revision}" if revision else node_tag
    require(matches(node_tag, TAG_PATTERN) and type(revision) is int and 0 <= revision <= 999999
            and "-go." not in node_tag
            and release.get("release_tag") in (legacy_tag, expected_tag)
            and matches(release.get("node_sha"), r"[0-9a-f]{40}")
            and isinstance(release.get("compatibility"), str) and release["compatibility"].strip(),
            "Invalid Node baseline provenance")
    require(matches(release.get("go_version"), VERSION_PATTERN), "Invalid Go application version in provenance")
    require(release.get("dry_run") is fixture, "Release channel does not match provenance")
    if not fixture:
        ci = release.get("ci")
        require(isinstance(ci, dict) and set(ci) == {"core", "p0"}
                and all(type(run_id) is int and run_id > 0 for run_id in ci.values()),
                "Missing Core CI or P0 evidence")
        require(ci_runs is None or ci == ci_runs, "Provenance does not match the gated CI runs")
    keep = release.get("sqlite_keep_from")
    require(isinstance(keep, list) and all(matches(sha, r"[0-9a-f]{40}") for sha in keep),
            "Invalid SQLite rollback compatibility")
    checksums = {}
    for line in (dest / "SHA256SUMS").read_text(encoding="ascii").splitlines():
        entry = re.fullmatch(r"([0-9a-f]{64})  (9router-go-linux-(?:amd64|arm64))", line)
        require(entry and entry[2] not in checksums, "Invalid or duplicate checksum entry")
        checksums[entry[2]] = entry[1]
    require(set(checksums) == set(LINUX_ASSETS) and checksums == release.get("assets")
            and all(digest(dest / asset) == checksums[asset] for asset in assets), "Binary checksum mismatch")
    return release


def verify_release(cfg, dest, fetch):
    arch = current_arch()
    asset = "9router-go-linux-" + arch
    fetch(cfg, dest, asset)
    release = validate_bundle(dest, cfg["go_sha"], (asset,), tag=cfg["tag"],
                              fixture=cfg["fixture_provenance_sha256"] is not None)
    with (dest / asset).open("rb") as stream:
        header = stream.read(20)
    machine = {"amd64": 62, "arm64": 183}[arch]
    require(header[:6] == b"\x7fELF\x02\x01" and int.from_bytes(header[18:20], "little") == machine,
            "Artifact architecture does not match this host")
    return dest / asset, {
        "tag": cfg["tag"], "sha": cfg["go_sha"], "version": release["go_version"], "digest": release["assets"][asset],
    }, release["sqlite_keep_from"]


def sync_directory(path):
    fd = os.open(path, os.O_RDONLY | os.O_DIRECTORY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def atomic_write(path, write, mode=0o600, owner=None):
    fd, name = tempfile.mkstemp(dir=path.parent)
    temp = Path(name)
    try:
        with os.fdopen(fd, "wb") as out:
            write(out)
            if owner is not None:
                os.fchown(out.fileno(), *owner)
            os.fchmod(out.fileno(), mode)
            out.flush()
            os.fsync(out.fileno())
        temp.replace(path)
        sync_directory(path.parent)
    finally:
        temp.unlink(missing_ok=True)


def atomic_copy(source, path, mode=0o600, owner=None):
    with source.open("rb") as stream:
        atomic_write(path, lambda out: shutil.copyfileobj(stream, out), mode, owner)


def write_json(path, value):
    atomic_write(path, lambda out: out.write((json.dumps(value) + "\n").encode()))


def check_sqlite(connection):
    require(connection.execute("PRAGMA quick_check").fetchall() == [("ok",)], "SQLite quick_check failed")


def backup_sqlite(db, snapshot):
    start = time.monotonic()

    def progress(_status, _remaining, _total):
        require(time.monotonic() - start < 120, "SQLite snapshot timed out")

    with contextlib.closing(sqlite3.connect(db.as_uri() + "?mode=ro", uri=True, timeout=3)) as source:
        source.execute("PRAGMA trusted_schema=OFF")
        with contextlib.closing(sqlite3.connect(snapshot)) as target:
            source.backup(target, pages=128, progress=progress)
            target.execute("PRAGMA trusted_schema=OFF")
            target.execute("PRAGMA journal_mode=DELETE")
            check_sqlite(target)
    with snapshot.open("rb") as stream:
        os.fsync(stream.fileno())
    sync_directory(snapshot.parent)


def systemctl(*args):
    return run("systemctl", *args, UNIT)


def wait_healthy(port, binary, expected):
    client = build_opener(ProxyHandler({}))
    deadline = time.monotonic() + HEALTH_TIMEOUT
    while time.monotonic() < deadline:
        try:
            pid = int(systemctl("show", "--property=MainPID", "--value"))
            require(pid > 0 and os.path.samefile(f"/proc/{pid}/exe", binary), "Unexpected gateway process")
            base = f"http://127.0.0.1:{port}"
            with client.open(base + "/health", timeout=2) as response:
                healthy = json.loads(response.read(8192)).get("status") == "ok"
            with client.open(base + "/api/version", timeout=2) as response:
                version = json.loads(response.read(8192))
            if (healthy and version.get("currentVersion") == expected["version"]
                    and (not expected["sha"] or (
                        version.get("buildSha") == expected["sha"] and version.get("releaseTag") == expected["tag"]
                    ))
                    and systemctl("show", "--property=MainPID", "--value") == str(pid)):
                return
        except (OSError, ValueError, UpdateError, subprocess.SubprocessError):
            pass
        time.sleep(0.5)
    raise UpdateError(f"Gateway failed health/version check for {expected['tag'] or expected['version']}")


def archive(transaction):
    destination = STATE / f"backup-{time.time_ns()}"
    transaction.rename(destination)
    sync_directory(STATE)
    print(f"Backup retained at {destination}", flush=True)


def retention(dry_run=False):
    """Prune only fully verified, unreferenced archives after a healthy start."""
    require(not (STATE / "transaction").exists(), "Pending transaction blocks retention")
    active = read_json(STATE / "installed.json")
    binary = INSTALL / "9router-go"
    regular_file(binary, 0)
    require(digest(binary) == active["digest"], "Active binary checksum changed")
    archives = []
    staging = []
    for path in STATE.iterdir():
        info = path.lstat()
        require(not stat.S_ISLNK(info.st_mode), f"Unsafe state entry: {path}")
        if path.name.startswith("backup-"):
            require(stat.S_ISDIR(info.st_mode), f"Unsafe archive: {path}")
            require(set(child.name for child in path.iterdir()) ==
                    {"journal.json", "previous-binary", "previous.sqlite"},
                    f"Incomplete archive: {path}")
            for child in path.iterdir():
                regular_file(child, 0)
            journal = read_json(path / "journal.json")
            require(journal.get("snapshot_sha256") and journal.get("old", {}).get("digest"),
                    f"Missing rollback evidence: {path}")
            verify_rollback_files(path, {**journal, "snapshot_ready": True})
            archives.append((path, info.st_mtime, journal["old"]["digest"]))
        elif path.name.startswith("9router-go-download-"):
            require(stat.S_ISDIR(info.st_mode), f"Unsafe staging: {path}")
            for child in path.iterdir():
                regular_file(child, 0)
            staging.append(path)
        else:
            require(path.name in {"installed.json", "failed.json", "fixture"},
                    f"Unknown state entry blocks retention: {path}")
    archives.sort(key=lambda entry: entry[1], reverse=True)
    now = time.time()
    keep = set()
    binary_versions = {active["digest"]}
    for path, _stamp, checksum in archives:
        if checksum not in binary_versions and len(binary_versions) < 3:
            binary_versions.add(checksum)
            keep.add(path)
    for index, (path, stamp, _checksum) in enumerate(archives):
        if index < 3 or now - stamp <= 7 * 86400:
            keep.add(path)
    remove = [path for path, _stamp, _checksum in archives if path not in keep] + staging
    bytes_freed = sum(child.stat().st_size for path in remove for child in path.iterdir())
    if not dry_run:
        for path in remove:
            shutil.rmtree(path)
        sync_directory(STATE)
    print(f"Retention {'would free' if dry_run else 'freed'} {bytes_freed} bytes; "
          f"kept {len(keep)} verified backups and {len(binary_versions)} binary versions", flush=True)
    return bytes_freed


def verify_rollback_files(transaction, journal):
    previous = transaction / "previous-binary"
    regular_file(previous, 0)
    require(digest(previous) == journal["old"]["digest"], "Rollback binary backup checksum mismatch")
    if journal["snapshot_ready"]:
        snapshot = transaction / "previous.sqlite"
        regular_file(snapshot, 0)
        require(digest(snapshot) == journal.get("snapshot_sha256"), "Rollback SQLite snapshot checksum missing or mismatched")
        # Validate the exact standalone file that would be restored, without
        # opening or creating WAL/SHM files next to the snapshot.
        with contextlib.closing(sqlite3.connect(snapshot.as_uri() + "?mode=ro&immutable=1", uri=True)) as connection:
            connection.execute("PRAGMA trusted_schema=OFF")
            require(connection.execute("PRAGMA integrity_check").fetchall() == [("ok",)],
                    "Rollback SQLite snapshot integrity_check failed")


def rollback(transaction, journal, binary, db):
    # After an interrupted rollback, snapshot_ready is cleared before the old
    # service starts, so another recovery preserves its later SQLite writes.
    old = journal["old"]
    verify_rollback_files(transaction, journal)
    systemctl("stop")
    if journal["snapshot_ready"]:
        keep = journal["keep"]
        if keep:
            try:
                with contextlib.closing(sqlite3.connect(db.as_uri() + "?mode=ro", uri=True)) as connection:
                    connection.execute("PRAGMA trusted_schema=OFF")
                    check_sqlite(connection)
            except (UpdateError, sqlite3.Error):
                keep = False
        if not keep:
            for suffix in ("-wal", "-shm", "-journal"):
                db.with_name(db.name + suffix).unlink(missing_ok=True)
            atomic_copy(transaction / "previous.sqlite", db, owner=tuple(journal["db_owner"]))
    atomic_copy(transaction / "previous-binary", binary, 0o755)
    # Make repeated recovery safe once the previous service starts taking writes.
    journal["snapshot_ready"] = False
    write_json(transaction / "journal.json", journal)
    write_json(STATE / "failed.json", journal["new"])
    systemctl("start")
    wait_healthy(journal["port"], binary, old)
    archive(transaction)


@contextlib.contextmanager
def update_lock(dry_run):
    # Lock the state directory inode so dry-run and apply synchronize without
    # creating a lock file or opening the directory for writing.
    fd = os.open(STATE, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        mode = fcntl.LOCK_SH if dry_run else fcntl.LOCK_EX
        fcntl.flock(fd, mode | fcntl.LOCK_NB)
        yield
    finally:
        os.close(fd)


def apply(cfg, dry_run=False, retry_failed=False):
    private_directory(STATE, 0)
    binary = INSTALL / "9router-go"
    db = DATA / "data.sqlite"
    regular_file(binary, 0)
    data_owner = pwd.getpwnam("router-go-rehearsal").pw_uid
    private_directory(DATA, data_owner)
    installed = STATE / "installed.json"
    transaction = STATE / "transaction"
    with update_lock(dry_run):
        active = read_json(installed) if installed.exists() else {
            "tag": None, "sha": None, "version": cfg["bootstrap_version"], "digest": cfg["bootstrap_sha256"],
        }
        if transaction.exists():
            require(not dry_run, "Pending update transaction requires recovery")
            journal = read_json(transaction / "journal.json")
            if active == journal["new"]:
                require(digest(binary) == active["digest"], "Committed binary checksum changed")
                systemctl("start")
                wait_healthy(journal["port"], binary, active)
                archive(transaction)
            else:
                rollback(transaction, journal, binary, db)
                raise UpdateError("Interrupted update recovered to the previous release")
        require(digest(binary) == active["digest"], "Installed binary differs from the recorded build")
        require(not (INSTALL / ".env").exists(), "Unexpected gateway .env")
        regular_file(db, data_owner)
        if active["tag"] == cfg["tag"]:
            require(active["sha"] == cfg["go_sha"], "Attempted to change the SHA of the installed tag")
            wait_healthy(cfg["port"], binary, active)
            if not dry_run:
                retention()
            print("Approved release is already healthy")
            return
        if active["tag"] is not None:
            require(release_order(cfg["tag"]) > release_order(active["tag"]), "Refusing an older release")
        failed_path = STATE / "failed.json"
        failed = read_json(failed_path) if failed_path.exists() else {}
        require(dry_run or retry_failed or (failed.get("tag"), failed.get("sha")) != (cfg["tag"], cfg["go_sha"]),
                "Approved release previously failed health checks; review before retrying")

        fetch = fetch_fixture if cfg["fixture_provenance_sha256"] is not None else fetch_github
        with tempfile.TemporaryDirectory(prefix="9router-go-download-", dir=None if dry_run else STATE) as folder:
            asset, candidate, keep = verify_release(cfg, Path(folder), fetch)
            wait_healthy(cfg["port"], binary, active)
            if dry_run:
                print(f"Verified {candidate['tag']} ({candidate['sha']}); gateway unchanged")
                return

            journal = {
                "old": active, "new": candidate, "keep": active["sha"] in keep,
                "snapshot_ready": False, "port": cfg["port"], "db_owner": [],
            }
            pending = Path(folder) / "transaction"
            pending.mkdir(mode=0o700)
            atomic_copy(binary, pending / "previous-binary")
            write_json(pending / "journal.json", journal)
            pending.rename(transaction)
            sync_directory(STATE)
            try:
                systemctl("stop")
                info = regular_file(db, data_owner)
                snapshot = transaction / "previous.sqlite"
                backup_sqlite(db, snapshot)
                journal["db_owner"] = [info.st_uid, info.st_gid]
                journal["snapshot_sha256"] = digest(snapshot)
                journal["snapshot_ready"] = True
                write_json(transaction / "journal.json", journal)
                atomic_copy(asset, binary, 0o755)
                systemctl("start")
                wait_healthy(cfg["port"], binary, candidate)
                write_json(installed, candidate)
            except (UpdateError, OSError, ValueError, sqlite3.Error, subprocess.SubprocessError):
                # An error after replacing installed.json can leave a committed
                # upgrade. The next run will verify and archive that journal.
                if not installed.exists() or read_json(installed) != candidate:
                    rollback(transaction, read_json(transaction / "journal.json"), binary, db)
                raise
            archive(transaction)
            retention()
            print(f"Installed {candidate['tag']} ({candidate['sha']})")


def serve(cfg):
    binary = INSTALL / "9router-go"
    regular_file(binary, 0)
    private_directory(DATA, os.getuid())
    require(not (INSTALL / ".env").exists(), "Unexpected gateway .env")
    os.chdir(INSTALL)
    env = {
        "PATH": "/usr/bin:/bin", "HOME": str(DATA), "DATA_DIR": str(DATA),
        "HOST": "127.0.0.1", "PORT": str(cfg["port"]), "DB_PATH": str(DATA / "data.sqlite"),
        "AUTO_UPDATE": "false", "ROUTER_GO_MANAGED_UPDATE": "1",
    }
    os.execve(binary, [str(binary), "--auto-update=false", "serve"], env)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("serve")
    commands.add_parser("dry-run")
    commands.add_parser("retention-dry-run", help="Show verified post-health cleanup without changes")
    commands.add_parser("apply").add_argument("--retry-failed", action="store_true")
    validate = commands.add_parser("validate-bundle", help="Validate a live bundle and print its release tag")
    validate.add_argument("directory", type=Path)
    validate.add_argument("go_sha")
    validate.add_argument("core", type=int)
    validate.add_argument("p0", type=int)
    args = parser.parse_args()
    try:
        if args.command == "validate-bundle":
            release = validate_bundle(args.directory, args.go_sha, LINUX_ASSETS,
                                      ci_runs={"core": args.core, "p0": args.p0})
            print(release["release_tag"])
            return 0
        cfg = load_config()
        if args.command == "serve":
            serve(cfg)
        else:
            require(os.geteuid() == 0, "The update command requires root")
            if args.command == "retention-dry-run":
                private_directory(STATE, 0)
                with update_lock(True):
                    active = read_json(STATE / "installed.json")
                    wait_healthy(cfg["port"], INSTALL / "9router-go", active)
                    retention(dry_run=True)
            else:
                apply(cfg, dry_run=args.command == "dry-run", retry_failed=getattr(args, "retry_failed", False))
    except (UpdateError, OSError, ValueError, KeyError, sqlite3.Error, subprocess.SubprocessError) as error:
        print(f"9Router Go update: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
