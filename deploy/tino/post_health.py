#!/usr/bin/env python3
"""Fail-closed retention hook for a versioned Tino systemd deployment."""

import argparse
import copy
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import sqlite3
import stat
import subprocess
import tempfile
import time
from urllib.request import ProxyHandler, build_opener
from urllib.error import URLError


class Refuse(Exception):
    pass


def need(ok, message):
    if not ok:
        raise Refuse(message)


def sha(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def regular(path):
    info = path.lstat()
    need(stat.S_ISREG(info.st_mode) and info.st_nlink == 1, f"unsafe file: {path}")
    return info


def manifest(path):
    regular(path)
    raw = path.read_bytes()
    cfg = json.loads(raw)
    need(type(cfg.get("manifest_version")) is int and cfg["manifest_version"] >= 0,
         "missing manifest version")
    return raw, cfg


def save_manifest(path, cfg):
    fd, name = tempfile.mkstemp(prefix=".retention-", dir=path.parent)
    temp = Path(name)
    try:
        with os.fdopen(fd, "w") as stream:
            json.dump(cfg, stream, indent=2)
            stream.write("\n")
            stream.flush()
            os.fchmod(stream.fileno(), 0o600)
            os.fsync(stream.fileno())
        temp.replace(path)
        directory = os.open(path.parent, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
        try:
            os.fsync(directory)
        finally:
            os.close(directory)
    finally:
        temp.unlink(missing_ok=True)


def bootstrap_manifest(path, cfg):
    fd, name = tempfile.mkstemp(prefix=".retention-bootstrap-", dir=path.parent)
    temp = Path(name)
    try:
        with os.fdopen(fd, "w") as stream:
            json.dump(cfg, stream, indent=2)
            stream.write("\n")
            stream.flush()
            os.fchmod(stream.fileno(), 0o600)
            os.fsync(stream.fileno())
        os.link(temp, path, follow_symlinks=False)
        directory = os.open(path.parent, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
        try:
            os.fsync(directory)
        finally:
            os.close(directory)
    finally:
        temp.unlink(missing_ok=True)


def within(root, path):
    need(path == root or root in path.parents, f"outside deploy root: {path}")
    return path


def checked(root, name):
    need(isinstance(name, str) and name and not name.startswith("/"), "invalid relative path")
    path = root / name
    need(".." not in Path(name).parts, f"parent traversal: {name}")
    need(path.resolve() == path, f"symlink in protected path: {path}")
    return path


def verified(root, name, digest):
    path = checked(root, name)
    regular(path)
    need(re.fullmatch(r"[0-9a-f]{64}", digest or ""), f"missing digest: {path}")
    need(sha(path) == digest, f"digest mismatch: {path}")
    return path


def active_unit(unit):
    def show(prop):
        return subprocess.check_output(
            ["systemctl", "--user", "show", unit, f"--property={prop}", "--value"],
            text=True, timeout=5).strip()
    pid = int(show("MainPID"))
    need(pid > 0 and show("ActiveState") == "active", "unit is not active")
    command = show("ExecStart")
    paths = re.findall(r"(?:^|[ ;{])path=([^ ;}]+)", command)
    need(len(paths) == 1, "ambiguous ExecStart")
    return pid, Path(paths[0])


def health(cfg):
    for key in ("health_url", "version_url"):
        need(re.fullmatch(r"http://127\.0\.0\.1:[0-9]{2,5}/[A-Za-z0-9/_-]+", cfg[key]),
             f"unsafe or missing {key}")
    client = build_opener(ProxyHandler({}))
    deadline = time.monotonic() + 30
    while True:
        try:
            with client.open(cfg["health_url"], timeout=3) as response:
                need(response.status == 200 and json.loads(response.read(8192))["status"] == "ok", "health failed")
            with client.open(cfg["version_url"], timeout=3) as response:
                version = json.loads(response.read(8192))
            need(isinstance(version.get("buildSha"), str) and
                 re.fullmatch(r"[0-9a-f]{40}", version["buildSha"]) and
                 version["buildSha"].startswith(cfg["go_sha"]), "version SHA mismatch")
            return
        except (URLError, OSError, ValueError, KeyError, Refuse):
            if time.monotonic() >= deadline:
                raise Refuse("health or version proof missing")
            time.sleep(0.5)


def sqlite_valid(path):
    with sqlite3.connect(path.as_uri() + "?mode=ro&immutable=1", uri=True) as db:
        need(db.execute("PRAGMA integrity_check").fetchall() == [("ok",)], f"invalid SQLite: {path}")


def run(cfg, dry_run=False, clock=time.time, guard=None):
    root = Path(cfg["root"])
    need(root.is_absolute() and root.resolve() == root, "unsafe deploy root")
    need(stat.S_ISDIR(root.lstat().st_mode), "deploy root is not a directory")
    need(re.fullmatch(r"[0-9a-f]{8}|[0-9a-f]{40}", cfg["go_sha"]), "invalid Go SHA")
    need(re.fullmatch(r"[0-9a-f]{64}", cfg["binary_sha256"]), "missing binary digest")
    need(not (root / "transaction").exists(), "pending transaction")
    pid, executable = active_unit(cfg["unit"])
    need(executable == checked(root, cfg["active_binary"]), "unexpected ExecStart")
    need(re.fullmatch(r"9router-go-[0-9a-f]{8,40}", executable.name), "unexpected binary name")
    need(executable.name.endswith(cfg["go_sha"]), "binary name SHA mismatch")
    verified(root, cfg["active_binary"], cfg["binary_sha256"])
    need(os.path.samefile(f"/proc/{pid}/exe", executable), "MainPID executable mismatch")
    health(cfg)
    need(active_unit(cfg["unit"]) == (pid, executable), "unit changed during health check")

    protected = {executable}
    for item in root.iterdir():
        if item.is_symlink():
            target = within(root, item.resolve())
            need(target.exists(), f"dangling reference: {item}")
            protected.add(target)
    for ref in cfg.get("rollback_refs", []):
        target = checked(root, ref)
        need(target.exists(), f"missing rollback reference: {ref}")
        protected.add(target)

    binaries = []
    for name, expected in cfg["binaries"].items():
        need(re.fullmatch(r"9router-go-[0-9a-f]{8,40}", name), "invalid binary inventory")
        path = verified(root, name, expected)
        binaries.append((path, path.stat().st_mtime, expected))
    actual_binaries = {p.name for p in root.iterdir() if re.fullmatch(r"9router-go-[0-9a-f]{8,40}", p.name)}
    need(actual_binaries == set(cfg["binaries"]) | {executable.name}, "incomplete binary inventory")

    backups = []
    for name, files in cfg["backups"].items():
        need(re.fullmatch(r"backup-deploy-[0-9a-f]{8,40}", name), "invalid backup name")
        folder = checked(root, name)
        need(stat.S_ISDIR(folder.lstat().st_mode), f"unsafe backup: {folder}")
        need(set(files) == {"data-prestart.sqlite", "binary", "unit", "env"},
             f"incomplete backup evidence: {name}")
        snapshot = verified(root, f"{name}/data-prestart.sqlite", files["data-prestart.sqlite"])
        sqlite_valid(snapshot)
        for kind in ("binary", "unit", "env"):
            entry = files[kind]
            need(set(entry) == {"name", "sha256"}, f"incomplete {kind} evidence")
            verified(root, f"{name}/{entry['name']}", entry["sha256"])
        need({p.name for p in folder.iterdir()} ==
             {"data-prestart.sqlite", *(files[k]["name"] for k in ("binary", "unit", "env"))},
             f"unexpected backup contents: {name}")
        backups.append((folder, folder.stat().st_mtime, files["binary"]["sha256"]))
    actual_backups = {p.name for p in root.iterdir() if p.name.startswith("backup-deploy-")}
    need(actual_backups == set(cfg["backups"]), "incomplete backup inventory")
    backups.sort(key=lambda row: row[1], reverse=True)
    keep = set(protected)
    seen = {cfg["binary_sha256"]}
    # Keep runnable standalone binaries first. An archive copied during a
    # newer deploy can have a later mtime than its original binary, but must
    # not make that binary eligible for deletion.
    for inventory in (binaries, backups):
        for path, _stamp, digest in sorted(inventory, key=lambda row: row[1], reverse=True):
            if digest not in seen and len(seen) < 3:
                keep.add(path)
                seen.add(digest)
    for index, (folder, stamp, _digest) in enumerate(backups):
        if (index < 3 or clock() - stamp <= 7 * 86400 or
                any(ref == folder or folder in ref.parents for ref in protected)):
            keep.add(folder)
    staging = []
    for name in cfg.get("staging", []):
        path = checked(root, name)
        need(re.fullmatch(r"staging-[A-Za-z0-9_-]+", name), "invalid staging name")
        need(stat.S_ISDIR(path.lstat().st_mode), "unsafe staging")
        need(all(stat.S_ISREG(p.lstat().st_mode) and p.stat().st_nlink == 1 for p in path.iterdir()),
             "unsafe staging content")
        staging.append(path)
    need({p.name for p in root.iterdir() if p.name.startswith("staging-")} == set(cfg.get("staging", [])),
         "incomplete staging inventory")
    remove = [p for p, _stamp, _digest in binaries + backups if p not in keep] + staging
    bytes_freed = sum(p.stat().st_size if p.is_file() else sum(c.stat().st_size for c in p.iterdir()) for p in remove)
    if not dry_run:
        need(active_unit(cfg["unit"]) == (pid, executable) and sha(executable) == cfg["binary_sha256"],
             "runtime changed before cleanup")
        if guard is not None:
            guard()
        for path in remove:
            if path.is_dir():
                shutil.rmtree(path)
            else:
                path.unlink()
        for path in remove:
            cfg["binaries"].pop(path.name, None)
            cfg["backups"].pop(path.name, None)
        cfg["staging"] = [name for name in cfg.get("staging", []) if root / name not in remove]
    print(f"{'would free' if dry_run else 'freed'} {bytes_freed} bytes; kept {len(backups) - sum(p in remove for p, *_ in backups)} backups")
    return bytes_freed


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("dry-run", "apply", "bootstrap", "update-manifest", "with-lock"))
    parser.add_argument("--config", type=Path, required=True)
    parser.add_argument("--root", type=Path, help="Existing deploy root for one-time bootstrap")
    parser.add_argument("--candidate", type=Path, help="Complete private manifest for update-manifest")
    parser.add_argument("--expected-version", type=int, help="Current manifest version for update-manifest")
    parser.add_argument("--writer-script", type=Path, help="No-argument deploy or rollback script run under the root lock")
    args = parser.parse_args()
    try:
        if args.mode == "bootstrap":
            need(args.root is not None and args.candidate is not None, "bootstrap root and candidate required")
            root = args.root
            need(root.is_absolute() and root.resolve() == root, "unsafe bootstrap root")
            need(not args.config.exists() and not args.config.is_symlink(), "manifest already exists")
            raw = None
            cfg = None
        else:
            raw, cfg = manifest(args.config)
            root = Path(cfg["root"])
        if args.mode == "apply":
            # Expensive health, hashing and SQLite checks happen before taking
            # the writer lock. Any manifest change invalidates this plan.
            run(cfg, dry_run=True)
        fd = os.open(root, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
        try:
            fcntl.flock(fd, (fcntl.LOCK_SH if args.mode == "dry-run" else fcntl.LOCK_EX) | fcntl.LOCK_NB)
            if args.mode == "bootstrap":
                need(not args.config.exists() and not args.config.is_symlink(), "manifest already exists")
                _raw, replacement = manifest(args.candidate)
                need(replacement["manifest_version"] == 0 and replacement["root"] == str(root),
                     "bootstrap requires version zero for this root")
                run(replacement, dry_run=True)
                need(not args.config.exists() and not args.config.is_symlink(), "manifest appeared during bootstrap")
                # An exclusive link publishes a fully fsynced manifest at once.
                bootstrap_manifest(args.config, replacement)
                return
            current_raw, current = manifest(args.config)
            need(current_raw == raw and current["root"] == str(root),
                 "manifest changed during verification; retry from new state")
            if args.mode in ("update-manifest", "with-lock"):
                need(args.candidate is not None and args.expected_version is not None,
                     "candidate and expected version required")
                need(args.expected_version == current["manifest_version"], "stale manifest version")
                if args.mode == "with-lock":
                    need(args.writer_script is not None, "writer script required")
                    regular(args.writer_script)
                    need(os.access(args.writer_script, os.X_OK), "writer script is not executable")
                    subprocess.run([str(args.writer_script)], check=True)
                root_info = root.lstat()
                locked_info = os.fstat(fd)
                need(stat.S_ISDIR(root_info.st_mode) and
                     (root_info.st_dev, root_info.st_ino) == (locked_info.st_dev, locked_info.st_ino),
                     "deploy root changed while locked")
                _candidate_raw, replacement = manifest(args.candidate)
                need(replacement["manifest_version"] == args.expected_version + 1 and
                     replacement["root"] == str(root), "invalid next manifest version or root")
                run(replacement, dry_run=True)
                need(manifest(args.config)[0] == current_raw, "manifest replaced during update")
                save_manifest(args.config, replacement)
            else:
                original = copy.deepcopy(current)
                run(current, dry_run=args.mode == "dry-run",
                    guard=lambda: need(manifest(args.config)[0] == current_raw,
                                       "manifest replaced before deletion"))
                if args.mode == "apply" and current != original:
                    need(manifest(args.config)[0] == current_raw, "manifest replaced during cleanup")
                    current["manifest_version"] += 1
                    save_manifest(args.config, current)
        finally:
            os.close(fd)
    except (Refuse, OSError, ValueError, KeyError, sqlite3.Error, subprocess.SubprocessError) as error:
        parser.exit(1, f"Tino retention refused: {error}\n")


if __name__ == "__main__":
    main()
