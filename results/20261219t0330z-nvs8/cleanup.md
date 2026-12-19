# Resource cleanup

## Cloud (verified by API after deletion)

Created for this run and deleted:

- Worker `pgd1-t1-20261219t0330z-nvs8` — GET returns 404.
- Worker `pgd1-proxyb-20261219t0330z-nvs8` — GET returns 404.
- D1 `pgd1-20261219t0330z-nvs8-a` (66a0a28d-fac7-49f4-99f6-6c1054b28dc2).
- D1 `pgd1-20261219t0330z-nvs8-b` (74823b25-a609-48b5-b3f5-ab2cfaf7cc25).
- T3 worker `pgd1-t3-20261219t0330z-nvs8` — GET returns 404.
- T3 container application `93cee630c21e49b4bcc2b22a1849683d` (`pgd1-app`) — GET returns 404,
  `containers/applications` now lists 0. Its lite instance (`dc4df691…`, sjc07) was stopped by
  the platform's inactivity timeout before the delete.
- T3 D1 `pgd1-t3-20261219t0330z-nvs8` (a6039605-75b2-435d-afb8-11cbd1bb263b).

Post-cleanup listing with the same token:

```json
{"workers":  ["ingress-portal-decay","ingrss-sync-backend"]}   // pre-existing, untouched
{"d1":       ["ingress-portal-decay","ingrss_sync_db"]}       // pre-existing, untouched
{"containers": 0}                                           // nothing left of T3
```

The container image pushed to the Cloudflare registry went with the application; no separate image
store entry, DNS record or Access policy was created for it.

An earlier attempt in this run had already created and deleted a first pair of databases
(`2a6bbb76-…`, `c608bf4b-…`); the names are reused, not duplicated, because
`scripts/provision.sh` looks the name up before creating.

No pre-existing resource was modified.

## Local

- PostgreSQL container `pgd1-pg` (host port 55432) for the baselines and the migration target.
- `worker/lab-d1/.wrangler` workerd state (gitignored).
- Fault proxies on 8790/8792/8793/8801/8802 and the local shim on 8787 — stopped.
- The T3-local docker container and the local gateway Worker — stopped.
- No service is left listening on the lab ports.

Reproducing the remote stages needs only an authorized token plus `scripts/provision.sh`
(idempotent), then `remote-smoke.sh`, `functional.sh`, `bench.sh`, `migrate-check.sh`; the hosted
container stage is `t3-cloud.sh` then `t3-verify.sh` (Workers Paid required), and `cleanup.sh`
removes both sets.
