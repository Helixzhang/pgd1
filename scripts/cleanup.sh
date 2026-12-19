#!/usr/bin/env bash
# Deletes only resources recorded in state/resources.json for this RUN_ID.
set -euo pipefail
source "$(dirname "$0")/lib/common.sh"
need_run_id
RES="$STATE/resources.json"
[ -f "$RES" ] || die "nothing to clean: $RES missing"
need_wrangler_auth

cf_api() { # method path
  curl -sS -m 60 -o /dev/null -w '%{http_code}' -X "$1" \
    -H "Authorization: Bearer $CLOUDFLARE_API_TOKEN" \
    "https://api.cloudflare.com/client/v4/accounts/$CLOUDFLARE_ACCOUNT_ID$2"
}

for w in T1 proxyB; do
  name=$(jq -r ".workers.$w.name // empty" "$RES")
  [ -n "$name" ] || continue
  cfg="$STATE/wrangler-$([ "$w" = T1 ] && echo t1 || echo proxyb).jsonc"
  "${WRANGLER[@]}" delete "$name" --config "$cfg" --force >/dev/null 2>&1 || \
    "${WRANGLER[@]}" delete "$name" --force >/dev/null 2>&1 || echo "worker $name: delete failed, verify manually"
  echo "worker $name: deleted (verify below)"
done

# T3 holds three resources: the worker, the container application it created, and its D1.
T3_WORKER=$(jq -r ".t3.worker // empty" "$RES")
T3_APP=$(jq -r ".t3.container_id // empty" "$RES")
T3_DB=$(jq -r ".t3.d1_name // empty" "$RES")

if [ -n "$T3_WORKER" ]; then
  cfg="$STATE/wrangler-t3.jsonc"
  "${WRANGLER[@]}" delete "$T3_WORKER" --config "$cfg" --force >/dev/null 2>&1 || \
    "${WRANGLER[@]}" delete "$T3_WORKER" --force >/dev/null 2>&1 || echo "t3 worker $T3_WORKER: delete failed, verify manually"
  echo "t3 worker $T3_WORKER: deleted (verify below)"
fi

if [ -n "$T3_APP" ]; then
  echo "t3 container app $T3_APP: DELETE -> $(cf_api DELETE "/containers/applications/$T3_APP")"
fi

for d in A B t3; do
  name=$(jq -r --arg d "$d" 'if $d == "t3" then (.t3.d1_name // empty) else (.d1[$d].name // empty) end' "$RES")
  [ -n "$name" ] || continue
  "${WRANGLER[@]}" d1 delete "$name" --skip-confirmation >/dev/null 2>&1 || \
    "${WRANGLER[@]}" d1 delete "$name" >/dev/null 2>&1 || echo "d1 $name: delete failed, verify manually"
  echo "d1 $name: deletion requested"
done

echo "== verify"
"${WRANGLER[@]}" d1 list --json 2>/dev/null | jq -r '.[] | .name' | grep "^pgd1-$RUN_ID" || echo "no D1 databases with this prefix remain"
if [ -n "$T3_WORKER" ]; then
  echo "worker $T3_WORKER: HTTP $(cf_api GET "/workers/scripts/$T3_WORKER") (404 = gone)"
fi
if [ -n "$T3_APP" ]; then
  echo "container app $T3_APP: HTTP $(cf_api GET "/containers/applications/$T3_APP") (404 = gone)"
fi
jq --arg ts "$(date -u +%Y-%m-%dT%H:%M:%SZ)" '.cleanup_at = $ts' "$RES" > "$RES.tmp" && mv "$RES.tmp" "$RES"
