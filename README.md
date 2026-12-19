# pgd1

Research project: can a Go + GORM business layer target Cloudflare D1 the same way it targets
PostgreSQL, and what does switching back to PostgreSQL cost?

This repository holds the measurement harness, candidate adapters, minimal Worker/container
fixtures, migrations, and sanitized results. It does not contain credentials, private resource
manifests, or the private task book (ignored).

## Layout

| Path | Content |
|---|---|
| `harness/` | Shared business cases and assertions (one Go module) |
| `adapters/` | One independently runnable adapter per candidate driver |
| `fixtures/`, `migrations/` | Synthetic seed data, D1/PG DDL |
| `worker/`, `container/` | Baseline D1 Worker, protected proxy, Go container image |
| `scripts/` | preflight, local, provision, remote-smoke, functional, bench, report, cleanup |
| `state/` | Private run state (gitignored) |
| `results/<run_id>/` | Sanitized JSONL/CSV, case tables, decision notes |

## Status

Work in progress. See `state/checkpoint.md` locally and `results/` for published evidence.

## Rerun

Every script is executable end to end; remote stages require an explicit `RUN_ID` and an
authorized Cloudflare account.
