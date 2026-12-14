#!/usr/bin/env bash
set -euo pipefail

cd "$1"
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
checksums=$(sha256sum "$amd64" "$arm64")
if ! cmp -s <(LC_ALL=C sort SHA256SUMS) <(printf '%s\n' "$checksums" | LC_ALL=C sort); then
    echo "SHA256SUMS must contain exactly the checksums of both Linux assets" >&2
    exit 1
fi
tag=$(jq -ser --arg repo "$repo" --arg sha "$sha" --arg amd64 "$amd64" --arg arm64 "$arm64" \
    --arg sums "$checksums" --argjson core "$CORE_RUN_ID" --argjson p0 "$P0_RUN_ID" '
    def sha: type == "string" and test("\\A[0-9a-f]{40}\\z");
    def natural: type == "number" and . == floor and . >= 0;
    def node_tag: type == "string" and test("\\Av(0|[1-9][0-9]{0,5})\\.(0|[1-9][0-9]{0,5})\\.(0|[1-9][0-9]{0,5})\\z");
    ($sums | split("\n") | map(split("  ") | .[0])) as $digests |
    select(length == 1) | .[0] |
    select(.schema == 1 and .repository == $repo and .go_sha == $sha and .dry_run == false
        and .node_repository == "decolua/9router" and (.node_tag | node_tag) and (.node_sha | sha)
        and (.revision | natural and . <= 999999)
        and .release_tag == (if .revision == 0 then .node_tag else "\(.node_tag)-go.\(.revision)" end)
        and (.go_version | type == "string" and test("\\A[0-9]+\\.[0-9]+\\.[0-9]+([-+][A-Za-z0-9.-]+)?\\z"))
        and (.compatibility | type == "string" and test("\\S"))
        and (.sqlite_keep_from | type == "array" and all(.[]; sha))
        and .ci == {core: $core, p0: $p0}
        and .assets == {($amd64): $digests[0], ($arm64): $digests[1]}) | .release_tag
' provenance.json)
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-go\.[1-9][0-9]*)?$ ]]

metadata_sums=$(sha256sum SHA256SUMS provenance.json)
asset_digests=$(printf '%s\n' "$checksums" "$metadata_sums" |
    jq -Rn '[inputs | split("  ") | {(.[1]): ("sha256:" + .[0])}] | add')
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
release_id() {
    jq -er --arg sha "$sha" --arg tag "$tag" --arg body "$body" --arg name "9Router Go $tag" '
        select(.tag_name == $tag and .target_commitish == $sha and .body == $body
           and .name == $name and .prerelease == false)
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
    release=$(gh api --method POST "repos/$repo/releases" \
        -f tag_name="$tag" -f target_commitish="$sha" -f name="9Router Go $tag" -f body="$body" \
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
verify_assets "$release" true
for asset in "${files[@]}"; do
    ensure_asset "$asset"
done
release=$(gh api "repos/$repo/releases/$id")
verify_draft "$release"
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
