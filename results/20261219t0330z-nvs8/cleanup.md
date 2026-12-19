# Resource cleanup

## Cloud (verified by API after deletion)

Created for this run and deleted:

- Worker `pgd1-t1-20261219t0330z-nvs8` — GET returns 404.
- Worker `pgd1-proxyb-20261219t0330z-nvs8` — GET returns 404.
- D1 `pgd1-20261219t0330z-nvs8-a` (66a0a28d-fac7-49f4-99f6-6c1054b28dc2).
- D1 `pgd1-20261219t0330z-nvs8-b` (74823b25-a609-48b5-b3f5-ab2cfaf7cc25).

Post-cleanup listing with the same token:

```json
{"count":2,"names":["ingress-portal-decay","ingrss-sync-backend"]}   // pre-existing workers, untouched
{"count":2,"names":["ingress-portal-decay","ingrss_sync_db"]}       // pre-existing D1, untouched
```

An earlier attempt in this run had already created and deleted a first pair of databases
(`2a6bbb76-…`, `c608bf4b-…`); the names are reused, not duplicated, because
`scripts/provision.sh` looks the name up before creating.

No containers, images, DNS records or Access policies were created. No pre-existing
resource was modified.

## Local

- PostgreSQL container `pgd1-pg` (host port 55432) for the baselines and the migration target.
- `worker/lab-d1/.wrangler` workerd state (gitignored).
- Fault proxies on 8790/8792/8793/8801/8802 and the local shim on 8787 — stopped.
- No service is left listening on the lab ports.

Reproducing the remote stage needs only an authorized token plus `scripts/provision.sh`
(idempotent), then `remote-smoke.sh`, `functional.sh`, `bench.sh`, `migrate-check.sh`,
`cleanup.sh`.
