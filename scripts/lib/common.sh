#!/usr/bin/env bash
# Shared helpers. Never echo secrets; only presence checks.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
export PATH="${NODE_BIN_DIR:-$HOME/.nvm/versions/node/v24.22.3/bin}:/usr/local/bin:/usr/bin:/bin:$PATH"

# This host reaches *.workers.dev only through its HTTP proxy, which lives in
# /etc/environment and is therefore absent from non-login shells.
LAB_PROXY=${LAB_PROXY:-http://192.168.88.103:7897}
export http_proxy="${http_proxy:-$LAB_PROXY}" https_proxy="${https_proxy:-$LAB_PROXY}"
export HTTP_PROXY="$http_proxy" HTTPS_PROXY="$https_proxy"
# Loopback and the docker/LAN ranges must never take the proxy: the local
# container reaches the gateway through the docker bridge address.
lan="localhost,127.0.0.1,::1,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16"
export no_proxy="$lan" NO_PROXY="$lan"
WRANGLER=(node "$ROOT/node_modules/wrangler/bin/wrangler.js")
GO_ENV=(GOPROXY=https://goproxy.cn GOSUMDB=sum.golang.org GOFLAGS=-mod=mod GOTOOLCHAIN=go1.27.5)
RUN_ID=${RUN_ID:-$(sed -n 's/^run_id=//p' "$ROOT/state/run_id.env" 2>/dev/null || true)}
if [ -f "$ROOT/state/cloudflare.env" ]; then
  set -a
  # shellcheck disable=SC1091
  . "$ROOT/state/cloudflare.env"
  set +a
fi
STATE="$ROOT/state"
RESULTS="$ROOT/results/$RUN_ID"
PG_DSN=${PG_DSN:-host=127.0.0.1 port=55432 user=postgres password=pgd1lab dbname=pgd1 sslmode=disable}
PG_CONTAINER=${PG_CONTAINER:-pgd1-pg}

die() { echo "error: $*" >&2; exit 1; }
need_run_id() { [ -n "$RUN_ID" ] || die "RUN_ID is required"; }
need_wrangler_auth() {
  local out
  out=$("${WRANGLER[@]}" whoami 2>&1 || true)
  case "$out" in
    *"You are not authenticated"*) die "wrangler is not authenticated: run 'npx wrangler login' or set CLOUDFLARE_API_TOKEN";;
  esac
}
go_run() { env "${GO_ENV[@]}" "$@"; }
