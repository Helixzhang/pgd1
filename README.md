# pgd1

Research project: can a Go + GORM business layer target Cloudflare D1 the way it targets
PostgreSQL, and what does switching back to PostgreSQL cost?

Status: the measured stage is complete — PostgreSQL baseline, local workerd D1 through two
drivers, and the real Cloudflare paths T1 (Worker→native Binding→D1), T2A (driver REST→D1),
T2B (driver→hardened proxy→D1) plus the D1→PostgreSQL migration. T3 (Containers) is open
because the current API token has no Containers permission. Verdict and numbers:
`results/20261219t0330z-nvs8/decision.md`.

Short version: use `cnb.cool/114514n/D1Driver` v0.4.0 (MIT) behind a Repository facade —
no `db.Transaction`, atomic multi-writes through `d1sql.Client.Batch`, TEXT primary keys,
values below 2^53 — for low-frequency demos, and return to PostgreSQL for the signed product.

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
| `scripts/` | preflight, local, provision, remote-smoke, functional, bench, migrate-check, report, cleanup |
| `results/<run_id>/` | Sanitized JSONL/CSV, compatibility, decision, costs, cleanup |

## Rerun

```bash
./scripts/preflight.sh
RUN_ID=$(sed -n 's/^run_id=//p' state/run_id.env) ./scripts/local.sh
./scripts/provision.sh && ./scripts/remote-smoke.sh
./scripts/functional.sh && ./scripts/bench.sh
./scripts/migrate-check.sh remote pgd1_mig
./scripts/report.sh && ./scripts/cleanup.sh
```

Remote stages need `CLOUDFLARE_API_TOKEN` + `CLOUDFLARE_ACCOUNT_ID` in `state/cloudflare.env`
(Workers Scripts:Edit and D1:Edit). This host reaches `*.workers.dev` only through its HTTP
proxy; `scripts/lib/common.sh` exports it. `state/` is private and never committed.
