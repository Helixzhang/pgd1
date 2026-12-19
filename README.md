# pgd1

Research project: can a Go + GORM business layer target Cloudflare D1 the same way it targets
PostgreSQL, and what does switching back to PostgreSQL cost?

Current status: local stage complete (PostgreSQL baseline, workerd D1 through two drivers,
transaction/race/idempotency/type evidence, D1-to-PostgreSQL round trip). Cloudflare cloud stages
are BLOCKED until this host is authorized; see `results/20261219t0330z-nvs8/decision.md`.

## Layout

| Path | Content |
|---|---|
| `harness/` | Shared business cases, assertions, export/load, fault proxy |
| `adapters/lab-a` | D1Driver v0.4.0 (REST) adapter |
| `adapters/lab-b` | go-d1 v0.0.14 (Worker proxy) adapter |
| `migrations/` | Shared DDL for D1 and PostgreSQL |
| `worker/lab-d1` | Local REST/binding shim on workerd D1 |
| `worker/t1-baseline` | Native-binding baseline Worker (deployable) |
| `worker/proxy-b` | Hardened go-d1 proxy with shared-secret identity |
| `scripts/` | preflight, local, provision, remote-smoke, functional, bench, report, cleanup |
| `results/<run_id>/` | Sanitized JSONL/CSV, compatibility, decision, costs, cleanup |

## Rerun

```bash
./scripts/preflight.sh
RUN_ID=$(sed -n 's/^run_id=//p' state/run_id.env) ./scripts/local.sh
RUN_ID=... ./scripts/report.sh
```

Remote stages need `npx wrangler login` or `CLOUDFLARE_API_TOKEN` + `CLOUDFLARE_ACCOUNT_ID`.
`state/` is private and never committed.
