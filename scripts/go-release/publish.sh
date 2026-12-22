#!/usr/bin/env bash
set -euo pipefail

script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
validator="$script_dir/../../deploy/systemd/update.py"
cd -- "$1"
repo=tranminh1236/9router-go
if [[ "$GITHUB_REPOSITORY" != "$repo" || "$GITHUB_EVENT_NAME" != workflow_run ]]; then
    echo "Publishing requires a release workflow run in $repo" >&2
    exit 1
fi
sha=$GO_RELEASE_SHA
[[ "$sha" =~ ^[0-9a-f]{40}$ ]]
[[ "$CORE_RUN_ID" =~ ^[1-9][0-9]*$ ]]
[[ "$P0_RUN_ID" =~ ^[1-9][0-9]*$ ]]
amd64=9router-go-linux-amd64
arm64=9router-go-linux-arm64
files=("$amd64" "$arm64" SHA256SUMS provenance.json)
for file in "${files[@]}" release-notes.md; do
    if [[ ! -f "$file" || -L "$file" || ! -s "$file" ]]; then
        echo "Missing, empty, or non-regular release file: $file" >&2
        exit 1
    fi
done
tag=$(python3 "$validator" validate-bundle . "$sha" "$CORE_RUN_ID" "$P0_RUN_ID")
assert_main() {
    local current_main
    current_main=$(gh api "repos/$repo/git/ref/heads/main" --jq .object.sha) || {
        echo "Unable to verify current main SHA" >&2
        return 1
    }
    [[ "$current_main" == "$sha" ]] || {
        echo "Main moved after CI; refusing stale release" >&2
        return 1
    }
}
assert_main

checksums=$(sha256sum "${files[@]}")
asset_digests=$(printf '%s\n' "$checksums" |
    jq -Rn '[inputs | split("  ") | {(.[1]): ("sha256:" + .[0])}] | add')
body=$(cat release-notes.md)
name="9Router Go $tag"
identity_args=(--arg tag "$tag" --arg sha "$sha" --arg name "$name" --arg body "$body")
# Treat an API error as fatal. This includes failures reading existing drafts.
lookup_release() {
    gh api --paginate --slurp "repos/$repo/releases?per_page=100" |
        jq -ce -L "$script_dir" "${identity_args[@]}" '
          include "release-identity"; add | find_release($tag; $sha; $name; $body)'
}
lookup_ref() {
    gh api --paginate --slurp "repos/$repo/git/matching-refs/tags/$tag" |
        jq -ce --arg ref "refs/tags/$tag" 'add | map(select(.ref == $ref)) | .[0] // {}'
}
verify_ref() {
    jq -e --arg sha "$sha" '.object | .type == "commit" and .sha == $sha' <<< "$1" >/dev/null
}
release_id() {
    jq -er -L "$script_dir" "${identity_args[@]}" '
        include "release-identity";
        select(expected_release($tag; $sha; $name; $body))
        | .id | select(type == "number" and . > 0 and . == floor)
    ' <<< "$1"
}
verify_draft() {
    [[ $(release_id "$1") == "$id" ]] &&
        jq -e '.draft == true and .immutable != true' <<< "$1" >/dev/null
}
verify_assets() {
    jq -e --argjson digests "$asset_digests" --argjson incomplete "$2" '
      .assets | type == "array" and
      (map(.name) | length == (unique | length)) and
      ($incomplete or length == ($digests | length)) and
      all(.[]; $digests[.name] as $expected | $expected != null and (
        (.state == "uploaded" and .digest == $expected) or
        ($incomplete and .state == "starter" and .size == 0 and (.digest == null or .digest == "")
          and (.id | type == "number" and . > 0 and . == floor))))
    ' <<< "$1" >/dev/null || {
        echo "Release asset set or digest conflict" >&2
        return 1
    }
}

ensure_asset() {
    local asset=$1 attempt draft state asset_id upload_url
    # Reconcile server state after a failed request. An upload can have been stored
    # even if its response was lost. Permit at most two upload attempts per run.
    for attempt in 1 2 3; do
        draft=$(gh api "repos/$repo/releases/$id")
        verify_draft "$draft"
        verify_assets "$draft" true
        state=$(jq -r --arg name "$asset" '.assets[] | select(.name == $name) | .state' <<< "$draft")
        if [[ "$state" == uploaded ]]; then
            return
        fi
        if [[ "$attempt" == 3 ]]; then
            echo "Upload incomplete for $asset; rerun against the same bundle" >&2
            return 1
        fi
        upload_url=$(jq -er '.upload_url | split("{")[0]' <<< "$draft")
        [[ "$upload_url" == "https://uploads.github.com/repos/$repo/releases/$id/assets" ]]
        if [[ "$state" == starter ]]; then
            asset_id=$(jq -er --arg name "$asset" '.assets[] | select(.name == $name) | .id' <<< "$draft")
            gh api --method DELETE "repos/$repo/releases/assets/$asset_id" >/dev/null
        fi
        if gh api --method POST "$upload_url?name=$asset" -H 'Content-Type: application/octet-stream' --input "$asset" >/dev/null; then
            return
        fi
    done
}

ref=$(lookup_ref)
if [[ "$ref" != '{}' ]]; then
    verify_ref "$ref" || { echo "Conflicting existing tag $tag" >&2; exit 1; }
fi
release=$(lookup_release)
if [[ "$release" == '{}' ]]; then
    [[ "$ref" == '{}' ]] || { echo "Existing tag without a matching release draft: $tag" >&2; exit 1; }
    assert_main
    release=$(gh api --method POST "repos/$repo/releases" \
        -f tag_name="$tag" -f target_commitish="$sha" -f name="$name" -f body="$body" \
        -F draft=true -F prerelease=false -f make_latest=false)
fi
id=$(release_id "$release")
if jq -e '.draft == false' <<< "$release" >/dev/null; then
    verify_ref "$ref"
    verify_assets "$release" false
    jq -e '.immutable == true' <<< "$release" >/dev/null
    echo "Verified immutable release $tag already exists"
    exit
fi
verify_draft "$release"
echo "Preparing Go release draft $id for $tag" >&2
verify_assets "$release" true
for asset in "${files[@]}"; do
    ensure_asset "$asset"
done
release=$(gh api "repos/$repo/releases/$id")
verify_draft "$release"
verify_assets "$release" false
ref=$(lookup_ref)
if [[ "$ref" == '{}' ]]; then
    assert_main
    gh api --method POST "repos/$repo/git/refs" -f ref="refs/tags/$tag" -f sha="$sha" >/dev/null
    ref=$(lookup_ref)
fi
verify_ref "$ref"
assert_main
gh api --method PATCH "repos/$repo/releases/$id" -f tag_name="$tag" -F draft=false -f make_latest=false >/dev/null
release=$(gh api "repos/$repo/releases/$id")
if ! actual_id=$(release_id "$release") || [[ "$actual_id" != "$id" ]]; then
    echo "Published release identity mismatch for ID $id and tag $tag" >&2
    exit 1
fi
jq -e '.draft == false and .immutable == true' <<< "$release" >/dev/null
verify_ref "$(lookup_ref)"
verify_assets "$release" false
echo "Published immutable $tag ($sha)"
