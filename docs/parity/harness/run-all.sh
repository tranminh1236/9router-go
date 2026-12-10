#!/usr/bin/env bash
# Start only disposable Node, Go and mock processes against fresh fixture copies.
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
source "$HERE/${PARITY_NODE_VERSIONS:-versions.env}"
GO_SRC=$(cd "${GO_SRC:-$HERE/../../..}" && pwd)
NODE_SRC=$(cd "${NODE_SRC:?set NODE_SRC to the pinned Node checkout}" && pwd)
WORK=$(cd "${PARITY_WORK:?set PARITY_WORK to a new scratch directory}" && pwd)
GO_BIN=${GO_BIN:-$WORK/9router-go}
GO_SHA=${GO_SHA:?set GO_SHA to the full expected revision}
NODE_PORT=${NODE_PORT:-20228}
GO_PORT=${GO_PORT:-20230}
MOCK_PORT=${MOCK_PORT:-20999}
PASSWORD=parity-pass
CASES=${CASES:-"T-001 T-002 T-003 T-004 T-004b T-004c T-004d T-004e T-004f T-004g T-004h T-005 T-007"}
[[ $(git -C "$NODE_SRC" rev-parse HEAD) == "$NODE_SHA" && -f "$NODE_SRC/.next/BUILD_ID" ]] || {
  echo "Build the pinned Node checkout ($NODE_SHA) before running parity." >&2
  exit 1
}
for env_file in .env .env.local .env.production .env.production.local; do
  if [[ -e "$NODE_SRC/$env_file" ]]; then
    echo "Use a disposable Node checkout without $env_file." >&2
    exit 1
  fi
done
[[ -x "$GO_BIN" && ! -e "$WORK/evidence" && ! -e "$WORK/data" && ! -e "$WORK/home" ]] || {
  echo "Use a built Go binary and a fresh PARITY_WORK directory." >&2
  exit 1
}
for port in "$NODE_PORT" "$GO_PORT" "$MOCK_PORT"; do
  if lsof -tiTCP:"$port" -sTCP:LISTEN >/dev/null 2>&1; then
    echo "Port $port is already in use." >&2
    exit 1
  fi
done
node "$HERE/provenance.mjs" "$GO_SRC" "$GO_BIN" "$GO_SHA" "$NODE_SRC"
mkdir -p "$WORK"/{fixtures,data,evidence,home}
node "$HERE/fixtures/build-db.mjs" --node-src "$NODE_SRC" --out "$WORK/fixtures/fixture.sqlite" \
  --mock-base "http://127.0.0.1:$MOCK_PORT/v1" --mock-claude-base "http://127.0.0.1:$MOCK_PORT"
node "$HERE/provenance.mjs" "$GO_SRC" "$GO_BIN" "$GO_SHA" "$NODE_SRC" "$WORK"
gateway= mock=
stop_all() {
  if [[ -n "$gateway" ]]; then kill "$gateway" 2>/dev/null || true; wait "$gateway" 2>/dev/null || true; fi
  if [[ -n "$mock" ]]; then kill "$mock" 2>/dev/null || true; wait "$mock" 2>/dev/null || true; fi
  gateway= mock=
}
trap stop_all EXIT
wait_health() {
  local i
  for i in $(seq 1 60); do
    if curl --noproxy "*" -fsS -o /dev/null "$1" 2>/dev/null; then return 0; fi
    kill -0 "$2" 2>/dev/null || return 1
    sleep 0.25
  done
  return 1
}
status=0
for case_id in $CASES; do
  for target in node go; do
    echo "[parity] $case_id -> $target"
    env -i PATH="$PATH" HOME="$WORK/home" MOCK_PORT="$MOCK_PORT" node "$HERE/mock-upstream.mjs" >"$WORK/evidence/$case_id.$target.mock.log" 2>&1 &
    mock=$!
    wait_health "http://127.0.0.1:$MOCK_PORT/_ctl/health" "$mock"
    data=$(mktemp -d "$WORK/data/$case_id.$target.XXXXXX")
    mkdir "$data/db"
    cp "$WORK/fixtures/fixture.sqlite" "$data/db/data.sqlite"
    if [[ "$case_id" == T-007 ]]; then
      node "$HERE/fixtures/add-ollama.mjs" "$data/db/data.sqlite" "http://127.0.0.1:$MOCK_PORT"
    fi
    if [[ "$target" == node ]]; then
      port=$NODE_PORT sha=$NODE_SHA cwd=$NODE_SRC
      command=(node custom-server.js --port "$port" --hostname 127.0.0.1)
    else
      port=$GO_PORT sha=$GO_SHA cwd=$data
      command=("$GO_BIN" serve)
    fi
    (cd "$cwd" && exec env -i PATH="$PATH" HOME="$WORK/home" HOSTNAME=127.0.0.1 HOST=127.0.0.1 \
      DATA_DIR="$data" INITIAL_PASSWORD="$PASSWORD" AUTO_UPDATE=false PORT="$port" "${command[@]}") \
      >"$WORK/evidence/$case_id.$target.log" 2>&1 &
    gateway=$!
    wait_health "http://127.0.0.1:$port/api/health" "$gateway"
    node "$HERE/run.mjs" --target "$target" --base "http://127.0.0.1:$port" --mock "http://127.0.0.1:$MOCK_PORT" \
      --manifest "$WORK/fixtures/fixture.sqlite.manifest.json" --sha "$sha" --password "$PASSWORD" \
      --provenance "$WORK/evidence/provenance.json" --cases "$case_id" --out "$WORK/evidence/$case_id.$target.json" || status=1
    stop_all
  done
done
echo "[parity] evidence written under $WORK/evidence"
exit "$status"
