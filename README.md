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
| `backend/` | The service built on this verdict: one store, `BACKEND=d1\|pg`, same DDL (see `backend/README.md`) |
| `worker/t3-backend` | That same backend image behind a Durable Object, D1 reached through an intercepted WorkerEntrypoint |
| `AGENTS.md` | Rules for agents: the decision, D1 constraints, how to verify |
| `ci/golden/` | Recorded case statuses per candidate, see its README |
| `scripts/` | preflight, local, ci-assert, provision, remote-smoke, functional, bench, migrate-check, t3-local, t3-cloud, t3-verify, report, cleanup, backend-smoke, backend-cloud |

## Rerun

```bash
./scripts/preflight.sh
RUN_ID=$(date -u +%Y%m%dt%H%M%Sz) ./scripts/local.sh   # pg + workerd d1, drivers A and B
./scripts/ci-assert.sh                               # statuses must equal ci/golden

# cloud layers: need an account, see the table below
./scripts/provision.sh && ./scripts/remote-smoke.sh
./scripts/functional.sh && ./scripts/bench.sh
./scripts/migrate-check.sh remote pgd1_mig
./scripts/t3-local.sh          # Docker container → local Worker → local D1
./scripts/t3-cloud.sh && ./scripts/t3-verify.sh   # hosted container (Workers Paid required)
./scripts/report.sh && ./scripts/cleanup.sh

# the backend itself, offline, on either backend
./scripts/backend-smoke.sh d1                        # workerd D1
./scripts/backend-smoke.sh pg                        # PostgreSQL container

# the same backend on Cloudflare Containers (Workers Paid; cleanup removes it)
./scripts/backend-cloud.sh deploy                    # build, deploy, verify
./scripts/backend-cloud.sh cleanup
```

Every stage reads its host-specific settings from the environment, so the same
scripts run on a bare runner and on a workstation with a proxy:

| Variable | Default | Purpose |
|---|---|---|
| `RUN_ID` | `local-<utc>` | evidence directory; cloud scripts refuse an auto id |
| `LAB_PROXY` | unset = direct | outbound HTTP(S) proxy; `LAB_NO_PROXY` keeps loopback and LAN direct |
| `NODE_BIN_DIR` | `PATH` | node install to prefer, must be >= 22 |
| `PGD1_STATE`, `PGD1_RESULTS` | `state/`, `results/` | private state and evidence roots |
| `GOPROXY`, `GOTOOLCHAIN` | `goproxy.cn,direct`, `go1.27.5` | module fetch and toolchain pin |
| `PG_CONTAINER`, `PG_DSN`, `PG_WAIT_SECONDS` | `pgd1-pg`, localhost:55432, 60 | baseline PostgreSQL |

`state/cloudflare.env` is loaded when present (private, gitignored). It holds
`CLOUDFLARE_API_TOKEN`, `CLOUDFLARE_ACCOUNT_ID`, and on a proxied host
`LAB_PROXY` / `LAB_NO_PROXY`. CI has no such file: the job environment carries
the same names, and absence of `LAB_PROXY` means a direct connection.

## CI

`.github/workflows/verify.yml` runs the offline layer on every push and pull
request: `npm ci`, three `go build`s, `postgres:16-alpine` in docker,
`wrangler dev` D1, then `scripts/ci-assert.sh`.

The assertion is deliberately not "zero FAIL". D1 has platform limits that the
harness records as failures (F05, TX1, TX2 on A; F04, F05, F07 on B), so the
check is that the measured `case_id → status` mapping equals `ci/golden`, in
both directions. See `ci/golden/README.md`.

Cloud layers stay manual: they need a Cloudflare account, a Paid plan for
Containers, and secrets a pull request from a fork cannot inherit.
