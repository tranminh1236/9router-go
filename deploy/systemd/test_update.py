#!/usr/bin/env python3
"""Loopback and SQLite rehearsal in a disposable Linux container."""

import contextlib
import fcntl
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import shutil
import sqlite3
import subprocess
import tempfile
import threading
import time
import unittest
from unittest.mock import patch

import update


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


class Rehearsal(unittest.TestCase):
    def setUp(self):
        tmp = self.enterContext(tempfile.TemporaryDirectory())
        root = Path(tmp)
        self.install, self.data, self.state = [root / part for part in ("opt", "data", "state")]
        self.fixture = self.state / "fixture"
        for directory in (self.install, self.data, self.state, self.fixture):
            directory.mkdir(0o700)
        self.config = root / "config.json"
        self.binary = self.install / "9router-go"
        # A real Linux process supplies the MainPID/executable identity check.
        self.baseline = Path("/usr/bin/sleep").read_bytes()
        self.binary.write_bytes(self.baseline)
        self.binary.chmod(0o755)
        self.db = self.data / "data.sqlite"
        with contextlib.closing(sqlite3.connect(self.db)) as conn:
            with conn:
                conn.execute("PRAGMA journal_mode=WAL")
                conn.execute("CREATE TABLE logs (val TEXT)")
                conn.execute("INSERT INTO logs VALUES ('original')")
        self.process = None
        self.starts = 0
        self.stops = 0
        self.old_version = {"currentVersion": "1.9.19-exp.1"}
        self.version = self.old_version
        self.is_healthy = True
        self.break_candidate = False
        test = self

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self):
                payload = test.version
                if self.path == "/health":
                    payload = {"status": "ok" if test.is_healthy else "failed"}
                self.send_response(200)
                self.end_headers()
                self.wfile.write(json.dumps(payload).encode())

            def log_message(self, *_args):
                pass

        server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        self.addCleanup(self.stop)
        self.port = server.server_port
        self.enterContext(patch.multiple(update, INSTALL=self.install, STATE=self.state, DATA=self.data,
                                         CONFIG=self.config, HEALTH_TIMEOUT=1, systemctl=self.control))
        self.enterContext(patch("update.pwd.getpwnam", return_value=type("User", (), {"pw_uid": os.getuid()})()))
        self.cfg = {}
        self.arch = update.current_arch()
        self.select_release(0, "a" * 40)
        self.control("start")

    def select_release(self, revision, go_sha, keep=None):
        node_tag = "v0.5.128"
        tag = node_tag if revision == 0 else f"{node_tag}-go.{revision}"
        payload = self.baseline + go_sha.encode()
        asset = self.fixture / ("9router-go-linux-" + self.arch)
        asset.write_bytes(payload)
        sums = {f"9router-go-linux-{arch}": "b" * 64 for arch in ("amd64", "arm64")}
        sums[asset.name] = sha(asset)
        (self.fixture / "SHA256SUMS").write_text("".join(f"{digest}  {name}\n" for name, digest in sums.items()))
        provenance = self.fixture / "provenance.json"
        self.expected_version = {"currentVersion": "1.9.19-exp.2", "buildSha": go_sha, "releaseTag": tag}
        provenance.write_text(json.dumps({
            "schema": 1, "repository": update.REPO, "node_repository": update.NODE_REPO,
            "node_tag": node_tag, "node_sha": "1" * 40, "go_sha": go_sha,
            "go_version": self.expected_version["currentVersion"], "release_tag": tag, "revision": revision,
            "compatibility": "Fixture", "sqlite_keep_from": keep or [], "dry_run": True, "assets": sums,
        }))
        self.cfg = {
            "port": self.port, "tag": tag, "go_sha": go_sha, "fixture_provenance_sha256": sha(provenance),
            "bootstrap_version": self.old_version["currentVersion"],
            "bootstrap_sha256": hashlib.sha256(self.baseline).hexdigest(),
        }
        self.config.write_text(json.dumps(self.cfg))

    def stop(self):
        if self.process:
            self.process.terminate()
            self.process.wait(timeout=5)
            self.process = None

    def control(self, command, *_options):
        if command == "show":
            return str(self.process.pid if self.process else 0)
        if command == "stop":
            self.stops += 1
            self.stop()
            return ""
        if command == "start":
            self.starts += 1
            self.stop()
            self.process = subprocess.Popen([self.binary, "300"])
            self.is_healthy = True
            self.version = self.old_version
            if self.binary.read_bytes() != self.baseline:
                build_sha = self.binary.read_bytes()[-40:].decode()
                self.version = {
                    **self.expected_version, "buildSha": build_sha,
                    "releaseTag": "v0.5.128" if build_sha == "a" * 40 else self.expected_version["releaseTag"],
                }
                if self.break_candidate and build_sha == self.cfg["go_sha"]:
                    self.is_healthy = False
                    with sqlite3.connect(self.db) as conn:
                        conn.execute("INSERT INTO logs VALUES ('candidate')")
            return ""
        raise AssertionError(command)

    def values(self):
        with sqlite3.connect(self.db) as conn:
            return [row[0] for row in conn.execute("SELECT val FROM logs ORDER BY rowid")]

    def test_dry_run_success_and_rerun(self):
        entries = set(self.state.iterdir())
        binary, db = self.binary.read_bytes(), self.db.read_bytes()
        pid = self.process.pid
        update.apply(update.load_config(), dry_run=True)
        self.assertEqual(self.stops, 0)
        self.assertEqual(set(self.state.iterdir()), entries)
        self.assertEqual(self.binary.read_bytes(), binary)
        self.assertEqual(self.db.read_bytes(), db)
        self.assertEqual(self.process.pid, pid)
        update.apply(update.load_config())
        self.assertEqual(self.stops, 1)
        self.assertEqual(self.values(), ["original"])
        backups = list(self.state.glob("backup-*"))
        self.assertEqual(len(backups), 1)
        with sqlite3.connect(backups[0] / "previous.sqlite") as conn:
            self.assertEqual(conn.execute("SELECT val FROM logs").fetchall(), [("original",)])
        update.apply(update.load_config())
        self.assertEqual(self.stops, 1)
        self.select_release(0, "c" * 40)
        with self.assertRaisesRegex(update.UpdateError, "change the SHA"):
            update.apply(update.load_config())

    def test_post_health_retention_and_fail_closed(self):
        update.apply(update.load_config())
        active = json.loads((self.state / "installed.json").read_text())
        original = next(self.state.glob("backup-*"))
        original.rename(self.state / "backup-0")
        for index in range(1, 6):
            archive = self.state / f"backup-{index}"
            archive.mkdir()
            prior = self.baseline if index in (4, 5) else self.baseline + bytes([index])
            (archive / "previous-binary").write_bytes(prior)
            update.backup_sqlite(self.db, archive / "previous.sqlite")
            (archive / "journal.json").write_text(json.dumps({
                "old": {"digest": hashlib.sha256(prior).hexdigest()},
                "snapshot_sha256": sha(archive / "previous.sqlite"),
                "snapshot_ready": True,
            }))
            os.utime(archive, (time.time() - (10 + 5 - index) * 86400,) * 2)
        staging = self.state / "9router-go-download-orphan"
        staging.mkdir()
        (staging / "asset").write_bytes(b"staged")
        self.assertGreater(update.retention(dry_run=True), 0)
        self.assertTrue(staging.exists())
        freed = update.retention()
        self.assertGreater(freed, 0)
        self.assertEqual(update.retention(), 0)
        self.assertFalse(staging.exists())
        # Indices 4 and 5 repeat the original binary; index 3 supplies the
        # second distinct previous version even though it is older.
        self.assertEqual(len(list(self.state.glob("backup-*"))), 4)
        self.assertEqual(sha(self.binary), active["digest"])
        unsafe = self.state / "backup-unsafe"
        unsafe.symlink_to(self.data, target_is_directory=True)
        with self.assertRaisesRegex(update.UpdateError, "Unsafe state entry"):
            update.retention()
        unsafe.unlink()
        (self.state / "transaction").mkdir()
        with self.assertRaisesRegex(update.UpdateError, "Pending transaction"):
            update.retention()

    def test_bad_checksum_before_stop(self):
        (self.fixture / ("9router-go-linux-" + self.arch)).write_bytes(b"wrong")
        with self.assertRaisesRegex(update.UpdateError, "checksum"):
            update.apply(update.load_config())
        self.assertEqual(self.stops, 0)
        self.assertEqual(self.binary.read_bytes(), self.baseline)

    def test_tampered_provenance_before_stop(self):
        with (self.fixture / "provenance.json").open("a") as stream:
            stream.write(" ")
        with self.assertRaisesRegex(update.UpdateError, "provenance checksum"):
            update.apply(update.load_config())
        self.assertEqual(self.stops, 0)

    def test_live_bundle_requires_integer_json_literals(self):
        manifest = self.fixture / "provenance.json"
        provenance = json.loads(manifest.read_text())
        provenance.update(dry_run=False, ci={"core": 123, "p0": 456})
        cfg = {**self.cfg, "fixture_provenance_sha256": None}

        def fetch(_cfg, dest, asset):
            for name in (asset, "SHA256SUMS", "provenance.json"):
                shutil.copyfile(self.fixture / name, dest / name)

        with tempfile.TemporaryDirectory() as folder:
            for changes, message in (
                ({"revision": 0.0}, "Invalid Node baseline provenance"),
                ({"ci": {"core": 123.0, "p0": 456}}, "Missing Core CI or P0 evidence"),
            ):
                with self.subTest(changes=changes):
                    manifest.write_text(json.dumps(provenance | changes))
                    with self.assertRaisesRegex(update.UpdateError, message):
                        update.verify_release(cfg, Path(folder), fetch)
            manifest.write_text(json.dumps(provenance))
            _, candidate, _ = update.verify_release(cfg, Path(folder), fetch)
            self.assertEqual(candidate["sha"], self.cfg["go_sha"])
            self.assertEqual(candidate["tag"], self.cfg["tag"])

    def test_health_failure_restores_database_and_blocks_rerun(self):
        self.break_candidate = True
        with self.assertRaisesRegex(update.UpdateError, "failed health"):
            update.apply(update.load_config())
        self.assertEqual(self.values(), ["original"])
        self.assertEqual(self.binary.read_bytes(), self.baseline)
        self.assertEqual(self.stops, 2)
        with self.assertRaisesRegex(update.UpdateError, "previously failed"):
            update.apply(update.load_config())
        self.assertEqual(self.stops, 2)

    def test_health_failure_keeps_compatible_database(self):
        update.apply(update.load_config())
        self.select_release(1, "c" * 40, keep=["a" * 40])
        self.break_candidate = True
        with self.assertRaisesRegex(update.UpdateError, "failed health"):
            update.apply(update.load_config())
        self.assertEqual(self.values(), ["original", "candidate"])
        self.assertTrue(self.is_healthy)
        self.assertEqual(self.version["buildSha"], "a" * 40)

    def test_invalid_config(self):
        self.config.write_text(json.dumps({**self.cfg, "port": 20130}))
        with self.assertRaisesRegex(update.UpdateError, "dedicated loopback port"):
            update.load_config()

    def test_concurrent_apply_cannot_stop_gateway(self):
        fd = os.open(self.state, os.O_RDONLY | os.O_DIRECTORY)
        try:
            for locked in (fcntl.LOCK_SH, fcntl.LOCK_EX):
                fcntl.flock(fd, locked)
                with self.assertRaises(BlockingIOError):
                    update.apply(update.load_config())
            with self.assertRaises(BlockingIOError):
                update.apply(update.load_config(), dry_run=True)
        finally:
            os.close(fd)
        self.assertEqual(self.stops, 0)

    def interrupt_update(self):
        wait_healthy = update.wait_healthy

        def interrupt_candidate(port, binary, expected):
            if expected["sha"]:
                raise SystemExit("simulated interruption")
            wait_healthy(port, binary, expected)

        self.break_candidate = True
        with patch("update.wait_healthy", side_effect=interrupt_candidate):
            with self.assertRaises(SystemExit):
                update.apply(update.load_config())
        return self.state / "transaction"

    def test_interrupted_update_recovers_before_another_apply(self):
        self.assertTrue(self.interrupt_update().exists())
        self.assertEqual(self.values(), ["original", "candidate"])
        with self.assertRaisesRegex(update.UpdateError, "Interrupted update recovered"):
            update.apply(update.load_config())
        self.assertEqual(self.values(), ["original"])
        self.assertEqual(self.binary.read_bytes(), self.baseline)

    def test_corrupt_rollback_backups_preserve_running_gateway_and_files(self):
        transaction = self.interrupt_update()
        journal_path = transaction / "journal.json"
        snapshot_path = transaction / "previous.sqlite"
        backup_path = transaction / "previous-binary"
        original_snapshot = snapshot_path.read_bytes()
        original_journal = journal_path.read_bytes()
        pid, stops = self.process.pid, self.stops
        with contextlib.closing(sqlite3.connect(self.db)) as conn:
            conn.execute("PRAGMA journal_mode=WAL")
            conn.execute("PRAGMA wal_autocheckpoint=0")
            conn.execute("INSERT INTO logs VALUES ('wal')")
            conn.commit()
            sidecars = [self.db.with_name(self.db.name + suffix) for suffix in ("-wal", "-shm")]
            current = {path: path.read_bytes() for path in [self.binary, self.db, *sidecars]}
            for damage in ("snapshot", "snapshot-with-matching-hash", "binary", "legacy-journal"):
                with self.subTest(damage=damage):
                    snapshot_path.write_bytes(original_snapshot)
                    backup_path.write_bytes(self.baseline)
                    journal_path.write_bytes(original_journal)
                    if damage == "snapshot":
                        snapshot_path.write_bytes(b"corrupt SQLite snapshot")
                        expected = update.UpdateError
                    elif damage == "snapshot-with-matching-hash":
                        snapshot_path.write_bytes(b"corrupt SQLite snapshot")
                        journal = json.loads(original_journal)
                        journal["snapshot_sha256"] = sha(snapshot_path)
                        journal_path.write_text(json.dumps(journal))
                        expected = sqlite3.DatabaseError
                    elif damage == "binary":
                        backup_path.write_bytes(b"corrupt executable backup")
                        expected = update.UpdateError
                    else:
                        journal = json.loads(original_journal)
                        del journal["snapshot_sha256"]
                        journal_path.write_text(json.dumps(journal))
                        expected = update.UpdateError
                    current_journal = journal_path.read_bytes()
                    with self.assertRaises(expected):
                        update.apply(update.load_config())
                    self.assertEqual(self.stops, stops)
                    self.assertEqual(self.process.pid, pid)
                    self.assertEqual(journal_path.read_bytes(), current_journal)
                    self.assertEqual({path: path.read_bytes() for path in current}, current)
                    self.assertFalse((self.state / "failed.json").exists())


if __name__ == "__main__":
    unittest.main()
