# Decision (conditional: cloud stages blocked)

**推荐（条件性）：以 A（cnb.cool/114514n/D1Driver v0.4.0，MIT）为驱动，外围包一层只有 Repository 接口的封装（禁止业务层拿到 *gorm.DB、禁止 db.Transaction、多写走 d1sql.Client.Batch），D1 只承载 Demo 的低频 CRUD；签约后回到 PostgreSQL，不把这个方案当作 PG 替代品。B（go-d1）只保留为传输/诊断对照；C 无许可证，不采用；本轮不做 pgd1 完整代理或 PG Wire Protocol。**

这里写“条件性”，因为真实 Cloudflare 远程链路（T1/T2A/T2B/T3）尚未获得账号授权，全部标 BLOCKED；本地结论只覆盖驱动语义与本地 D1 引擎。

## 实际跑到哪

| 环境 | 路径 | 状态 | 证据 |
|---|---|---|---|
| T0 | Go → PostgreSQL 16 | 14 PASS, 2 SKIP (TX4/F13) | cases-baseline-pg.jsonl |
| L1-local | Go → A REST → workerd D1 | 12 PASS, 3 FAIL, 1 SKIP | cases-A-d1driver-local.jsonl |
| L1-local | Go → B → proxy → workerd D1 | 11 PASS, 3 FAIL, 1 UNSUPPORTED, 1 SKIP | cases-B-go-d1-local.jsonl |
| T1/T2A/T2B/T3 | 远程 | BLOCKED（无授权） | remote-smoke.sh 未运行 |
| P | D1 数据导出 → PostgreSQL，重跑业务 | PASS（3 预约 + 2 律师逐行一致；F09 重跑通过） | d1-dump.jsonl, cases-pg-after-migration.jsonl |

## 三个最影响选型的复现发现

1. **A 的事务是静默空操作**（TX1/TX2，cases-A-d1driver-local.jsonl）：`db.Transaction` 内先插入、再返回错误，函数返回错误，但行仍然存在；源码 d1sql/conn.go 的 tx.Commit/Rollback 都返回 nil。按任务书硬条件，原版 A 不得直接进业务模板；最小修复是让 BeginTx 直接返回错误（B 的做法），业务多写改走 Batch。TX4 证明 A 的 `d1sql.Client.Batch` 是原子的（零行 UPDATE 不阻断后续 INSERT）。

2. **超过 2^53 的整数在 D1 上必损**（F05 A/B）：2^53+1 读回 2^53；MaxInt64 读回 float64 无法转回 int64。B 在参数绑定阶段显式拒绝（安全失败），A 则是静默舍入（高危）。业务主键必须用 TEXT，业务数值需要限制在安全范围或按 TEXT 存。

3. **B 的约束错误在代理链路上全部塌缩为 “unexpected status code: 500”**（F07 B FAIL）：唯一键、外键、CHECK、NOT NULL 无法区分；A 至少能从 D1_ERROR 文本区分（但只有主键重复映射到 gorm.ErrDuplicatedKey）。B 还有 DATETIME 文本无法扫描进 time.Time（F04 FAIL）和没有 Batch（TX4 UNSUPPORTED）。

补充：两者在本地 D1 上 50 并发抢同一时段都是 1 成功 + 49 冲突、幂等并发重试只留 1 行（F11 PASS）；“提交成功但响应丢失”后同幂等键重试只留 1 行（F13 PASS，经 `cmd/faultproxy` 注入）。F14 证明同一套业务代码在 PG 上重跑通过。

## 成本

见 costs.md / costs.csv：轻量模型 10/30 个项目为 $5/月，100 个项目约 $5.97/月；重度（5 倍场次）100 个项目约 $20.86/月，主要由 DO 时长与最坏 CPU 假设构成；单容器 24/7 轮询约 $12.60 叠加。Neon/PlanetScale 价格本轮未核实，退回 PG 的现金对比标 UNVERIFIED。

## 首选与退路

- 首选（D1 演示）：A + Repository 封装 + 显式迁移；禁用 `Transaction`/`clause.Locking`，多写用 Batch；整数边界写进 DTO 校验；约束错误按文本映射并在业务层只依赖 `RETURNING`/影响行数。
  退出条件：远程 T1 出现 A 与原生 Binding 的同 SQL 结果不一致，或 F01/F09 在远程失败，或 Batch 无法覆盖业务原子写。
- 退路（更省心）：单个常驻 PostgreSQL 容器/低价 PG 实例，多项目共用 schema 或按库隔离；Go 代码零改动。若容器只用于低频 Demo，这是维护成本最低的方案。
- 不值得现在做 pgd1：本轮采样中真正需要的原生 SQL 只有建表、抢号、取消、幂等查询四种形状；GORM 覆盖其余；PG 协议代理没有多个不可改的外部客户端作为理由。

## 远程阶段的最小缺口

1. 账号授权：本机 `npx wrangler login` 或 `CLOUDFLARE_API_TOKEN` + `CLOUDFLARE_ACCOUNT_ID`（A 需要 D1 读写 API Token，OAuth 不能驱动 REST 驱动）。
2. 运行 `scripts/provision.sh` → `remote-smoke.sh` → `functional.sh` → `bench.sh` → `cleanup.sh`。
3. 容器资格与镜像推送能力；T3 需要真实容器与 DO。
