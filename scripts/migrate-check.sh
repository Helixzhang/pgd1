#!/usr/bin/env bash
# F14: copy the real D1 rows into a fresh PostgreSQL database in fixed column
# order, compare table by table, then rerun the business flow on PostgreSQL.
# Usage: scripts/migrate-check.sh [remote|local] [target-db]
set -euo pipefail
source "$(dirname "$0")/lib/common.sh"
need_run_id
RES="$STATE/resources.json"
[ -f "$RES" ] || die "missing $RES"
mkdir -p "$RESULTS"

SRC=${1:-remote}
DBNAME=${2:-pgd1_mig}
DUMP="$RESULTS/d1-dump-$SRC.jsonl"
PG_DSN="host=127.0.0.1 port=55432 user=postgres password=pgd1lab dbname=$DBNAME sslmode=disable"

docker inspect "$PG_CONTAINER" >/dev/null 2>&1 || \
  docker run -d --name "$PG_CONTAINER" -e POSTGRES_PASSWORD=pgd1lab -e POSTGRES_DB=pgd1 \
    -p 127.0.0.1:55432:5432 postgres:16-alpine >/dev/null
docker exec "$PG_CONTAINER" pg_isready -U postgres >/dev/null

# 1) produce business rows on the source, then export them
if [ "$SRC" = remote ]; then
  UUID_A=$(jq -r '.d1.A.uuid' "$RES")
  LAB_API_URL="${D1_API_BASE:-https://api.cloudflare.com/client/v4}" LAB_ACCOUNT="$CLOUDFLARE_ACCOUNT_ID" \
  LAB_DB="$UUID_A" LAB_TOKEN="$CLOUDFLARE_API_TOKEN" \
    "$ROOT/bin/lab-a" --dsn=d1://env --schema="$ROOT/migrations/d1.sql" --only=F09 \
      --candidate=A-d1driver --db=A --path=T2A --remote --run-id="$RUN_ID" \
      --out="$RESULTS/cases-A-remote-f09.jsonl"
  LAB_API_URL="${D1_API_BASE:-https://api.cloudflare.com/client/v4}" LAB_ACCOUNT="$CLOUDFLARE_ACCOUNT_ID" \
  LAB_DB="$UUID_A" LAB_TOKEN="$CLOUDFLARE_API_TOKEN" \
    "$ROOT/bin/lab-a" --dsn=d1://env --apply=false --candidate=A-d1driver --db=A --run-id="$RUN_ID" \
      --dump="$DUMP"
else
  "$ROOT/bin/lab" --dialect=sqlite --dsn="$STATE/local-d1.db" --schema="$ROOT/migrations/d1.sql" \
    --only=F09 --candidate=baseline-sqlite --db=local --run-id="$RUN_ID" \
    --out="$RESULTS/cases-local-sqlite-f09.jsonl"
  "$ROOT/bin/lab" --dialect=sqlite --dsn="$STATE/local-d1.db" --candidate=baseline-sqlite --db=local \
    --run-id="$RUN_ID" --dump="$DUMP"
fi

# 2) import into an empty PostgreSQL database
docker exec "$PG_CONTAINER" psql -U postgres -q -c "DROP DATABASE IF EXISTS $DBNAME" \
  -c "CREATE DATABASE $DBNAME" >/dev/null
go_run go run -C "$ROOT/harness" ./cmd/lab --dialect=pg --dsn="$PG_DSN" --schema="$ROOT/migrations/pg.sql" \
  --load="$DUMP" --candidate=migrate --db=pg --run-id="$RUN_ID"

# 3) compare row sets, fixed column order
for t in control lawyers appointments; do
  case "$t" in
    control) cols="k,v" ;;
    lawyers) cols="id,name,firm_id,enabled" ;;
    appointments) cols="id,lawyer_id,user_id,start_ms,status,idem_key,payload_hash" ;;
  esac
  jq -r --arg t "$t" 'select(.Table==$t) | .Values | @csv' "$DUMP" > "/tmp/f14-src-$t.csv"
  docker exec "$PG_CONTAINER" psql -U postgres -d "$DBNAME" --csv -t -c "SELECT $cols FROM $t" \
    > "/tmp/f14-dst-$t.csv"
  python3 - "$t" "/tmp/f14-src-$t.csv" "/tmp/f14-dst-$t.csv" <<'PY'
import csv, sys
t, src, dst = sys.argv[1], sys.argv[2], sys.argv[3]
a = sorted(tuple(x.strip('\'"') for x in r) for r in csv.reader(open(src)))
b = sorted(tuple(x.strip('\'"') for x in r) for r in csv.reader(open(dst)))
ok = a == b
print(f"  {t:13} rows src={len(a):3d} dst={len(b):3d} equal={ok}")
if not ok:
    for x in sorted(set(a) - set(b))[:3]:
        print("    only source:", x)
    for x in sorted(set(b) - set(a))[:3]:
        print("    only target:", x)
    sys.exit(1)
PY
done

# 4) rerun the business suite on PostgreSQL
go_run go run -C "$ROOT/harness" ./cmd/lab --dialect=pg --dsn="$PG_DSN" --schema="$ROOT/migrations/pg.sql" \
  --only=F09 --candidate=pg-after-migration --db=pg --path=P --run-id="$RUN_ID" \
  --out="$RESULTS/cases-pg-after-migration.jsonl"

echo "F14 complete: $DUMP"
