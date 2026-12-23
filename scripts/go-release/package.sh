#!/usr/bin/env bash
set -euo pipefail

manifest=$1
output=$2
repo=tranminh1236/9router-go
node_repo=decolua/9router
sha=$(git rev-parse HEAD)
if [[ "$sha" != "${GO_RELEASE_SHA:-}" ]]; then
    echo "Go release SHA does not match HEAD" >&2
    exit 1
fi
if ! jq -e '
  def node_tag: type == "string" and test("^v(0|[1-9][0-9]{0,5})\\.(0|[1-9][0-9]{0,5})\\.(0|[1-9][0-9]{0,5})$");
  def sha: type == "string" and test("^[0-9a-f]{40}$");
  def prose: type == "string" and (length > 0 and length < 10000) and test("\\S");
  type == "object" and
  ((keys - ["go_version"]) == ["compatibility","node_sha","node_tag","notes","revision","sqlite_keep_from"]) and
  (.node_tag | node_tag) and (.node_sha | sha) and
  (.revision | type == "number" and . == floor and . >= 0 and . <= 999999) and
  (.compatibility | prose) and (.notes | prose) and
  (.sqlite_keep_from | type == "array" and all(.[]; sha))
' "$manifest" >/dev/null; then
    echo "Invalid Go release manifest: $manifest" >&2
    exit 1
fi
node_tag=$(jq -r .node_tag "$manifest")
node_sha=$(jq -r .node_sha "$manifest")
revision=$(jq -r .revision "$manifest")
tag=$(scripts/go-release/version.sh "$manifest")
if ! node_ref=$(git ls-remote --exit-code "https://github.com/$node_repo.git" "refs/tags/$node_tag" "refs/tags/$node_tag^{}"); then
    echo "Could not resolve upstream Node tag $node_tag" >&2
    exit 1
fi
resolved=$(awk -v ref="refs/tags/$node_tag" '$2==ref {tag=$1} $2==ref"^{}" {peeled=$1} END {print (peeled?peeled:tag)}' <<< "$node_ref")
if [[ "$resolved" != "$node_sha" ]]; then
    echo "Upstream Node tag $node_tag does not match manifest SHA $node_sha" >&2
    exit 1
fi

dry_run=true
core=${CORE_RUN_ID:-null}
p0=${P0_RUN_ID:-null}
if [[ "$manifest" == .github/go-release.json ]]; then
    dry_run=false
    if [[ ! "$core" =~ ^[0-9]+$ || ! "$p0" =~ ^[0-9]+$ ]]; then
        echo "Release manifest requires Core CI and P0 run IDs" >&2
        exit 1
    fi
    # The P0 job runs the Node build pinned here. Never claim a different baseline.
    if [[ $(sed -n 's/^NODE_TAG=//p' docs/parity/harness/versions.env) != "$node_tag" ||
          $(sed -n 's/^NODE_SHA=//p' docs/parity/harness/versions.env) != "$node_sha" ]]; then
        echo "Release manifest Node tag/SHA does not match the P0 CI pin" >&2
        exit 1
    fi
    if ! committed_manifest=$(git rev-parse "$sha:$manifest") ||
       ! working_manifest=$(git hash-object "$manifest") ||
       [[ "$committed_manifest" != "$working_manifest" ]]; then
        echo "Release manifest does not match the file committed at $sha" >&2
        exit 1
    fi
fi
# Core's PR check exercises the current release metadata against the same
# explicit pin as P0 CI. A newer parity record does not change that CI lane.
if [[ "$dry_run" == false && "${GITHUB_EVENT_NAME:-}" == pull_request && "${GITHUB_WORKFLOW:-}" == "Core CI" ]]; then
    source_pin=docs/parity/harness/versions.env
else
    # Publishing still requires the newest parity record to match the manifest.
    source_pin=$(find docs/parity/harness -maxdepth 1 -name 'versions-v*.env' | sort -V | tail -1)
fi
source_node_tag=$(sed -n 's/^NODE_TAG=//p' "$source_pin")
source_node_sha=$(sed -n 's/^NODE_SHA=//p' "$source_pin")
embed_node_tag=$node_tag
embed_node_sha=$node_sha
if [[ "$node_tag" != "$source_node_tag" || "$node_sha" != "$source_node_sha" ]]; then
    echo "release Node $node_tag/$node_sha differs from source $source_node_tag/$source_node_sha ($source_pin)" >&2
    if [[ "$dry_run" == false ]]; then
        exit 1
    fi
    # A rehearsal may exercise an older fixture, but its binary makes no
    # compatibility claim about this newer source checkout.
    embed_node_tag=
    embed_node_sha=
fi
version=${tag#v}
mkdir "$output"
(cd web && bun install --frozen-lockfile)
make web-build

for arch in amd64 arm64; do
    asset="9router-go-linux-$arch"
    CGO_ENABLED=0 GOOS=linux GOARCH="$arch" GOAMD64=v1 GOARM64=v8.0 go build \
        -mod=readonly -trimpath -buildvcs=false \
        -ldflags="-s -w -X 9router/proxy/internal/updater.CurrentVersion=$version -X 9router/proxy/internal/updater.BuildSHA=$sha -X 9router/proxy/internal/updater.ReleaseTag=$tag -X 9router/proxy/internal/updater.NodeTag=$embed_node_tag -X 9router/proxy/internal/updater.NodeSHA=$embed_node_sha" \
        -o "$output/$asset" ./cmd/9router-go
done

(
    cd "$output"
    sha256sum 9router-go-linux-amd64 9router-go-linux-arm64 > SHA256SUMS
)
jq -S --arg repo "$repo" --arg sha "$sha" --arg v "$version" --arg tag "$tag" \
    --arg node_repo "$node_repo" --argjson dry "$dry_run" --argjson core "$core" --argjson p0 "$p0" \
    --arg amd64 "$(awk '$2=="9router-go-linux-amd64" {print $1}' "$output/SHA256SUMS")" \
    --arg arm64 "$(awk '$2=="9router-go-linux-arm64" {print $1}' "$output/SHA256SUMS")" \
    '{schema: 1, repository: $repo, release_tag: $tag, go_sha: $sha, go_version: $v,
      node_repository: $node_repo, node_tag, node_sha, revision, compatibility, sqlite_keep_from,
      dry_run: $dry, ci: {core: $core, p0: $p0}, assets: {
        "9router-go-linux-amd64": $amd64, "9router-go-linux-arm64": $arm64
      }}' "$manifest" > "$output/provenance.json"
{
    printf '# 9Router Go %s\n\n' "$tag"
    printf -- '- Go build %s at https://github.com/%s/commit/%s\n' "$version" "$repo" "$sha"
    printf -- '- Node reference %s at https://github.com/%s/commit/%s\n' "$node_tag" "$node_repo" "$node_sha"
    if [[ -z "$embed_node_tag" ]]; then printf -- '- Binary Node baseline unavailable for this source\n'; fi
    if [[ "$dry_run" == true ]]; then
        printf -- '- Rehearsal only\n'
    else
        printf -- '- [Core CI](https://github.com/%s/actions/runs/%s) and [P0 parity](https://github.com/%s/actions/runs/%s)\n' "$repo" "$core" "$repo" "$p0"
    fi
    printf '\n## Compatibility\n\n'
    jq -r .compatibility "$manifest"
    printf '\n## Changes\n\n'
    jq -r .notes "$manifest"
} > "$output/release-notes.md"
