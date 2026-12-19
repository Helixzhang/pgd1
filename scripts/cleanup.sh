#!/usr/bin/env bash
# Deletes only resources recorded in state/resources.json for this RUN_ID.
set -euo pipefail
source "$(dirname "$0")/lib/common.sh"
need_run_id
RES="$STATE/resources.json"
[ -f "$RES" ] || die "nothing to clean: $RES missing"
need_wrangler_auth

for w in T1 proxyB; do
  name=$(jq -r ".workers.$w.name // empty" "$RES")
  [ -n "$name" ] || continue
  cfg="$STATE/wrangler-$([ "$w" = T1 ] && echo t1 || echo proxyb).jsonc"
  "${WRANGLER[@]}" delete "$name" --config "$cfg" --force >/dev/null 2>&1 || \
    "${WRANGLER[@]}" delete "$name" --force >/dev/null 2>&1 || echo "worker $name: delete failed, verify manually"
  echo "worker $name: deleted (verify below)"
done

for d in A B; do
  name=$(jq -r ".d1.$d.name // empty" "$RES")
  [ -n "$name" ] || continue
  "${WRANGLER[@]}" d1 delete "$name" --skip-confirmation >/dev/null 2>&1 || \
    "${WRANGLER[@]}" d1 delete "$name" >/dev/null 2>&1 || echo "d1 $name: delete failed, verify manually"
  echo "d1 $name: deletion requested"
done

echo "== verify"
"${WRANGLER[@]}" d1 list --json 2>/dev/null | jq -r '.[] | .name' | grep "^pgd1-$RUN_ID" || echo "no D1 databases with this prefix remain"
jq --arg ts "$(date -u +%Y-%m-%dT%H:%M:%SZ)" '.cleanup_at = $ts' "$RES" > "$RES.tmp" && mv "$RES.tmp" "$RES"
