"""Isolated fixture for the versioned Tino systemd layout."""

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
        self.root = Path(self.tmp.name)
        self.active = self.root / "9router-go-6bb356f5"
        self.active.write_bytes(b"active")
        (self.root / "current").symlink_to(self.active.name)
        self.cfg = {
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
