#!/usr/bin/env bash
set -euo pipefail

cd "$1"
repo=tranminh1236/9router-go
[[ "$GITHUB_REPOSITORY" == "$repo" && "$GITHUB_EVENT_NAME" == workflow_run ]]
sha=$GO_RELEASE_SHA
tag=$(jq -er --arg repo "$repo" --arg sha "$sha" '
    select(.repository == $repo and .go_sha == $sha and .dry_run == false) | .release_tag
' provenance.json)
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-go\.[1-9][0-9]*)?$ && "$sha" =~ ^[0-9a-f]{40}$ ]]
sha256sum --check SHA256SUMS

files=(9router-go-linux-amd64 9router-go-linux-arm64 SHA256SUMS provenance.json)
body=$(cat release-notes.md)
# Treat an API error as fatal. This includes failures reading existing drafts.
lookup_release() {
    gh api --paginate --slurp "repos/$repo/releases?per_page=100" |
        jq -ce --arg tag "$tag" 'add | map(select(.tag_name == $tag)) | select(length <= 1) | .[0] // {}'
}
lookup_ref() {
    gh api --paginate --slurp "repos/$repo/git/matching-refs/tags/$tag" |
        jq -ce --arg ref "refs/tags/$tag" 'add | map(select(.ref == $ref)) | .[0] // {}'
}
verify_ref() {
    jq -e --arg sha "$sha" '.object | .type == "commit" and .sha == $sha' <<< "$1" >/dev/null
}
verify_assets() {
    local release=$1 allow_missing=$2 asset expected
    jq -e --argjson max "${#files[@]}" '.assets | length <= $max' <<< "$release" >/dev/null
    for asset in "${files[@]}"; do
        expected="sha256:$(sha256sum "$asset" | cut -d ' ' -f1)"
        jq -e --arg name "$asset" --arg digest "$expected" --argjson missing "$allow_missing" '
          [.assets[] | select(.name == $name)] |
          (length == 0 and $missing) or (length == 1 and .[0].state == "uploaded" and .[0].digest == $digest)
        ' <<< "$release" >/dev/null || {
            echo "Release asset conflict: $asset" >&2
            return 1
        }
    done
}

ref=$(lookup_ref)
if [[ "$ref" != '{}' ]]; then
    verify_ref "$ref" || { echo "Conflicting existing tag $tag" >&2; exit 1; }
fi
release=$(lookup_release)
if [[ "$release" == '{}' ]]; then
    [[ "$ref" == '{}' ]] || { echo "Existing tag without a matching release draft: $tag" >&2; exit 1; }
    release=$(gh api --method POST "repos/$repo/releases" \
        -f tag_name="$tag" -f target_commitish="$sha" -f name="9Router Go $tag" -f body="$body" \
        -F draft=true -F prerelease=false -f make_latest=false)
fi
id=$(jq -er --arg sha "$sha" --arg body "$body" --arg name "9Router Go $tag" '
    select(.target_commitish == $sha and .body == $body and .name == $name and .prerelease == false) | .id
' <<< "$release")
if jq -e '.draft == false' <<< "$release" >/dev/null; then
    verify_ref "$ref"
    verify_assets "$release" false
    jq -e '.immutable == true' <<< "$release" >/dev/null
    echo "Verified immutable release $tag already exists"
    exit
fi
verify_assets "$release" true
for asset in "${files[@]}"; do
    if jq -e --arg name "$asset" 'any(.assets[]; .name == $name)' <<< "$release" >/dev/null; then
        continue
    fi
    upload_url=$(jq -er '.upload_url | split("{")[0]' <<< "$release")
    [[ "$upload_url" == "https://uploads.github.com/repos/$repo/releases/$id/assets" ]]
    gh api --method POST "$upload_url?name=$asset" -H 'Content-Type: application/octet-stream' --input "$asset" >/dev/null
done
release=$(gh api "repos/$repo/releases/$id")
verify_assets "$release" false
ref=$(lookup_ref)
if [[ "$ref" == '{}' ]]; then
    gh api --method POST "repos/$repo/git/refs" -f ref="refs/tags/$tag" -f sha="$sha" >/dev/null
    ref=$(lookup_ref)
fi
verify_ref "$ref"
release=$(gh api --method PATCH "repos/$repo/releases/$id" -F draft=false -f make_latest=false)
jq -e '.draft == false and .immutable == true' <<< "$release" >/dev/null
verify_ref "$(lookup_ref)"
verify_assets "$release" false
echo "Published immutable $tag ($sha)"
