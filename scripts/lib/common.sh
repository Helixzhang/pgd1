#!/usr/bin/env bash
# Shared helpers. Never echo secrets; only presence checks.
# Everything host-specific is injected: this file assumes no proxy address, no
# interpreter path and no pre-existing run directory, so it runs unchanged on a
# bare CI runner.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
STATE=${PGD1_STATE:-$ROOT/state}

die() { echo "error: $*" >&2; exit 1; }

# Private per-operator settings (credentials, proxy, run checkpoint). Absent in
# CI, where the job environment carries every value instead.
if [ -f "$STATE/cloudflare.env" ]; then
  set -a
  # shellcheck disable=SC1091
  . "$STATE/cloudflare.env"
  set +a
fi

# --- toolchain ---------------------------------------------------------
# NODE_BIN_DIR pins a node that is not on PATH; otherwise PATH decides.
if [ -n "${NODE_BIN_DIR:-}" ]; then
  export PATH="$NODE_BIN_DIR:$PATH"
fi
command -v node >/dev/null 2>&1 || die "node not found: put node >= 22 on PATH or set NODE_BIN_DIR"
node_major=$(node -p 'process.versions.node.split(".")[0]' 2>/dev/null || echo 0)
[ "$node_major" -ge 22 ] || die "node $node_major is too old: wrangler 4 requires >= 22"

# --- network -----------------------------------------------------------
# LAB_PROXY routes outbound HTTP(S). Unset or empty means direct, which is the
# CI default; no_proxy keeps loopback and LAN traffic off the proxy.
if [ -n "${LAB_PROXY:-}" ]; then
  export http_proxy="$LAB_PROXY" https_proxy="$LAB_PROXY"
  export HTTP_PROXY="$LAB_PROXY" HTTPS_PROXY="$LAB_PROXY"
  if [ -z "${LAB_NO_PROXY:-}" ]; then
    LAB_NO_PROXY=localhost,127.0.0.1,::1,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16
  fi
fi
if [ -n "${LAB_NO_PROXY:-}" ]; then
  export no_proxy="$LAB_NO_PROXY" NO_PROXY="$LAB_NO_PROXY"
fi

WRANGLER=(node "$ROOT/node_modules/wrangler/bin/wrangler.js")
export WRANGLER_SEND_METRICS=${WRANGLER_SEND_METRICS:-false}
GO_ENV=(
  GOPROXY="${GOPROXY:-https://goproxy.cn,direct}"
  GOSUMDB="${GOSUMDB:-sum.golang.org}"
  GOFLAGS=-mod=mod
  GOTOOLCHAIN="${GOTOOLCHAIN:-go1.27.5}"
)

# --- run identity ------------------------------------------------------
# An explicit RUN_ID wins, then the private checkpoint, then a fresh local id.
# Remote scripts reject an auto id: it cannot correspond to state/resources.json.
RUN_ID=${RUN_ID:-$(sed -n 's/^run_id=//p' "$STATE/run_id.env" 2>/dev/null || true)}
RUN_ID_AUTO=0
if [ -z "$RUN_ID" ]; then
  RUN_ID="local-$(date -u +%Y%m%dt%H%M%Sz)"
  RUN_ID_AUTO=1
fi
RESULTS="${PGD1_RESULTS:-$ROOT/results}/$RUN_ID"
PG_DSN=${PG_DSN:-host=127.0.0.1 port=55432 user=postgres password=pgd1lab dbname=pgd1 sslmode=disable}
PG_CONTAINER=${PG_CONTAINER:-pgd1-pg}

need_run_id() {
  [ "$RUN_ID_AUTO" -eq 0 ] || die "RUN_ID must be set explicitly for this script"
}
need_wrangler_auth() {
  local out
  out=$("${WRANGLER[@]}" whoami 2>&1 || true)
  case "$out" in
    *"You are not authenticated"*) die "wrangler is not authenticated: run 'npx wrangler login' or set CLOUDFLARE_API_TOKEN";;
  esac
}
go_run() { env "${GO_ENV[@]}" "$@"; }

# --- postgres container -------------------------------------------------
# Idempotent: create, restart a stopped container, then wait for readiness
# instead of probing once and racing the entrypoint.
ensure_pg() {
  if docker inspect "$PG_CONTAINER" >/dev/null 2>&1; then
    if [ "$(docker inspect -f '{{.State.Running}}' "$PG_CONTAINER")" != true ]; then
      docker start "$PG_CONTAINER" >/dev/null
    fi
  else
    docker run -d --name "$PG_CONTAINER" -e POSTGRES_PASSWORD=pgd1lab -e POSTGRES_DB=pgd1 \
      -p 127.0.0.1:55432:5432 postgres:16-alpine >/dev/null
  fi
  local waited=0 limit=${PG_WAIT_SECONDS:-60}
  while [ "$waited" -lt "$limit" ]; do
    if docker exec "$PG_CONTAINER" pg_isready -U postgres >/dev/null 2>&1; then return 0; fi
    sleep 1
    waited=$((waited + 1))
  done
  die "postgres container $PG_CONTAINER not ready after ${limit}s"
}
