"""Real user-systemd release transaction on a disposable CI runner.

Run explicitly with TINO_SYSTEMD_INTEGRATION=1; this file is excluded from
the ordinary unittest discovery and must not silently skip the systemd gate.
"""

import hashlib
import json
import os
from pathlib import Path
import shutil
import socket
import sqlite3
import subprocess
import tempfile
import time
from unittest.mock import patch
from urllib.request import urlopen

import update_release as update


OLD = "6bb356f5a33841bf9ff39a2aa45eb4e391eb2e6a"
NEW = "ce175832411636bc6b0f5c6d9edcff16d7fb573d"


def check(command):
    return subprocess.run(command, check=True, text=True, capture_output=True, timeout=15).stdout.strip()


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def evidence(root, name, binary, unit, env, database):
    folder = root / name
    folder.mkdir()
    files = {"binary": folder / "binary-before", "unit": folder / "unit-before.service",
             "env": folder / "env-before", "data-prestart.sqlite": folder / "data-prestart.sqlite"}
    for kind, source in (("binary", binary), ("unit", unit), ("env", env),
                         ("data-prestart.sqlite", database)):
        shutil.copy2(source, files[kind])
    return {"data-prestart.sqlite": digest(files["data-prestart.sqlite"]),
            **{kind: {"name": files[kind].name, "sha256": digest(files[kind])}
               for kind in ("binary", "unit", "env")}}


def wait_version(url, expected):
    deadline = time.monotonic() + 12
    while time.monotonic() < deadline:
        try:
            with urlopen(url, timeout=1) as response:
                if json.load(response)["buildSha"] == expected:
                    return
        except (OSError, ValueError):
            pass
        time.sleep(.2)
    raise AssertionError(f"service did not expose {expected}")


def run():
    assert os.environ.get("TINO_SYSTEMD_INTEGRATION") == "1", "systemd integration must be explicit"
    assert os.uname().sysname == "Linux"
    home = Path.home().resolve()
    unit_dir = home / ".config/systemd/user"
    unit_dir.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix=".9router-go-ci-", dir=home) as directory:
        root = Path(directory)
        unit_name = f"9router-go-ci-{os.getpid()}.service"
        unit = unit_dir / unit_name
        source = Path(__file__).parent / "testdata/fake_gateway.c"
        old, asset = root / "9router-go-6bb356f5", root / "candidate"
        for target, sha, tag in ((old, OLD, ""), (asset, NEW, "v0.6.2")):
            check(["gcc", "-O0", f'-DBUILD_SHA="{sha}"', f'-DRELEASE_TAG="{tag}"',
                   str(source), "-o", str(target)])
        with socket.socket() as probe:
            probe.bind(("127.0.0.1", 0))
            port = probe.getsockname()[1]
        database = root / "data.sqlite"
        with sqlite3.connect(database) as db:
            db.execute("CREATE TABLE proof (value TEXT)")
            db.execute("INSERT INTO proof VALUES ('preserved')")
        marker = root / "fail-new"
        env = root / "service.env"
        env.write_text(f"DB_PATH={database}\nPORT={port}\nFAIL_MARKER={marker}\n")
        unit_text = ("[Unit]\nDescription=Isolated Go updater CI gateway\n[Service]\n"
                     f"EnvironmentFile={env}\nExecStart=%h/{root.name}/{old.name} serve\n"
                     "Restart=no\n")
        unit.write_text(unit_text)
        manifest_path = root / "retention.json"
        prior = evidence(root, "backup-deploy-6bb356f5", old, unit, env, database)
        failed = root / "failed-db-ce175832-prior"
        failed.mkdir()
        (failed / "data-prestart.sqlite").write_bytes(b"earlier evidence")
        base = {"manifest_version": 0, "root": str(root), "unit": unit_name,
                "active_binary": old.name, "go_sha": OLD[:8], "binary_sha256": digest(old),
                "health_url": f"http://127.0.0.1:{port}/health",
                "version_url": f"http://127.0.0.1:{port}/api/version",
                "rollback_refs": [], "binaries": {},
                "backups": {"backup-deploy-6bb356f5": prior}, "staging": []}
        manifest_path.write_text(json.dumps(base))
        cfg = {"root": str(root), "unit": unit_name, "unit_path": str(unit),
               "env_path": str(env), "db_path": str(database), "manifest_path": str(manifest_path),
               "minimum_tag": "v0.6.1", "health_url": base["health_url"],
               "version_url": base["version_url"],
               "models_url": f"http://127.0.0.1:{port}/v1/models",
               "webhook_file": str(root / "unused-webhook")}
        item = {"tag_name": "v0.6.2", "html_url": "https://example.invalid/fixture"}
        try:
            check(["systemctl", "--user", "daemon-reload"])
            check(["systemctl", "--user", "start", unit_name])
            wait_version(cfg["version_url"], OLD)
            with patch.object(update, "latest", return_value=(item, NEW)), patch.object(
                    update, "bundle", return_value=(asset, {"go_sha": NEW})), patch.object(
                    update, "notify"):
                collision = evidence(root, "backup-deploy-ce175832", old, unit, env, database)
                base["backups"]["backup-deploy-ce175832"] = collision
                manifest_path.write_text(json.dumps(base))
                try:
                    update.apply(cfg)
                    raise AssertionError("duplicate target backup was accepted")
                except update.Refuse as error:
                    assert "Backup already exists" in str(error), error
                wait_version(cfg["version_url"], OLD)
                assert unit.read_text() == unit_text and json.loads(manifest_path.read_text()) == base
                shutil.rmtree(root / "backup-deploy-ce175832")
                del base["backups"]["backup-deploy-ce175832"]
                manifest_path.write_text(json.dumps(base))
                marker.touch()
                try:
                    update.apply(cfg)
                    raise AssertionError("unhealthy candidate was accepted")
                except update.Refuse as error:
                    assert "Runtime health/version failed" in str(error), error
                wait_version(cfg["version_url"], OLD)
                assert unit.read_text() == unit_text and json.loads(manifest_path.read_text()) == base
                assert (failed / "data-prestart.sqlite").read_bytes() == b"earlier evidence"
                assert len(list(root.glob("failed-db-ce175832-*"))) >= 2
                with sqlite3.connect(database) as db:
                    assert db.execute("SELECT value FROM proof").fetchone() == ("preserved",)
                marker.unlink()
                assert update.apply(cfg) == "v0.6.2"
                wait_version(cfg["version_url"], NEW)
                saved = json.loads(manifest_path.read_text())
                assert saved["go_sha"] == NEW[:8] and saved["manifest_version"] == 1
                assert str(root / ("9router-go-" + NEW[:8])) in unit.read_text()
                assert (failed / "data-prestart.sqlite").read_bytes() == b"earlier evidence"
                with sqlite3.connect(database) as db:
                    assert db.execute("SELECT value FROM proof").fetchone() == ("preserved",)
            print("systemd integration: duplicate backup refused; rollback and retry verified")
        finally:
            subprocess.run(["systemctl", "--user", "stop", unit_name], timeout=15, check=False)
            unit.unlink(missing_ok=True)
            subprocess.run(["systemctl", "--user", "daemon-reload"], timeout=15, check=False)


if __name__ == "__main__":
    run()
