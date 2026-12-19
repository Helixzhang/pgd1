# Decision (conditional on Worker transport not being reachable from this host)

**推荐（条件性）：A（cnb.cool/114514n/D1Driver v0.4.0，MIT）+ Repository 封装（业务层拿不到 `*gorm.DB`、禁用 `db.Transaction`、多写走 `d1sql.Client.Batch`）+ 显式迁移；主键全部 TEXT，业务数值限制在 2^53 内；D1 只承载 Demo 的低频 CRUD，签约后迁回 PostgreSQL。B（go-d1）保留为对照；C 无许可证不采用；不做 pgd1 代理或 Wire Protocol。**

证据边界：T2A（Go → REST → 真实 D1）、F13、F14 已在真实 Cloudflare 完成。T1/T2B 已成功部署，但本机网络无法访问任何 `*.workers.dev`（DNS 被污染为异常 IPv6，强制 IP、DoH 均失败），所以 Worker 入口的远程功能与时延未验证；T3 未做。结论因此是条件推荐。

## 实际跑到哪

| 编号 | 路径 | 状态 | 证据 |
|---|---|---|---|
| T0 | Go → PostgreSQL 16 | 14 PASS, 2 SKIP | cases-baseline-pg.jsonl |
| T1 | Worker → 原生 Binding → D1 | 已部署，BLOCKED：本机 `*.workers.dev` 不可达（t1-dns.txt）；本地 workerd 已验证 Worker 逻辑 | worker-before? 见 workers-before-cleanup.json |
| T2A | Go(A v0.4.0 REST) → 真实 D1 | 12 PASS；F05/TX1/TX2 FAIL；F13 单独 PASS | cases-A-d1driver-remote.jsonl, cases-A-remote-f13.jsonl |
| T2B | Go(B) → 加固代理 → 真实 D1 | 代理已部署；BLOCKED，同一 workers.dev 不可达；协议在本地 shim 上已全量验证 | cases-B-go-d1-local.jsonl |
| T3 | 容器 | 未做（网络 + 容器资格） | — |
| P | 真实 D1 导出 → PostgreSQL | 3 预约 + 2 律师逐行一致，F09 重跑 PASS | remote-d1-dump.jsonl, cases-pg-after-remote-migration.jsonl |
| 非ce | wrangler --remote 写 → 驱动读；驱动写 → wrangler 读 | 双向 true | 见下方 |
| 隔离 | A/B 同名键 | A=0 行，B=1 行 | 见下方 |

双向 nonce 与隔离的原始输出（本次运行）：`wrangler_write_driver_read ok=true`、`driver_write_wrangler_read ok=true`、`isolation a_rows=0 b_rows=1`。

## 三个最影响选型的发现

1. **A 的事务静默不回滚**（TX1/TX2，本地与真实 D1 都失败）：`db.Transaction` 闭包插入后返回错误，行仍在；d1sql/conn.go 的 Commit/Rollback 都是 nil。原版不得直接进模板。A 的 `Client.Batch` 在真实 D1 上原子（TX4 PASS）。
2. **超过 2^53 的整数在真实 D1 上丢精度**（F05 远程 FAIL）：2^53+1 读回 2^53，MaxInt64 无法转回 int64；B 在绑定阶段显式拒绝。
3. **约束错误无法映射成业务错误码**：A 只有主键重复映射为 gorm.ErrDuplicatedKey；B 经代理全部变成 “unexpected status code: 500”。业务只能依赖 RETURNING/影响行数。

补充：本地 50 并发抢号 1 成功 49 冲突；同键并发重试与“提交成功但响应丢失后重试”都只留 1 行（F13 远程 PASS）；真实 D1 数据导入 PG 后逐字段一致。D1 本地还拒绝 `sqlite_version()`（not authorized to use function），已改用 `SELECT 1`。

## 时延

- 真实 D1 REST `/raw` 单条 SELECT：n=20，p50 757 ms，p95 1648 ms，max 1897 ms（benchmarks.csv）。
- 业务用例：F01 779 ms、F03 4072 ms、F09 6941 ms、F06 8869 ms（多次往返）。
- 本地 workerd 原生 Binding 的 /active：n=20，p50 21.7 ms，p95 34.0 ms（仅证明本地引擎，不代表边缘）。
- 以 800 ms 暖请求 p95 目标衡量，本机经 REST 到 D1 不达标；容器同区路径尚未测。

## 成本

见 costs.md / costs.csv：轻量 10/30 项目 $5/月，100 项目约 $5.97/月；重度 100 项目约 $20.86/月；单容器 24/7 轮询约 $12.60 叠加。本轮未读取账单，实耗未知。

## 首选与退路

- 首选：A + Repository 封装 + Batch；主键 TEXT；错误按文本映射；合并往返。退出条件：T1 同 SQL 结果不一致、Batch 覆盖不了原子写、或容器同区 p95 仍超 800 ms。
- 退路：单个常驻 PostgreSQL（容器或低价托管），多项目共享；Go 代码零改动，事务/约束/错误/迁移全部恢复 PG 语义。
- 不做 pgd1：真实用到的原生 SQL 只有建表、抢号、取消、幂等查询四种形状；没有多个不可改的 PG 客户端。

## 远程最小缺口

1. 从可访问 `*.workers.dev` 的网络（或给 Worker 绑定已授权域名）复测 T1/T2B：部署命令已固化，`scripts/provision.sh` 可重放。
2. Containers 资格与镜像推送，之后按 T3 模板测冷启动与隔离。
3. 若继续二开：先补 T1 对照，再决定 10 行 fork（BeginTx 直接报错）还是仅 Repository 封装。
