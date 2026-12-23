#!/usr/bin/env bash
set -euo pipefail

# Go release versions have their own sequence. The Node pin is compatibility
# metadata and must never determine the Go binary's version.
latest=$(git tag --list 'v[0-9]*.[0-9]*.[0-9]*' |
    awk '/^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$/ {print}' |
    sort -V | tail -1)
[[ -n "$latest" ]] || { echo 'No stable Go release tag in checkout; fetch tags before packaging' >&2; exit 1; }
base=${latest#v}
IFS=. read -r major minor patch <<< "$base"
automatic="v$major.$minor.$((patch + 1))"
declared=$(jq -r '.go_version // empty' "$1")
if [[ -z "$declared" ]]; then
    echo "$automatic"
    exit
fi
[[ "$declared" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || {
    echo 'Invalid declared Go SemVer' >&2; exit 1;
}
IFS=. read -r new_major new_minor new_patch <<< "${declared#v}"
if (( new_major < major || (new_major == major && new_minor < minor) ||
      (new_major == major && new_minor == minor && new_patch <= patch) )); then
    echo 'Declared Go version must increase' >&2; exit 1
fi
echo "$declared"
