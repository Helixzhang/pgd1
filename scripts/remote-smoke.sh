#!/usr/bin/env bash
# Cross-path proof on real D1: each write goes through one path, each read
# through an independent one (wrangler --remote, a driver dump, or the other
# transport). Requires state/resources.json from scripts/provision.sh.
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
EVID="$RESULTS/remote-nonce.jsonl"
: > "$EVID"

# wrangler --remote --json returns [{results:[{results:[row...]}]}]
sql_json() { "${WRANGLER[@]}" d1 execute "$1" --remote --command "$2" --json --yes 2>/dev/null; }
sql_cell() { sql_json "$1" "$2" | jq -r --arg f "$3" '(if type=="array" then .[0] else . end) | .results[0] | .[$f]'; }
record() { printf '%s\n' "$1" >> "$EVID"; }
sha() { printf '%s' "$1" | sha256sum | cut -c1-16; }

NONCE1=$(openssl rand -hex 16)
NONCE2=$(openssl rand -hex 16)

# 1) wrangler writes A; the T1 worker reads it through the native env.DB binding.
sql_json "$NAME_A" "INSERT OR REPLACE INTO control (k,v) VALUES ('nonce-wr-t1','$NONCE1')" >/dev/null
GOT1=$(curl -sf -m 20 -H "Authorization: Bearer $T1_TOKEN" "$T1_URL/control?k=nonce-wr-t1" | jq -r .v)
record "$(jq -cn --argjson ok "$([ "$GOT1" = "$NONCE1" ] && echo true || echo false)" \
  --arg sha "$(sha "$NONCE1")" '{step:"wrangler_write_t1_read",path:"T1",db:"A",ok:$ok,nonce_sha:$sha}')"

# 2) T1 writes A; wrangler reads it.
curl -sf -m 20 -X POST -H "Authorization: Bearer $T1_TOKEN" -H 'content-type: application/json' \
  -d "{\"k\":\"nonce-t1-wr\",\"v\":\"$NONCE2\"}" "$T1_URL/control" >/dev/null
GOT2=$(sql_cell "$NAME_A" "SELECT v FROM control WHERE k='nonce-t1-wr'" v)
record "$(jq -cn --argjson ok "$([ "$GOT2" = "$NONCE2" ] && echo true || echo false)" \
  --arg sha "$(sha "$NONCE2")" '{step:"t1_write_wrangler_read",path:"T1",db:"A",ok:$ok,nonce_sha:$sha}')"

# 3) T2A: the Go REST driver writes A (F01); wrangler reads the same row.
API="${D1_API_BASE:-https://api.cloudflare.com/client/v4}"
LAB_API_URL="$API" LAB_ACCOUNT="$CLOUDFLARE_ACCOUNT_ID" LAB_DB="$UUID_A" LAB_TOKEN="$CLOUDFLARE_API_TOKEN" \
  "$ROOT/bin/lab-a" --dsn=d1://env --schema="$ROOT/migrations/d1.sql" --only=F01 \
    --candidate=A-d1driver --version=v0.4.0 --path=T2A --db=A --remote --run-id="$RUN_ID" \
    --out="$RESULTS/cases-A-d1driver-remote.jsonl" >/dev/null
LAB_API_URL="$API" LAB_ACCOUNT="$CLOUDFLARE_ACCOUNT_ID" LAB_DB="$UUID_A" LAB_TOKEN="$CLOUDFLARE_API_TOKEN" \
  "$ROOT/bin/lab-a" --dsn=d1://env --apply=false --candidate=A-d1driver --db=A --run-id="$RUN_ID" \
    --dump="$RESULTS/nonce-a.jsonl" >/dev/null
K3=$(jq -r 'select(.Table=="control" and (.Values[0]|startswith("nonce-"))) | .Values[0]' "$RESULTS/nonce-a.jsonl" | tail -1)
V3=$(jq -r --arg k "$K3" 'select(.Table=="control" and .Values[0]==$k) | .Values[1]' "$RESULTS/nonce-a.jsonl")
GOT3=$(sql_cell "$NAME_A" "SELECT v FROM control WHERE k='$K3'" v)
record "$(jq -cn --argjson ok "$([ -n "$V3" ] && [ "$GOT3" = "$V3" ] && echo true || echo false)" \
  --arg sha "$(sha "$V3")" '{step:"t2a_driver_write_wrangler_read",path:"T2A",db:"A",ok:$ok,nonce_sha:$sha}')"

# 4) T2B: go-d1 writes B through the hardened proxy; wrangler reads it.
LAB_CF_ACCESS_ID="$CF_ACCESS_CLIENT_ID" LAB_CF_ACCESS_SECRET="$CF_ACCESS_CLIENT_SECRET" \
  "$ROOT/bin/lab-b" --dsn="$PROXY_URL/DB" --schema="$ROOT/migrations/d1.sql" --only=F01 \
    --candidate=B-go-d1 --version=v0.0.14 --path=T2B --db=B --remote --run-id="$RUN_ID" \
    --out="$RESULTS/cases-B-go-d1-remote.jsonl" >/dev/null
LAB_CF_ACCESS_ID="$CF_ACCESS_CLIENT_ID" LAB_CF_ACCESS_SECRET="$CF_ACCESS_CLIENT_SECRET" \
  "$ROOT/bin/lab-b" --dsn="$PROXY_URL/DB" --apply=false --candidate=B-go-d1 --db=B --run-id="$RUN_ID" \
    --dump="$RESULTS/nonce-b.jsonl" >/dev/null
K4=$(jq -r 'select(.Table=="control" and (.Values[0]|startswith("nonce-"))) | .Values[0]' "$RESULTS/nonce-b.jsonl" | tail -1)
V4=$(jq -r --arg k "$K4" 'select(.Table=="control" and .Values[0]==$k) | .Values[1]' "$RESULTS/nonce-b.jsonl")
GOT4=$(sql_cell "$NAME_B" "SELECT v FROM control WHERE k='$K4'" v)
record "$(jq -cn --argjson ok "$([ -n "$V4" ] && [ "$GOT4" = "$V4" ] && echo true || echo false)" \
  --arg sha "$(sha "$V4")" '{step:"t2b_proxy_write_wrangler_read",path:"T2B",db:"B",ok:$ok,nonce_sha:$sha}')"

# 5) Isolation: each database must not see the other's key.
#    Re-seed both keys first: the harness resets control/appointments before
#    every case, so keys written in steps 1-2 are already gone.
sql_json "$NAME_A" "INSERT OR REPLACE INTO control (k,v) VALUES ('iso-a','A-only')" >/dev/null
sql_json "$NAME_B" "INSERT OR REPLACE INTO control (k,v) VALUES ('iso-b','B-only')" >/dev/null
A_SEES_B=$(sql_cell "$NAME_A" "SELECT COUNT(*) AS n FROM control WHERE k='iso-b'" n)
B_SEES_B=$(sql_cell "$NAME_B" "SELECT COUNT(*) AS n FROM control WHERE k='iso-b'" n)
A_SEES_A=$(sql_cell "$NAME_A" "SELECT COUNT(*) AS n FROM control WHERE k='iso-a'" n)
B_SEES_A=$(sql_cell "$NAME_B" "SELECT COUNT(*) AS n FROM control WHERE k='iso-a'" n)
record "$(jq -cn --argjson asb "$A_SEES_B" --argjson bsb "$B_SEES_B" --argjson asa "$A_SEES_A" --argjson bsa "$B_SEES_A" \
  --argjson ok "$([ "$A_SEES_B" = 0 ] && [ "$B_SEES_B" = 1 ] && [ "$A_SEES_A" = 1 ] && [ "$B_SEES_A" = 0 ] && echo true || echo false)" \
  '{step:"isolation",a_sees_b:$asb,b_sees_b:$bsb,a_sees_a:$asa,b_sees_a:$bsa,ok:$ok}')"

# 6) The deployed entry must reject a request without the bearer token.
CODE=$(curl -s -o /dev/null -w '%{http_code}' -m 20 "$T1_URL/control?k=nonce-wr-t1")
record "$(jq -cn --argjson code "$CODE" --argjson ok "$([ "$CODE" = 401 ] && echo true || echo false)" \
  '{step:"t1_rejects_unauth",http:$code,ok:$ok}')"

cat "$EVID"
