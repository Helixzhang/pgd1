#!/usr/bin/env bash
# Aggregate cases.jsonl into a compact CSV plus status counts.
set -euo pipefail
source "$(dirname "$0")/lib/common.sh"
need_run_id
mkdir -p "$RESULTS"
CSV="$RESULTS/cases.csv"
first=1
for f in "$RESULTS"/cases-*.jsonl; do
  [ -f "$f" ] || continue
  if [ $first -eq 1 ]; then
    jq -r '[.run_id,.candidate,.version,.path,.db_alias,.remote_verified,.case_id,.status,.duration_ms,.expected,.cause] | @csv' "$f" > "$CSV"
    first=0
  else
    jq -r '[.run_id,.candidate,.version,.path,.db_alias,.remote_verified,.case_id,.status,.duration_ms,.expected,.cause] | @csv' "$f" >> "$CSV"
  fi
done
echo "== status counts"
jq -r '.status' "$RESULTS"/cases-*.jsonl | sort | uniq -c
echo "wrote $CSV"
