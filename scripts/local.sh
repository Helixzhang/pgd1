#!/usr/bin/env bash
# Local baseline: PostgreSQL + workerd D1 (real SQLite engine) through A and B.
# Needs docker and node, no cloud credentials. Every host-specific value is an
# env override; nothing here points at one machine's proxy or interpreter.
set -euo pipefail
source "$(dirname "$0")/lib/common.sh"
unset PGD1_FAULT_PROXY
mkdir -p "$RESULTS" "$ROOT/bin"
ensure_pg

LAB_LOCAL_PORT=${LAB_LOCAL_PORT:-8787}
LAB_API_URL=${LAB_API_URL:-http://127.0.0.1:$LAB_LOCAL_PORT}
LAB_ACCOUNT=${LAB_ACCOUNT:-local}
LAB_DB=${LAB_DB:-labdb}
LAB_TOKEN=${LAB_TOKEN:-local-dev-token}
export LAB_API_URL LAB_ACCOUNT LAB_DB LAB_TOKEN

if ! curl -sf -m 2 "$LAB_API_URL/healthz" >/dev/null; then
  "${WRANGLER[@]}" dev -c "$ROOT/worker/lab-d1/wrangler.jsonc" --port "$LAB_LOCAL_PORT" --ip 127.0.0.1 \
    --persist-to "$ROOT/worker/lab-d1/.wrangler" >"$STATE/wrangler-local.log" 2>&1 &
  WRANGLER_PID=$!
  trap 'kill $WRANGLER_PID 2>/dev/null || true' EXIT
  ready=0
  for _ in $(seq 1 60); do
    if curl -sf -m 1 "$LAB_API_URL/healthz" >/dev/null; then ready=1; break; fi
    sleep 1
  done
  [ "$ready" -eq 1 ] || die "wrangler dev did not answer on $LAB_API_URL, see $STATE/wrangler-local.log"
fi

go_run go build -C "$ROOT/harness" -o "$ROOT/bin/lab" ./cmd/lab
go_run go build -C "$ROOT/adapters/lab-a" -o "$ROOT/bin/lab-a" .
go_run go build -C "$ROOT/adapters/lab-b" -o "$ROOT/bin/lab-b" .

# The CLI exits 1 whenever a run records a FAIL, and D1 has expected FAILs
# (F05, TX1, TX2). Success here means "evidence written", so assert on the file
# and let scripts/ci-assert.sh judge the statuses.
run_suite() {
  local label=$1 out=$2
  shift 2
  local rc=0
  "$@" --out="$out" || rc=$?
  [ -f "$out" ] || die "$label produced no evidence (exit $rc)"
  case "$rc" in
    0) ;;
    1) echo "note: $label recorded expected failures" ;;
    *) die "$label failed with exit $rc" ;;
  esac
}

echo "run_id=$RUN_ID -> $RESULTS"
run_suite baseline-pg "$RESULTS/cases-baseline-pg.jsonl" \
  "$ROOT/bin/lab" --dialect=pg --dsn="$PG_DSN" --schema="$ROOT/migrations/pg.sql" \
  --candidate=baseline-pg --path=T0 --db=pg --run-id="$RUN_ID" --timeout=5m

run_suite A-d1driver "$RESULTS/cases-A-d1driver-local.jsonl" \
  "$ROOT/bin/lab-a" --dsn=d1://env --schema="$ROOT/migrations/d1.sql" \
  --candidate=A-d1driver --version=v0.4.0 --path=L1-local --db=A --run-id="$RUN_ID" --timeout=5m

run_suite B-go-d1 "$RESULTS/cases-B-go-d1-local.jsonl" \
  "$ROOT/bin/lab-b" --dsn="$LAB_API_URL/DB2" --schema="$ROOT/migrations/d1.sql" \
  --candidate=B-go-d1 --version=v0.0.14 --path=L1-local --db=B --run-id="$RUN_ID" --timeout=5m

echo "local runs written to $RESULTS"
