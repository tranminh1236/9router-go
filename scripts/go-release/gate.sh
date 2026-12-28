#!/usr/bin/env bash
set -euo pipefail

repo=tranminh1236/9router-go
manifest=.github/go-release.json
[[ "$GITHUB_REPOSITORY" == "$repo" && "$GITHUB_REF" == refs/heads/main ]]
if [[ "$GITHUB_EVENT_NAME" == workflow_dispatch ]]; then
    printf 'sha=%s\n' "$(git rev-parse HEAD)" >> "$GITHUB_OUTPUT"
    exit
fi

[[ "$GITHUB_EVENT_NAME" == workflow_run ]]
sha=$(jq -er --arg repo "$repo" '
    .workflow_run | select(.event == "push" and .head_branch == "main"
      and .head_repository.full_name == $repo and .conclusion == "success")
    | .head_sha | select(test("^[0-9a-f]{40}$"))' "$GITHUB_EVENT_PATH")
git merge-base --is-ancestor "$sha" HEAD
[[ "$sha" == "$(git rev-parse HEAD)" ]] || { echo "Only the current main tip may release"; exit; }
if gh api --paginate --slurp "repos/$repo/releases?per_page=100" |
    jq -e --arg sha "$sha" 'add | any(.[]; .draft == false and .target_commitish == $sha)' >/dev/null; then
    echo "A published release already targets $sha"
    exit
fi

pr=$(gh api --paginate --slurp "repos/$repo/commits/$sha/pulls?per_page=100" |
    jq -er --arg sha "$sha" --arg repo "$repo" '
      add | map(select(.merge_commit_sha == $sha and .merged_at != null
        and .base.ref == "main" and .base.repo.full_name == $repo))
      | select(length == 1) | .[0].number')

successful_run() {
    gh api "repos/$repo/actions/workflows/$1/runs?event=push&branch=main&head_sha=$sha&per_page=1" |
        jq -r --arg sha "$sha" --arg repo "$repo" '
          .workflow_runs[0] | select(.head_sha == $sha and .head_branch == "main"
            and .event == "push" and .head_repository.full_name == $repo
            and .status == "completed" and .conclusion == "success"
            and (.id | type == "number" and . > 0 and . == floor)
            and (.updated_at | type == "string" and test("^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$")))
          | [.id, .updated_at] | @tsv'
}

core_run=$(successful_run ci.yml)
p0_run=$(successful_run p0-parity.yml)
if [[ -z "$core_run" ]]; then
    echo "Waiting for successful Core CI on $sha"
    exit
fi
if [[ -z "$p0_run" ]]; then
    echo "Waiting for successful P0 parity on $sha"
    exit
fi
IFS=$'\t' read -r core core_updated <<< "$core_run"
IFS=$'\t' read -r p0 p0_updated <<< "$p0_run"
event_run=$(jq -er '.workflow_run.id | select(type == "number" and . > 0 and . == floor)' "$GITHUB_EVENT_PATH")
# Both completions trigger this workflow. Elect the later completion so only
# one builds and publishes, regardless of which workflow finishes first.
selected=$p0
if [[ "$core_updated" > "$p0_updated" ||
      ( "$core_updated" == "$p0_updated" && "$core" -gt "$p0" ) ]]; then
    selected=$core
fi
if [[ "$event_run" != "$selected" ]]; then
    echo "Release election selected run $selected; skipping trigger $event_run"
    exit
fi
printf 'sha=%s\ncore=%s\np0=%s\n' "$sha" "$core" "$p0" >> "$GITHUB_OUTPUT"
echo "Release PR #$pr, Go $sha, Core CI $core, P0 parity $p0"
