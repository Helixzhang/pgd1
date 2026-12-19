# Cost model (one account)

> Plan gate: this run started on **Workers Free** — the Containers API answered "Deploying
> containers requires the Workers Paid plan" (see `plan-check.md`). The account was moved to
> Workers Paid later so T3 could run, so the numbers below price the plan that is now active.
> On Free there is no subscription fee, Containers are unavailable, and D1 is capped at
> 5M rows read/day, 100k rows written/day, 5 GB storage and 10 databases.

Rates retrieved 2026-12-19 from:
- D1: rows read 25B/mo included then $0.001/M; rows written 50M/mo then $1.00/M; storage 5 GB then $0.75/GB-mo; 100k databases included.
- Workers Paid: $5/mo minimum; 10M requests then $0.30/M; 30M CPU-ms then $0.02/M.
- Containers: 25 GiB-h memory, 375 vCPU-min, 200 GB-h disk included; $0.0000025/GiB-s memory, $0.000020/vCPU-s CPU, $0.00000007/GB-s disk; egress $0.025/GB (NA/EU, 1 TB included) or $0.04/GB (elsewhere, 500 GB included).
- Durable Objects: 1M requests then $0.15/M; 400,000 GB-s then $12.50/M GB-s.

## Formula check

H = projects x sessions/month x (30 + 5)/60. For 4 sessions: 30 projects -> 70 h, 100 projects -> 233.33 h. Both match the expected self-check.
GiB-h = 0.25H (256 MiB instance), GB-h = 2H (2 GB disk), CPU vCPU-s <= 0.0625 x H x 3600, DO GB-s = 0.25 x H x 3600.

## Results

See `costs.csv`. Headlines:

- Light model (4 sessions/month of 35 min), 10 or 30 projects: $5/month total.
- Light, 100 projects: about $5.97/month; container overages only.
- Heavy model (5x sessions), 100 projects: about $20.86/month, dominated by Durable Object duration ($8.13) and CPU at the pessimistic max ($4.80).
- One container polled 24/7 for a month: about $12.60 in usage on top of the $5 minimum.
- Workers, D1 and R2 stay inside included quotas for all modelled sizes (10 MB D1 and 50 MB R2 per project; 100 requests/session).

## Measured container usage (T3)

One lite instance (0.0625 vCPU, 256 MiB, 2 GB disk) served the whole T3 stage. `t3-instances.json`
shows a single instance alive from 06:45:54.669Z to 06:51:15.643Z — 321 s — then `state: stopped`,
which is the platform applying its inactivity timeout rather than a crash.

| Resource | Measured or estimated | Included (Paid) | Share |
|---|---|---|---|
| memory | 0.25 GiB x 1500 s = 0.10 GiB-h (~$0.001) | 25 GiB-h | 0.4% |
| CPU | 0.0625 vCPU x 1500 s = 1.6 vCPU-min (~$0.002) | 375 vCPU-min | 0.4% |
| disk | 2 GB x 1500 s = 0.8 GB-h (~$0.0002) | 200 GB-h | 0.4% |
| Durable Object | 1500 s of a 256 MiB object = 375 GB-s | 400,000 GB-s | <0.1% |
| D1 | ~40 statements, 3 rows stored | 25B reads, 50M writes | negligible |

1500 s is the alive-time estimate for the whole stage (three cold-start rounds of roughly 150 s
each plus the functional suite); only the 321 s window was observed directly, so treat the totals
as ±50%. At list rates the whole overage is about **$0.003** — effectively zero next to the $5/month
subscription Containers require. The expensive shape is a demo that keeps one lite container awake
around the clock, already modelled as `abnormal_keepalive` in `costs.csv` (~$12.60/month).

## Unknowns and caveats

- CPU is billed on active use; without per-session CPU samples the model uses the 1/16 vCPU ceiling, so CPU cost is an upper bound.
- Concurrency: one instance per project is assumed; overlapping projects on one instance need the union of active windows, not the sum.
- Neon and PlanetScale prices were retrieved on 2026-12-19 and are reflected in the fallback section below.
- $5 is a minimum subscription, not a cap: D1 rows written, DO duration and Containers CPU can exceed it under load.


## PostgreSQL fallback, now with verified prices

| Option | Price | Included | Fit for the demo model |
|---|---|---|---|
| Neon Free | $0 | 100 projects, 100 CU-hours each, 1 GB storage each, 20 GB total, scale-to-zero after 5 min | 10/30/100 light demos fit at $0; cold resume adds a few hundred ms to the first query |
| Neon Launch | $0.106/CU-hour, $0.35/GB-month, no monthly minimum | pay as you go | 100 light demos ≈ 58 CU-hours ≈ **$6.18** compute + ~$0.35 storage ≈ **$6.5/month** |
| PlanetScale Postgres PS-5 | $5/month single node | 10 GB disk per cluster | one shared instance for all demos ≈ **$5/month** |

For the light model (4 sessions × 35 min, 0.25 CU), the PostgreSQL fallback costs the same order as
Cloudflare ($5–6.5 vs $5.0–6.0 per month for 10–100 demos), while keeping real transactions, row locks,
typed errors and zero driver adaptation. The Cloudflare route pays for edge proximity and per-project
isolation, not for lower cash cost.

Caveats: Neon free-tier eligibility and the exact CU draw of a demo are estimates, not measurements from
this run; PlanetScale prices exclude egress and backups beyond the included allowance.

