#!/usr/bin/env bash
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
source "$HERE/${PARITY_NODE_VERSIONS:-versions.env}"
NODE_SRC=$(cd "${NODE_SRC:?set NODE_SRC to a disposable Node checkout}" && pwd)
WORK=$(cd "${PARITY_WORK:?set PARITY_WORK to a scratch directory}" && pwd)
[[ $(node -p 'process.versions.node') == "$NODE_VERSION" && $(npm --version) == "$NPM_VERSION" ]]
[[ $(git -C "$NODE_SRC" rev-parse HEAD) == "$NODE_SHA" ]]
[[ $(git -C "$NODE_SRC" rev-parse "${NODE_TAG}^{commit}") == "$NODE_SHA" ]]
[[ -z $(git -C "$NODE_SRC" status --porcelain --untracked-files=no) ]]
for file in .env .env.local .env.production .env.production.local .npmrc tests/.npmrc; do
  [[ ! -e "$NODE_SRC/$file" ]] || { echo "Unexpected $file in Node checkout" >&2; exit 1; }
done
# Use the tag's committed locks if present. This tag ships neither lock.
for spec in "package-lock.json:${NODE_ROOT_LOCK:-node-root.package-lock.json}" "tests/package-lock.json:node-tests.package-lock.json"; do
  rel=${spec%:*}
  name=${spec#*:}
  if ! git -C "$NODE_SRC" cat-file -e "HEAD:$rel" 2>/dev/null; then
    cp "$HERE/locks/$name" "$NODE_SRC/$rel"
  fi
done
mkdir -p "$WORK/node-build-home" "$WORK/node-build-data"
# Dependency downloads are the only required external access.
export HOME="$WORK/node-build-home" DATA_DIR="$WORK/node-build-data"
export NEXT_TELEMETRY_DISABLED=1
export NEXT_FONT_GOOGLE_MOCKED_RESPONSES="$HERE/fixtures/next-fonts.cjs"
export npm_config_userconfig=/dev/null npm_config_globalconfig="$HOME/empty-global-npmrc"
export npm_config_registry=https://registry.npmjs.org
(cd "$NODE_SRC" && npm ci --no-audit --no-fund)
(cd "$NODE_SRC/tests" && npm ci --no-audit --no-fund)
(cd "$NODE_SRC" && npm run build)
