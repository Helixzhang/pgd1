# Decision (conditional: T1/T2B/T3 blocked by token scope)

**推荐（条件性）：以 A（cnb.cool/114514n/D1Driver v0.4.0，MIT）为驱动，业务层只暴露 Repository 接口（禁止 `db.Transaction`、禁止把 `*gorm.DB` 传出），多写走 `d1sql.Client.Batch`，整数主键全部用 TEXT、业务数值限制在 2^53 以内；D1 只承载 Demo 的低频 CRUD；签约后回到 PostgreSQL，不把 D1 方案当作 PG 替代。B（go-d1）保留为传输/诊断对照；C 无许可证，不采用；不做 pgd1 完整代理或 PG Wire Protocol。**

证据边界：T2A（Go → REST → 真实 D1）、F13、F14 已在真实 Cloudflare 上完成；T1（Worker Binding 基准）、T2B（B 的 Worker 代理）、T3（容器）因 API Token 缺 Workers Scripts:Edit 而未部署，标 BLOCKED。因此这是**条件推荐**，不是完整云端验收。

## 实际跑到哪

| 环境 | 路径 | 状态 | 证据 |
|---|---|---|---|
| T0 | Go → PostgreSQL 16 | 14 PASS, 2 SKIP | cases-baseline-pg.jsonl |
| T1 | Worker → Binding → D1 | BLOCKED：Token 无 Workers Scripts:Edit（部署返回 "No access to the specified resource"） | state/deploy-t1.log |
| T2A | Go(A v0.4.0 REST) → 真实 D1 A | 12 PASS, F05/TX1/TX2 FAIL, F13 SKIP | cases-A-d1driver-remote.jsonl |
| T2B | Go(B) → 代理 Worker → D1 B | BLOCKED（同一 Worker 权限） | state/deploy-proxyb.log |
| T2A-fault | Go → 本地故障代理 → 真实 D1 | F13 PASS | cases-A-remote-f13.jsonl |
| 非ce | wrangler --remote 写 → 驱动读；驱动写 → wrangler 读 | 双向 true | 本文件下方命令记录 |
| 隔离 | A/B 同名键 | A=0 行，B=1 行 | 同上 |
| P | 真实 D1 导出 → PostgreSQL | 3 预约 + 2 律师逐行一致；F09 重跑 PASS | remote-d1-dump.jsonl |

## 三个最影响选型的复现发现

1. **A 的事务静默不回滚**（TX1/TX2 本地与远程一致失败）：`db.Transaction` 内插入后返回错误，行仍在；源码 d1sql/conn.go 的 tx.Commit/Rollback 均为 nil。硬条件不满足，原版不能直接进模板。A 的 `Client.Batch` 是原子的（TX4 PASS，本地与远程一致）。
2. **超过 2^53 的整数在真实 D1 上同样丢精度**（F05 远程 FAIL）：2^53+1 读回 2^53，MaxInt64 无法转回 int64。B 在绑定阶段显式拒绝（安全失败）。
3. **约束错误不可区分会传染业务错误码**：A 只有主键重复映射到 gorm.ErrDuplicatedKey，唯一/外键/CHECK 退化为文本；B 经代理全部变成 “unexpected status code: 500”（F07 B FAIL）。业务只能依赖 RETURNING/影响行数，不能依赖错误类型。

补充：本地 50 并发抢号 1 成功 49 冲突（F11，本地与远程都 PASS）；同键并发重试只留 1 行；提交成功但响应丢失后重试仍只留 1 行（F13 远程 PASS）；真实 D1 数据导出到 PG 后逐字段一致且业务用例重跑通过。

## 时延（真实 D1 REST，从本机）

- D1 `/raw` 单条 SELECT 1：n=20，p50 757 ms，p95 1648 ms，max 1897 ms（benchmarks.csv）。
- 完整业务用例耗时：F01 779 ms、F03 4072 ms、F09 6941 ms、F06 8869 ms（每条业务操作要多次 HTTP 往返）。
- 这组数字只说明“从本机经 REST 到 D1”的路径；T1/T3 的同区域对照尚未取得，不能据此断言容器方案更快或更慢。以 800 ms 暖请求 p95 的建议目标衡量，当前 REST 路径不达标。

## 成本

见 costs.md / costs.csv。轻量模型 10/30 项目 $5/月，100 项目约 $5.97/月；重度 100 项目约 $20.86/月（DO 时长为主）；单容器 24/7 轮询约 $12.60 叠加。本次未读取账单，实耗未知；本轮创建 2 个 D1，未产生 Worker/容器常驻。

## 首选与退路

- 首选（D1 演示）：A + Repository 封装 + 显式迁移；禁用 GORM 默认事务，多写入 Batch；主键 TEXT；错误按文本映射；对时延敏感的操作合并往返。
  退出条件：远程 T1 出现同 SQL 结果不一致；或 F01/F09 在远程失败；或 Batch 无法覆盖业务原子写；或容器同区时延仍高于 800 ms。
- 退路（更稳）：单个常驻 PostgreSQL（容器或低价托管实例），多项目共享实例、按 schema/库隔离；Go 代码零改动，事务、约束、错误类型、迁移全部恢复 PG 语义。
- 不做 pgd1：本轮真实用到的原生 SQL 只有建表、抢号、取消、幂等查询四种形状，GORM 覆盖其余；没有多个不可改的 PG 客户端，Wire Protocol 无依据。

## 远程最小缺口

1. 给现有 Token 增加 **Workers Scripts:Edit**（可再加 Workers Scripts:Read），或执行 `npx wrangler login`；之后重跑 `scripts/provision.sh`（幂等）→ `remote-smoke.sh` → `functional.sh` → `bench.sh`。
2. Containers 资格与镜像推送能力（T3）。
3. 若继续，先补 T1 同区对照，再决定是否为 A 写 10 行 fork（BeginTx 直接返回错误）还是仅靠 Repository 封装。
