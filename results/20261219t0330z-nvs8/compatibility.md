# Compatibility notes (measured on real Cloudflare D1 and local baselines)

Paths: T0 = Go→PostgreSQL 16, T1 = deployed Worker→native Binding→D1,
T2A = Go→A driver REST→D1, T2B = Go→B driver→hardened proxy Worker→D1,
L1 = workerd local D1 (same SQLite engine, local transport).

## Where each difference lives

| Symptom | Layer | Evidence | Another driver fixes it? |
|---|---|---|---|
| `db.Transaction` errors but the row survives | A driver: `d1sql` tx is a no-op (`Commit`/`Rollback` return nil) | TX1/TX2 FAIL on L1 and T2A | Yes: B rejects `Begin`/`BeginTx` (TX1/TX2 PASS) |
| Only duplicate PK maps to `gorm.ErrDuplicatedKey` | A driver error translation | F07 A: unique/FK/NOT NULL arrive as raw `SQLITE_CONSTRAINT` text | B maps everything to HTTP 500, worse |
| Constraint errors collapse to `unexpected status code: 500` | B proxy protocol drops D1 error detail | F07 B FAIL on L1 and T2B | Yes: A preserves the D1 error text |
| `2^53+1` reads back as `2^53`; `MaxInt64` unreadable | D1 platform JSON/JS number bridge | F05 A fails on L1 and T2A | B refuses at bind time (explicit error, still unsupported) |
| DATETIME text cannot scan into `time.Time` | B driver: no text→time parsing | F04 B FAIL | Yes: A parses the known layouts |
| BLOB rejected before the request | B driver `CheckNamedValue` | source `conn.go` | A passes bytes through (not exercised by the schema) |
| `FOR UPDATE` silently dropped | GORM SQLite dialect (both A and B) | TX5: `lock_emitted=false` for both | No. PostgreSQL emits it |
| Nested `SavePoint` is a no-op | A dialector `SavePoint`/`RollbackTo` return nil | TX3 `savepoint_err` empty | B rejects the whole transaction instead |
| One `Batch` call is atomic | A `d1sql.Client.Batch` → D1 batch | TX4 PASS on L1 and T2A (zero-row UPDATE does not abort the insert) | B has no batch API (TX4 UNSUPPORTED) |
| Association create: parent stays, children roll back | GORM association + D1 batch semantics | TX5: `parent_rows=1`, `child_rows=0` | Same for both |
| Slot conflict and idempotency | Application design | F09, F11 PASS everywhere | Both work |
| Lost write response + retry | Transport + application idempotency | F13 PASS on T2A and T2B (`EOF`, one row, retried request resolves the original id) | Both work |

## Native platform behaviour observed

- Every entry point rejects unauthenticated calls: T1 returns 401 without the bearer token.
- The hardened B proxy returns 403 without the `cf-access-client-` pair and 404 for an unknown binding
  name; the upstream example proxy only checked that a JWT header existed, which is why it was replaced.
- A and B never share rows: key written to A is invisible in B and vice versa (4/4 checks).
- `wrangler d1 execute --json` returns `[{results:[{results:[...]}]}]`; scripts normalise both shapes.
- Local workerd rejects `sqlite_version()` ("not authorized to use function"); the T1 worker uses `SELECT 1`.

## Environment

- This host reaches `*.workers.dev` only through `http://192.168.88.103:7897`; shells that lack it
  resolve the name to `2a03:2880:f10d:183:face:b00c:0:25de` and time out. See `network-notes.md`.
- All latency numbers were taken with the proxy active, so T1 and T2A share the same network detour.

## PostgreSQL baseline and migration

F01–F11 and TX1–TX5 pass on PostgreSQL 16 (TX4 is D1-specific and skipped). F14: rows exported from the
real D1 in fixed column order and imported into an empty PostgreSQL database; `control`, `lawyers` and
`appointments` compare row-for-row equal, and F09 passes again on PostgreSQL.
