# Network notes (this host)

- `*.workers.dev` is only reachable through the host HTTP proxy
  `http://192.168.88.103:7897`, which is defined in `/etc/environment` and therefore
  absent from non-login shells. A shell without those variables gets a poisoned
  resolution (the T1 name resolved to `2a03:2880:f10d:183:face:b00c:0:25de`) and every
  request times out. With the proxy: `workers.dev` answers 301, the deployed worker 200.
- `api.cloudflare.com` answers directly as well, so earlier REST measurements ran without
  the proxy hop while the worker measurements could not run at all. The numbers below were
  all taken with the proxy active, so both paths share the same network detour.
- `scripts/lib/common.sh` now exports the proxy (and keeps `127.0.0.1` out of it), so
  wrangler, curl and the Go drivers use the same path.
- D1 reported `served_by: v3-prod`, `served_by_region: APAC`, `served_by_colo: HKG` for this
  run's database, so the measured ~710 ms floor is the path from this host to Hong Kong plus the
  proxy hop, not a database cost.
- The earlier run's claim "workers.dev unreachable, T1/T2B blocked" was a harness bug in the
  test shell, not a platform finding. It is superseded by this file.
