#!/usr/bin/env bash
set -Eeuo pipefail

repo=${1:-"$HOME/.local/share/9router-go-source"}
expected=https://github.com/tranminh1236/9router-go.git
lock=${2:-"$HOME/.local/state/9router-go-source-sync.lock"}
mkdir -p "$(dirname "$lock")"
exec 9>"$lock"
if ! flock -n 9; then
  echo "$(date -Is) ERROR sync already running" >&2
  exit 1
fi
trap 'echo "$(date -Is) ERROR sync failed at line $LINENO (exit $?)" >&2' ERR

if [[ ! -d "$repo/.git" ]]; then
  echo "$(date -Is) ERROR checkout missing: $repo" >&2
  exit 1
fi
cd "$repo"
if [[ $(git remote get-url origin) != "$expected" ]]; then
  echo "$(date -Is) ERROR unexpected origin" >&2
  exit 1
fi
if [[ $(git symbolic-ref --quiet --short HEAD) != main ]]; then
  echo "$(date -Is) ERROR checkout is not on main" >&2
  exit 1
fi
if [[ -n $(git status --porcelain --untracked-files=all) ]]; then
  echo "$(date -Is) ERROR working tree is dirty" >&2
  exit 1
fi

git fetch --no-prune origin main 'refs/tags/*:refs/tags/*'
before=$(git rev-parse HEAD)
target=$(git rev-parse refs/remotes/origin/main)
if ! git merge-base --is-ancestor "$before" "$target"; then
  echo "$(date -Is) ERROR local main diverged from origin/main" >&2
  exit 1
fi
git merge --ff-only "$target" >/dev/null
after=$(git rev-parse HEAD)
tags=$(git tag --points-at "$after" | paste -sd, -)
echo "$(date -Is) source=$expected main=$after previous=$before head_tags=${tags:-none} tag_count=$(git tag --list | wc -l | tr -d ' ')"
