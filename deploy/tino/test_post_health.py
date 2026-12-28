"""Isolated fixture for the versioned Tino systemd layout."""

import copy
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import sqlite3
import shutil
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from unittest.mock import patch

import post_health as hook


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


class TinoRetention(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name).resolve()
        self.active = self.root / "9router-go-6bb356f5"
        self.active.write_bytes(b"active")
        (self.root / "current").symlink_to(self.active.name)
        self.cfg = {
            "manifest_version": 0,
            "root": str(self.root), "unit": "9router-go-test.service",
            "active_binary": self.active.name, "go_sha": "6bb356f5",
            "binary_sha256": digest(self.active),
            "health_url": "http://127.0.0.1:22130/health",
            "version_url": "http://127.0.0.1:22130/api/version",
            "rollback_refs": [], "binaries": {}, "backups": {}, "staging": [],
        }
        for index in range(1, 6):
            binary = self.root / f"9router-go-{index:08x}"
            binary.write_bytes(f"old{index}".encode())
            os.utime(binary, (time.time() - (10 + index) * 86400,) * 2)
            self.cfg["binaries"][binary.name] = digest(binary)
            folder = self.root / f"backup-deploy-{index:08x}"
            folder.mkdir()
            snapshot = folder / "data-prestart.sqlite"
            with sqlite3.connect(snapshot) as db:
                db.execute("CREATE TABLE proof (value INTEGER)")
                db.execute("INSERT INTO proof VALUES (1)")
            old = folder / binary.name
            old.write_bytes(binary.read_bytes())
            unit = folder / "9router-go-test.service"
            unit.write_text(f"ExecStart={binary}\n")
            env = folder / "service.env"
            env.write_text("SAFE=1\n")
            os.utime(folder, (time.time() - (10 + index) * 86400,) * 2)
            self.cfg["backups"][folder.name] = {
                "data-prestart.sqlite": digest(snapshot),
                "binary": {"name": old.name, "sha256": digest(old)},
                "unit": {"name": unit.name, "sha256": digest(unit)},
                "env": {"name": env.name, "sha256": digest(env)},
            }
        stage = self.root / "staging-old"
        stage.mkdir()
        (stage / "asset").write_bytes(b"artifact")
        self.cfg["staging"] = [stage.name]
        self.unit = patch.object(hook, "active_unit", return_value=(123, self.active))
        self.samefile = patch.object(hook.os.path, "samefile", return_value=True)
        self.health = patch.object(hook, "health")
        for patcher in (self.unit, self.samefile, self.health):
            patcher.start()
            self.addCleanup(patcher.stop)

    def single_history(self):
        for index in range(2, 6):
            name = f"{index:08x}"
            (self.root / f"9router-go-{name}").unlink()
            shutil.rmtree(self.root / f"backup-deploy-{name}")
            del self.cfg["binaries"][f"9router-go-{name}"]
            del self.cfg["backups"][f"backup-deploy-{name}"]
        shutil.rmtree(self.root / "staging-old")
        self.cfg["staging"] = []

    def test_bootstrap_once_from_existing_binary_and_archive(self):
        self.single_history()
        config = self.root / "retention.json"
        candidate = self.root / "candidate.json"
        candidate.write_text(json.dumps(self.cfg))
        argv = ["post_health.py", "bootstrap", "--config", str(config),
                "--candidate", str(candidate), "--root", str(self.root)]
        with patch.object(sys, "argv", argv):
            hook.main()
            saved = config.read_bytes()
            with self.assertRaises(SystemExit):
                hook.main()
        self.assertEqual(config.read_bytes(), saved)
        self.assertEqual(json.loads(saved)["manifest_version"], 0)
        self.assertEqual(len(json.loads(saved)["backups"]), 1)

    def test_invalid_candidates_preserve_old_manifest(self):
        self.single_history()
        config = self.root / "retention.json"
        config.write_text(json.dumps(self.cfg))
        baseline = config.read_bytes()
        candidate = self.root / "candidate.json"
        snapshot = self.root / "backup-deploy-00000001/data-prestart.sqlite"
        original_snapshot = snapshot.read_bytes()
        backup_binary = self.root / "backup-deploy-00000001/9router-go-00000001"
        original_binary = backup_binary.read_bytes()
        for damage in ("active-sha", "snapshot-sha", "sqlite-integrity", "missing-file"):
            with self.subTest(damage=damage):
                replacement = copy.deepcopy(self.cfg)
                replacement["manifest_version"] = 1
                if damage == "active-sha":
                    replacement["binary_sha256"] = "0" * 64
                elif damage == "snapshot-sha":
                    replacement["backups"]["backup-deploy-00000001"]["data-prestart.sqlite"] = "0" * 64
                elif damage == "sqlite-integrity":
                    snapshot.write_bytes(b"not SQLite")
                    replacement["backups"]["backup-deploy-00000001"]["data-prestart.sqlite"] = digest(snapshot)
                else:
                    backup_binary.unlink()
                candidate.write_text(json.dumps(replacement))
                with patch.object(sys, "argv", ["post_health.py", "update-manifest", "--config", str(config),
                                              "--candidate", str(candidate), "--expected-version", "0"]):
                    with self.assertRaises(SystemExit):
                        hook.main()
                self.assertEqual(config.read_bytes(), baseline)
                snapshot.write_bytes(original_snapshot)
                backup_binary.write_bytes(original_binary)

    def test_bootstrap_deploy_failure_and_rollback_under_one_lock(self):
        self.single_history()
        config = self.root / "retention.json"
        candidate = self.root / "candidate.json"
        candidate.write_text(json.dumps(self.cfg))
        with patch.object(sys, "argv", ["post_health.py", "bootstrap", "--root", str(self.root),
                                      "--config", str(config), "--candidate", str(candidate)]):
            hook.main()
        script = self.root / "writer.sh"
        script.write_text("#!/bin/sh\nexit 0\n")
        script.chmod(0o700)
        running = [self.active]
        self.unit.stop()
        second = self.root / "9router-go-22222222"
        failed = self.root / "9router-go-33333333"

        def invoke(expected, action):
            with patch.object(hook, "active_unit", side_effect=lambda _unit: (123, running[0])):
                with patch.object(hook.subprocess, "run", side_effect=action):
                    with patch.object(sys, "argv", ["post_health.py", "with-lock", "--config", str(config),
                                                  "--candidate", str(candidate), "--expected-version", str(expected),
                                                  "--writer-script", str(script)]):
                        hook.main()

        def deploy(*_args, **_kwargs):
            second.write_bytes(b"new binary")
            archive = self.root / "backup-deploy-6bb356f5"
            archive.mkdir()
            (archive / "data-prestart.sqlite").write_bytes(
                (self.root / "backup-deploy-00000001/data-prestart.sqlite").read_bytes())
            (archive / "binary-before").write_bytes(self.active.read_bytes())
            (archive / "unit-before.service").write_text("ExecStart=old\n")
            (archive / "env-before").write_text("SAFE=1\n")
            self.cfg["backups"][archive.name] = {
                "data-prestart.sqlite": digest(archive / "data-prestart.sqlite"),
                "binary": {"name": "binary-before", "sha256": digest(archive / "binary-before")},
                "unit": {"name": "unit-before.service", "sha256": digest(archive / "unit-before.service")},
                "env": {"name": "env-before", "sha256": digest(archive / "env-before")},
            }
            self.cfg["binaries"][self.active.name] = digest(self.active)
            self.cfg.update(manifest_version=1, active_binary=second.name, go_sha="22222222",
                            binary_sha256=digest(second))
            (self.root / "current").unlink()
            (self.root / "current").symlink_to(second.name)
            running[0] = second
            candidate.write_text(json.dumps(self.cfg))

        invoke(0, deploy)
        self.assertEqual(json.loads(config.read_text())["manifest_version"], 1)
        self.assertEqual(len(list(self.root.glob("backup-deploy-*"))), 2)

        def fail_deploy(*_args, **_kwargs):
            failed.write_bytes(b"failed candidate")
            running[0] = failed
            raise subprocess.CalledProcessError(1, str(script))

        with self.assertRaises(SystemExit):
            invoke(1, fail_deploy)
        self.assertEqual(json.loads(config.read_text())["active_binary"], second.name)
        with patch.object(hook, "active_unit", return_value=(123, failed)):
            with patch.object(sys, "argv", ["post_health.py", "apply", "--config", str(config)]):
                with self.assertRaises(SystemExit):
                    hook.main()
        self.assertEqual(len(list(self.root.glob("backup-deploy-*"))), 2)

        def rollback(*_args, **_kwargs):
            failed.unlink()
            running[0] = self.active
            (self.root / "current").unlink()
            (self.root / "current").symlink_to(self.active.name)
            self.cfg["binaries"].pop(self.active.name)
            self.cfg["binaries"][second.name] = digest(second)
            self.cfg.update(manifest_version=2, active_binary=self.active.name, go_sha="6bb356f5",
                            binary_sha256=digest(self.active))
            candidate.write_text(json.dumps(self.cfg))

        invoke(1, rollback)
        saved = json.loads(config.read_text())
        self.assertEqual(saved["manifest_version"], 2)
        self.assertEqual(saved["active_binary"], self.active.name)
        self.assertEqual(len(saved["backups"]), 2)

    def test_dry_run_apply_and_idempotence(self):
        before = set(self.root.iterdir())
        self.assertGreater(hook.run(self.cfg, dry_run=True), 0)
        self.assertEqual(set(self.root.iterdir()), before)
        self.assertGreater(hook.run(self.cfg), 0)
        self.assertEqual(hook.run(self.cfg), 0)
        self.assertTrue(self.active.exists())
        self.assertEqual((self.root / "current").resolve(), self.active)
        self.assertEqual(len(self.cfg["backups"]), 3)

    def test_cli_persists_inventory_for_rerun(self):
        config = self.root / "retention.json"
        config.write_text(json.dumps(self.cfg))
        with patch.object(sys, "argv", ["post_health.py", "apply", "--config", str(config)]):
            hook.main()
            first = json.loads(config.read_text())
            hook.main()
        self.assertEqual(json.loads(config.read_text()), first)
        self.assertEqual(len(first["backups"]), 3)

    def test_writer_during_slow_health_invalidates_cleanup_plan(self):
        config = self.root / "retention.json"
        config.write_text(json.dumps(self.cfg))
        entered = threading.Event()
        release = threading.Event()
        result = []
        health_calls = 0

        def slow(_cfg):
            nonlocal health_calls
            health_calls += 1
            if health_calls == 1:
                entered.set()
                self.assertTrue(release.wait(3))

        def cleanup():
            with patch.object(sys, "argv", ["post_health.py", "apply", "--config", str(config)]):
                try:
                    hook.main()
                except SystemExit as error:
                    result.append(error.code)

        with patch.object(hook, "health", side_effect=slow):
            worker = threading.Thread(target=cleanup)
            worker.start()
            self.assertTrue(entered.wait(1))
            newer = dict(self.cfg, manifest_version=1,
                         rollback_refs=["backup-deploy-00000004/data-prestart.sqlite"])
            candidate = self.root / "candidate.json"
            candidate.write_text(json.dumps(newer))
            with patch.object(sys, "argv", ["post_health.py", "update-manifest", "--config", str(config),
                                          "--candidate", str(candidate), "--expected-version", "0"]):
                hook.main()
            release.set()
            worker.join(3)
        self.assertFalse(worker.is_alive())
        self.assertEqual(result, [1])
        self.assertTrue((self.root / "backup-deploy-00000004").exists())
        self.assertEqual(json.loads(config.read_text()), newer)

    def test_writer_before_cleanup_preserves_rollback_ref(self):
        config = self.root / "retention.json"
        config.write_text(json.dumps(self.cfg))
        newer = dict(self.cfg, manifest_version=1,
                     rollback_refs=["backup-deploy-00000004/data-prestart.sqlite"])
        candidate = self.root / "candidate.json"
        candidate.write_text(json.dumps(newer))
        with patch.object(sys, "argv", ["post_health.py", "update-manifest", "--config", str(config),
                                      "--candidate", str(candidate), "--expected-version", "0"]):
            hook.main()
        with patch.object(sys, "argv", ["post_health.py", "apply", "--config", str(config)]):
            hook.main()
        saved = json.loads(config.read_text())
        self.assertEqual(saved["rollback_refs"], newer["rollback_refs"])
        self.assertTrue((self.root / "backup-deploy-00000004").exists())
        self.assertIn("backup-deploy-00000004", saved["backups"])

    def test_cleanup_before_stale_writer_refuses_overwrite(self):
        config = self.root / "retention.json"
        config.write_text(json.dumps(self.cfg))
        candidate = self.root / "candidate.json"
        candidate.write_text(json.dumps(dict(self.cfg, manifest_version=1,
                                             rollback_refs=["backup-deploy-00000004/data-prestart.sqlite"])))
        with patch.object(sys, "argv", ["post_health.py", "apply", "--config", str(config)]):
            hook.main()
        saved = config.read_bytes()
        with patch.object(sys, "argv", ["post_health.py", "update-manifest", "--config", str(config),
                                      "--candidate", str(candidate), "--expected-version", "0"]):
            with self.assertRaises(SystemExit):
                hook.main()
        self.assertEqual(config.read_bytes(), saved)
        self.assertEqual(json.loads(saved)["manifest_version"], 1)

    def test_atomic_manifest_replace_during_final_check_aborts(self):
        config = self.root / "retention.json"
        config.write_text(json.dumps(self.cfg))
        candidate = self.root / "candidate.json"
        newer = dict(self.cfg, manifest_version=1,
                     rollback_refs=["backup-deploy-00000004/data-prestart.sqlite"])
        candidate.write_text(json.dumps(newer))
        calls = 0

        def replace_on_second_health(_cfg):
            nonlocal calls
            calls += 1
            if calls == 2:
                candidate.replace(config)

        with patch.object(hook, "health", side_effect=replace_on_second_health):
            with patch.object(sys, "argv", ["post_health.py", "apply", "--config", str(config)]):
                with self.assertRaises(SystemExit):
                    hook.main()
        self.assertEqual(calls, 2)
        self.assertEqual(json.loads(config.read_text()), newer)
        self.assertTrue((self.root / "backup-deploy-00000004").exists())

    def test_writer_lock_blocks_cleanup_until_manifest_commit(self):
        config = self.root / "retention.json"
        config.write_text(json.dumps(self.cfg))
        candidate = self.root / "candidate.json"
        newer = dict(self.cfg, manifest_version=1,
                     rollback_refs=["backup-deploy-00000004/data-prestart.sqlite"])
        candidate.write_text(json.dumps(newer))
        script = self.root / "writer.sh"
        script.write_text("#!/bin/sh\nexit 0\n")
        script.chmod(0o700)
        entered = threading.Event()
        release = threading.Event()

        def slow_writer(*_args, **_kwargs):
            entered.set()
            self.assertTrue(release.wait(3))

        def writer():
            with patch.object(sys, "argv", ["post_health.py", "with-lock", "--config", str(config),
                                          "--candidate", str(candidate), "--expected-version", "0",
                                          "--writer-script", str(script)]):
                hook.main()

        with patch.object(hook.subprocess, "run", side_effect=slow_writer):
            thread = threading.Thread(target=writer)
            thread.start()
            self.assertTrue(entered.wait(1))
            with patch.object(sys, "argv", ["post_health.py", "apply", "--config", str(config)]):
                with self.assertRaises(SystemExit):
                    hook.main()
            self.assertTrue((self.root / "backup-deploy-00000004").exists())
            release.set()
            thread.join(3)
        self.assertFalse(thread.is_alive())
        self.assertEqual(json.loads(config.read_text()), newer)

    def test_full_sha_binary_name(self):
        full_sha = "6bb356f5" + "a" * 32
        renamed = self.active.with_name("9router-go-" + full_sha)
        self.active.rename(renamed)
        (self.root / "current").unlink()
        (self.root / "current").symlink_to(renamed.name)
        self.cfg["active_binary"] = renamed.name
        self.cfg["go_sha"] = full_sha
        with patch.object(hook, "active_unit", return_value=(123, renamed)):
            self.assertGreater(hook.run(self.cfg, dry_run=True), 0)

    def test_slow_health_does_not_prune_before_proof(self):
        entered = threading.Event()
        release = threading.Event()
        outcomes = []

        def slow_health(_cfg):
            entered.set()
            if not release.wait(2):
                raise hook.Refuse("delayed health proof")

        with patch.object(hook, "health", side_effect=slow_health):
            worker = threading.Thread(target=lambda: outcomes.append(hook.run(self.cfg)))
            worker.start()
            self.assertTrue(entered.wait(1))
            self.assertTrue(worker.is_alive())
            self.assertEqual(len(list(self.root.glob("backup-deploy-*"))), 5)
            self.assertTrue((self.root / "staging-old").exists())
            time.sleep(0.15)
            self.assertTrue(worker.is_alive())
            release.set()
            worker.join(3)
        self.assertFalse(worker.is_alive())
        self.assertGreater(outcomes[0], 0)

    def test_systemd_dispatch_does_not_run_cleanup_in_startup(self):
        folder = Path(__file__).parent
        dropin = (folder / "retention-post-health.conf.example").read_text()
        unit = (folder / "9router-go-retention.service.example").read_text()
        self.assertIn("ExecStartPost=-/usr/bin/systemctl --user start --no-block 9router-go-retention.service", dropin)
        self.assertNotIn("post_health.py", dropin)
        self.assertIn("After=9router-go-test.service", unit)
        self.assertIn("TimeoutStartSec=infinity", unit)

    def test_newer_archive_does_not_displace_previous_runnable_binary(self):
        # A deploy archive is created after the binary it copied. Its mtime
        # must not take a previous-version slot from standalone rollback files.
        os.utime(self.root / "backup-deploy-00000005", None)
        hook.run(self.cfg)
        self.assertTrue((self.root / "9router-go-00000001").exists())
        self.assertTrue((self.root / "9router-go-00000002").exists())

    def test_failed_health_and_rollback_reference_do_not_delete(self):
        with patch.object(hook, "health", side_effect=hook.Refuse("health failed")):
            with self.assertRaisesRegex(hook.Refuse, "health failed"):
                hook.run(self.cfg)
        self.assertEqual(len(list(self.root.glob("backup-deploy-*"))), 5)
        self.cfg["rollback_refs"] = ["backup-deploy-00000005/data-prestart.sqlite"]
        self.assertGreater(hook.run(self.cfg), 0)
        self.assertTrue((self.root / "backup-deploy-00000005").exists())

    def test_rollback_runtime_mismatch_keeps_all_files(self):
        rollback = self.root / "9router-go-00000001"
        with patch.object(hook, "active_unit", return_value=(456, rollback)):
            with self.assertRaisesRegex(hook.Refuse, "unexpected ExecStart"):
                hook.run(self.cfg)
        self.assertEqual(len(list(self.root.glob("backup-deploy-*"))), 5)
        self.assertTrue((self.root / "staging-old").exists())

    def test_symlink_and_missing_evidence_fail_closed(self):
        extra = self.root / "outside"
        extra.symlink_to("/etc/passwd")
        with self.assertRaisesRegex(hook.Refuse, "outside deploy root"):
            hook.run(self.cfg)
        extra.unlink()
        del self.cfg["backups"]["backup-deploy-00000005"]
        with self.assertRaisesRegex(hook.Refuse, "incomplete backup inventory"):
            hook.run(self.cfg)

    @unittest.skipUnless(sys.platform == "linux", "requires Linux procfs")
    def test_direct_exec_pid_and_loopback_health(self):
        self.unit.stop()
        self.samefile.stop()
        self.health.stop()
        shutil.copyfile("/usr/bin/sleep", self.active)
        self.active.chmod(0o755)
        self.cfg["binary_sha256"] = digest(self.active)
        process = subprocess.Popen([self.active, "30"])
        self.addCleanup(lambda: (process.terminate(), process.wait()))
        test = self

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self):
                payload = ({"status": "ok"} if self.path == "/health" else
                           {"buildSha": "6bb356f5" + "a" * 32})
                self.send_response(200)
                self.end_headers()
                self.wfile.write(json.dumps(payload).encode())

            def log_message(self, *_args):
                pass

        server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        port = server.server_port
        self.cfg["health_url"] = f"http://127.0.0.1:{port}/health"
        self.cfg["version_url"] = f"http://127.0.0.1:{port}/api/version"

        def show(args, **_kwargs):
            prop = next(arg.split("=", 1)[1] for arg in args if arg.startswith("--property="))
            value = {"MainPID": str(process.pid), "ActiveState": "active",
                     "ExecStart": f"{{ path={test.active} ; argv[]={test.active} 30 ; }}"}[prop]
            return value

        with patch.object(hook.subprocess, "check_output", side_effect=show):
            self.assertGreater(hook.run(self.cfg, dry_run=True), 0)
            self.assertGreater(hook.run(self.cfg), 0)


if __name__ == "__main__":
    unittest.main()
