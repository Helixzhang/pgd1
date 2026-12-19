#!/usr/bin/env bash
set -euo pipefail
source "$(dirname "$0")/lib/common.sh"
mkdir -p "$STATE" "$RESULTS"
OUT="$STATE/preflight.txt"
{
  echo "utc=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "host=$(uname -srm)"
  echo "go=$(go version 2>&1 || echo missing)"
  echo "node=$(node --version 2>&1 || echo missing)"
  echo "npm=$(npm --version 2>&1 || echo missing)"
  echo "docker=$(docker --version 2>&1 || echo missing)"
  echo "wrangler=$("${WRANGLER[@]}" --version 2>&1 | tail -1)"
  echo "run_id=$RUN_ID"
  echo -n "cloudflare_token="; [ -n "${CLOUDFLARE_API_TOKEN:-}" ] && echo present || echo absent
  echo -n "cloudflare_account="; [ -n "${CLOUDFLARE_ACCOUNT_ID:-}" ] && echo present || echo absent
  echo -n "wrangler_auth="; if "${WRANGLER[@]}" whoami 2>&1 | grep -q "You are not authenticated"; then echo absent; else echo present; fi
  echo -n "pg=$"; docker exec "$PG_CONTAINER" psql -U postgres -tAc "select version()" 2>/dev/null | head -1 || echo "container absent"
} | tee "$OUT"
