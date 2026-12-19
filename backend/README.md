# backend

律师预约 API,单模块双后端:同一份 store、同一份 DDL,按 `BACKEND` 环境变量
指向 Cloudflare D1 或 PostgreSQL。两边跑同一套 `scripts/backend-smoke.sh` 断言。

```
cmd/server        配置装载、迁移/种子、HTTP 服务器
internal/store    SQL 只出现在这里;Batch 抽象 + Repository
internal/api      HTTP 面:鉴权、校验、结果到状态码的映射
migrations/       d1.sql 与 pg.sql 逐字节相同;seed.sql 幂等
```

## 运行

```bash
# 依赖只从模块缓存取(离线);需要联网时 GOPROXY=https://goproxy.cn,direct
cd backend
GO=$HOME/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.5.linux-amd64/bin/go
GOTOOLCHAIN=local GOFLAGS=-mod=mod $GO build -o ../bin/pgd1-api ./cmd/server

# PostgreSQL
PG_DSN="host=127.0.0.1 port=55432 user=postgres password=pgd1lab dbname=pgd1 sslmode=disable" \
BACKEND=pg MIGRATE=1 SEED=1 APP_TOKENS="dev-token:u-a" ../bin/pgd1-api

# 本地 workerd D1(scripts/backend-smoke.sh 会自己起 wrangler)
D1_ACCOUNT_ID=local D1_API_TOKEN=t D1_DATABASE_ID=labdb \
D1_API_URL=http://127.0.0.1:8788 BACKEND=d1 MIGRATE=1 SEED=1 \
APP_TOKENS="dev-token:u-a" ../bin/pgd1-api
```

## 环境变量

| 变量 | 默认 | 作用 |
|---|---|---|
| `BACKEND` | `d1` | `d1` 走 `cnb.cool/114514n/D1Driver/d1sql`(D1 REST),`pg` 走 pgx + gorm/driver/postgres |
| `LISTEN_ADDR` | `:8080` | 监听地址 |
| `D1_ACCOUNT_ID` | — | D1 账户,本地 shim 用 `local` |
| `D1_API_TOKEN` | — | D1 API token(本地 shim 不校验,任意非空) |
| `D1_DATABASE_ID` | — | D1 数据库 id/名字 |
| `D1_API_URL` | Cloudflare 官方 | API 根地址;本地指向 wrangler |
| `PG_DSN` | — | `BACKEND=pg` 必填 |
| `MIGRATE` | `0` | `1` = 启动时执行 `migrations/{d1,pg}.sql` |
| `SEED` | `0` | `1` = 启动时执行 `migrations/seed.sql`(幂等) |
| `MIGRATIONS_DIR` | `migrations` | 迁移与种子所在目录 |
| `APP_TOKENS` | — | `token:user` 逗号分隔;token 入库前做 SHA-256,不存明文 |
| `TZ_OFFSET_MIN` | `480` | 时段网格的墙钟时区偏移(分钟) |
| `SLOT_OPEN_HOUR` / `SLOT_CLOSE_HOUR` | `9` / `18` | 每日可约区间 `[open, close)` |
| `SLOT_MINUTES` | `60` | 单时段长度 |
| `BOOK_WINDOW_DAYS` | `90` | 可提前预约天数 |
| `LOG_LEVEL` | `info` | `debug` 让 GORM 打印每条语句 |

## 端点

鉴权:`Authorization: Bearer <token>`,缺失或未知 = 401 `UNAUTHORIZED`。

| 方法与路径 | 说明 | 主要错误码 |
|---|---|---|
| `GET /healthz` | 进程存活 | — |
| `GET /readyz` | 后端可达,回 `backend` 名 | 503 `DB_UNAVAILABLE` |
| `GET /v1/lawyers` | 可选 `firm_id`;每行带 `next_start_ms`(未来 7 天首个空位,0 = 约满) | — |
| `GET /v1/slots?lawyer_id=&date=YYYY-MM-DD` | 时段网格 `free/taken/past` | 400 `INVALID_REQUEST` `DATE_OUT_OF_RANGE`,404 `LAWYER_NOT_FOUND` |
| `GET /v1/slots/summary?days=7` | 聚合:律师数、单时段分钟数、未来 N 天总空位数(1..`BOOK_WINDOW_DAYS`) | 400 `INVALID_REQUEST` |
| `GET /v1/appointments` | 自己的预约;默认只返回 `confirmed`,`status=all` 全量,`limit=1..100` | 400 `INVALID_REQUEST` |
| `POST /v1/appointments` | 需 `Idempotency-Key`;`mode` 取 `onsite`/`online`(缺省 `onsite`);201 booked / 200 replay(`Idempotent-Replay: true`) | 400 `INVALID_JSON` `INVALID_REQUEST`,404 `LAWYER_NOT_FOUND`,409 `SLOT_TAKEN` `IDEMPOTENT_CONFLICT` |
| `POST /v1/appointments/{id}/cancel` | 条件 UPDATE;重复取消 200 且 `idempotent:true` | 404 `NOT_FOUND`(不存在或不属于当前用户) |

服务端故障一律 500 `INTERNAL`,原因只进日志。每个请求有 10s 上下文上限,
数据库无响应会变成 5xx 而不是挂住连接。

## 两个后端怎么换

差异只有两处,都在 `internal/store`:

1. `Store.Bind()`:语句一律用 `?` 写,PG 侧改写成 `$n`。
2. `Batch`:D1 = `d1sql.Client.Batch`(单事务批量),PG = 真事务。

因此业务代码里的 SQL、DDL、判冲突方式完全相同;`migrations/d1.sql` 与
`migrations/pg.sql` 用 `cmp` 校验逐字节一致。

## 遵守 AGENTS.md 的哪几条

| 规则 | 落点 |
|---|---|
| 不对 D1 调 `db.Transaction`/`Begin` | `gorm.Config{SkipDefaultTransaction: true}`;原子写只经 `Batch`,`pgBatch` 是唯一用 `Transaction` 的地方 |
| 多写原子性走 `Batch` | `Book`/`Cancel` 各是一批语句;D1 侧一次 `/raw` 批量,PG 侧一个事务 |
| 不用嵌套 savepoint | 全仓无 `SavePoint` |
| 应用生成 TEXT 主键 | `newID("ap")`/`newID("ev")`,`crypto/rand` 9 字节十六进制,无 `SERIAL`/`AUTOINCREMENT` |
| 整数 < 2^53 | 时间一律 Unix 毫秒 int64;handler 用 `maxSafeInt` 显式拒绝越界 `start_ms` |
| 冲突看 `RETURNING`/`RowsAffected`,不看错误类型 | `Book` 插入后回读 `(user_id, idem_key)` 判 booked/replayed/slot_taken/idem_conflict;`isUniqueViolation` 只用来选择回读路径 |
| 不依赖行锁/`FOR UPDATE` | 全仓无 `FOR UPDATE`;同一时段只靠 `uq_lawyer_active` 偏索引 |
| DDL 取 SQLite∩PostgreSQL 交集 | `migrations/d1.sql` ≡ `pg.sql`(`cmp` 校验);`ON CONFLICT (col) WHERE ... DO NOTHING` 两边都成立 |
| 只有占位符风格可因方言不同 | `Bind()` 是唯一的方言分支 |

## 部署到 Cloudflare Containers

同一个二进制,不改写成 Worker:镜像里就是 `backend/cmd/server`,它继续用 driver A 的
D1 REST 面,只是把 `D1_API_URL` 指到 `http://d1.internal`——由 Worker 的 `D1Gateway`
(WorkerEntrypoint)在进程内拦截并转成真实的 D1 binding。容器 `enableInternet: false`,
除这条拦截之外没有出网。

```
client --https--> Worker --DurableObject--> container :8080 (这个 Go 服务)
                                            |  POST {D1_API_URL}/accounts/local/d1/database/d1/raw
                                            v  interceptOutboundHttp("d1.internal")
                                          D1Gateway --> D1 binding
```

```bash
./scripts/backend-cloud.sh deploy    # 建 D1(apac)、构建镜像、部署、跑同一套断言
./scripts/backend-cloud.sh verify    # 只重跑断言(会先清空预约表)
./scripts/backend-cloud.sh reset     # 删干净再部署:schema 变了就走这条
./scripts/backend-cloud.sh cleanup   # 删 Worker、容器应用、D1
```

- 迁移与 seed 不由 `wrangler d1 execute` 代劳:容器启动时自己 `MIGRATE=1 SEED=1`,
  走同一条 `/raw` 通路,所以 schema 在两条路径上是同一份文件。
- `backend-cloud.sh verify` 复用 `backend-smoke.sh`:`SMOKE_BASE_URL` 指向线上 URL,
  `SMOKE_D1_NAME` 让审计计数改走 `wrangler d1 execute --remote`。断言不重写第二份。
- 应用令牌只有一处定义:`scripts/lib/backend-tokens.sh`,本地与云端用同一组 principal。
- 客户端该用哪个地址:`BACKEND_PUBLIC_URL=https://<你的域名> ./scripts/backend-cloud.sh deploy`。
  绑了自定义域名就走它,并把它写进 `state/miniprogram.env`、也用它对 `verify` 跑断言。
  为什么要绑:大陆链路对 SNI 以 `workers.dev` 结尾的握手直接 RST(实测同一边缘 IP,
  换成别的 SNI 就能握手),自定义域名绕过的是这一层;微信的备案白名单是另一回事。
- 成本:一个 Lite 容器 0.0625 vCPU / 256 MiB,`INACTIVITY_MS=30000` 后自动休眠,
  按秒计费;不删就一直留在账户里,收尾用 `cleanup`。
- 演示库不做原地 ALTER:`migrations/*.sql` 只在表不存在时建表。改 schema 后必须
  `reset`(删 Worker/容器/D1 再部署),否则旧表缺列。数据是演示数据,重建是预期的。
- H5 与浏览器调试是跨域请求:Worker 默认入口回 `OPTIONS` 并给所有响应加 CORS 头,
  鉴权用 Bearer(不用 cookie),所以允许 `*`。小程序端不走 CORS,但也在同一份代码里。

## 小程序接入

`lsyy`(uni-app)通过 `VITE_API_BASE_URL` + `VITE_API_TOKEN` 指向这里,
律师名册/时段/预约/取消全部走上面这组端点:

| 小程序调用 | 后端 |
|---|---|
| 律师列表、详情 | `GET /v1/lawyers`(展示字段仍在 `src/mock/*`,按 id 合并) |
| 时段网格 | `GET /v1/slots` 每天一次,7 天并行 |
| 首页"本周号源"等统计 | `GET /v1/slots/summary?days=7` |
| 提交预约 | `POST /v1/appointments`(客户端生成 `mp-<slotId>-<ms>` 幂等键) |
| 我的预约 / 取消 | `GET /v1/appointments?status=all` / `POST .../cancel` |

名册的 id 是两边的连接键:`migrations/seed.sql` 与 `lsyy/src/mock/lawyers.ts`
必须同一批 id、同一批 firm_id。`deploy` 会把小程序需要的那两行写进
`state/miniprogram.env`(私有),复制到 `lsyy/.env.local` 即可构建。

## 验证

```bash
./scripts/backend-smoke.sh d1   # workerd D1
./scripts/backend-smoke.sh pg   # 容器里的 PostgreSQL
```

同一套断言也能打线上实例:

```bash
SMOKE_BASE_URL=https://<worker>.workers.dev SMOKE_D1_NAME=<d1-name> ./scripts/backend-smoke.sh d1
```

断言覆盖:鉴权、时段网格、手机号校验、幂等重放与同键换载荷、时段独占、
取消释放时段、重复取消幂等、他人取消 404、审计行与成功写入一一对应,
以及六路并发抢同一时段恰好一个 201。
