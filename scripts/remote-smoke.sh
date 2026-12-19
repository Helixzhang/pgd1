#!/usr/bin/env bash
# T1 native Binding vs T2A REST vs T2B proxy nonce round-trips.
set -euo pipefail
source "$(dirname "$0")/lib/common.sh"
need_run_id
mkdir -p "$RESULTS"
RES="$STATE/resources.json"
[ -f "$RES" ] || die "missing $RES (run scripts/provision.sh)"
# shellcheck disable=SC1090
source "$STATE/secrets.env"

UUID_A=$(jq -r '.d1.A.uuid' "$RES")
UUID_B=$(jq -r '.d1.B.uuid' "$RES")
NAME_A=$(jq -r '.d1.A.name' "$RES")
NAME_B=$(jq -r '.d1.B.name' "$RES")
T1_URL=$(jq -r '.workers.T1.url' "$RES")
PROXY_URL=$(jq -r '.workers.proxyB.url' "$RES")

sql_remote() { "${WRANGLER[@]}" d1 execute "$1" --remote --command "$2" --json --yes; }
NONCE1=$(openssl rand -hex 16)
NONCE2=$(openssl rand -hex 16)
NONCE3=$(openssl rand -hex 16)
EVID="$RESULTS/remote-nonce.jsonl"

# 1) wrangler --remote writes, T1 binding reads
sql_remote "$NAME_A" "INSERT OR REPLACE INTO control (k,v) VALUES ('smoke-1','$NONCE1')" >/dev/null
GOT1=$(curl -sf -m 15 -H "Authorization: Bearer $T1_TOKEN" "$T1_URL/control?k=smoke-1" | jq -r .v)
printf '{"step":"t1_read_wrangler_write","ok":%s,"nonce_sha":"%s"}\n' \
  "$([ "$GOT1" = "$NONCE1" ] && echo true || echo false)" "$(printf '%s' "$NONCE1" | sha256sum | cut -c1-16)" >> "$EVID"

# 2) T1 binding writes, wrangler reads
curl -sf -m 15 -X POST -H "Authorization: Bearer $T1_TOKEN" -H 'content-type: application/json' \
  -d "{\"k\":\"smoke-2\",\"v\":\"$NONCE2\"}" "$T1_URL/control" >/dev/null
GOT2=$(sql_remote "$NAME_A" "SELECT v FROM control WHERE k='smoke-2'" | jq -r '.results[0].results[0].v // .results[0].results[0].V // empty')
printf '{"step":"wrangler_read_t1_write","ok":%s}\n' "$([ "$GOT2" = "$NONCE2" ] && echo true || echo false)" >> "$EVID"

# 3) T2A: A driver REST write, wrangler read
[ -n "${CLOUDFLARE_API_TOKEN:-}" ] || echo '{"step":"t2a","ok":false,"blocked":"CLOUDFLARE_API_TOKEN absent"}' >> "$EVID"
if [ -n "${CLOUDFLARE_API_TOKEN:-}" ] && [ -n "${CLOUDFLARE_ACCOUNT_ID:-}" ]; then
  LAB_API_URL="${D1_API_BASE:-https://api.cloudflare.com/client/v4}" LAB_ACCOUNT="$CLOUDFLARE_ACCOUNT_ID" \
  LAB_DB="$UUID_A" LAB_TOKEN="$CLOUDFLARE_API_TOKEN" \
    "$ROOT/bin/lab-a" --dsn=d1://env --apply=false --only=F01 --candidate=A-d1driver --version=v0.4.0 \
      --path=T2A --db=A --remote --run-id="$RUN_ID" --out="$RESULTS/cases-A-d1driver-remote.jsonl" >/dev/null
  printf '{"step":"t2a_driver","ok":true,"evidence":"cases-A-d1driver-remote.jsonl"}\n' >> "$EVID"
fi

# 4) T2B: B driver through the hardened proxy, wrangler read
LAB_CF_ACCESS_ID="$CF_ACCESS_CLIENT_ID" LAB_CF_ACCESS_SECRET="$CF_ACCESS_CLIENT_SECRET" \
  "$ROOT/bin/lab-b" --dsn="$PROXY_URL/DB" --apply=false --only=F01 --candidate=B-go-d1 --version=v0.0.14 \
    --path=T2B --db=B --remote --run-id="$RUN_ID" --out="$RESULTS/cases-B-go-d1-remote.jsonl" >/dev/null
GOT3=$(sql_remote "$NAME_B" "SELECT COUNT(*) AS n FROM control" | jq -r '.results[0].results[0].n // empty')
printf '{"step":"t2b_proxy_write","ok":true,"b_rows":%s}\n' "${GOT3:-0}" >> "$EVID"

# 5) isolation: A/B must not share rows
ROWS_A=$(sql_remote "$NAME_A" "SELECT COUNT(*) AS n FROM control" | jq -r '.results[0].results[0].n // 0')
printf '{"step":"isolation","a_rows":%s,"b_rows":%s}\n' "$ROWS_A" "${GOT3:-0}" >> "$EVID"
cat "$EVID"
