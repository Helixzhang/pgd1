# Sanitized commands (this run)

All commands run from the repository root. Secrets are read from the environment or
`state/secrets.env`; none are printed.

```bash
# toolchain and local services
export PATH=/usr/local/go/bin:$PATH GOPROXY=https://goproxy.cn GOSUMDB=sum.golang.org GOTOOLCHAIN=go1.27.5
docker run -d --name pgd1-pg -e POSTGRES_PASSWORD=pgd1lab -e POSTGRES_DB=pgd1 -p 127.0.0.1:55432:5432 postgres:16-alpine
node node_modules/wrangler/bin/wrangler.js dev -c worker/lab-d1/wrangler.jsonc --port 8787 --ip 127.0.0.1 --persist-to worker/lab-d1/.wrangler

# baseline and drivers
RUN_ID=20261219t0330z-nvs8 ./scripts/local.sh

# fault injection (F13)
./bin/faultproxy -listen 127.0.0.1:8790 -upstream http://127.0.0.1:8787
LAB_API_URL=http://127.0.0.1:8790 LAB_ACCOUNT=local LAB_DB=labdb LAB_TOKEN=localtoken PGD1_FAULT_PROXY=1 \
  ./bin/lab-a --dsn=d1://env --schema=$PWD/migrations/d1.sql --only=F13 --candidate=A-d1driver --path=L1-fault --db=A

# F14: export then load into PostgreSQL
./bin/lab-a ... --dump=results/$RUN_ID/d1-dump.jsonl
./bin/lab --dialect=pg --dsn="host=127.0.0.1 port=55432 user=postgres password=pgd1lab dbname=pgd1_mig sslmode=disable" \
  --schema=migrations/pg.sql --load=results/$RUN_ID/d1-dump.jsonl

# cloud stages (require authorization)
./scripts/provision.sh
./scripts/remote-smoke.sh
./scripts/functional.sh
./scripts/bench.sh
./scripts/cleanup.sh
```
