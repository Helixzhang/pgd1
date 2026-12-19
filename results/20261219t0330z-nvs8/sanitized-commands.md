# Sanitized commands (this run)

Run from the repository root. Secrets come from `state/cloudflare.env` and `state/secrets.env`;
nothing sensitive is printed. The host proxy is required for `*.workers.dev`:

```bash
export https_proxy=http://192.168.88.103:7897 HTTP_PROXY=$https_proxy HTTPS_PROXY=$https_proxy
export no_proxy=127.0.0.1,localhost
```

```bash
# S0
./scripts/preflight.sh

# local baselines (PostgreSQL container + workerd D1 shim)
./scripts/local.sh

# cloud stage
./scripts/provision.sh            # 2 D1 + T1 worker + hardened proxy, idempotent by name
./scripts/remote-smoke.sh         # 4 cross-path nonce proofs, isolation, 401 check
./scripts/functional.sh           # full F/TX suite on T2A and T2B
./scripts/bench.sh                # n=30 per operation, T1 and T2A, same transport
./scripts/migrate-check.sh remote pgd1_mig   # F14 + F09 re-run on PostgreSQL
./scripts/report.sh
./scripts/cleanup.sh              # deletes only the resources recorded in state/resources.json
```

Fault injection (F13) uses a local proxy that drops the first write response after the upstream
committed it:

```bash
./bin/faultproxy -listen 127.0.0.1:8801 -upstream https://api.cloudflare.com/client/v4
LAB_API_URL=http://127.0.0.1:8801 LAB_ACCOUNT=… LAB_DB=… LAB_TOKEN=… PGD1_FAULT_PROXY=1 \
  ./bin/lab-a --dsn=d1://env --schema="$PWD/migrations/d1.sql" --only=F13 \
    --candidate=A-d1driver --path=T2A-fault --db=A --remote
```

## T3-local (container link without Cloudflare Containers)

```bash
./scripts/t3-local.sh    # builds worker/t3-container, starts worker/t3-gateway, runs check.py
```

The gateway binds the docker bridge address (`docker network inspect bridge`), because the
container reaches the host through it, and `check.py` installs an empty `ProxyHandler` so local
traffic never takes the host HTTP proxy.

## T3 on hosted Containers (Workers Paid required)

```bash
./scripts/t3-cloud.sh     # create D1 + deploy worker/container app; wrangler builds and pushes the image
./scripts/t3-verify.sh    # functional suite, D1 row count from the caller, egress probe, three cold starts
```

Cold starts need the instance to go idle first: the script warms it with one request, then waits
longer than `INACTIVITY_MS` with no traffic, checks `running` once, and times the next request.
Polling `/_meta` re-arms the Durable Object and prevents the stop, so a stop-watching loop never
fires — that is why the earlier loop-based version reported "instance never stopped".
