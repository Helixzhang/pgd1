#!/usr/bin/env bash
# Local baseline: PostgreSQL + workerd D1 (real SQLite engine) through A and B.
set -euo pipefail
source "$(dirname "$0")/lib/common.sh"
need_run_id
unset PGD1_FAULT_PROXY
mkdir -p "$RESULTS" "$ROOT/bin"

docker inspect "$PG_CONTAINER" >/dev/null 2>&1 || \
  docker run -d --name "$PG_CONTAINER" -e POSTGRES_PASSWORD=pgd1lab -e POSTGRES_DB=pgd1 \
    -p 127.0.0.1:55432:5432 postgres:16-alpine >/dev/null
docker exec "$PG_CONTAINER" pg_isready -U postgres >/dev/null

if ! curl -sf -m 2 http://127.0.0.1:8787/healthz >/dev/null; then
  "${WRANGLER[@]}" dev -c "$ROOT/worker/lab-d1/wrangler.jsonc" --port 8787 --ip 127.0.0.1 \
    --persist-to "$ROOT/worker/lab-d1/.wrangler" >"$STATE/wrangler-local.log" 2>&1 &
  WRANGLER_PID=$!
  trap 'kill $WRANGLER_PID 2>/dev/null || true' EXIT
  for _ in $(seq 1 60); do
    curl -sf -m 1 http://127.0.0.1:8787/healthz >/dev/null && break
    sleep 1
  done
fi

go_run go build -C "$ROOT/harness" -o "$ROOT/bin/lab" ./cmd/lab
go_run go build -C "$ROOT/adapters/lab-a" -o "$ROOT/bin/lab-a" .
go_run go build -C "$ROOT/adapters/lab-b" -o "$ROOT/bin/lab-b" .

"$ROOT/bin/lab" --dialect=pg --dsn="$PG_DSN" --schema="$ROOT/migrations/pg.sql" \
  --candidate=baseline-pg --path=T0 --db=pg --run-id="$RUN_ID" \
  --out="$RESULTS/cases-baseline-pg.jsonl" --timeout=5m

LAB_API_URL=http://127.0.0.1:8787 LAB_ACCOUNT=local LAB_DB=labdb LAB_TOKEN=localtoken \
  "$ROOT/bin/lab-a" --dsn=d1://env --schema="$ROOT/migrations/d1.sql" \
  --candidate=A-d1driver --version=v0.4.0 --path=L1-local --db=A --run-id="$RUN_ID" \
  --out="$RESULTS/cases-A-d1driver-local.jsonl" --timeout=5m

"$ROOT/bin/lab-b" --dsn=http://127.0.0.1:8787/DB2 --schema="$ROOT/migrations/d1.sql" \
  --candidate=B-go-d1 --version=v0.0.14 --path=L1-local --db=B --run-id="$RUN_ID" \
  --out="$RESULTS/cases-B-go-d1-local.jsonl" --timeout=5m

echo "local runs written to $RESULTS"
