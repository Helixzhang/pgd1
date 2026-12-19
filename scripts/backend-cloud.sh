#!/usr/bin/env bash
# The backend on Cloudflare Containers: build the image from backend/, deploy it
# behind a Durable Object with D1 reached through an in-process WorkerEntrypoint,
# then run the same assertions scripts/backend-smoke.sh makes locally.
#
#   scripts/backend-cloud.sh deploy    # build, deploy, verify
#   scripts/backend-cloud.sh verify    # rerun the assertions only
#   scripts/backend-cloud.sh reset     # delete everything, then deploy (schema change)
#   scripts/backend-cloud.sh cleanup   # delete worker, container app, D1
#
# Cloud run: needs the Workers Paid plan for Containers, and
# CLOUDFLARE_API_TOKEN + CLOUDFLARE_ACCOUNT_ID from state/cloudflare.env.
#
# BACKEND_PUBLIC_URL names the host clients should use when it is not the
# *.workers.dev one (a custom domain on the same Worker). That host is what the
# mini-program is configured with, because mainland paths reset the TLS
# handshake for SNI ending in workers.dev (measured: same edge IP, only the SNI
# differs). verify() also runs against it.
set -euo pipefail
source "$(dirname "$0")/lib/common.sh"
# shellcheck source=lib/backend-tokens.sh
. "$(dirname "$0")/lib/backend-tokens.sh"

WORKER=${BACKEND_WORKER:-pgd1-backend}
DB=${BACKEND_D1:-pgd1-backend-d1}
DIR="$ROOT/worker/t3-backend"
DIST="$DIR/dist"
CFG="$STATE/wrangler-backend.jsonc"
REC="$STATE/backend-cloud.json"
# The pinned toolchain, because the ambient go cannot satisfy go 1.27.5.
GO=${GO:-$HOME/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.5.linux-amd64/bin/go}

case "${1:-deploy}" in
  deploy | verify | reset | cleanup) ;;
  *) die "usage: $0 [deploy|verify|reset|cleanup]" ;;
esac
ACTION=${1:-deploy}

[ -n "${CLOUDFLARE_API_TOKEN:-}" ] || die "CLOUDFLARE_API_TOKEN is empty: state/cloudflare.env is missing or incomplete"

cf_api() { # method path
  curl -sS -m 60 -o /dev/null -w '%{http_code}' -X "$1" \
    -H "Authorization: Bearer $CLOUDFLARE_API_TOKEN" \
    "https://api.cloudflare.com/client/v4/accounts/$CLOUDFLARE_ACCOUNT_ID$2"
}

# url_of is the host under test: the custom domain when one was recorded.
url_of() {
  jq -r '.backend.public_url // .backend.url // empty' "$REC" 2>/dev/null || true
}

# The container application is named "<worker>-containerapp"; its id is what the
# Containers API needs in order to delete it, and the deploy output omits it.
container_app_id() {
  "${WRANGLER[@]}" containers list --json 2>/dev/null |
    jq -r --arg n "$WORKER" '.[]? | select(.name | startswith($n)) | .id' | head -1
}

ensure_d1() {
  local uuid
  uuid=$("${WRANGLER[@]}" d1 list --json 2>/dev/null | jq -r --arg n "$DB" '.[] | select(.name==$n) | .uuid' | head -1)
  if [ -z "$uuid" ]; then
    local out
    out=$("${WRANGLER[@]}" d1 create "$DB" --location apac 2>&1)
    uuid=$(printf '%s' "$out" | grep -oE '[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}' | head -1)
  fi
  [ -n "$uuid" ] || die "could not create or find D1 $DB"
  printf '%s' "$uuid"
}

build_image() {
  [ -x "$GO" ] || die "pinned toolchain missing at $GO (set GO=...)"
  echo "== build the service binary (linux/amd64, static)"
  rm -rf "$DIST"
  mkdir -p "$DIST/migrations"
  GOTOOLCHAIN=local GOFLAGS=-mod=mod GOPROXY="${GOPROXY:-off}" CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    "$GO" build -C "$ROOT/backend" -o "$DIST/pgd1-api" ./cmd/server
  cp "$ROOT/backend/migrations/"*.sql "$DIST/migrations/"
  echo "== build the image locally, so a Dockerfile error fails here and not in the cloud"
  docker build -q -t "$WORKER:local" "$DIR" >/dev/null
  echo "   image $(docker image inspect -f '{{.Id}}' "$WORKER:local" | cut -c8-19) built"
}

write_config() { # uuid
  local uuid=$1
  jq -n --arg name "$WORKER" --arg main "$DIR/src/index.ts" --arg df "$DIR/Dockerfile" \
    --arg db "$DB" --arg uuid "$uuid" '{
  name: $name,
  main: $main,
  compatibility_date: "2026-04-26",
  compatibility_flags: ["nodejs_compat"],
  observability: { enabled: true },
  vars: {
    INACTIVITY_MS: "30000",
    SLOT_OPEN_HOUR: "9", SLOT_CLOSE_HOUR: "18",
    SLOT_MINUTES: "60", BOOK_WINDOW_DAYS: "90"
  },
  containers: [{ class_name: "ContainerApp", scheduling_policy: "durable_object",
                 images: { base: { dockerfile: $df } } }],
  durable_objects: { bindings: [{ class_name: "ContainerApp", name: "CONTAINER_APP" }] },
  exports: { ContainerApp: { type: "durable-object", storage: "sqlite" } },
  d1_databases: [{ binding: "DB", database_name: $db, database_id: $uuid }]
}' >"$CFG"
}

secret_once() { # name
  if ! grep -q "^$1=" "$STATE/secrets.env" 2>/dev/null; then
    printf '%s=%s\n' "$1" "$(openssl rand -hex 16)" >>"$STATE/secrets.env"
  fi
  sed -n "s/^$1=//p" "$STATE/secrets.env"
}

deploy() {
  local uuid app url public out rc d1_token mp_token app_tokens
  uuid=$(ensure_d1)
  echo "== d1 $DB uuid=$uuid"
  build_image
  write_config "$uuid"
  d1_token=$(secret_once BACKEND_D1_TOKEN)
  # The mini-program gets its own principal, so a demo run in the app and a
  # smoke run never see each other's appointments.
  mp_token=$(secret_once MP_TOKEN)
  app_tokens="$APP_TOKENS_SPEC,$mp_token:u-mp"

  echo "== deploy $WORKER"
  set +e
  out=$("${WRANGLER[@]}" deploy --config "$CFG" 2>&1)
  rc=$?
  set -e
  printf '%s\n' "$out" >"$STATE/deploy-backend.log"
  [ "$rc" -eq 0 ] || { printf '%s\n' "$out" | tail -30; die "deploy failed (exit $rc)"; }
  url=$(printf '%s' "$out" | grep -oE 'https://[a-z0-9.-]+\.workers\.dev' | head -1)
  [ -n "$url" ] || { tail -30 "$STATE/deploy-backend.log"; die "no worker URL in deploy output"; }
  public=${BACKEND_PUBLIC_URL:-$url}
  public=${public%/}

  # Secrets reach the container through the Durable Object's env at start().
  printf '%s' "$app_tokens" | "${WRANGLER[@]}" secret put APP_TOKENS --config "$CFG" >/dev/null
  printf '%s' "$d1_token" | "${WRANGLER[@]}" secret put D1_GATEWAY_TOKEN --config "$CFG" >/dev/null

  # wrangler derives the application name from the worker name.
  app=$(container_app_id)
  jq -n --arg w "$WORKER" --arg db "$DB" --arg u "$uuid" --arg url "$url" --arg pub "$public" \
    --arg app "$app" --arg ts "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
    '{backend:{worker:$w,url:$url,public_url:$pub,d1_name:$db,d1_uuid:$u,container_id:$app,deployed_at:$ts}}' >"$REC"
  # What the mini-program needs, in its own file so nothing has to be copied by
  # hand. state/ is private and gitignored.
  printf 'VITE_API_BASE_URL=%s\nVITE_API_TOKEN=%s\n' "$public" "$mp_token" >"$STATE/miniprogram.env"
  echo "== deployed $url (clients: $public; mini-program env: $STATE/miniprogram.env)"
  verify
}

verify() {
  local url db
  url=$(url_of)
  [ -n "$url" ] || die "nothing deployed: run $0 deploy first"
  db=$(jq -r '.backend.d1_name // empty' "$REC" 2>/dev/null || true)
  db=${db:-$DB}
  # The container applies migrations and the seed when it starts, so the first
  # request must land before the tables are touched. A cold start pulls the
  # image, which is why this wait is minutes and not seconds.
  echo "== warm $url (the first request starts the container)"
  code=$(curl -s -o "$STATE/backend-cloud-ready.json" -m 300 -w '%{http_code}' "$url/readyz" || true)
  [ "$code" = 200 ] || die "$url/readyz answered $code: $(head -c 300 "$STATE/backend-cloud-ready.json" 2>/dev/null)"
  # The row-count assertions start from a virgin database. Booking rows are
  # the only mutable state the smoke owns; lawyers come from the idempotent seed.
  "${WRANGLER[@]}" d1 execute "$db" --remote --yes \
    --command "DELETE FROM audit_events; DELETE FROM appointments;" >/dev/null
  echo "== verify $url with the local assertion set"
  SMOKE_BASE_URL="$url" SMOKE_D1_NAME="$db" bash "$ROOT/scripts/backend-smoke.sh" d1
}

cleanup() {
  local url app db
  url=$(url_of)
  app=$(jq -r '.backend.container_id // empty' "$REC" 2>/dev/null || true)
  db=$(jq -r '.backend.d1_name // empty' "$REC" 2>/dev/null || true)
  db=${db:-$DB}
  if [ -n "$url" ]; then
    "${WRANGLER[@]}" delete "$WORKER" --config "$CFG" --force >/dev/null 2>&1 ||
      "${WRANGLER[@]}" delete "$WORKER" --force >/dev/null 2>&1 ||
      echo "worker $WORKER: delete failed, verify manually"
    echo "worker $WORKER: deleted"
  fi
  if [ -n "$app" ]; then
    echo "container app $app: DELETE -> $(cf_api DELETE "/containers/applications/$app")"
  fi
  "${WRANGLER[@]}" d1 delete "$db" --skip-confirmation >/dev/null 2>&1 ||
    "${WRANGLER[@]}" d1 delete "$db" >/dev/null 2>&1 ||
    echo "d1 $db: delete failed, verify manually"
  echo "d1 $db: deletion requested"
  echo "worker $WORKER: HTTP $(cf_api GET "/workers/scripts/$WORKER") (404 = gone)"
  rm -f "$REC"
}

case "$ACTION" in
  deploy) deploy ;;
  verify) verify ;;
  # The demo database has no in-place ALTER: a schema change is applied by
  # creating it again. That also re-seeds the roster the app expects.
  reset)
    cleanup
    deploy
    ;;
  cleanup) cleanup ;;
esac
