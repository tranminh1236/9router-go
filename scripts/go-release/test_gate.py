"""The two CI completion events must elect exactly one release run."""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


REPO = "tranminh1236/9router-go"
GATE = Path(__file__).with_name("gate.sh")


class GateTest(unittest.TestCase):
    def setUp(self):
        self.tmp = self.enterContext(tempfile.TemporaryDirectory())
        self.root = Path(self.tmp)
        self.repo = self.root / "repo"
        self.repo.mkdir()
        subprocess.run(["git", "init", "-q", str(self.repo)], check=True)
        subprocess.run(["git", "-C", str(self.repo), "config", "user.email", "test@example.com"], check=True)
        subprocess.run(["git", "-C", str(self.repo), "config", "user.name", "Test"], check=True)
        (self.repo / "readme").write_text("fixture")
        subprocess.run(["git", "-C", str(self.repo), "add", "readme"], check=True)
        subprocess.run(["git", "-C", str(self.repo), "commit", "-qm", "fixture"], check=True)
        self.sha = subprocess.check_output(["git", "-C", str(self.repo), "rev-parse", "HEAD"], text=True).strip()
        self.event = self.root / "event.json"
        self.output = self.root / "output"
        mock = self.root / "gh"
        mock.write_text(f"#!{sys.executable}\n" + '''
import json
import os
import sys

repo = "tranminh1236/9router-go"
sha = os.environ["MOCK_SHA"]
endpoint = next(arg for arg in sys.argv[1:] if arg.startswith("repos/"))
if endpoint == f"repos/{repo}/releases?per_page=100":
    result = [[]]
elif endpoint == f"repos/{repo}/commits/{sha}/pulls?per_page=100":
    result = [[{"merge_commit_sha": sha, "merged_at": "2026-12-28T00:00:00Z",
                "base": {"ref": "main", "repo": {"full_name": repo}}, "number": 34}]]
else:
    lane = "core" if "/ci.yml/" in endpoint else "p0"
    result = {"workflow_runs": [{"id": 100 if lane == "core" else 200,
               "head_sha": sha, "head_branch": "main", "event": "push",
               "head_repository": {"full_name": repo}, "status": "completed",
               "conclusion": os.environ.get(f"MOCK_{lane.upper()}_CONCLUSION", "success"),
               "updated_at": os.environ[f"MOCK_{lane.upper()}_TIME"]}]}
print(json.dumps(result))
''')
        mock.chmod(0o700)

    def gate(self, event_id, core_time, p0_time, **extra):
        self.event.write_text(json.dumps({"workflow_run": {
            "id": event_id, "event": "push", "head_branch": "main",
            "head_repository": {"full_name": REPO}, "conclusion": "success",
            "head_sha": self.sha}}))
        self.output.write_text("")
        env = os.environ | {
            "PATH": f"{self.root}:{os.environ['PATH']}", "MOCK_SHA": self.sha,
            "MOCK_CORE_TIME": core_time, "MOCK_P0_TIME": p0_time,
            "GITHUB_REPOSITORY": REPO, "GITHUB_REF": "refs/heads/main",
            "GITHUB_EVENT_NAME": "workflow_run", "GITHUB_EVENT_PATH": str(self.event),
            "GITHUB_OUTPUT": str(self.output),
        } | extra
        result = subprocess.run(["bash", str(GATE)], cwd=self.repo, env=env,
                                capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        return self.output.read_text()

    def test_later_completion_wins_in_either_order(self):
        early = "2026-12-28T02:09:10Z"
        late = "2026-12-28T02:09:16Z"
        for core_time, p0_time, winner in ((late, early, 100), (early, late, 200)):
            with self.subTest(winner=winner):
                self.assertEqual(self.gate(100 if winner == 200 else 200, core_time, p0_time), "")
                self.assertEqual(self.gate(winner, core_time, p0_time),
                                 f"sha={self.sha}\ncore=100\np0=200\n")

    def test_tie_uses_larger_run_id(self):
        time = "2026-12-28T02:09:10Z"
        self.assertEqual(self.gate(100, time, time), "")
        self.assertIn("core=100\np0=200", self.gate(200, time, time))

    def test_failed_peer_never_opens_gate(self):
        time = "2026-12-28T02:09:10Z"
        self.assertEqual(self.gate(100, time, time, MOCK_P0_CONCLUSION="failure"), "")
        self.assertEqual(self.gate(200, time, time, MOCK_P0_CONCLUSION="failure"), "")


if __name__ == "__main__":
    unittest.main()
