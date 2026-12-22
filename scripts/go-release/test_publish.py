"""Exercise the publisher with a local GitHub API mock on Linux with Bash 5, jq and GNU coreutils."""

import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch


REPO = "tranminh1236/9router-go"
SHA = "a" * 40
TAG = "v0.5.128"
AMD64 = "9router-go-linux-amd64"
ARM64 = "9router-go-linux-arm64"
FILES = (AMD64, ARM64, "SHA256SUMS", "provenance.json")
RELEASE = f"repos/{REPO}/releases"
UPLOAD = f"https://uploads.github.com/{RELEASE}/42/assets"
RELEASE_BY_ID = RELEASE + "/42"
TEMPORARY_TAG = "untagged-ca9c99c05503f5b82b92"


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def mock_github(args):
    state_path = Path(os.environ["MOCK_STATE"])
    state = json.loads(state_path.read_text())
    endpoint = next(arg for arg in args if arg.startswith(("repos/", "https://uploads.")))
    method = args[args.index("--method") + 1] if "--method" in args else "GET"
    state["calls"].append([method, endpoint])
    release = state["release"]
    result = {}
    fail = None
    if endpoint == f"repos/{REPO}/git/ref/heads/main":
        index = state.get("main_checks", 0)
        state["main_checks"] = index + 1
        values = state.get("main_shas", [state.get("main_sha", SHA)])
        result = values[min(index, len(values) - 1)]
        if result == "error":
            fail = "main lookup failed"
    elif "/matching-refs/" in endpoint:
        result = [[state["ref"]] if state["ref"] else []]
    elif endpoint == RELEASE + "?per_page=100":
        result = [[release] if release else []]
    elif endpoint == RELEASE and method == "POST":
        params = dict(args[i + 1].split("=", 1) for i, arg in enumerate(args) if arg == "-f")
        release = {**params, "draft": True, "immutable": False, "prerelease": False, "id": 42,
                   "assets": [], "upload_url": UPLOAD + "{?name,label}"}
        if state.get("temporary_tag"):
            release["tag_name"] = TEMPORARY_TAG
        state["release"] = result = release
    elif endpoint.startswith(UPLOAD + "?"):
        name = endpoint.split("name=")[1]
        file = Path(args[args.index("--input") + 1])
        assert file.name == name and release["draft"] and not release["immutable"]
        assert not any(asset["name"] == name for asset in release["assets"])
        if state["failures"] and name == ARM64:
            fail = state["failures"].pop(0)
        if fail != "before":
            state["asset_id"] += 1
            result = {
                "id": state["asset_id"], "name": name,
                "state": "starter" if fail == "starter" else "uploaded",
                "size": 0 if fail == "starter" else file.stat().st_size,
                "digest": None if fail == "starter" else "sha256:" + digest(file),
            }
            release["assets"].append(result)
    elif endpoint.startswith(RELEASE + "/assets/") and method == "DELETE":
        asset_id = int(endpoint.rsplit("/", 1)[1])
        asset = next(asset for asset in release["assets"] if asset["id"] == asset_id)
        assert release["draft"] and not release["immutable"]
        assert asset["state"] == "starter" and asset["size"] == 0 and not asset["digest"]
        release["assets"].remove(asset)
    elif endpoint.endswith("/git/refs") and method == "POST":
        assert {asset["name"] for asset in release["assets"] if asset["state"] == "uploaded"} == set(FILES)
        assert f"sha={SHA}" in args and f"ref=refs/tags/{TAG}" in args
        state["ref"] = result = {"ref": f"refs/tags/{TAG}", "object": {"type": "commit", "sha": SHA}}
    elif endpoint == RELEASE_BY_ID:
        if method == "PATCH":
            assert state["ref"] and release["draft"]
            tags = [args[i + 1] for i, arg in enumerate(args) if arg in ("-f", "-F")
                    and args[i + 1].startswith("tag_name=")]
            if tags != [f"tag_name={TAG}"]:
                raise ValueError("PATCH must explicitly set the expected tag_name")
            # Model a stale PATCH response to require a fresh GET of this ID.
            result = release.copy()
            release.update(tag_name=TAG, draft=False, immutable=True)
        elif method == "GET":
            result = release if release["draft"] else release | state.get("published_get_override", {})
        else:
            raise AssertionError(args)
    else:
        raise AssertionError(args)
    state_path.write_text(json.dumps(state))
    if fail:
        sys.exit("simulated HTTP 502")
    print(result if "--jq" in args else json.dumps(result))


class Publisher(unittest.TestCase):
    def setUp(self):
        self.temp = self.enterContext(tempfile.TemporaryDirectory())
        self.root = Path(self.temp)
        self.bundle = self.root / "bundle"
        self.bundle.mkdir()
        for name in FILES[:2]:
            (self.bundle / name).write_text("binary fixture: " + name)
        self.sums = self.bundle / "SHA256SUMS"
        self.sums.write_text("".join(f"{digest(self.bundle / name)}  {name}\n" for name in FILES[:2]))
        self.manifest = self.bundle / "provenance.json"
        self.provenance = {
            "schema": 1, "repository": REPO, "go_sha": SHA, "go_version": "1.9.19-exp.1",
            "node_repository": "decolua/9router", "node_tag": TAG, "node_sha": "b" * 40,
            "revision": 0, "release_tag": TAG, "dry_run": False, "compatibility": "Release fixture",
            "sqlite_keep_from": [], "ci": {"core": 123, "p0": 456},
            "assets": {name: digest(self.bundle / name) for name in FILES[:2]},
        }
        self.manifest.write_text(json.dumps(self.provenance))
        (self.bundle / "release-notes.md").write_text("Release notes\n")
        # Invoke the mock with a script named gh so PATH cannot fall through to real GitHub.
        driver = self.root / "gh"
        driver.write_text(f"#!{sys.executable}\nimport runpy\n"
                          f"runpy.run_path({str(Path(__file__).resolve())!r}, run_name='mock')\n")
        driver.chmod(0o700)
        self.state_path = self.root / "state.json"
        self.state_path.write_text(json.dumps({
            "calls": [], "release": None, "ref": None, "failures": [], "asset_id": 0,
        }))

    def state(self):
        return json.loads(self.state_path.read_text())

    def configure(self, **values):
        self.state_path.write_text(json.dumps(self.state() | values))

    def publish(self, succeeds=True, event="workflow_run", error=None):
        env = {"PATH": f"{self.root}:{os.environ['PATH']}", "MOCK_STATE": str(self.state_path),
               "GITHUB_REPOSITORY": REPO, "GITHUB_EVENT_NAME": event, "GO_RELEASE_SHA": SHA,
               "CORE_RUN_ID": "123", "P0_RUN_ID": "456"}
        result = subprocess.run(["bash", str(Path(__file__).with_name("publish.sh")), str(self.bundle)],
                                env=env, text=True, capture_output=True)
        self.assertEqual(result.returncode == 0, succeeds, result.stdout + result.stderr)
        if error is not None:
            self.assertIn(error, result.stderr)
            self.assertNotIn("Published immutable", result.stdout)
        return self.state()

    def test_patch_requires_explicit_expected_tag(self):
        draft = {"id": 42, "tag_name": TAG, "draft": True, "immutable": False}
        self.configure(release=draft, ref={"object": {"type": "commit", "sha": SHA}})
        for fields in ([], ["-f", "tag_name=v9.9.9"]):
            with self.subTest(fields=fields), patch.dict(os.environ, {"MOCK_STATE": str(self.state_path)}):
                with self.assertRaisesRegex(ValueError, "expected tag_name"):
                    mock_github(["api", "--method", "PATCH", RELEASE_BY_ID, "-F", "draft=false", *fields])
                self.assertEqual(self.state()["release"], draft)

    def test_reads_same_release_id_after_patch_with_explicit_tag(self):
        self.configure(temporary_tag=True)
        complete = self.publish()
        patch_index = complete["calls"].index(["PATCH", RELEASE_BY_ID])
        self.assertEqual(complete["calls"][patch_index + 1], ["GET", RELEASE_BY_ID])
        self.assertEqual(complete["release"]["id"], 42)
        self.assertEqual(complete["release"]["tag_name"], TAG)
        self.assertTrue(complete["release"]["immutable"])

    def test_refuses_mismatched_identity_from_post_patch_get(self):
        original = self.state()
        for override in ({"id": 43}, {"tag_name": TEMPORARY_TAG}, {"target_commitish": "b" * 40}):
            with self.subTest(override=override):
                self.configure(**original, published_get_override=override)
                state = self.publish(succeeds=False, error="Published release identity mismatch")
                patch_index = state["calls"].index(["PATCH", RELEASE_BY_ID])
                self.assertEqual(state["calls"][patch_index + 1:], [["GET", RELEASE_BY_ID]])

    def test_recovers_starter_after_retry_limit_and_preserves_uploaded_asset(self):
        self.configure(failures=["starter", "starter"])
        failed = self.publish(succeeds=False)
        old_assets = {asset["name"]: asset for asset in failed["release"]["assets"]}
        self.assertTrue(failed["release"]["draft"])
        self.assertIsNone(failed["ref"])
        self.assertEqual(old_assets[ARM64]["state"], "starter")
        complete = self.publish()
        new_assets = {asset["name"]: asset for asset in complete["release"]["assets"]}
        self.assertEqual(new_assets[AMD64], old_assets[AMD64])
        self.assertEqual({asset["state"] for asset in new_assets.values()}, {"uploaded"})
        self.assertTrue(complete["release"]["immutable"])
        self.assertEqual(complete["calls"].count(["PATCH", RELEASE + "/42"]), 1)
        self.configure(calls=[])
        self.assertTrue(all(method == "GET" for method, _ in self.publish()["calls"]))

    def test_lost_upload_response_reconciles_without_second_post(self):
        self.configure(failures=["after"])
        complete = self.publish()
        self.assertEqual(complete["calls"].count(["POST", UPLOAD + "?name=" + ARM64]), 1)

    def test_failure_before_asset_creation_retries(self):
        self.configure(failures=["before"])
        self.assertEqual(self.publish()["calls"].count(["POST", UPLOAD + "?name=" + ARM64]), 2)

    def test_refuses_conflicting_assets_before_writes(self):
        self.configure(failures=["starter", "starter"])
        original = self.publish(succeeds=False)["release"]
        for changes in ({"state": "uploaded", "digest": "sha256:" + "0" * 64}, {"size": 1},
                        {"digest": "sha256:" + "f" * 64}, {"name": "unexpected"}):
            with self.subTest(changes=changes):
                release = {**original, "assets": [original["assets"][0], original["assets"][1] | changes]}
                self.configure(release=release, calls=[])
                self.assertTrue(all(method == "GET" for method, _ in self.publish(succeeds=False)["calls"]))

    def test_refuses_starter_in_published_release(self):
        complete = self.publish()
        release = complete["release"]
        release["assets"][1].update(state="starter", size=0, digest=None)
        self.configure(release=release, calls=[])
        self.assertTrue(all(method == "GET" for method, _ in self.publish(succeeds=False)["calls"]))

    def test_rejects_bad_checksums_before_any_api_call(self):
        lines = self.sums.read_text().splitlines()
        for entries in ([lines[0]], [lines[0], lines[0]], [lines[0], lines[1], lines[1]],
                        [lines[0], "0" * 64 + "  " + ARM64]):
            with self.subTest(entries=entries):
                self.sums.write_text("\n".join(entries) + "\n")
                self.assertEqual(self.publish(succeeds=False)["calls"], [])

    def test_rejects_bad_provenance_before_any_api_call(self):
        assets = self.provenance["assets"]
        for changes in ({"assets": {}}, {"assets": assets | {ARM64: "0" * 64}},
                        {"assets": assets | {"extra": "0" * 64}}, {"ci": {"core": 123, "p0": 1}},
                        {"node_sha": "?"}, {"node_sha": "b" * 40 + "\n"}, {"go_version": "1.9.19\n"},
                        {"node_tag": TAG + "\n", "release_tag": TAG + "\n"}, {"revision": 1}, {"dry_run": True}):
            with self.subTest(changes=changes):
                self.manifest.write_text(json.dumps(self.provenance | changes))
                self.assertEqual(self.publish(succeeds=False)["calls"], [])

    def test_manual_event_cannot_publish_valid_bundle(self):
        self.assertEqual(self.publish(succeeds=False, event="workflow_dispatch")["calls"], [])

    def test_live_bundle_requires_integer_json_literals(self):
        for changes in (
            {"revision": 0.0},
            {"ci": {"core": 123.0, "p0": 456}},
        ):
            with self.subTest(changes=changes):
                self.manifest.write_text(json.dumps(self.provenance | changes))
                self.assertEqual(self.publish(succeeds=False)["calls"], [])
        self.manifest.write_text(json.dumps(self.provenance))
        self.assertTrue(self.publish()["release"]["immutable"])

    def test_main_moves_before_creating_draft(self):
        state = self.state()
        self.configure(**state, main_shas=[SHA, "b" * 40])
        stopped = self.publish(succeeds=False, error="Main moved")
        self.assertIsNone(stopped["release"])
        self.assertIsNone(stopped["ref"])
        self.assertTrue(all(method == "GET" for method, _ in stopped["calls"]))

    def test_main_moves_before_tag_and_retry_refuses_old_draft(self):
        self.configure(main_shas=[SHA, SHA, "b" * 40])
        stopped = self.publish(succeeds=False, error="Main moved")
        self.assertTrue(stopped["release"]["draft"])
        self.assertIsNone(stopped["ref"])
        self.configure(main_shas=["b" * 40], main_checks=0, calls=[])
        retried = self.publish(succeeds=False, error="Main moved")
        self.assertTrue(retried["release"]["draft"])
        self.assertIsNone(retried["ref"])
        self.assertTrue(all(method == "GET" for method, _ in retried["calls"]))

    def test_main_moves_before_publish_and_never_publishes_draft(self):
        self.configure(main_shas=[SHA, SHA, SHA, "b" * 40])
        stopped = self.publish(succeeds=False, error="Main moved")
        self.assertTrue(stopped["release"]["draft"])
        self.assertIsNotNone(stopped["ref"])
        self.assertNotIn(["PATCH", RELEASE_BY_ID], stopped["calls"])

    def test_main_lookup_error_before_publish_is_fail_closed(self):
        self.configure(main_shas=[SHA, SHA, SHA, "error"])
        stopped = self.publish(succeeds=False, error="Unable to verify")
        self.assertTrue(stopped["release"]["draft"])
        self.assertNotIn(["PATCH", RELEASE_BY_ID], stopped["calls"])


if __name__ == "mock":
    mock_github(sys.argv[1:])
elif __name__ == "__main__":
    unittest.main()
