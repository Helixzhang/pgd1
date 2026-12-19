# Case-status goldens

One tab-separated `case_id<TAB>status` file per candidate, sorted. They are the
expected outcome of `scripts/local.sh`, not a "must be green" list.

D1 has platform limits that the harness records as failures; treating those as
regressions would make CI permanently red, and hiding them would make it
pointless. So `scripts/ci-assert.sh` diffs the measured mapping against these
files and fails on drift in either direction:

- a PASS that became FAIL is a regression;
- a recorded FAIL that became PASS means the platform fact changed and the docs
  (`results/<run>/compatibility.md`) are stale, which also deserves a human.

Expected failures, measured locally on workerd D1 (`wrangler dev`) and
`postgres:16-alpine`:

| Candidate | Expected non-PASS | Cause |
|---|---|---|
| `A-d1driver` | F05 FAIL, TX1 FAIL, TX2 FAIL, F13 SKIP | 2^53 JSON bridge; `d1sql` transaction is a no-op; F13 needs the fault proxy |
| `B-go-d1` | F04 FAIL, F05 FAIL, F07 FAIL, F13 SKIP, TX4 UNSUPPORTED | no text-to-time parsing; bind-time refusal; proxy collapses constraint errors; no batch API |
| `baseline-pg` | TX4 SKIP, F13 SKIP | D1-specific case; F13 needs the fault proxy |

Regenerate after a reviewed run:

```bash
RUN_ID=<run> ./scripts/ci-assert.sh --update
```

Provenance: the goldens were re-measured on the current harness (all three
candidates, 16 cases each). `results/20261219t0330z-nvs8/cases-B-go-d1-local.jsonl`
is older evidence: it predates F13 and records F07 as PASS, which contradicts
`compatibility.md` ("F07 B FAIL on L1 and T2B"). The golden follows the
reproducible measurement, not that stale file.
