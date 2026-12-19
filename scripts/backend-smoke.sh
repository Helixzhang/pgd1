#!/usr/bin/env bash
# End-to-end check of backend/ against workerd D1 (real SQLite engine) or
# PostgreSQL 16. Offline: no Cloudflare account, no paid plan.
#
#   ./scripts/backend-smoke.sh d1
#   ./scripts/backend-smoke.sh pg
#
# The assertions are the rules this backend claims: idempotent replay, slot
# exclusivity, cancel freeing the slot, foreign users unable to cancel, one
# audit row per successful write, and exactly one winner when six clients race
# for the same slot.
set -euo pipefail
source "$(dirname "$0")/lib/common.sh"

TARGET=${1:-d1}
case "$TARGET" in
  d1 | pg) ;;
  *) die "usage: $0 [d1|pg]" ;;
esac

API_PORT=${API_PORT:-18080}
# SMOKE_BASE_URL drives an already deployed instance (scripts/backend-cloud.sh)
# with the same assertions; unset means start one locally on API_PORT.
BASE=${SMOKE_BASE_URL:-http://127.0.0.1:$API_PORT}
BASE=${BASE%/}
REMOTE=0
[ -z "${SMOKE_BASE_URL:-}" ] || REMOTE=1
SMOKE_D1_NAME=${SMOKE_D1_NAME:-}
D1_PORT=${D1_PORT:-8788}
D1_URL="http://127.0.0.1:$D1_PORT"
D1_ACCOUNT=local
D1_DB=labdb
D1_TOKEN=local-dev-token
PERSIST="$ROOT/worker/lab-d1/.wrangler-smoke"
PG_APP_DB=pgd1_app
PG_APP_DSN="host=127.0.0.1 port=55432 user=postgres password=pgd1lab dbname=$PG_APP_DB sslmode=disable"

# shellcheck source=lib/backend-tokens.sh
. "$(dirname "$0")/lib/backend-tokens.sh"
TOKEN_A=$BACKEND_TOKEN_A
TOKEN_B=$BACKEND_TOKEN_B
APP_TOKENS=$APP_TOKENS_SPEC

BODY=$(mktemp)
HEADERS=$(mktemp)
TMPD=$(mktemp -d)
SERVER_PID=""
WRANGLER_PID=""

cleanup() {
  if [ -n "$SERVER_PID" ]; then kill "$SERVER_PID" 2>/dev/null || true; fi
  if [ -n "$WRANGLER_PID" ]; then kill "$WRANGLER_PID" 2>/dev/null || true; fi
  rm -f "$BODY" "$HEADERS"
  rm -rf "$TMPD"
}
trap cleanup EXIT

pass=0
failed=0
check() {
  if [ "$2" = "$3" ]; then
    printf 'PASS %s\n' "$1"
    pass=$((pass + 1))
  else
    printf 'FAIL %s (want %s, got %s)\n' "$1" "$2" "$3"
    failed=$((failed + 1))
  fi
}

# call writes the body to $BODY, headers to $HEADERS and echoes the status code.
# A token of "-" sends no Authorization header.
call() {
  local method=$1 path=$2 data=${3:-} token=${4:-$TOKEN_A} extra=${5:-}
  local args=(-s -m 15 --connect-timeout 5 -o "$BODY" -D "$HEADERS" -w '%{http_code}' -X "$method" "$BASE$path")
  if [ "$token" != "-" ]; then args+=(-H "Authorization: Bearer $token"); fi
  if [ -n "$data" ]; then args+=(-H 'Content-Type: application/json' -d "$data"); fi
  if [ -n "$extra" ]; then args+=(-H "$extra"); fi
  curl "${args[@]}"
}

jqv() { jq -r "$1" <"$BODY"; }

header_has() { grep -qi "^$1: $2" "$HEADERS"; }

# db_scalar runs one query straight against the backend, bypassing the service,
# so the assertions below are about what the database holds.
db_scalar() {
  if [ "$TARGET" = d1 ] && [ "$REMOTE" -eq 1 ] && [ -n "$SMOKE_D1_NAME" ]; then
    "${WRANGLER[@]}" d1 execute "$SMOKE_D1_NAME" --remote --json --command "$1" 2>/dev/null |
      jq -r '.[0].results[0] | to_entries[0].value'
  elif [ "$TARGET" = d1 ]; then
    # The shim answers with the same envelope as Cloudflare's /raw endpoint:
    # {success, errors, result:[{success, results:{columns, rows}}]}.
    curl -s -m 15 --connect-timeout 5 -X POST "$D1_URL/accounts/$D1_ACCOUNT/d1/database/$D1_DB/raw" \
      -H "authorization: Bearer $D1_TOKEN" -H 'content-type: application/json' \
      -d "{\"sql\":\"$1\"}" | jq -r '.result[0].results.rows[0][0]'
  else
    docker exec "$PG_CONTAINER" psql -U postgres -d "$PG_APP_DB" -tAc "$1" | tr -d ' '
  fi
}

# --- dependencies ------------------------------------------------------

serving() { curl -sf -m 1 "$1/healthz" >/dev/null 2>&1; }

if [ "$REMOTE" -eq 1 ]; then
  # A deployed instance: nothing to build or start. The first request after a
  # deploy may still be pulling the image, so this one waits longer than the
  # assertions do, and a wrong backend is a hard error rather than a FAIL count.
  [ "$TARGET" = d1 ] || die "SMOKE_BASE_URL only drives the d1 backend"
  echo "== remote $BASE (audit source: ${SMOKE_D1_NAME:-local d1 at $D1_URL})"
  code=$(curl -s -o "$BODY" -m 180 -w '%{http_code}' "$BASE/readyz" || true)
  [ "$code" = 200 ] || die "$BASE/readyz answered $code: $(head -c 200 "$BODY" 2>/dev/null)"
  served=$(jq -r '.data.backend' <"$BODY")
  [ "$served" = "$TARGET" ] || die "$BASE answers backend=$served, expected $TARGET"
else

# Refuse to test a process this script did not start. A leftover server would
# answer readiness and every assertion below, producing a verdict about the
# wrong backend and the wrong database.
serving "$BASE" && die "something already serves $BASE (API_PORT=$API_PORT): stop it or pick another port"
if [ "$TARGET" = d1 ]; then
  serving "$D1_URL" && die "something already serves $D1_URL (D1_PORT=$D1_PORT): stop it or pick another port"
fi

go_run go build -C "$ROOT/backend" -o "$ROOT/bin/pgd1-api" ./cmd/server

if [ "$TARGET" = d1 ]; then
  rm -rf "$PERSIST"
  mkdir -p "$PERSIST"
  "${WRANGLER[@]}" dev -c "$ROOT/worker/lab-d1/wrangler.jsonc" --port "$D1_PORT" --ip 127.0.0.1 \
    --persist-to "$PERSIST" >"$STATE/backend-smoke-wrangler.log" 2>&1 &
  WRANGLER_PID=$!
  ready=0
  for _ in $(seq 1 60); do
    if curl -sf -m 1 "$D1_URL/healthz" >/dev/null; then ready=1; break; fi
    sleep 1
  done
  [ "$ready" -eq 1 ] || die "wrangler dev did not answer on $D1_URL, see $STATE/backend-smoke-wrangler.log"
  SERVER_ENV=(D1_ACCOUNT_ID="$D1_ACCOUNT" D1_API_TOKEN="$D1_TOKEN" D1_DATABASE_ID="$D1_DB" D1_API_URL="$D1_URL")
else
  ensure_pg
  if ! docker exec "$PG_CONTAINER" psql -U postgres -tAc "SELECT 1 FROM pg_database WHERE datname='$PG_APP_DB'" | grep -qx 1; then
    docker exec "$PG_CONTAINER" psql -U postgres -qc "CREATE DATABASE $PG_APP_DB" >/dev/null
  fi
  docker exec "$PG_CONTAINER" psql -U postgres -d "$PG_APP_DB" -qc 'DROP SCHEMA public CASCADE; CREATE SCHEMA public;' >/dev/null
  SERVER_ENV=(PG_DSN="$PG_APP_DSN")
fi

env "${SERVER_ENV[@]}" \
  BACKEND="$TARGET" LISTEN_ADDR="127.0.0.1:$API_PORT" \
  MIGRATE=1 SEED=1 MIGRATIONS_DIR="$ROOT/backend/migrations" \
  APP_TOKENS="$APP_TOKENS" \
  SLOT_OPEN_HOUR=9 SLOT_CLOSE_HOUR=18 SLOT_MINUTES=60 BOOK_WINDOW_DAYS=90 \
  "$ROOT/bin/pgd1-api" >"$STATE/backend-smoke-$TARGET.log" 2>&1 &
SERVER_PID=$!

ready=0
for _ in $(seq 1 60); do
  if curl -sf -m 2 "$BASE/readyz" >/dev/null; then ready=1; break; fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then break; fi
  sleep 1
done
[ "$ready" -eq 1 ] || die "backend did not become ready, see $STATE/backend-smoke-$TARGET.log"
served=$(curl -s -m 5 "$BASE/readyz" | jq -r '.data.backend')
[ "$served" = "$TARGET" ] || die "$BASE answers backend=$served, expected $TARGET, see $STATE/backend-smoke-$TARGET.log"
fi

# --- assertions --------------------------------------------------------

check "healthz answers" 200 "$(call GET /healthz - '-')"
call GET /readyz - '-' >/dev/null
check "readyz reports the backend" "$TARGET" "$(jqv .data.backend)"
check "lawyers require a token" 401 "$(call GET /v1/lawyers - '-' )"
# The roster is the one the mini-program catalog describes; ids match.
check "lawyers list is seeded" 12 "$(call GET /v1/lawyers >/dev/null; jqv '.data.lawyers | length')"
check "lawyers advertise a next free slot" 12 "$(jqv '[.data.lawyers[] | select(.next_start_ms > 0)] | length')"
check "summary counts the roster" 12 "$(call GET /v1/slots/summary >/dev/null; jqv '.data.lawyers')"
# 31 days, so the booking below (day +30) is inside the window.
OPEN0=$(call GET "/v1/slots/summary?days=31" >/dev/null; jqv '.data.open_slots')
[ "$OPEN0" -gt 0 ] || die "summary reports no open slots at all"

DAY=$(date -d '+30 days' +%F)
check "unknown lawyer is 404" 404 "$(call GET "/v1/slots?lawyer_id=L9&date=$DAY" - "$TOKEN_A")"

code=$(call GET "/v1/slots?lawyer_id=L1001&date=$DAY")
check "slot grid answers" 200 "$code"
check "slot grid holds nine hourly offers" 9 "$(jqv '.data.slots | length')"
SLOT=$(jqv '[.data.slots[] | select(.status == "free")][0].start_ms')
[ "$SLOT" != "null" ] || die "no free slot in the grid"

bad_phone=$(printf '{"lawyer_id":"L1001","mode":"online","start_ms":%s,"contact_name":"张先生","contact_phone":"123","note":""}' "$SLOT")
check "bad phone is rejected" 400 "$(call POST /v1/appointments "$bad_phone")"

book_a=$(printf '{"lawyer_id":"L1001","mode":"online","start_ms":%s,"contact_name":"张先生","contact_phone":"13800000000","note":"合同咨询"}' "$SLOT")
check "missing idempotency key is rejected" 400 "$(call POST /v1/appointments "$book_a")"
code=$(call POST /v1/appointments "$book_a" "$TOKEN_A" "Idempotency-Key: k-a1")
check "first booking is 201" 201 "$code"
APT=$(jqv .data.appointment.id)
check "booking records the slot" "$SLOT" "$(jqv .data.appointment.start_ms)"
check "booking has a generated text id" "ap_" "$(printf '%s' "$APT" | cut -c1-3)"
check "booking keeps the chosen mode" "online" "$(jqv .data.appointment.mode)"
# One booking removes exactly one open slot from the summary. The window is a
# few seconds, so it stays inside one slot boundary.
check "summary loses the booked slot" "$((OPEN0 - 1))" "$(call GET "/v1/slots/summary?days=31" >/dev/null; jqv '.data.open_slots')"

call POST /v1/appointments "$book_a" "$TOKEN_A" "Idempotency-Key: k-a1" >/dev/null
check "replay returns the same row" "$APT" "$(jqv .data.appointment.id)"
if header_has "idempotent-replay" "true"; then check "replay is marked in a header" yes yes; else check "replay is marked in a header" yes no; fi

book_a_other=$(printf '{"lawyer_id":"L1001","mode":"online","start_ms":%s,"contact_name":"张先生","contact_phone":"13800000000","note":"改期"}' "$SLOT")
code=$(call POST /v1/appointments "$book_a_other" "$TOKEN_A" "Idempotency-Key: k-a1")
check "key reuse with another payload is 409" 409 "$code"
check "key reuse reports IDEMPOTENT_CONFLICT" IDEMPOTENT_CONFLICT "$(jqv .error.code)"

book_b=$(printf '{"lawyer_id":"L1001","mode":"onsite","start_ms":%s,"contact_name":"李女士","contact_phone":"13900000000","note":""}' "$SLOT")
code=$(call POST /v1/appointments "$book_b" "$TOKEN_B" "Idempotency-Key: k-b1")
check "second user on the same slot is 409" 409 "$code"
check "slot collision reports SLOT_TAKEN" SLOT_TAKEN "$(jqv .error.code)"

call GET "/v1/slots?lawyer_id=L1001&date=$DAY" >/dev/null
check "the slot now reads taken" "taken" "$(jqv "[.data.slots[] | select(.start_ms == $SLOT)][0].status")"

check "the owner sees one appointment" 1 "$(call GET /v1/appointments >/dev/null; jqv '.data.appointments | length')"
check "the other user sees none" 0 "$(call GET /v1/appointments - "$TOKEN_B" >/dev/null; jqv '.data.appointments | length')"

code=$(call POST "/v1/appointments/$APT/cancel" - "$TOKEN_B")
check "a foreign user cannot cancel" 404 "$code"
code=$(call POST "/v1/appointments/$APT/cancel")
check "the owner cancels" 200 "$code"
check "the first cancel is not a replay" "false" "$(jqv .data.idempotent)"
code=$(call POST "/v1/appointments/$APT/cancel")
check "cancelling twice is fine" 200 "$code"
check "the second cancel is idempotent" "true" "$(jqv .data.idempotent)"

call GET "/v1/slots?lawyer_id=L1001&date=$DAY" >/dev/null
check "cancel frees the slot" "free" "$(jqv "[.data.slots[] | select(.start_ms == $SLOT)][0].status")"

code=$(call POST /v1/appointments "$book_a" "$TOKEN_A" "Idempotency-Key: k-a1")
check "a cancelled key does not revive" 409 "$code"
check "the dead key reports IDEMPOTENT_CONFLICT" IDEMPOTENT_CONFLICT "$(jqv .error.code)"

code=$(call POST /v1/appointments "$book_a" "$TOKEN_A" "Idempotency-Key: k-a2")
check "a new key rebooks the freed slot" 201 "$code"

check "two bookings wrote two audit rows" 2 "$(db_scalar "SELECT COUNT(*) FROM audit_events WHERE kind = 'booked'")"
check "one cancel wrote one audit row" 1 "$(db_scalar "SELECT COUNT(*) FROM audit_events WHERE kind = 'cancelled'")"

# Six clients race for one slot. The partial unique index decides, not the app.
call GET "/v1/slots?lawyer_id=L1001&date=$DAY" >/dev/null
SLOT2=$(jqv '[.data.slots[] | select(.status == "free")][0].start_ms')
[ "$SLOT2" != "null" ] || die "no second free slot in the grid"
race_body=$(printf '{"lawyer_id":"L1001","mode":"onsite","start_ms":%s,"contact_name":"并发","contact_phone":"13700000000","note":"race"}' "$SLOT2")
race_pids=()
for i in 1 2 3 4 5 6; do
  (
    curl -s -m 15 --connect-timeout 5 -o /dev/null -w '%{http_code}' -X POST "$BASE/v1/appointments" \
      -H "Authorization: Bearer $BACKEND_RACE_TOKEN" -H 'Content-Type: application/json' \
      -H "Idempotency-Key: race-$i" -d "$race_body" >"$TMPD/$i"
  ) &
  race_pids+=($!)
done
# Wait only for the racers: a bare wait also waits for wrangler and the API
# server, which never exit, so the script would hang instead of failing.
wait "${race_pids[@]}"
check "exactly one racer wins" 1 "$(grep -l '^201$' "$TMPD"/* 2>/dev/null | wc -l | tr -d ' ')"
check "the other racers get 409" 5 "$(grep -l '^409$' "$TMPD"/* 2>/dev/null | wc -l | tr -d ' ')"
check "the losing racers wrote no audit row" 3 "$(db_scalar "SELECT COUNT(*) FROM audit_events WHERE kind = 'booked'")"
# Three rows: the cancelled first booking, its rebooking and the race winner.
# Two are confirmed, because the first was cancelled before the slot was rebooked.
check "the losing racers wrote no appointment row" 3 "$(db_scalar "SELECT COUNT(*) FROM appointments")"
check "the database holds two confirmed rows" 2 "$(db_scalar "SELECT COUNT(*) FROM appointments WHERE status = 'confirmed'")"

echo
echo "backend=$TARGET pass=$pass fail=$failed"
[ "$failed" -eq 0 ] || die "backend smoke failed on $TARGET"
echo "ok: backend smoke on $TARGET"

