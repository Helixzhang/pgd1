#!/usr/bin/env bash
# T3 on a paid account: one Lite container behind a Durable Object, D1 through
# an intercepted WorkerEntrypoint. Creates its own D1, deploys, verifies cold
# starts, then leaves cleanup to scripts/cleanup.sh (or --cleanup).
set -euo pipefail
source "$(dirname "$0")/lib/common.sh"
need_run_id
mkdir -p "$RESULTS"

NAME="pgd1-t3-$RUN_ID"
RES="$STATE/resources.json"

ensure_d1() {
  local uuid
  uuid=$(${WRANGLER[@]} d1 list --json 2>/dev/null | jq -r --arg n "$NAME" '.[] | select(.name==$n) | .uuid' | head -1)
  if [ -z "$uuid" ]; then
    local out
    out=$(${WRANGLER[@]} d1 create "$NAME" --location apac 2>&1)
    uuid=$(printf '%s' "$out" | grep -oE '[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}' | head -1)
  fi
  [ -n "$uuid" ] || die "could not create or find $NAME"
  printf '%s' "$uuid"
}

UUID=$(ensure_d1)
echo "d1=$NAME uuid=$UUID"

if ! grep -q '^T3_TOKEN=' "$STATE/secrets.env" 2>/dev/null; then
  printf 'T3_TOKEN=%s\n' "$(openssl rand -hex 16)" >> "$STATE/secrets.env"
fi
T3_TOKEN=$(sed -n 's/^T3_TOKEN=//p' "$STATE/secrets.env")

jq -n --arg name "$NAME" --arg uuid "$UUID" --arg main "$ROOT/worker/t3-container/src/index.ts" \
  --arg df "$ROOT/worker/t3-container/Dockerfile" '{
  name: $name,
  main: $main,
  compatibility_date: "2026-04-26",
  compatibility_flags: ["nodejs_compat"],
  observability: { enabled: true },
  vars: { INACTIVITY_MS: "30000" },
  containers: [{ class_name: "ContainerApp", scheduling_policy: "durable_object",
                images: { base: { dockerfile: $df } } }],
  durable_objects: { bindings: [{ class_name: "ContainerApp", name: "CONTAINER_APP" }] },
  exports: { ContainerApp: { type: "durable-object", storage: "sqlite" } },
  d1_databases: [{ binding: "DB", database_name: $name, database_id: $uuid }]
}' > "$STATE/wrangler-t3.jsonc"

echo "== deploy"
set +e
OUT=$(${WRANGLER[@]} deploy --config "$STATE/wrangler-t3.jsonc" 2>&1)
RC=$?
set -e
printf '%s\n' "$OUT" > "$STATE/deploy-t3.log"
[ "$RC" -eq 0 ] || { printf '%s\n' "$OUT" | tail -25; die "deploy failed (exit $RC)"; }
URL=$(printf '%s' "$OUT" | grep -oE 'https://[a-z0-9.-]+\.workers\.dev' | head -1)
[ -n "$URL" ] || { tail -25 "$STATE/deploy-t3.log"; die "no worker URL in deploy output"; }
printf '%s' "$T3_TOKEN" | ${WRANGLER[@]} secret put APP_TOKEN --config "$STATE/wrangler-t3.jsonc" >/dev/null

${WRANGLER[@]} d1 execute "$NAME" --remote --file "$ROOT/migrations/d1.sql" --yes >/dev/null

jq --arg n "$NAME" --arg u "$UUID" --arg url "$URL" \
  '.t3 = {d1_name: $n, d1_uuid: $u, worker: $n, url: $url}' "$RES" > "$RES.tmp" && mv "$RES.tmp" "$RES"
echo "deployed: $URL"
