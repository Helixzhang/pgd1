# Resource cleanup

## Cloud (verified)

Created this run and deleted:

- Worker `pgd1-t1-20261219t0330z-nvs8` — API GET returns 404 after deletion.
- Worker `pgd1-proxyb-20261219t0330z-nvs8` — API GET returns 404 after deletion.
- D1 `pgd1-20261219t0330z-nvs8-a` (2a6bbb76-1c98-4416-a5e7-848ef4bd8303) — removed.
- D1 `pgd1-20261219t0330z-nvs8-b` (c608bf4b-8225-4738-8be4-4718c760f97a) — removed.

Post-cleanup verification (API, same token):

```json
{"count":2,"names":["ingress-portal-decay","ingrss-sync-backend"]}   // pre-existing workers untouched
{"count":2,"names":["ingress-portal-decay","ingrss_sync_db"]}       // pre-existing D1 untouched
```

No containers, images or DNS records were created. No pre-existing resource was modified.

## Local

- PostgreSQL container `pgd1-pg` for baselines (host port 55432).
- workerd local D1 state under `worker/lab-d1/.wrangler` (gitignored).
- Local fault proxies on 8790/8792/8793 and local shim on 8787 were stopped.

Rerunning the remote stage needs only `scripts/provision.sh` after authorization; names include
the run id and creation is idempotent (existing names are reused, not duplicated).
