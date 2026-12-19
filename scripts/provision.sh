#!/usr/bin/env bash
# Creates isolated D1 A/B and deploys the T1 baseline plus the hardened go-d1 proxy.
# Requires an authorized Cloudflare token/session and an explicit RUN_ID.
set -euo pipefail
source "$(dirname "$0")/lib/common.sh"
need_run_id
need_wrangler_auth
command -v jq >/dev/null || die "jq is required"

PREFIX="pgd1-$RUN_ID"
mkdir -p "$STATE"
umask 077

ensure_db() {
  local name=$1 out uuid
  uuid=$("${WRANGLER[@]}" d1 list --json 2>/dev/null | jq -r --arg n "$name" '.[] | select(.name==$n) | .uuid' | head -1)
  if [ -n "$uuid" ]; then
    printf '%s' "$uuid"
    return 0
  fi
  out=$("${WRANGLER[@]}" d1 create "$name" --location apac 2>"$STATE/d1-create-$name.err") || {
    die "d1 create $name failed: see $STATE/d1-create-$name.err"
  }
  uuid=$(printf '%s' "$out" | grep -oE '[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}' | head -1)
  [ -n "$uuid" ] || die "no uuid in d1 create output"
  printf '%s' "$uuid"
}

UUID_A=$(ensure_db "$PREFIX-a")
UUID_B=$(ensure_db "$PREFIX-b")
NOW=$(date -u +%Y-%m-%dT%H:%M:%SZ)

cat > "$STATE/resources.json" <<JSON
{
  "run_id": "$RUN_ID",
  "created_at": "$NOW",
  "account_alias": "authorized-test-account",
  "d1": {
    "A": {"name": "$PREFIX-a", "uuid": "$UUID_A", "created_at": "$NOW"},
    "B": {"name": "$PREFIX-b", "uuid": "$UUID_B", "created_at": "$NOW"}
  },
  "workers": {},
  "containers": {}
}
JSON

T1_NAME="pgd1-t1-$RUN_ID"
PROXY_NAME="pgd1-proxyb-$RUN_ID"
sed -e "s|__WORKER_NAME__|$T1_NAME|" -e "s|__D1_NAME__|$PREFIX-a|" -e "s|__D1_ID__|$UUID_A|" \
  -e "s|src/index.ts|$ROOT/worker/t1-baseline/src/index.ts|" \
  "$ROOT/worker/t1-baseline/wrangler.template.jsonc" > "$STATE/wrangler-t1.jsonc"
sed -e "s|__WORKER_NAME__|$PROXY_NAME|" -e "s|__D1_NAME__|$PREFIX-b|" -e "s|__D1_ID__|$UUID_B|" \
  -e "s|src/index.ts|$ROOT/worker/proxy-b/src/index.ts|" \
  "$ROOT/worker/proxy-b/wrangler.template.jsonc" > "$STATE/wrangler-proxyb.jsonc"

T1_TOKEN=$(openssl rand -hex 24)
CLIENT_ID="pgd1-client-$RUN_ID"
CLIENT_SECRET=$(openssl rand -hex 24)
cat > "$STATE/secrets.env" <<ENV
T1_TOKEN=$T1_TOKEN
CF_ACCESS_CLIENT_ID=$CLIENT_ID
CF_ACCESS_CLIENT_SECRET=$CLIENT_SECRET
ENV

T1_OUT=$("${WRANGLER[@]}" deploy --config "$STATE/wrangler-t1.jsonc" 2>&1)
printf '%s\n' "$T1_OUT" > "$STATE/deploy-t1.log"
T1_URL=$(printf '%s' "$T1_OUT" | grep -oE 'https://[a-z0-9.-]+\.workers\.dev' | head -1)
[ -n "$T1_URL" ] || die "could not read T1 URL from deploy log"

PROXY_OUT=$("${WRANGLER[@]}" deploy --config "$STATE/wrangler-proxyb.jsonc" 2>&1)
printf '%s\n' "$PROXY_OUT" > "$STATE/deploy-proxyb.log"
PROXY_URL=$(printf '%s' "$PROXY_OUT" | grep -oE 'https://[a-z0-9.-]+\.workers\.dev' | head -1)
[ -n "$PROXY_URL" ] || die "could not read proxy URL from deploy log"

printf '%s' "$T1_TOKEN" | "${WRANGLER[@]}" secret put LAB_TOKEN --config "$STATE/wrangler-t1.jsonc" >/dev/null
printf '%s' "$CLIENT_ID" | "${WRANGLER[@]}" secret put LAB_CLIENT_ID --config "$STATE/wrangler-proxyb.jsonc" >/dev/null
printf '%s' "$CLIENT_SECRET" | "${WRANGLER[@]}" secret put LAB_CLIENT_SECRET --config "$STATE/wrangler-proxyb.jsonc" >/dev/null

"${WRANGLER[@]}" d1 execute "$PREFIX-a" --remote --file "$ROOT/migrations/d1.sql" --yes >/dev/null
"${WRANGLER[@]}" d1 execute "$PREFIX-b" --remote --file "$ROOT/migrations/d1.sql" --yes >/dev/null

jq --arg t1 "$T1_NAME" --arg t1u "$T1_URL" --arg px "$PROXY_NAME" --arg pxu "$PROXY_URL" \
  '.workers = {"T1": {"name": $t1, "url": $t1u}, "proxyB": {"name": $px, "url": $pxu}}' \
  "$STATE/resources.json" > "$STATE/resources.json.tmp" && mv "$STATE/resources.json.tmp" "$STATE/resources.json"

echo "provisioned: D1 A=$UUID_A B=$UUID_B; T1=$T1_URL; proxyB=$PROXY_URL"
echo "secrets in $STATE/secrets.env (chmod 600, gitignored)"
