def temporary_draft_tag:
  (.tag_name // "") | test("^untagged-[0-9a-f]{20}$");

def draft_at_target($sha; $name; $body):
  .draft == true and .immutable != true and .prerelease == false and
  .target_commitish == $sha and .name == $name and .body == $body;

def expected_release($tag; $sha; $name; $body):
  .prerelease == false and .target_commitish == $sha and .name == $name and .body == $body and
  ((.draft == false and .tag_name == $tag) or
    (draft_at_target($sha; $name; $body) and (.tag_name == $tag or temporary_draft_tag)));

def find_release($tag; $sha; $name; $body):
  map(select(.tag_name == $tag or (draft_at_target($sha; $name; $body) and temporary_draft_tag))) |
  if length > 1 then error("Ambiguous release identity") else .[0] // {} end;
