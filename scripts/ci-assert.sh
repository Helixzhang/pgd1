#!/usr/bin/env bash
# Golden check for one run: per candidate, the sorted case_id -> status mapping
# must equal the recorded one. A platform limit is an expected FAIL, so "zero
# FAIL" is the wrong assertion. Drift in either direction fails the build: a new
# FAIL is a regression, a fixed FAIL means the recorded platform fact is stale.
#
# Usage: scripts/ci-assert.sh [--update]
#   CI_SET="cases-A-d1driver-local cases-baseline-pg"  override the candidate set
#   CI_GOLDEN_DIR=/path/to/golden                     override the golden dir
set -euo pipefail
source "$(dirname "$0")/lib/common.sh"

GOLDEN=${CI_GOLDEN_DIR:-$ROOT/ci/golden}
if [ -z "${CI_SET:-}" ]; then
  CI_SET="cases-A-d1driver-local cases-B-go-d1-local cases-baseline-pg"
fi
UPDATE=0
if [ "${1:-}" = "--update" ]; then UPDATE=1; fi

mkdir -p "$GOLDEN"
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
fail=0

for name in $CI_SET; do
  src="$RESULTS/$name.jsonl"
  gold="$GOLDEN/$name.tsv"
  if [ ! -f "$src" ]; then
    echo "MISSING result $name.jsonl in $RESULTS"
    fail=1
    continue
  fi
  jq -r '[.case_id,.status]|@tsv' "$src" | sort > "$TMP/$name.tsv"
  if [ "$UPDATE" -eq 1 ]; then
    cp "$TMP/$name.tsv" "$gold"
    echo "updated $name ($(wc -l < "$gold" | tr -d ' ') cases)"
    continue
  fi
  if [ ! -f "$gold" ]; then
    echo "MISSING golden $gold: review the run, then rerun with --update"
    fail=1
    continue
  fi
  if diff -u "$gold" "$TMP/$name.tsv" > "$TMP/$name.diff"; then
    echo "ok    $name ($(wc -l < "$gold" | tr -d ' ') cases)"
  else
    echo "DRIFT $name"
    sed -e '1,2d' -e 's/^/      /' "$TMP/$name.diff"
    fail=1
  fi
done

[ "$fail" -eq 0 ] || die "case statuses differ from $GOLDEN"
if [ "$UPDATE" -eq 1 ]; then echo "goldens written to $GOLDEN"; fi
exit 0
