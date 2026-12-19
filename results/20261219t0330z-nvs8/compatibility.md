# Compatibility notes (measured, local stage)

All local runs use workerd's D1 engine (real SQLite) through the same HTTP shapes as production.
Remote Cloudflare runs are not yet authorized (see cleanup.md / checkpoint).

## Where each difference lives

| Symptom | Layer | Evidence | Changes with another driver? |
|---|---|---|---|
| `db.Transaction` returns an error but the row survives | A driver (d1sql tx is a no-op: Commit/Rollback return nil) | TX1/TX2 in cases-A-d1driver-local.jsonl; source d1sql/conn.go | Yes: B rejects Begin/BeginTx before any write (TX1/TX2 PASS) |
| Error types: only duplicate PK maps to gorm.ErrDuplicatedKey | A driver translation | F07 A: pk=duplicated_key, unique/fk/not-null=other with SQLITE_CONSTRAINT text | B returns "unexpected status code: 500" for every constraint (F07 FAIL) |
| Values above 2^53 are rounded (2^53+1 -> 2^53); MaxInt64 unreadable | D1 platform JSON/JS number bridge (also visible through the local workerd binding) | F05 A | No driver fixes it; B rejects at bind time (explicit error) |
| DATETIME text cannot be scanned into time.Time | B driver (no text->time parsing) | F04 B | A parses known formats (F04 PASS) |
| BLOB values rejected | B driver CheckNamedValue | source conn.go | A passes BLOB through base64? untested (no BLOB in schema) |
| `FOR UPDATE` disappears | GORM sqlite dialect (both A and B) | TX5: lock_emitted=false | No; PG emits it |
| Nested savepoints silently no-op | A dialector SavePoint/RollbackTo return nil | TX3 savepoint_err empty | B rejects the transaction |
| One batch call runs atomically | A d1sql.Client.Batch -> D1 /raw batch | TX4 A: zero-row update + insert committed | B has no batch API (TX4 UNSUPPORTED) |
| Association create: parent survives, children roll back | GORM association + D1 batch semantics | TX5: parent_rows=1, child_rows=0 | Same for B |
| Slot conflict and idempotency logic | Application design | F09, F11: 1 insert + 49 conflicts; concurrent same-key retries leave one row | Works on both |
| Lost write response then retry | Transport + application idempotency | F13: first_err EOF, retry resolves original id, rows=1 | Works on both |

## Test-environment limits

- Local workerd D1 is the same SQLite engine but not the same network path, auth, rate limits or
  colo placement. Nothing here proves remote latency or platform errors.
- The local shim (worker/lab-d1) is a test double for the Cloudflare REST envelope. It maps
  `/accounts/:a/d1/database/:d/:id/raw` for A and `POST /DB|/DB2` for B; it is not deployed.
- A/B isolation was enforced with two separate local D1 databases (DB, DB2).

## PostgreSQL baseline

F01-F11, TX1-TX5 pass on PostgreSQL 16 (TX4 is D1-specific and SKIPped). F14: 3 appointments and
2 lawyers exported from D1 in fixed column order and imported into an empty PostgreSQL database;
row-for-row equal, and F09 passes again after the load.

## Remote transport (new)

- `*.workers.dev` is unreachable from this host: DNS resolves the T1 host to
  `2a03:2880:f10d:183:face:b00c:0:25de` (unrelated IPv6 range), `https://workers.dev` times out,
  forced Cloudflare IPv4 under SNI fails, and DoH to cloudflare-dns.com is reset. Recorded in
  `t1-dns.txt`. This is network reachability, not worker failure: both workers deployed
  successfully and were deleted only after evidence capture.
- `api.cloudflare.com` IS reachable, which is why T2A (REST) and `wrangler d1 execute --remote`
  work from this host.
- Local workerd rejects `sqlite_version()`: "not authorized to use function: sqlite_version".
  The T1 baseline uses `SELECT 1` instead.

## T1 worker logic, validated locally (workerd + local D1)

- `/healthz` 200; `/meta` ok; `/control` put/get round-trip; `/book` inserts and returns
  `inserted=true`; `/active` counts one; `/batch` with a zero-row UPDATE and an INSERT returns
  `batch_error=null, rows=1`; FK violations surface as D1_ERROR.
- /active latency on the local binding: n=20, p50 21.7 ms, p95 34.0 ms (not an edge measurement).

