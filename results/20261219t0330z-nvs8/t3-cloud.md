# T3: container → WorkerEntrypoint → D1, on real Cloudflare Containers

This is the stage `t3-local.md` could not reach: a platform-hosted container, pulled from the
Cloudflare registry, running the same Go binary that `worker/t3-container` builds, with D1
reached through an intercepted in-process Worker entrypoint. Evidence: `t3-cloud.jsonl`,
`t3-instances.json`. Reproduce with `scripts/t3-cloud.sh` then `scripts/t3-verify.sh`.

Scope: the container runs worker/t3-container/main.go, which speaks its own small HTTP contract
(POST http://d1.internal/query) instead of GORM. T3 therefore measures the platform side -- image
pull, container lifecycle, the intercepted D1 route, cold start, egress policy -- plus the booking
logic end to end. It does not re-measure the A/B drivers; those numbers stay with T1/T2A/T2B, which
is why the driver scoring in decision.md is unchanged.

Account note: `plan-check.md` recorded `Deploying containers requires the Workers Paid plan`
on this account. The account is now on Workers Paid, which is why the same API accepts this
deployment; the gate was the plan, not the token.

## Deployed topology

```
client (this host, through its HTTP proxy)
   │  GET/POST https://pgd1-t3-20261219t0330z-nvs8.jyt769199221.workers.dev/…
   ▼
Worker fetch()                      ← bearer token required on every data route
   │  CONTAINER_APP.idFromName("pgd1-app")   one stable object, one container
   ▼
Durable Object ContainerApp (sqlite storage)
   │  ctx.container.start({ instance:"lite", enableInternet:false })
   │  getTcpPort(8080).fetch(…)        http://container/healthz, /appointments, /slots
   ▼
container: Go binary on :8080       ← boot_id issued here, D1_URL=http://d1.internal
   │  POST http://d1.internal/query  {sql, params}
   ▼
D1Gateway (WorkerEntrypoint)        ← token check (403), statement allow-list (400), env.DB
   │
   ▼
D1 database pgd1-t3-20261219t0330z-nvs8 (a6039605-…, created with --location apac)
```

`interceptOutboundHttp("d1.internal", exports.D1Gateway)` is registered before `start()`, so the
container has no route to the internet at all and D1 is reachable only through the entrypoint.
The gateway is not exposed publicly, which is why the suite records
`G_gateway_internal_only INFO` instead of re-running the G1–G3 gateway cases from T3-local.

`INACTIVITY_MS=30000` for this run, so a cold start is reachable without waiting minutes.

## Instance facts (from the Containers API)

| Field | Value |
|---|---|
| application | `93cee630c21e49b4bcc2b22a1849683d`, name `pgd1-app` |
| instance | `dc4df6915b09b8687a3a9e7db753962259b206a0e082129d4e9b8ab708041153` |
| image | `registry.cloudflare.com/ec890a0873643f5ee2fb82e4de3763b6/pgd1-t3-20261219t0330z-nvs8-containerapp-base@sha256:a98cebee…` |
| size | lite — 0.0625 vCPU, 256 MiB memory, 2000 MB disk |
| location | **sjc07 / WNAM** (San Jose) |
| observed lifetime | started 06:45:54.669Z, stopped 06:51:15.643Z → 321 s, then `state: stopped` |

Two facts worth keeping: the image came from the Cloudflare registry (so `wrangler deploy`
built and pushed it, and the platform pulled it), and the placement `WNAM` is not chosen by us
— containers have no region pin, while the D1 database was created `--location apac` and this
run's D1 reads were served from HKG/APAC in the earlier stages.

## Functional suite (14 PASS, 0 FAIL)

| Case | Result | Detail |
|---|---|---|
| F15a container health | PASS | `boot_id` from the container process, 824.7 ms |
| F15b book | PASS | 201, row created, 887.9 ms |
| F15c slots after book | PASS | active = 1 |
| F15d idempotent replay | PASS | same id, `IDEMPOTENT_REPLAY` |
| F15e same key, different payload | PASS | 409 `IDEMPOTENT_CONFLICT` |
| F15f second user, same slot | PASS | 409 `SLOT_TAKEN` |
| F15g 20-way race for one slot | PASS | 1 × 201, 19 × 409, active = 1 |
| F15h cancel by a foreign user | PASS | changes = 0 |
| F15i cancel by the owner | PASS | changes = 1 |
| F15j slot freed | PASS | active = 0 |
| F15k rebook with a new key | PASS | 201 |
| F15l latency, worker → container → D1 | PASS | n=30, p50 926.9 ms, p95 993.1 ms, max 1011.5 ms |
| F15m row total, read straight from D1 | PASS | rows = 3, counted by `wrangler d1 execute`, not by the app |
| F15p unauthenticated data routes | PASS | `/appointments` 401, `/slots` 401, `/_meta` 401, `POST /appointments` 401 |
| F15q `/healthz` without a token | INFO | 200, by design; it starts the container but returns only `boot_id` |
| F15o egress probe | INFO | `reachable: false` |

The race, idempotency, cancel and rebook cases are the same assertions used in T1/T2A/T2B, so the
container path is comparable case-by-case with the Worker path, not just in aggregate.

## Three cold starts

Each round: warm the instance with one request, then **zero** traffic, then a single `/healthz`.

| Round | boot_id | first response | data after the restart |
|---|---|---|---|
| 1 | `boot-783fb1cee5ba34e9` | 1117 ms | active = 1 |
| 2 | `boot-92e9d19f697bbe4e` | 1069 ms | active = 1 |
| 3 | `boot-ac85c304ebb9a0a7` | 1026 ms | active = 1 |

A different `boot_id` every round means the container process really was destroyed and created
again; `active = 1` afterwards means the booking state lives in D1, not in the container.

Methodology warning, learned the hard way: **polling `/_meta` keeps the Durable Object awake.**
Each poll re-arms the inactivity timer, so a stop-watching loop never observes `running: false`
— two earlier attempts reported "did not stop within 200 s" for exactly this reason. The working
sequence is silence for 130 s (more than `INACTIVITY_MS`), one query of `running`, then the
measured request. `scripts/t3-verify.sh` still contains the polling loop; the numbers above were
taken with the idle-then-check sequence instead.

## `enableInternet: false` holds

F15o asks the container to fetch `https://example.com`:

```json
{"reachable": false,
 "error": "Get \"https://example.com\": dial tcp: lookup example.com on 1.1.1.1:53: no such host"}
```

The container gets a nameserver but no route: resolution itself fails. So the container can reach
`d1.internal` (intercepted in-process) and nothing on the public internet.

## What the 927 ms is made of

Same host, same proxy, for comparison: T1 `/healthz` p50 709.6 ms (no database), T1 binding read
879.4 ms, T2A REST 1307.4 ms.

| Segment | Approx. | Basis |
|---|---|---|
| this host → Cloudflare edge (via proxy) | ~710 ms | T1 `/healthz` floor, unchanged |
| edge → Durable Object → container HTTP hop | ~115 ms | 824.7 ms healthz − 710 ms |
| container in sjc07 → D1 in APAC/HKG | ~100 ms | 926.9 ms slots read − 824.7 ms healthz |
| container boot + first SQL on a cold instance | ~290 ms | 1117 ms cold − 825 ms warm |

So the premise that mattered for the decision holds: **the ORM and the container hop are cheap,
the ocean is not.** A container and its D1 database on different continents cost about 100 ms per
query, and the host-to-edge detour costs 710 ms before any code runs. The first is fixable by
moving the D1 database into the container's region; the second is a property of where the client
sits.

## What T3 proves and does not prove

Proves: a Go binary ships as a Cloudflare container image and runs there; the intercepted
WorkerEntrypoint gives it D1 with the same token check and statement allow-list as the local
gateway; booking, idempotency, race handling, cancel and rebook behave identically to the Worker
path; state survives container destruction; a cold start costs about 1.0–1.1 s end-to-end from
this host including the network; `enableInternet: false` blocks egress; the bearer token gates
every data route.

Does not prove: p99 or sustained load (30 samples, one instance, one client); multi-instance
scheduling under concurrency; actual billing (the model in `costs.md` is still a model); container
region pinning (it landed in WNAM with no knob to move it — pairing it with D1 means moving the D1
side instead, and that is untested); Durable Object sqlite durability under eviction. Also
untested: what a request arriving exactly at the inactivity boundary sees — that the stop is
graceful for *idle* instances is a design statement here, not a measurement.
