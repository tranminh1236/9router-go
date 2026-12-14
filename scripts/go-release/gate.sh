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
if ! git cat-file -e "$sha:$manifest" 2>/dev/null; then
    echo "No release declaration at $sha"
    exit
fi
if git diff --quiet "$sha^1" "$sha" -- "$manifest"; then
    echo "No release declaration change at $sha"
    exit
fi

pr=$(gh api --paginate --slurp "repos/$repo/commits/$sha/pulls?per_page=100" |
    jq -er --arg sha "$sha" --arg repo "$repo" '
      add | map(select(.merge_commit_sha == $sha and .merged_at != null
        and .base.ref == "main" and .base.repo.full_name == $repo))
      | select(length == 1) | .[0].number')
gh api --paginate --slurp "repos/$repo/pulls/$pr/files?per_page=100" |
    jq -e --arg manifest "$manifest" 'add | any(.filename == $manifest and (.status == "added" or .status == "modified"))' >/dev/null

successful_run() {
    gh api "repos/$repo/actions/workflows/$1/runs?event=push&branch=main&head_sha=$sha&per_page=1" |
        jq -r --arg sha "$sha" --arg repo "$repo" '
          .workflow_runs[0] | select(.head_sha == $sha and .head_branch == "main"
            and .event == "push" and .head_repository.full_name == $repo
            and .status == "completed" and .conclusion == "success") | .id // empty'
}

# Either completion can arrive first. The later successful completion opens the gate.
core=$(successful_run ci.yml)
p0=$(successful_run p0-parity.yml)
if [[ -z "$core" ]]; then
    echo "Waiting for successful Core CI on $sha"
    exit
fi
if [[ -z "$p0" ]]; then
    echo "Waiting for successful P0 parity on $sha"
    exit
fi
printf 'sha=%s\ncore=%s\np0=%s\n' "$sha" "$core" "$p0" >> "$GITHUB_OUTPUT"
echo "Release PR #$pr, Go $sha, Core CI $core, P0 parity $p0"
