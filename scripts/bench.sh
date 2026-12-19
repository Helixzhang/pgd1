#!/usr/bin/env bash
# Latency samples on the real deployment, from this host, warm path.
# Each measurement is an HTTP round-trip on the same transport that the
# corresponding Go path uses; DB work is a single indexed row lookup.
set -euo pipefail
source "$(dirname "$0")/lib/common.sh"
need_run_id
RES="$STATE/resources.json"
[ -f "$RES" ] || die "missing $RES (run scripts/provision.sh)"
# shellcheck disable=SC1090
source "$STATE/secrets.env"
mkdir -p "$RESULTS"

T1_URL=$(jq -r '.workers.T1.url' "$RES")
NAME_A=$(jq -r '.d1.A.name' "$RES")
OUT="$RESULTS/benchmarks.csv"
SAMPLES=${SAMPLES:-30}
echo "when,path,op,n,http,ms" > "$OUT"

now() { date -u +%Y-%m-%dT%H:%M:%SZ; }

# warm the worker
curl -s -o /dev/null -m 10 "$T1_URL/healthz" || true

# seed one row that /active will look up
"${WRANGLER[@]}" d1 execute "$NAME_A" --remote --yes >/dev/null 2>&1 <<'SQL' || true
INSERT OR REPLACE INTO lawyers (id,name,firm_id,enabled) VALUES ('bench','bench','F',1);
DELETE FROM appointments WHERE lawyer_id='bench';
INSERT INTO appointments (id,lawyer_id,user_id,start_ms,status,idem_key,payload_hash)
VALUES ('bench-1','bench','bench',1800000000000,'confirmed','bench-k','p');
SQL

sample() {
  local path=$1 op=$2; shift 2
  local i code ms
  for i in $(seq 1 "$SAMPLES"); do
    code=$(curl -s -o /dev/null -w '%{http_code} %{time_total}' -m 25 "$@" 2>/dev/null || echo "000 0")
    ms=$(awk -v t="${code#* }" 'BEGIN{printf "%.1f", t*1000}')
    printf '%s,%s,%s,%d,%s,%s\n' "$(now)" "$path" "$op" "$i" "${code% *}" "$ms" >> "$OUT"
  done
}

sample T1 healthz -H "Authorization: Bearer $T1_TOKEN" "$T1_URL/healthz"
sample T1 active_db -H "Authorization: Bearer $T1_TOKEN" "$T1_URL/active?lawyer_id=bench&start_ms=1800000000000"
sample T1 control_get -H "Authorization: Bearer $T1_TOKEN" "$T1_URL/control?k=bench-missing"

RAW="https://api.cloudflare.com/client/v4/accounts/$CLOUDFLARE_ACCOUNT_ID/d1/database/$(jq -r '.d1.A.uuid' "$RES")/raw"
sample T2A raw_select1 -X POST -H "Authorization: Bearer $CLOUDFLARE_API_TOKEN" -H 'content-type: application/json' \
  -d '{"sql":"SELECT 1 AS one"}' "$RAW"
sample T2A raw_indexed -X POST -H "Authorization: Bearer $CLOUDFLARE_API_TOKEN" -H 'content-type: application/json' \
  -d "{\"sql\":\"SELECT COUNT(*) AS n FROM appointments WHERE lawyer_id=? AND start_ms=? AND status IN ('pending','confirmed')\",\"params\":[\"bench\",1800000000000]}" "$RAW"

python3 - "$OUT" <<'PY'
import csv, statistics, sys
rows = list(csv.DictReader(open(sys.argv[1])))
groups = {}
for r in rows:
    groups.setdefault((r["path"], r["op"]), []).append(r)
print(f"{'path':6} {'op':14} {'n':>3} {'ok':>4} {'p50':>8} {'p95':>8} {'max':>8}")
for (path, op), rs in groups.items():
    ms = sorted(float(r["ms"]) for r in rs)
    ok = sum(1 for r in rs if r["http"] == "200")
    n = len(ms)
    def p(q): return ms[min(n - 1, int(round(q * (n - 1))))]
    print(f"{path:6} {op:14} {n:3d} {ok:4d} {statistics.median(ms):8.1f} {p(.95):8.1f} {max(ms):8.1f}")
PY
