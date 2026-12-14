"""Exercise release identity rules with synthetic JSON and local jq."""

import json
from pathlib import Path
import subprocess
import unittest


MODULE_DIR = Path(__file__).resolve().parent
TAG = "v0.5.128"
SHA = "a" * 40
NAME = f"9Router Go {TAG}"
BODY = "Synthetic release notes"
DRAFT = {"id": 481, "tag_name": "untagged-ca9c99c05503f5b82b92", "target_commitish": SHA,
         "name": NAME, "body": BODY, "draft": True, "immutable": False, "prerelease": False}


def query(expression, value):
    return subprocess.run(
        ["jq", "-ce", "-L", str(MODULE_DIR), "--arg", "tag", TAG, "--arg", "sha", SHA,
         "--arg", "name", NAME, "--arg", "body", BODY, 'include "release-identity"; ' + expression],
        input=json.dumps(value), text=True, capture_output=True,
    )


class ReleaseIdentity(unittest.TestCase):
    def test_recovers_unique_temporary_draft(self):
        other = DRAFT | {"id": 482, "target_commitish": "b" * 40}
        result = query("find_release($tag; $sha; $name; $body) | .id", [other, DRAFT])
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(json.loads(result.stdout), 481)

    def test_no_match_for_temporary_tag_with_different_identity(self):
        for field, value in (("name", "Other release"), ("body", "Other notes"), ("immutable", True)):
            with self.subTest(field=field):
                result = query("find_release($tag; $sha; $name; $body)", [DRAFT | {field: value}])
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(json.loads(result.stdout), {})

    def test_ambiguous_release_stops_before_selection(self):
        named = DRAFT | {"id": 482, "tag_name": TAG}
        result = query("find_release($tag; $sha; $name; $body)", [DRAFT, named])
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Ambiguous release identity", result.stderr)

    def test_temporary_tag_is_only_valid_before_publish(self):
        for release, valid in (
            (DRAFT, True),
            (DRAFT | {"tag_name": TAG}, True),
            (DRAFT | {"draft": False, "immutable": True}, False),
            (DRAFT | {"draft": False, "immutable": True, "tag_name": TAG}, True),
            (DRAFT | {"tag_name": TAG, "target_commitish": "b" * 40}, False),
        ):
            with self.subTest(release=release):
                result = query("expected_release($tag; $sha; $name; $body)", release)
                self.assertEqual(result.returncode == 0, valid, result.stderr)


if __name__ == "__main__":
    unittest.main()
