#!/usr/bin/env bash
# T3 verification against the deployed container: functional suite on the real
# Workers route, then three cold starts after the instance goes idle.
set -euo pipefail
source "$(dirname "$0")/lib/common.sh"
need_run_id
RES="$STATE/resources.json"
[ -f "$RES" ] || die "missing $RES"
source "$STATE/secrets.env"
URL=$(jq -r '.t3.url // empty' "$RES")
[ -n "$URL" ] || die "no t3.url in $RES (run scripts/t3-cloud.sh)"
NAME=$(jq -r '.t3.d1_name' "$RES")
OUT="$RESULTS/t3-cloud.jsonl"
: > "$OUT"
AUTH="Authorization: Bearer $T3_TOKEN"

echo "== seed fixture"
${WRANGLER[@]} d1 execute "$NAME" --remote --yes --command "DELETE FROM appointments; DELETE FROM lawyers;" >/dev/null
${WRANGLER[@]} d1 execute "$NAME" --remote --yes \
  --command "INSERT INTO lawyers (id,name,firm_id,enabled) VALUES ('L1','李律师','F1',1),('L2','王律师','F2',1);" >/dev/null

echo "== functional suite against $URL"
T3_AUTH_TOKEN="$T3_TOKEN" T3_SKIP_GATEWAY=1 \
  python3 "$ROOT/worker/t3-local/check.py" "$URL" "$OUT" || true

ROWS=$(${WRANGLER[@]} d1 execute "$NAME" --remote --yes --json --command "SELECT COUNT(*) AS n FROM appointments" 2>/dev/null | jq -r '(if type=="array" then .[0] else . end).results[0].n')
jq -cn --argjson rows "$ROWS" '{case:"F15m_row_total_d1", status:(if $rows == 3 then "PASS" else "FAIL" end), rows:$rows}' >> "$OUT"

echo "== egress probe (container starts with enableInternet=false)"
curl -sS -m 60 -H "$AUTH" "$URL/egress?host=https://example.com" \
  | jq -c '{case:"F15o_egress", status:"INFO"} + .' >> "$OUT"
tail -1 "$OUT"

echo "== cold starts"
IDLE=$(( ${INACTIVITY_MS:-30000} / 1000 + 100 ))
for round in 1 2 3; do
  # Warm the instance, then leave it alone. Polling /_meta goes through the Durable
  # Object and re-arms its inactivity timer, so a stop-watching loop never observes
  # running=false; silence longer than INACTIVITY_MS then a single check does.
  curl -sS -m 120 -o /dev/null -H "$AUTH" "$URL/slots?lawyer_id=L1&start_ms=1"
  sleep "$IDLE"
  running=$(curl -sS -m 30 -H "$AUTH" "$URL/_meta" | jq -r .running)
  [ "$running" = "false" ] || { echo "round $round: still running after ${IDLE}s idle"; break; }
  T0=$(date +%s%N)
  BODY=$(curl -sS -m 180 -H "$AUTH" "$URL/healthz")
  MS=$(( ($(date +%s%N) - T0) / 1000000 ))
  BOOT=$(printf '%s' "$BODY" | jq -r .boot_id)
  ACTIVE=$(curl -sS -m 60 -H "$AUTH" "$URL/slots?lawyer_id=L1&start_ms=1800001800000" | jq -r .active)
  jq -cn --argjson round "$round" --arg boot "$BOOT" --argjson ms "$MS" --argjson active "$ACTIVE" \
    '{case:("F15n_cold_start_" + ($round|tostring)), status:(if $boot != "" and $active == 1 then "PASS" else "FAIL" end),
      boot_id:$boot, cold_first_response_ms:$ms, active_after:$active}' >> "$OUT"
  tail -1 "$OUT"
done

echo "== summary"
jq -r '.status' "$OUT" | sort | uniq -c
