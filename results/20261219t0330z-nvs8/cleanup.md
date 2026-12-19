# Resource cleanup

## This run

No Cloudflare resources were created: the Wrangler session on this host is not authenticated and
no CLOUDFLARE_API_TOKEN is present. Therefore T1/T2A/T2B/T3 and the remote nonce checks are
BLOCKED, not passed.

Local-only artifacts:

- Docker container `pgd1-pg` (PostgreSQL 16, host port 55432) — remove with
  `docker rm -f pgd1-pg`.
- workerd local D1 state under `worker/lab-d1/.wrangler` (gitignored) — delete the directory.
- No workers were deployed, no images were pushed, no D1 databases were created.

## When the cloud stage runs

`scripts/cleanup.sh` deletes only the workers and D1 databases recorded in
`state/resources.json` for the current RUN_ID, then re-checks with `wrangler d1 list`.
It never deletes by name prefix and never touches pre-existing resources.
