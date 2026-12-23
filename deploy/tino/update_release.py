#!/usr/bin/env python3
"""Update the existing Tino user service from a verified GitHub Go release."""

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
from urllib.error import HTTPError
from urllib.request import ProxyHandler, Request, build_opener

import post_health as retention


REPO = "tranminh1236/9router-go"
TAG = re.compile(r"v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$")
SHA = re.compile(r"[0-9a-f]{40}$")
DIGEST = re.compile(r"[0-9a-f]{64}$")
MAX_ASSET = 160 * 1024 * 1024
MAX_METADATA = 128 * 1024
MAX_COMPARE = 2 * 1024 * 1024
OPENER = build_opener(ProxyHandler({}))


class Refuse(Exception):
    pass


def need(condition, message):
    if not condition:
        raise Refuse(message)


def sha(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def api(path, limit=MAX_METADATA):
    url = f"https://api.github.com/repos/{REPO}/{path}"
    with OPENER.open(Request(url, headers={"Accept": "application/vnd.github+json",
                                           "User-Agent": "9router-go-tino-updater"}), timeout=20) as response:
        body = response.read(limit + 1)
    need(len(body) <= limit, f"GitHub API response exceeds {limit} byte limit: {path}")
    try:
        return json.loads(body)
    except (UnicodeDecodeError, json.JSONDecodeError) as error:
        raise Refuse(f"Invalid GitHub API JSON: {path}") from error


def download(url, target, limit):
    need(url.startswith(f"https://github.com/{REPO}/releases/download/") or
         url.startswith(f"https://api.github.com/repos/{REPO}/releases/assets/"), "Untrusted asset URL")
    with OPENER.open(Request(url, headers={"Accept": "application/octet-stream",
                                          "User-Agent": "9router-go-tino-updater"}), timeout=60) as source:
        length = source.headers.get("Content-Length")
        need(length is None or int(length) <= limit, "Release asset exceeds size limit")
        with target.open("xb") as out:
            copied = 0
            while chunk := source.read(min(1024 * 1024, limit + 1 - copied)):
                copied += len(chunk)
                need(copied <= limit, "Release asset exceeds size limit")
                out.write(chunk)
            out.flush()
            os.fsync(out.fileno())
    need(copied > 0, "Empty release asset")


def version(tag):
    match = TAG.fullmatch(tag or "")
    need(match, "Invalid Go release tag")
    return tuple(map(int, match.groups()))


def source_is_newer(active_sha, candidate_sha):
    need(SHA.fullmatch(active_sha or "") and SHA.fullmatch(candidate_sha or ""),
         "Invalid source SHA for comparison")
    comparison = api(f"compare/{active_sha}...{candidate_sha}", MAX_COMPARE)
    need(isinstance(comparison, dict), "Invalid GitHub comparison response")
    status = comparison.get("status")
    need(status in ("ahead", "behind", "diverged", "identical"),
         "Invalid GitHub comparison status")
    base = comparison.get("base_commit")
    need(isinstance(base, dict) and base.get("sha") == active_sha,
         "GitHub comparison base SHA mismatch")
    if status != "ahead":
        return False
    commits = comparison.get("commits")
    need(isinstance(commits, list) and commits and
         comparison.get("total_commits") == len(commits) and
         isinstance(comparison.get("merge_base_commit"), dict) and
         comparison["merge_base_commit"].get("sha") == active_sha and
         isinstance(commits[-1], dict) and commits[-1].get("sha") == candidate_sha,
         "GitHub comparison SHA or history mismatch")
    return True


def latest(cfg, current):
    releases = api("releases?per_page=100")
    need(isinstance(releases, list), "Invalid GitHub release listing")
    releases = [item for item in releases if TAG.fullmatch(item.get("tag_name", ""))
                and item.get("draft") is False and item.get("prerelease") is False
                and item.get("immutable") is True]
    releases.sort(key=lambda item: version(item["tag_name"]), reverse=True)
    floor = version(current.get("release_tag") or cfg["minimum_tag"])
    for item in releases:
        if version(item["tag_name"]) <= floor:
            continue
        commit = api(f"git/ref/tags/{item['tag_name']}")["object"]
        need(commit.get("type") == "commit" and SHA.fullmatch(commit.get("sha", "")),
             "Release tag must resolve to a commit")
        candidate_sha = commit["sha"]
        need(item.get("target_commitish") == candidate_sha, "Release target SHA mismatch")
        if not source_is_newer(current["go_sha"], candidate_sha):
            continue
        return item, candidate_sha
    return None, None


def bundle(item, commit, folder):
    arch = {"x86_64": "amd64", "aarch64": "arm64"}.get(platform.machine())
    need(platform.system() == "Linux" and arch, "Only Linux amd64 and arm64 are supported")
    binary_name = "9router-go-linux-" + arch
    names = (binary_name, "SHA256SUMS", "provenance.json")
    assets = {asset["name"]: asset for asset in item.get("assets", [])}
    need(all(name in assets for name in names), "Release assets missing")
    for name in names:
        entry = assets[name]
        need(entry.get("state") == "uploaded" and 0 < entry.get("size", 0) <=
             (MAX_ASSET if name == binary_name else MAX_METADATA), "Invalid release asset size")
        download(entry["browser_download_url"], folder / name,
                 MAX_ASSET if name == binary_name else MAX_METADATA)
        need(entry.get("digest") == "sha256:" + sha(folder / name), "GitHub asset digest mismatch")
    metadata = json.loads((folder / "provenance.json").read_text())
    need(metadata.get("repository") == REPO and metadata.get("go_sha") == commit and
         metadata.get("release_tag") == item["tag_name"] and metadata.get("dry_run") is False,
         "Release provenance mismatch")
    checksum_lines = (folder / "SHA256SUMS").read_text().splitlines()
    entries = [re.fullmatch(r"([0-9a-f]{64})  (9router-go-linux-(?:amd64|arm64))", line)
               for line in checksum_lines]
    need(len(entries) == 2 and all(entries), "Invalid checksum list")
    checksums = {entry[2]: entry[1] for entry in entries}
    need(len(checksums) == 2 and checksums == metadata.get("assets") and
         sha(folder / binary_name) == checksums[binary_name], "Checksum mismatch")
    header = (folder / binary_name).open("rb").read(20)
    need(header[:6] == b"\x7fELF\x02\x01" and int.from_bytes(header[18:20], "little") ==
         {"amd64": 62, "arm64": 183}[arch], "Wrong binary architecture")
    return folder / binary_name, metadata


def ctl(*args):
    subprocess.run(["systemctl", "--user", *args], check=True, timeout=30,
                   stdout=subprocess.PIPE, stderr=subprocess.PIPE)


def health(cfg, expected):
    deadline = time.monotonic() + 30
    while time.monotonic() < deadline:
        try:
            with OPENER.open(cfg["health_url"], timeout=2) as response:
                need(response.status == 200 and json.load(response).get("status") == "ok", "Health failed")
            with OPENER.open(cfg["version_url"], timeout=2) as response:
                data = json.load(response)
            need(data.get("buildSha") == expected["go_sha"] and
                 data.get("releaseTag") == expected["release_tag"], "Version mismatch")
            try:
                with OPENER.open(cfg["models_url"], timeout=2):
                    raise Refuse("Anonymous models access changed")
            except HTTPError as error:
                need(error.code == 401, "Anonymous models access changed")
            return
        except HTTPError as error:
            pass
        except (OSError, ValueError, Refuse):
            pass
        time.sleep(0.5)
    raise Refuse("Runtime health/version failed")


def snapshot(db, target):
    with contextlib.closing(sqlite3.connect(db.as_uri() + "?mode=ro", uri=True)) as source:
        with contextlib.closing(sqlite3.connect(target)) as destination:
            source.backup(destination)
            need(destination.execute("PRAGMA integrity_check").fetchone() == ("ok",), "SQLite backup failed")


def atomic_copy(source, target):
    temporary = target.with_name(target.name + ".new")
    need(not temporary.exists(), "Pending replacement exists")
    try:
        shutil.copy2(source, temporary)
        with temporary.open("rb") as stream:
            os.fsync(stream.fileno())
        temporary.replace(target)
        directory = os.open(target.parent, os.O_RDONLY | os.O_DIRECTORY)
        try:
            os.fsync(directory)
        finally:
            os.close(directory)
    finally:
        temporary.unlink(missing_ok=True)


def inventory(cfg, active_name, active_sha):
    root = Path(cfg["root"])
    candidate = json.loads(json.dumps(cfg["manifest"]))
    candidate["manifest_version"] += 1
    candidate["active_binary"] = active_name
    candidate["go_sha"] = active_sha
    candidate["binary_sha256"] = sha(root / active_name)
    candidate["binaries"] = {p.name: sha(p) for p in root.iterdir()
                             if re.fullmatch(r"9router-go-[0-9a-f]{8,40}", p.name) and p.name != active_name}
    candidate["backups"] = {}
    for folder in root.glob("backup-deploy-*"):
        files = {kind: next(p for p in folder.iterdir() if p.name.startswith(prefix))
                 for kind, prefix in (("binary", "binary-before"), ("unit", "unit-before"), ("env", "env-before"))}
        candidate["backups"][folder.name] = {
            "data-prestart.sqlite": sha(folder / "data-prestart.sqlite"),
            **{kind: {"name": path.name, "sha256": sha(path)} for kind, path in files.items()},
        }
    candidate["staging"] = [p.name for p in root.glob("staging-*")]
    return candidate


def db_open_by_gateway(unit, db):
    pid, _ = retention.active_unit(unit)
    return any(Path(f"/proc/{pid}/fd/{fd}").resolve() == db for fd in os.listdir(f"/proc/{pid}/fd"))


def preserve_failed_db(db, root, commit):
    folder = root / ("failed-db-" + commit[:8] + "-" + str(time.time_ns()))
    folder.mkdir(mode=0o700)
    for suffix in ("", "-wal", "-shm", "-journal"):
        path = db.with_name(db.name + suffix)
        if path.exists():
            shutil.copy2(path, folder / path.name)
    return folder


def user_home():
    return Path(pwd.getpwuid(os.getuid()).pw_dir)


def rewrite_unit_exec(unit_text, old, target):
    lines = unit_text.splitlines(keepends=True)
    matches = [(index, re.fullmatch(r"([ \t]*ExecStart[ \t]*=[ \t]*)(\S+)([^\r\n]*)(\r?\n?)", line))
               for index, line in enumerate(lines) if re.match(r"[ \t]*ExecStart[ \t]*=", line)]
    need(len(matches) == 1 and matches[0][1], "Expected exactly one unambiguous ExecStart")
    index, match = matches[0]
    executable = match[2]
    need(executable.startswith("/") or executable.startswith("%h/"), "Unsafe ExecStart executable")
    expanded = user_home() / executable[3:] if executable.startswith("%h/") else Path(executable)
    need(".." not in expanded.parts and expanded == old and expanded.resolve() == old,
         "ExecStart executable does not match active binary")
    lines[index] = match[1] + str(target) + match[3] + match[4]
    return "".join(lines)


def notify(cfg, event, tag, commit, result, link):
    path = Path(cfg["webhook_file"])
    need(path.is_file() and not path.is_symlink(), "Webhook URL file missing or unsafe")
    need(path.stat().st_mode & 0o077 == 0, "Webhook file must be private")
    url = path.read_text().strip()
    need(url.startswith("https://"), "Webhook URL must use HTTPS")
    payload = json.dumps({"event": event, "tag": tag, "sha": commit, "link": link, "result": result}).encode()
    with OPENER.open(Request(url, payload, {"Content-Type": "application/json"}), timeout=10):
        pass


def safe_notify(cfg, event, tag, commit, result, link):
    try:
        notify(cfg, event, tag, commit, result, link)
    except Exception as error:
        # Notifications are outside the deployment transaction. Never turn a
        # committed update or successful rollback into another deploy attempt.
        print(f"Orca notification failed: {type(error).__name__}", file=sys.stderr)


def apply(cfg):
    root = Path(cfg["root"])
    need(root.is_absolute() and root.resolve() == root, "Unsafe deploy root")
    manifest_path = Path(cfg["manifest_path"])
    raw, manifest = retention.manifest(manifest_path)
    need(manifest["root"] == str(root) and manifest["unit"] == cfg["unit"], "Manifest target mismatch")
    cfg["manifest"] = manifest
    need(all(cfg.get(key) for key in ("unit", "unit_path", "env_path", "db_path", "health_url",
                                      "version_url", "models_url", "minimum_tag", "webhook_file")),
         "Missing updater configuration")
    need(all(cfg[key].startswith("http://127.0.0.1:") for key in
             ("health_url", "version_url", "models_url")), "Runtime probes must be loopback")
    with OPENER.open(cfg["version_url"], timeout=3) as response:
        live = json.load(response)
    need(isinstance(live.get("buildSha"), str) and
         live["buildSha"].startswith(manifest["go_sha"]), "Live SHA differs from manifest")
    active = {"go_sha": live["buildSha"], "release_tag": live.get("releaseTag")}
    item, commit = latest(cfg, active)
    if item is None:
        return "up-to-date"
    tag = item["tag_name"]
    link = item["html_url"]
    with tempfile.TemporaryDirectory(prefix="9router-go-release-") as directory:
        asset, metadata = bundle(item, commit, Path(directory))
        fd = os.open(root, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
        try:
            fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
            need(retention.manifest(manifest_path)[0] == raw, "Manifest changed during download")
            old = root / manifest["active_binary"]
            need(sha(old) == manifest["binary_sha256"], "Running binary changed")
            retention.run(manifest, dry_run=True)
            target = root / ("9router-go-" + commit[:8])
            need(not target.exists(), "Target binary already exists")
            backup = root / ("backup-deploy-" + commit[:8])
            need(not backup.exists(), "Backup already exists")
            db = Path(cfg["db_path"])
            unit = Path(cfg["unit_path"])
            env = Path(cfg["env_path"])
            need(db.is_file() and unit.is_file() and env.is_file(), "Deployment files missing")
            need(f"DB_PATH={db}" in env.read_text().splitlines(), "DB_PATH does not name the active SQLite file")
            need(db_open_by_gateway(cfg["unit"], db), "Gateway has not opened the configured SQLite file")
            original_unit = unit.read_text()
            updated_unit = rewrite_unit_exec(original_unit, old, target)
            temp_unit = unit.with_name(unit.name + ".new")
            need(not temp_unit.exists(), "Pending unit replacement exists")
            backup.mkdir(mode=0o700)
            shutil.copy2(old, backup / "binary-before")
            shutil.copy2(unit, backup / "unit-before.service")
            shutil.copy2(env, backup / "env-before")
            shutil.copy2(asset, target)
            target.chmod(0o755)
            changed = False
            snapshot_ready = False
            try:
                changed = True
                ctl("stop", cfg["unit"])
                snapshot(db, backup / "data-prestart.sqlite")
                snapshot_ready = True
                need(unit.read_text() == original_unit, "Unit changed during update")
                temp_unit.write_text(updated_unit)
                temp_unit.replace(unit)
                need(unit.read_text() == updated_unit, "Unit binary replacement failed")
                ctl("daemon-reload")
                ctl("start", cfg["unit"])
                health(cfg, {"go_sha": commit, "release_tag": tag})
                replacement = inventory(cfg, target.name, commit[:8])
                retention.run(replacement, dry_run=True)
                retention.save_manifest(manifest_path, replacement)
            except Exception:
                if changed:
                    ctl("stop", cfg["unit"])
                    try:
                        preserve_failed_db(db, root, commit)
                    except OSError as error:
                        print(f"Failed DB archive could not be saved: {type(error).__name__}", file=sys.stderr)
                    atomic_copy(backup / "unit-before.service", unit)
                    atomic_copy(backup / "env-before", env)
                    if snapshot_ready:
                        for suffix in ("-wal", "-shm", "-journal"):
                            db.with_name(db.name + suffix).unlink(missing_ok=True)
                        atomic_copy(backup / "data-prestart.sqlite", db)
                    ctl("daemon-reload")
                    ctl("start", cfg["unit"])
                target.unlink(missing_ok=True)
                shutil.rmtree(backup)
                if changed:
                    retention.run(manifest, dry_run=True)
                safe_notify(cfg, "go_release_update", tag, commit, "rolled_back", link)
                raise
        finally:
            os.close(fd)
    safe_notify(cfg, "go_release_update", tag, commit, "success", link)
    return tag


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--config", type=Path, required=True)
    args = parser.parse_args()
    cfg = None
    try:
        cfg = json.loads(args.config.read_text())
        print(apply(cfg))
    except Exception as error:
        print(f"Tino update refused: {error}", file=sys.stderr)
        if isinstance(cfg, dict) and cfg.get("webhook_file"):
            safe_notify(cfg, "go_release_update", None, None, "failed",
                        f"https://github.com/{REPO}/releases")
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
