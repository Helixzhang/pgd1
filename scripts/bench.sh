#!/usr/bin/env bash
# Latency samples: T1 endpoints (HTTP) and driver cases (JSONL durations).
set -euo pipefail
source "$(dirname "$0")/lib/common.sh"
need_run_id
RES="$STATE/resources.json"
[ -f "$RES" ] || die "missing $RES"
# shellcheck disable=SC1090
source "$STATE/secrets.env"
mkdir -p "$RESULTS"
T1_URL=$(jq -r '.workers.T1.url' "$RES")
OUT="$RESULTS/benchmarks.csv"
echo "when,path,op,n,status,time_total_ms" > "$OUT"
sample() {
  local path=$1 method=$2 data=${3:-}
  local i start end code
  for i in $(seq 1 30); do
    if [ "$method" = GET ]; then
      code=$(curl -s -o /dev/null -w '%{http_code} %{time_total}' -m 20 -H "Authorization: Bearer $T1_TOKEN" "$T1_URL$path")
    else
      code=$(curl -s -o /dev/null -w '%{http_code} %{time_total}' -m 20 -X POST \
        -H "Authorization: Bearer $T1_TOKEN" -H 'content-type: application/json' -d "$data" "$T1_URL$path")
    fi
    printf '%s,%s,%s,%d,%s,%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$path" "$method" "$i" \
      "${code% *}" "$(awk -v t="${code#* }" 'BEGIN{printf "%.1f", t*1000}')" >> "$OUT"
  done
}
sample /healthz GET
sample "/meta" GET
sample "/active?lawyer_id=bench&start_ms=1" GET
sample /book POST '{"id":"bench-1","lawyer_id":"bench","user_id":"bench","start_ms":1,"idem_key":"b1","payload_hash":"p"}'
echo "wrote $OUT (T1 native binding path)"
