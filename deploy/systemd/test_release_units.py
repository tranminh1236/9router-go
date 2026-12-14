"""Offline release units using synthetic temporary files only."""

from contextlib import closing
import hashlib
import json
import os
from pathlib import Path
import shutil
import sqlite3
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import Mock, patch

import update


def sha256(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


class ReleaseMetadata(unittest.TestCase):
    def setUp(self):
        root = Path(self.enterContext(TemporaryDirectory()))
        self.source = root / "source"
        self.dest = root / "download"
        self.source.mkdir()
        self.dest.mkdir()

        # verify_release reads only the 20-byte ELF identification and machine
        # fields. These are synthetic headers and cannot be executed.
        for arch, machine in (("amd64", 62), ("arm64", 183)):
            header = b"\x7fELF\x02\x01" + bytes(12) + machine.to_bytes(2, "little")
            (self.source / f"9router-go-linux-{arch}").write_bytes(header)

        self.fixture_sha = hashlib.sha1(b"offline Go release fixture").hexdigest()
        self.ci = {"core": 123, "p0": 456}
        self.sums = {
            name: sha256(self.source / name)
            for name in ("9router-go-linux-amd64", "9router-go-linux-arm64")
        }
        (self.source / "SHA256SUMS").write_text(
            "".join(f"{digest}  {name}\n" for name, digest in self.sums.items()),
            encoding="ascii",
        )
        self.provenance = {
            "schema": 1, "repository": "tranminh1236/9router-go", "node_repository": "decolua/9router",
            "go_sha": self.fixture_sha, "go_version": "1.9.19-exp.1", "node_sha": "b" * 40,
            "release_tag": "v0.5.128", "node_tag": "v0.5.128", "revision": 0,
            "compatibility": "Synthetic test data", "dry_run": False, "ci": self.ci,
            "sqlite_keep_from": ["c" * 40], "assets": self.sums,
        }
        self.config = {"tag": "v0.5.128", "go_sha": self.fixture_sha, "fixture_provenance_sha256": None}

    def write_provenance(self, **changes):
        (self.source / "provenance.json").write_text(
            json.dumps(self.provenance | changes), encoding="utf-8",
        )

    def fetch_local(self, _cfg, dest, asset):
        for name in (asset, "SHA256SUMS", "provenance.json"):
            shutil.copyfile(self.source / name, dest / name)

    def test_integer_metadata_matches_gated_bundle(self):
        self.write_provenance()
        release = update.validate_bundle(
            self.source, self.fixture_sha, tuple(self.sums), ci_runs={"core": 123, "p0": 456},
        )
        self.assertEqual(release["go_sha"], self.fixture_sha)
        self.assertEqual(release["release_tag"], "v0.5.128")
        self.assertEqual(release["revision"], 0)
        self.assertIs(type(release["revision"]), int)
        self.assertEqual(release["ci"]["core"], 123)
        self.assertIs(type(release["ci"]["core"]), int)
        self.assertEqual(release["ci"]["p0"], 456)
        self.assertIs(type(release["ci"]["p0"]), int)

    def test_verify_release_accepts_integer_metadata_for_each_architecture(self):
        self.write_provenance()
        for arch in ("amd64", "arm64"):
            with self.subTest(arch=arch), patch.object(update, "current_arch", return_value=arch):
                fetch = Mock(side_effect=self.fetch_local)
                asset, candidate, keep_from = update.verify_release(self.config, self.dest, fetch)
                filename = f"9router-go-linux-{arch}"
                fetch.assert_called_once_with(self.config, self.dest, filename)
                self.assertEqual(asset, self.dest / filename)
                self.assertEqual(candidate["sha"], self.fixture_sha)
                self.assertEqual(candidate["tag"], "v0.5.128")
                self.assertEqual(candidate["version"], "1.9.19-exp.1")
                self.assertEqual(candidate["digest"], self.sums[filename])
                self.assertEqual(keep_from, ["c" * 40])

    def test_verify_release_rejects_metadata_for_another_sha(self):
        self.write_provenance(go_sha="e" * 40)
        with patch.object(update, "current_arch", return_value="arm64"):
            with self.assertRaisesRegex(update.UpdateError, "Inconsistent Go provenance"):
                update.verify_release(self.config, self.dest, self.fetch_local)


class LocalState(unittest.TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(TemporaryDirectory()))

    def test_rollback_backup_validation_rejects_corruption(self):
        previous = self.root / "previous-binary"
        previous.write_bytes(b"synthetic previous binary")
        snapshot = self.root / "previous.sqlite"
        with closing(sqlite3.connect(snapshot)) as db:
            db.execute("CREATE TABLE marker (value TEXT)")
            db.execute("INSERT INTO marker VALUES ('baseline')")
            db.commit()
        journal = {"old": {"digest": sha256(previous)}, "snapshot_ready": True,
                   "snapshot_sha256": sha256(snapshot)}

        # Exercise file checks as the current unprivileged owner of the fixture.
        def check_local_file(path, _owner):
            return regular_file(path, os.getuid())

        regular_file = update.regular_file
        with patch.object(update, "regular_file", side_effect=check_local_file):
            update.verify_rollback_files(self.root, journal)
            original = previous.read_bytes()
            previous.write_bytes(b"corrupt binary")
            with self.assertRaisesRegex(update.UpdateError, "binary backup checksum mismatch"):
                update.verify_rollback_files(self.root, journal)
            previous.write_bytes(original)
            snapshot.write_bytes(b"corrupt snapshot")
            with self.assertRaisesRegex(update.UpdateError, "snapshot checksum missing or mismatched"):
                update.verify_rollback_files(self.root, journal)
            journal["snapshot_sha256"] = sha256(snapshot)
            with self.assertRaises(sqlite3.DatabaseError):
                update.verify_rollback_files(self.root, journal)

    def test_dry_run_shared_lock_leaves_no_state(self):
        state = self.root / "state"
        state.mkdir()
        before = state.stat()
        with patch.object(update, "STATE", state):
            with update.update_lock(dry_run=True), update.update_lock(dry_run=True):
                self.assertEqual(list(state.iterdir()), [])
                with self.assertRaises(BlockingIOError), update.update_lock(dry_run=False):
                    self.fail("Exclusive lock acquired while read-only locks were held")
        after = state.stat()
        self.assertEqual(list(state.iterdir()), [])
        self.assertEqual(after.st_ino, before.st_ino)
        self.assertEqual(after.st_mode, before.st_mode)
        self.assertEqual(after.st_mtime_ns, before.st_mtime_ns)


if __name__ == "__main__":
    unittest.main()
