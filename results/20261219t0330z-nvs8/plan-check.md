# Plan check (why T3 stops here)

> Superseded in part: this file records the plan gate as it stood earlier in the run. The account
> was later moved to Workers Paid and T3 was deployed and verified on hosted Containers — see
> `t3-cloud.md`. The API responses below are kept as the evidence for why T3 was skipped at the
> time, not as a current statement about the account.

Retrieved 2026-12-19 with the project token, account alias `authorized-test-account`.

```console
$ wrangler containers list
{"error":"{\"error\":\"Unauthorized: You do not have access to Cloudflare Containers.
 Deploying containers requires the Workers Paid plan. Upgrade your plan at
 https://dash.cloudflare.com/?to=/:account/workers/plans\"}"}

$ curl .../accounts/<account>/containers/applications
{"success":false,"errors":[{"code":1000,"message":"{\"error\":\"Unauthorized: You do not have
 access to Cloudflare Containers. Deploying containers requires the Workers Paid plan. ...\"}"}]}
```

`wrangler whoami` shows exactly one account (`Jyt769199221@gmail.com's Account`). The billing
endpoints (`/subscriptions`, `/memberships`) return `success:false` because the token has no
billing scope, and the user-details permission is missing too, so the plan cannot be read
directly — but the Containers API states the requirement explicitly.

## What this means

1. The account is on **Workers Free**. That is consistent with everything else in this run:
   Workers deploy, D1 create/query, `workers.dev` hosting all work on Free.
2. Containers are not a token-scope problem. Adding permissions cannot unlock them; only a
   plan upgrade (a purchase) can. Per the task book, upgrades need explicit user authorization,
   so T3 stops here.
3. Free-plan D1 caps apply to this account today: 5 million rows read/day, 100,000 rows
   written/day, 5 GB storage in total, 10 databases. The whole run consumed a few hundred
   queries and two databases, far inside those limits.
4. Durable Objects on Free are SQLite-backed only; nothing in this run needed them because T3
   was not built.

## Options, in order of cost

- Use the paid account's token if the Workers Paid subscription belongs to a different account.
  This token only sees the Free account above.
- Upgrade this account (5 USD/month minimum) and rerun `scripts/provision.sh` plus a T3 template.
- Skip containers for the demo phase: the demo backend is Workers + D1 only, which already
  works on Free. Containers matter only for running the original Go/GORM process unchanged.
