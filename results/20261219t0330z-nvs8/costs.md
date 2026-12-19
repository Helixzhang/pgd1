# Cost model (Workers Paid, one account)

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

## Unknowns and caveats

- CPU is billed on active use; without per-session CPU samples the model uses the 1/16 vCPU ceiling, so CPU cost is an upper bound.
- Concurrency: one instance per project is assumed; overlapping projects on one instance need the union of active windows, not the sum.
- Neon free-tier and PlanetScale Postgres prices were NOT verified in this run (the Neon page timed out); the fallback comparison is therefore UNVERIFIED.
- $5 is a minimum subscription, not a cap: D1 rows written, DO duration and Containers CPU can exceed it under load.
