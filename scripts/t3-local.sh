#!/usr/bin/env bash
# T3-local: a real Docker container talking HTTP to a local Worker that holds the
# D1 binding. Mirrors the Containers topology, but nothing is hosted by Cloudflare.
set -euo pipefail
source "$(dirname "$0")/lib/common.sh"
need_run_id
mkdir -p "$RESULTS" worker/t3-local
PERSIST="$ROOT/worker/t3-gateway/.wrangler"
IMAGE="pgd1-t3-app:local"
CT=pgd1-t3-app
APP_TOKEN=local-container-token
GW_PORT=8788
# wrangler binds loopback by default; the container reaches the host through the
# docker bridge gateway, so the gateway must listen there.
GW_IP=$(docker network inspect bridge -f '{{(index .IPAM.Config 0).Gateway}}' 2>/dev/null || echo 127.0.0.1)
GW_BASE="http://$GW_IP:$GW_PORT"
CT_PORT=$(python3 - <<'PY'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
PY
)
OUT="$RESULTS/t3-local.jsonl"
: > "$OUT"

wait_http() {
  local url=$1 code
  for _ in $(seq 1 60); do
    code=$(curl -s -o /dev/null -w '%{http_code}' -m 1 "$url" 2>/dev/null || true)
    [ -n "$code" ] && [ "$code" != "000" ] && return 0
    sleep 1
  done
  return 1
}

cleanup() {
  docker rm -f "$CT" >/dev/null 2>&1 || true
  [ -n "${GW_PID:-}" ] && kill "$GW_PID" 2>/dev/null || true
}
trap cleanup EXIT

echo "== build image"
docker build -q -t "$IMAGE" "$ROOT/worker/t3-container" >/dev/null

echo "== start gateway worker"
"${WRANGLER[@]}" dev -c "$ROOT/worker/t3-gateway/wrangler.jsonc" --port "$GW_PORT" --ip "$GW_IP" \
  --persist-to "$PERSIST" >"$STATE/t3-gateway.log" 2>&1 &
GW_PID=$!
wait_http "$GW_BASE/query"

echo "== apply schema to the local D1 used by the gateway"
"${WRANGLER[@]}" d1 execute pgd1lab --local --file "$ROOT/migrations/d1.sql" \
  -c "$ROOT/worker/t3-gateway/wrangler.jsonc" --persist-to "$PERSIST" --yes >/dev/null 2>&1
"${WRANGLER[@]}" d1 execute pgd1lab --local --yes -c "$ROOT/worker/t3-gateway/wrangler.jsonc" \
  --persist-to "$PERSIST" --command "DELETE FROM appointments; DELETE FROM lawyers;" >/dev/null 2>&1

echo "== start container"
docker run -d --name "$CT" --add-host d1.internal:host-gateway \
  -e D1_URL="http://d1.internal:$GW_PORT" -e APP_TOKEN="$APP_TOKEN" \
  -p "127.0.0.1:$CT_PORT:8080" "$IMAGE" >/dev/null
wait_http "http://127.0.0.1:$CT_PORT/healthz"

echo "== functional check"
GATEWAY_URL="$GW_BASE" python3 "$ROOT/worker/t3-local/check.py" "http://127.0.0.1:$CT_PORT" "$OUT"

echo "== restart the container (manual, not platform sleep)"
BOOT_BEFORE=$(curl -s "http://127.0.0.1:$CT_PORT/healthz" | jq -r .boot_id)
docker restart "$CT" >/dev/null
wait_http "http://127.0.0.1:$CT_PORT/healthz"
BOOT_AFTER=$(curl -s "http://127.0.0.1:$CT_PORT/healthz" | jq -r .boot_id)
ROWS=$(curl -s "http://127.0.0.1:$CT_PORT/slots?lawyer_id=L1&start_ms=1800001800000" | jq -r .active)
jq -cn --arg b1 "$BOOT_BEFORE" --arg b2 "$BOOT_AFTER" --argjson rows "$ROWS" \
  '{case:"F15n_restart", status:(if $b1 != $b2 and $rows == 1 then "PASS" else "FAIL" end), boot_before:$b1, boot_after:$b2, active_after:$rows}' >> "$OUT"
tail -1 "$OUT"

echo "== egress: the container must not reach the public internet unproxied"
curl -s "http://127.0.0.1:$CT_PORT/egress" | jq -c '{case:"F15o_egress_probe", status:"INFO"}' >/dev/null
curl -s "http://127.0.0.1:$CT_PORT/egress" | jq -c '{reachable, error, status:"INFO", case:"F15o_egress"}' >> "$OUT"

echo "T3-local done: $OUT"
