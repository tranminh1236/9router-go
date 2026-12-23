"""Go release numbering stays independent of the Node compatibility pin."""

import json
from pathlib import Path
import subprocess
import tempfile
import unittest


SCRIPT = Path(__file__).with_name("version.sh")


class VersionTest(unittest.TestCase):
    def setUp(self):
        self.tmp = self.enterContext(tempfile.TemporaryDirectory())
        self.root = Path(self.tmp)
        subprocess.run(["git", "init", "-q", str(self.root)], check=True)
        subprocess.run(["git", "-C", str(self.root), "config", "user.email", "test@example.com"], check=True)
        subprocess.run(["git", "-C", str(self.root), "config", "user.name", "Test"], check=True)
        (self.root / "readme").write_text("fixture")
        subprocess.run(["git", "-C", str(self.root), "add", "readme"], check=True)
        subprocess.run(["git", "-C", str(self.root), "commit", "-qm", "fixture"], check=True)
        for tag in ("v0.6.1", "v0.6.1-go.1", "v0.5.99"):
            subprocess.run(["git", "-C", str(self.root), "tag", tag], check=True)

    def version(self, declared=None):
        manifest = self.root / "manifest.json"
        manifest.write_text(json.dumps({"node_tag": "v9.9.9", **({"go_version": declared} if declared else {})}))
        # package.sh executes version.sh directly, so this must catch a missing
        # executable bit in a clean checkout.
        return subprocess.run([str(SCRIPT), str(manifest)], cwd=self.root,
                              capture_output=True, text=True)

    def test_auto_patch_uses_go_tag(self):
        result = self.version()
        self.assertEqual(result.returncode, 0)
        self.assertEqual(result.stdout.strip(), "v0.6.2")

    def test_valid_declared_bump(self):
        self.assertEqual(self.version("v0.7.0").stdout.strip(), "v0.7.0")

    def test_next_patch_after_go_release_tag(self):
        subprocess.run(["git", "-C", str(self.root), "tag", "v0.6.2"], check=True)
        self.assertEqual(self.version().stdout.strip(), "v0.6.3")
        self.assertNotEqual(self.version("v0.6.2").returncode, 0)

    def test_shallow_checkout_without_tags_has_diagnostic(self):
        checkout = self.root / "shallow"
        subprocess.run(["git", "clone", "--quiet", "--depth", "1", "--no-tags",
                        self.root.as_uri(), str(checkout)], check=True)
        manifest = checkout / "manifest.json"
        manifest.write_text('{"node_tag":"v9.9.9"}')
        result = subprocess.run([str(SCRIPT), str(manifest)], cwd=checkout,
                                capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("fetch tags before packaging", result.stderr)
        subprocess.run(["git", "-C", str(checkout), "fetch", "--quiet", "--unshallow", "--tags"], check=True)
        result = subprocess.run([str(SCRIPT), str(manifest)], cwd=checkout,
                                capture_output=True, text=True)
        self.assertEqual(result.stdout.strip(), "v0.6.2")

    def test_rejects_reused_and_invalid_declaration(self):
        for value in ("v0.6.1", "v0.6.0", "v0.06.2", "v0.6.2-rc.1"):
            with self.subTest(value=value):
                self.assertNotEqual(self.version(value).returncode, 0)


if __name__ == "__main__":
    unittest.main()
