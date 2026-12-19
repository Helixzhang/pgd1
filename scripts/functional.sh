#!/usr/bin/env bash
# Full F/TX suite remotely for A (REST) and B (proxy).
set -euo pipefail
source "$(dirname "$0")/lib/common.sh"
need_run_id
RES="$STATE/resources.json"
[ -f "$RES" ] || die "missing $RES"
# shellcheck disable=SC1090
source "$STATE/secrets.env"
mkdir -p "$RESULTS"
UUID_A=$(jq -r '.d1.A.uuid' "$RES")
PROXY_URL=$(jq -r '.workers.proxyB.url' "$RES")

[ -n "${CLOUDFLARE_API_TOKEN:-}" ] || die "CLOUDFLARE_API_TOKEN required for T2A"
[ -n "${CLOUDFLARE_ACCOUNT_ID:-}" ] || die "CLOUDFLARE_ACCOUNT_ID required for T2A"

LAB_API_URL="${D1_API_BASE:-https://api.cloudflare.com/client/v4}" LAB_ACCOUNT="$CLOUDFLARE_ACCOUNT_ID" \
LAB_DB="$UUID_A" LAB_TOKEN="$CLOUDFLARE_API_TOKEN" \
  "$ROOT/bin/lab-a" --dsn=d1://env --schema="$ROOT/migrations/d1.sql" --candidate=A-d1driver \
    --version=v0.4.0 --path=T2A --db=A --remote --run-id="$RUN_ID" \
    --out="$RESULTS/cases-A-d1driver-remote.jsonl" --timeout=20m || echo "note: A finished with failing cases"

LAB_CF_ACCESS_ID="$CF_ACCESS_CLIENT_ID" LAB_CF_ACCESS_SECRET="$CF_ACCESS_CLIENT_SECRET" \
  "$ROOT/bin/lab-b" --dsn="$PROXY_URL/DB" --schema="$ROOT/migrations/d1.sql" --candidate=B-go-d1 \
    --version=v0.0.14 --path=T2B --db=B --remote --run-id="$RUN_ID" \
    --out="$RESULTS/cases-B-go-d1-remote.jsonl" --timeout=20m || echo "note: B finished with failing cases"
