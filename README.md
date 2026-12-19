# pgd1

Research project: can a Go + GORM business layer target Cloudflare D1 the way it targets
PostgreSQL, and what does switching back to PostgreSQL cost?

Status: measured stage complete. PostgreSQL baseline, local workerd D1 through two drivers,
real Cloudflare paths T1 (Worker→native Binding→D1), T2A (driver REST→D1), T2B (driver→hardened
proxy→D1), the D1→PostgreSQL migration, and the container→Worker→D1 link both locally and on
platform-hosted Containers (T3: 14 PASS, three cold starts at 1026–1117 ms, egress blocked,
container in WNAM against D1 in APAC). Verdict: `results/20261219t0330z-nvs8/decision.md`.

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
| `worker/t3-container` | Go container image + DO/WorkerEntrypoint variant (deployable on a Paid account) |
| `worker/t3-gateway` | Local Worker that serves D1 to a container over HTTP |
| `worker/t3-local` | Container test client (`check.py`) |
| `scripts/` | preflight, local, provision, remote-smoke, functional, bench, migrate-check, t3-local, t3-cloud, t3-verify, report, cleanup |

## Rerun

```bash
./scripts/preflight.sh
RUN_ID=$(sed -n 's/^run_id=//p' state/run_id.env) ./scripts/local.sh
./scripts/provision.sh && ./scripts/remote-smoke.sh
./scripts/functional.sh && ./scripts/bench.sh
./scripts/migrate-check.sh remote pgd1_mig
./scripts/t3-local.sh          # Docker container → local Worker → local D1
./scripts/t3-cloud.sh && ./scripts/t3-verify.sh   # hosted container (Workers Paid required)
./scripts/report.sh && ./scripts/cleanup.sh
```

Remote stages need `CLOUDFLARE_API_TOKEN` + `CLOUDFLARE_ACCOUNT_ID` in `state/cloudflare.env`
(Workers Scripts:Edit, D1:Edit, and a Paid plan for Containers). This host reaches
`*.workers.dev` only through its HTTP proxy; `scripts/lib/common.sh` exports it and keeps
loopback plus the docker/LAN ranges out of it. `state/` is private and never committed.
