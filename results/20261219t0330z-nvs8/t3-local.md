# T3-local: container → Worker gateway → D1, on this machine

Cloudflare Containers cannot run on this account (Workers Free, see `plan-check.md`), and
`wrangler dev`'s local container runtime does not work here either: it builds the image and
starts the egress sidecar (`cloudflare/proxy-everything`) but never creates the application
container, so every `ctx.container.getTcpPort()` call ends in "container did not become ready".
Tried `instance` lite and basic, `enableInternet` true and false, with the documented
`containers[].images` shape and with `interceptOutboundHttp` registered before `start()`.

What did run is the same topology, assembled from parts that work locally:

```
python test client ──► docker container (Go, :8080)
                              │  HTTP POST http://d1.internal:8788/query
                              ▼
                    wrangler dev Worker, D1 binding (workerd D1)
```

- The container is a real Docker image (`worker/t3-container`), built from the same Go source
  that a deployed container would run.
- The gateway (`worker/t3-gateway`) is the same handler as the container's `D1Gateway`
  WorkerEntrypoint: it rejects requests without `x-container-token`, and rejects any statement
  that is not SELECT/INSERT/UPDATE/WITH.
- The container reaches it through the docker bridge address, so the host loopback is not the
  path a real container would use either.

## Results (run `20261219t0330z-nvs8`, `results/.../t3-local.jsonl`)

| Case | Result | Detail |
|---|---|---|
| G1 gateway rejects requests without the container token | PASS | 403 |
| G2 gateway executes SELECT | PASS | `SELECT 1` → 1 |
| G3 gateway refuses `DELETE` | PASS | 400 |
| F15a container health | PASS | boot id issued, 2.7 ms |
| F15b book | PASS | 201, row created |
| F15c slots after book | PASS | active = 1 |
| F15d idempotent replay | PASS | same id, `IDEMPOTENT_REPLAY` |
| F15e same key, different payload | PASS | 409 `IDEMPOTENT_CONFLICT` |
| F15f second user, same slot | PASS | 409 `SLOT_TAKEN` |
| F15g 20-way race for one slot | PASS | 1 × 201, 19 × 409, active = 1 |
| F15h cancel by a foreign user | PASS | changes = 0 |
| F15i cancel by the owner | PASS | changes = 1 |
| F15j slot freed | PASS | active = 0 |
| F15k rebook with a new key | PASS | 201 |
| F15l latency, container → gateway → D1 | PASS | n=30, p50 30.9 ms, p95 49.5 ms, max 51.6 ms |
| F15m row total | PASS | 3 |
| F15n restart | PASS | new boot id, data still present |
| F15o egress probe to example.com | INFO | unreachable, but because this host needs a proxy, not because of platform policy |

## What this does and does not prove

Proves: the container-side code, the HTTP contract with the gateway, token rejection, statement
allow-listing, the booking/idempotency/cancel logic running inside a container process, and that
the gateway's D1 writes are visible to a restarted container.

Does not prove: platform container placement, image pull from the Cloudflare registry,
`enableInternet: false` enforcement, DO-managed lifecycle and inactivity sleep, boot time on real
hardware, or billing. The restart above is a manual `docker restart`, not a platform sleep wake.
