"""Isolated Tino release transaction fixture; no GitHub, systemd or production paths."""

import hashlib
import json
import os
from pathlib import Path
import shutil
import sqlite3
import tempfile
import unittest
from urllib.error import HTTPError
from unittest.mock import patch

import update_release as update

REAL_LATEST = update.latest
REAL_BUNDLE = update.bundle
REAL_NOTIFY = update.notify
REAL_RETENTION_RUN = update.retention.run

OLD = "6bb356f5" + "0" * 32
NEW = "a" * 40


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


class Response:
    def __init__(self, value):
        self.value = value

    def __enter__(self):
        return self

    def __exit__(self, *_args):
        return False

    def read(self, *_args):
        return json.dumps(self.value).encode()


class TinoUpdate(unittest.TestCase):
    def setUp(self):
        self.tmp = self.enterContext(tempfile.TemporaryDirectory())
        self.root = Path(self.tmp).resolve()
        self.old = self.root / "9router-go-6bb356f5"
        self.old.write_bytes(b"old go")
        self.db = self.root / "data/db/data.sqlite"
        self.db.parent.mkdir(parents=True)
        with sqlite3.connect(self.db) as con:
            con.execute("CREATE TABLE proof (value TEXT)")
            con.execute("INSERT INTO proof VALUES ('before')")
        self.unit = self.root / "unit.service"
        self.unit.write_text(f"[Service]\nExecStart={self.old} serve\n")
        self.env = self.root / "private.env"
        self.env.write_text(f"DB_PATH={self.db}\n")
        self.manifest = self.root / "retention.json"
        self.base = {"manifest_version": 0, "root": str(self.root), "unit": "9router-go-test.service",
                     "active_binary": self.old.name, "go_sha": OLD[:8],
                     "binary_sha256": digest(self.old), "health_url": "http://127.0.0.1:20130/health",
                     "version_url": "http://127.0.0.1:20130/api/version",
                     "rollback_refs": [], "binaries": {}, "backups": {}, "staging": []}
        self.manifest.write_text(json.dumps(self.base))
        self.cfg = {"root": str(self.root), "unit": "9router-go-test.service",
                    "unit_path": str(self.unit), "env_path": str(self.env), "db_path": str(self.db),
                    "manifest_path": str(self.manifest), "minimum_tag": "v0.6.1",
                    "health_url": self.base["health_url"], "version_url": self.base["version_url"],
                    "models_url": "http://127.0.0.1:20130/v1/models",
                    "webhook_file": str(self.root / "webhook-url")}
        (self.root / "webhook-url").write_text("https://example.invalid/private\n")
        (self.root / "webhook-url").chmod(0o600)
        self.item = {"tag_name": "v0.6.2", "html_url": "https://github.com/tranminh1236/9router-go/releases/tag/v0.6.2"}
        self.asset = self.root / "candidate"
        self.asset.write_bytes(b"new go")
        self.patchers = [
            patch.object(update.OPENER, "open", return_value=Response({"buildSha": OLD, "releaseTag": ""})),
            patch.object(update, "latest", return_value=(self.item, NEW)),
            patch.object(update, "bundle", return_value=(self.asset, {"go_sha": NEW})),
            patch.object(update.retention, "run"),
            patch.object(update, "db_open_by_gateway", return_value=True),
            patch.object(update, "ctl"),
            patch.object(update, "notify"),
            patch.object(update, "health"),
        ]
        for item in self.patchers:
            item.start()
            self.addCleanup(item.stop)

    def test_success_and_rerun(self):
        def active_unit(_unit):
            binary = Path(self.unit.read_text().split("ExecStart=", 1)[1].split()[0])
            return 123, binary
        real_samefile = os.path.samefile
        def samefile(a, b):
            return True if str(a).startswith("/proc/") else real_samefile(a, b)
        with patch.object(update.retention, "run", side_effect=REAL_RETENTION_RUN), patch.object(
                update.retention, "active_unit", side_effect=active_unit), patch.object(
                update.retention, "health"), patch.object(
                update.retention.os.path, "samefile", side_effect=samefile):
            self.assertEqual(update.apply(self.cfg), "v0.6.2")
        manifest = json.loads(self.manifest.read_text())
        self.assertEqual(manifest["manifest_version"], 1)
        self.assertEqual(manifest["go_sha"], NEW[:8])
        self.assertEqual(len(manifest["backups"]), 1)
        with sqlite3.connect(self.db) as con:
            self.assertEqual(con.execute("SELECT value FROM proof").fetchone(), ("before",))
        with patch.object(update, "latest", return_value=(None, None)), patch.object(
                update.OPENER, "open", return_value=Response({"buildSha": NEW, "releaseTag": "v0.6.2"})):
            self.assertEqual(update.apply(self.cfg), "up-to-date")

    def test_failed_health_rolls_back_files_and_sqlite(self):
        def corrupt_and_fail(*_args):
            self.db.write_bytes(b"bad")
            raise update.Refuse("new runtime unhealthy")
        def active_unit(_unit):
            binary = Path(self.unit.read_text().split("ExecStart=", 1)[1].split()[0])
            return 123, binary
        real_samefile = os.path.samefile
        def samefile(a, b):
            return True if str(a).startswith("/proc/") else real_samefile(a, b)
        with patch.object(update, "health", side_effect=corrupt_and_fail), patch.object(
                update.retention, "run", side_effect=REAL_RETENTION_RUN), patch.object(
                update.retention, "active_unit", side_effect=active_unit), patch.object(
                update.retention, "health"), patch.object(
                update.retention.os.path, "samefile", side_effect=samefile):
            with self.assertRaisesRegex(update.Refuse, "unhealthy"):
                update.apply(self.cfg)
        with sqlite3.connect(self.db) as con:
            self.assertEqual(con.execute("SELECT value FROM proof").fetchone(), ("before",))
        self.assertIn(str(self.old), self.unit.read_text())
        self.assertFalse((self.root / ("9router-go-" + NEW[:8])).exists())
        self.assertEqual(json.loads(self.manifest.read_text()), self.base)

    def test_concurrent_manifest_change_refuses_before_stop(self):
        modified = {**self.base, "manifest_version": 1}
        def change_manifest(*_args):
            self.manifest.write_text(json.dumps(modified))
            return self.asset, {}
        with patch.object(update, "bundle", side_effect=change_manifest), patch.object(update, "ctl") as ctl:
            with self.assertRaisesRegex(update.Refuse, "Manifest changed"):
                update.apply(self.cfg)
            ctl.assert_not_called()

    def test_missing_db_path_refuses_before_stop(self):
        self.env.write_text("SAFE=1\n")
        with patch.object(update, "ctl") as ctl:
            with self.assertRaisesRegex(update.Refuse, "DB_PATH"):
                update.apply(self.cfg)
            ctl.assert_not_called()

    def test_old_release_cannot_replace_newer_main_binary(self):
        release = {**self.item, "draft": False, "prerelease": False, "immutable": True,
                   "target_commitish": NEW}
        def github(path):
            if path.startswith("releases?"):
                return [release]
            if path.startswith("git/ref/tags/"):
                return {"object": {"type": "commit", "sha": NEW}}
            if path.startswith("compare/"):
                return {"status": "behind"}
            raise AssertionError(path)
        with patch.object(update, "api", side_effect=github):
            self.assertEqual(REAL_LATEST(self.cfg, {"go_sha": OLD, "release_tag": None}), (None, None))

    def test_checksum_mismatch_refuses_bundle(self):
        binary = b"\x7fELF\x02\x01" + b"\x00" * 12 + (62).to_bytes(2, "little")
        name = "9router-go-linux-amd64"
        assets = {entry: {"name": entry, "state": "uploaded", "size": 100,
                          "digest": "sha256:" + "0" * 64,
                          "browser_download_url": f"https://github.com/{update.REPO}/releases/download/v0.6.2/{entry}"}
                  for entry in (name, "SHA256SUMS", "provenance.json")}
        release = {**self.item, "assets": list(assets.values())}
        folder = self.root / "download"
        folder.mkdir()
        with patch.object(update.platform, "system", return_value="Linux"), patch.object(
                update.platform, "machine", return_value="x86_64"), patch.object(
                update, "download", side_effect=lambda _url, path, _limit: path.write_bytes(binary)):
            with self.assertRaisesRegex(update.Refuse, "digest mismatch"):
                REAL_BUNDLE(release, NEW, folder)

    def test_valid_bundle_accepts_named_checksum_entries(self):
        source = self.root / "source-assets"
        source.mkdir()
        name = "9router-go-linux-amd64"
        (source / name).write_bytes(b"\x7fELF\x02\x01" + b"\x00" * 12 + (62).to_bytes(2, "little"))
        amd = digest(source / name)
        arm = "0" * 64
        (source / "SHA256SUMS").write_text(f"{amd}  {name}\n{arm}  9router-go-linux-arm64\n")
        (source / "provenance.json").write_text(json.dumps({
            "repository": update.REPO, "go_sha": NEW, "release_tag": "v0.6.2",
            "dry_run": False, "assets": {name: amd, "9router-go-linux-arm64": arm},
        }))
        names = (name, "SHA256SUMS", "provenance.json")
        release = {**self.item, "assets": [{
            "name": entry, "state": "uploaded", "size": (source / entry).stat().st_size,
            "digest": "sha256:" + digest(source / entry),
            "browser_download_url": f"https://github.com/{update.REPO}/releases/download/v0.6.2/{entry}",
        } for entry in names]}
        folder = self.root / "destination"
        folder.mkdir()
        with patch.object(update.platform, "system", return_value="Linux"), patch.object(
                update.platform, "machine", return_value="x86_64"), patch.object(
                update, "download", side_effect=lambda _url, path, _limit: shutil.copy2(source / path.name, path)):
            result, provenance = REAL_BUNDLE(release, NEW, folder)
        self.assertEqual(result.name, name)
        self.assertEqual(provenance["go_sha"], NEW)

    def test_orca_payload_contains_no_url_or_secret(self):
        secret = self.root / "webhook-url"
        secret.write_text("https://example.invalid/orca-private-hook\n")
        secret.chmod(0o600)
        with patch.object(update.OPENER, "open", return_value=Response({})) as opened:
            REAL_NOTIFY(self.cfg, "go_release_update", "v0.6.2", NEW, "success",
                        self.item["html_url"])
        request = opened.call_args.args[0]
        payload = json.loads(request.data)
        self.assertEqual(set(payload), {"event", "tag", "sha", "link", "result"})
        self.assertNotIn("orca-private-hook", json.dumps(payload))

    def assert_notification_failure_does_not_rollback(self, failure=None):
        def fake_open(request, **_kwargs):
            if isinstance(request, str):
                return Response({"buildSha": OLD, "releaseTag": ""})
            raise failure
        with patch.object(update, "notify", side_effect=REAL_NOTIFY), patch.object(
                update.OPENER, "open", side_effect=fake_open), patch.object(
                update, "ctl") as ctl, patch("sys.stderr") as stderr:
            self.assertEqual(update.apply(self.cfg), "v0.6.2")
        self.assertEqual(json.loads(self.manifest.read_text())["manifest_version"], 1)
        self.assertEqual(ctl.call_count, 3)
        self.assertIn("Orca notification failed:", "".join(str(call) for call in stderr.write.call_args_list))

    def test_public_webhook_file_does_not_rollback(self):
        Path(self.cfg["webhook_file"]).chmod(0o644)
        self.assert_notification_failure_does_not_rollback()

    def test_missing_webhook_file_does_not_rollback(self):
        Path(self.cfg["webhook_file"]).unlink()
        self.assert_notification_failure_does_not_rollback()

    def test_webhook_timeout_does_not_rollback(self):
        self.assert_notification_failure_does_not_rollback(TimeoutError("private URL"))

    def test_webhook_http_error_does_not_rollback(self):
        self.assert_notification_failure_does_not_rollback(
            HTTPError("https://private.invalid/hook", 500, "fail", {}, None))

    def test_notification_error_preserves_original_health_failure(self):
        with patch.object(update, "health", side_effect=update.Refuse("original health failure")), patch.object(
                update, "notify", side_effect=TimeoutError("private URL")), patch("sys.stderr") as stderr:
            with self.assertRaisesRegex(update.Refuse, "original health failure"):
                update.apply(self.cfg)
        self.assertEqual(json.loads(self.manifest.read_text())["manifest_version"], 0)
        self.assertIn("Orca notification failed: TimeoutError",
                      "".join(str(call) for call in stderr.write.call_args_list))


if __name__ == "__main__":
    unittest.main()
