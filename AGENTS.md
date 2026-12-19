# AGENTS.md

Operational guide for agents working in this repo or borrowing its results.
Read this before writing D1 code, before rerunning anything, and before
changing an existing conclusion.

## What this repo is

- A measurement harness plus its evidence: `harness/` (business cases),
  `adapters/lab-a|lab-b` (drivers), `worker/*` (Workers and one container),
  `scripts/*` (how each path is driven), `results/<run>/` (what came out).
- It is **not** a library. Do not import it into product code and do not vendor
  `harness/`. Take the verdict, the two-code-point swap, and the rules below.
- The verdict is `results/20261219t0330z-nvs8/decision.md`. Compatibility facts
  per path are in `results/20261219t0330z-nvs8/compatibility.md`.

## The decision, as of run 20261219t0330z-nvs8

Use driver A (`cnb.cool/114514n/D1Driver` v0.4.0, MIT) behind a Repository
facade. D1 carries low-frequency demo CRUD only; the signed product returns to
PostgreSQL. B (`mdmourao/go-d1` v0.0.14) stays as a comparison, not a choice. C
(intmian) has no license, so it is unusable. **No PG wire-protocol proxy**
(`pgd1`) is built: the native SQL surface is four shapes, GORM covers the rest,
and no "several unmodifiable PG clients" requirement was ever observed.

Do not reopen the decision without new measured evidence. If you have it, add a
case in `harness/cases_*.go`, record the run under a new `RUN_ID`, and update
`decision.md`; do not edit old evidence files in place.

## Hard rules when writing code that touches D1

| Rule | Why (measured) |
|---|---|
| Never call `db.Transaction` / `Begin` / `BeginTx` on A | `d1sql` transactions are no-ops: the closure errors, `Commit`/`Rollback` return nil, the row survives (TX1/TX2 FAIL on local and real D1) |
| Do every atomic multi-write through `d1sql.Client.Batch` | TX4 PASS on real D1: one batch commits together, a zero-row UPDATE does not abort the following INSERT |
| Do not use nested savepoints | `SavePoint`/`RollbackTo` are no-ops on A (TX3 records an empty error) |
| Application-generated `TEXT` primary keys | avoids `SERIAL`/`AUTOINCREMENT`, so the PG move needs no id regeneration |
| Keep integers below 2^53 | the D1 transport is JSON/JS numbers: A silently rounds (`2^53+1` reads back as `2^53`, `MaxInt64` unreadable), B rejects at bind (F05 FAIL on both) |
| Decide conflicts from `RETURNING` and `RowsAffected`, never from error types | A maps only duplicate-PK to `gorm.ErrDuplicatedKey`; unique/FK/NOT NULL arrive as raw SQLite text; through B they collapse to `unexpected status code: 500` (F07) |
| Do not rely on row locks or `FOR UPDATE` | GORM's SQLite dialect drops the clause silently (TX5 records `lock_emitted=false`); the same code becomes a real lock on PG, so behavior changes across the swap |
| Keep DDL in the SQLite/PostgreSQL intersection | `migrations/d1.sql` and `migrations/pg.sql` are byte-identical; `ON CONFLICT ... WHERE ... DO NOTHING RETURNING` works on both |
| Only `?` vs `$n` may differ between dialects | that is the whole job of `harness/sql.go` `Dialect.Bind()` |

## What D1 cannot do, whatever the driver

- interactive transactions, nested savepoints, row locks, `SERIALIZABLE`;
- precise constraint error codes (use `RETURNING` / affected rows);
- integers outside the 2^53 JSON range (use `TEXT` or clamp);
- with B specifically: `DATETIME` text does not scan into `time.Time` (F04),
  and BLOB is rejected in `CheckNamedValue` before the request is sent.

Platform behaviour worth not rediscovering: unauthenticated calls to the T1
Worker return 401; the hardened B proxy returns 403 without the
`cf-access-client-` pair and 404 for an unknown binding; A and B never see each
other's rows; Cloudflare Containers need the Workers Paid plan and have no
region choice, so cross-Pacific latency dominates (`t3-cloud.md`,
`plan-check.md`).

## The two code points that make PostgreSQL the escape hatch

Everything else stays put because the dialect difference was pushed into one
function and the capability differences into `Backend` fields
(`harness/backend.go`):

```go
// D1
gorm.Open(d1.New(d1.Config{DBConfig: cfg}), &gorm.Config{SkipDefaultTransaction: true})
Batch: func(ctx context.Context, s []harness.Stmt) error { return client.Batch(ctx, ...) }

// PostgreSQL
gorm.Open(postgres.Open(dsn), cfg)
Batch: func(ctx context.Context, s []harness.Stmt) error { return db.Transaction(...) }
```

Before swapping, export with `harness/export.go` (`NeutralTables` fixes column
order) and replay `scripts/migrate-check.sh`, which imports into an empty
PostgreSQL, compares table by table, and reruns the business suite there.

## How to verify anything you change

```bash
./scripts/preflight.sh                 # toolchain and credentials snapshot
RUN_ID=$(date -u +%Y%m%dt%H%M%Sz) ./scripts/local.sh   # PG + workerd D1, A and B
./scripts/ci-assert.sh                 # statuses must equal ci/golden
```

The gate is **not** "zero FAIL". F05, TX1, TX2 on A and F04, F05, F07 on B are
recorded platform facts. `ci-assert.sh` diffs the measured `case_id -> status`
mapping against `ci/golden/*.tsv` and fails on drift in either direction, so a
new FAIL is a regression and a fixed FAIL means documentation is stale.

- Add a case? Run it, review the result, then `./scripts/ci-assert.sh --update`.
  Never regenerate goldens to make a red run green.
- `RUN_ID` for local runs is auto-generated when unset; cloud scripts refuse an
  auto id because it cannot match `state/resources.json`.
- Nothing here hardcodes a host: proxy, node, state and results roots come from
  `LAB_PROXY`, `NODE_BIN_DIR`, `PGD1_STATE`, `PGD1_RESULTS`. See README.

## Evidence map

| File (`results/20261219t0330z-nvs8/`) | Question it answers |
|---|---|
| `decision.md` | what was chosen, why, exit conditions, cost model |
| `compatibility.md` | symptom -> which layer owns it -> whether another driver fixes it |
| `cases-*.jsonl` | one record per case: status, duration, cause, evidence file |
| `d1-dump-remote.jsonl`, `cases-pg-after-migration.jsonl` | the D1 -> PostgreSQL round trip |
| `t3-cloud.md`, `t3-instances.json` | hosted container route, cold starts, egress block |
| `costs.md`, `cleanup.md` | what a cloud run creates and what was deleted |
| `network-notes.md` | why some shells time out on `*.workers.dev` |

## Repo conventions (non-negotiable while working here)

- `state/` is private (credentials, resource manifests, run checkpoint) and is
  gitignored. Never commit it, never print its contents, only presence checks.
- `results/` is append-only evidence. New run, new `RUN_ID`; do not rewrite the
  jsonl or markdown of a finished run, and do not "confirm" a reported result by
  rerunning it.
- Cloud layers cost money and touch a shared account: `scripts/provision.sh`,
  `functional.sh`, `t3-cloud.sh` run only when asked, and `scripts/cleanup.sh`
  must follow. A Cloudflare run is not done until cleanup reports 404/0.
- Three Go modules, pinned toolchain (`GOTOOLCHAIN=go1.27.5`), node 24,
  wrangler 4.176.0 from `package-lock.json`. `bin/` and `node_modules/` are
  generated; build, do not commit.
- Do not add a PG wire protocol shim, a SQL translator, or a second ORM layer.
  The measurements exist to keep that scope closed.
