#!/usr/bin/env bash
# Run this script inside an outbound-loopback-only environment.
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
export GO_SRC NODE_SRC GO_BIN PARITY_WORK GO_SHA
unset CASES
status=0
bash "$HERE/run-all.sh" || status=1
node "$HERE/t006.mjs" --work "$PARITY_WORK" --repo "$NODE_SRC" --go-bin "$GO_BIN" --go-src "$GO_SRC" || status=1
node "$HERE/compare.mjs" --work "$PARITY_WORK" || status=1
mkdir -p "$PARITY_WORK/node-test-home" "$PARITY_WORK/node-test-data"
(
  cd "$NODE_SRC/tests"
  env -i PATH="$PATH" HOME="$PARITY_WORK/node-test-home" DATA_DIR="$PARITY_WORK/node-test-data" \
    ./node_modules/.bin/vitest run unit/key-access.test.js unit/key-access-migration.test.js \
    unit/key-access-handlers.test.js unit/dashboard-guard.test.js \
    --reporter=json --outputFile="$PARITY_WORK/evidence/node-contract.json"
) || status=1
node "$HERE/public-summary.mjs" "$PARITY_WORK" "${PARITY_ARTIFACT:?set PARITY_ARTIFACT to a clean output directory}" || status=1
exit "$status"
