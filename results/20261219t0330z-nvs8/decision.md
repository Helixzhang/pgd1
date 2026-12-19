# Decision

**采用 A（`cnb.cool/114514n/D1Driver` v0.4.0，MIT）做 D1 驱动，并配一层 Repository 封装：业务层拿不到 `*gorm.DB`，禁用 `db.Transaction`，原子多写走 `d1sql.Client.Batch`，主键用 TEXT，业务数值限制在 2^53 内。D1 只承载 Demo 的低频 CRUD；签约后回到 PostgreSQL。B（go-d1）留作对照，不选；C（intmian）无许可证，不采用；不做 pgd1 代理或 PG Wire Protocol。**

证据已覆盖 T0/P、T1、T2A、T2B 与 T3（Containers）五条真实链路。T3 曾被 Containers API 拒绝：账号当时是 Workers Free，API 原文 `Deploying containers requires the Workers Paid plan`（`plan-check.md`），不是 Token 权限问题。账号升级到 Paid 后，同一份代码、同一条链路在平台托管容器上跑通：14 PASS / 0 FAIL，三轮冷启动 1026–1117 ms，`enableInternet:false` 实测拦截出网，容器落在 WNAM 而 D1 在 APAC，每查询约多 100 ms（`t3-cloud.md`）。

## 实际跑到哪

| 编号 | 路径 | 结果 | 证据 |
|---|---|---|---|
| T0 | Go → PostgreSQL 16 | 14 PASS，2 SKIP（TX4 为 D1 专有，F13 需故障注入） | `cases-baseline-pg.jsonl` |
| T1 | Go 客户端 → 已部署 Worker → 原生 `env.DB` Binding → 真实 D1 | 交叉写入/读回 4 项全 true，未授权访问 401 | `remote-nonce.jsonl` |
| T2A | Go → A 驱动 REST → 真实 D1 | 12 PASS；F05/TX1/TX2 FAIL；F13 单独 PASS | `cases-A-d1driver-remote.jsonl`、`cases-A-remote-f13.jsonl` |
| T2B | Go → B 驱动 → 加固代理 Worker → Binding → 真实 D1 | 11 PASS；F04/F05/F07 FAIL；TX4 UNSUPPORTED；F13 单独 PASS | `cases-B-go-d1-remote.jsonl`、`cases-B-remote-f13.jsonl` |
| T3 | Go 容器（Cloudflare Containers）→ 拦截的 WorkerEntrypoint → 真实 D1 | 平台托管已跑通：14 PASS / 0 FAIL，三轮冷启动全 PASS（1026–1117 ms），出网被拦 | `t3-cloud.md`、`t3-cloud.jsonl`、`t3-instances.json`；本地等价拓扑见 `t3-local.md` |
| P | 真实 D1 → PostgreSQL，重跑业务 | 3 预约 + 2 律师逐字段一致；F09 在 PG 上重跑 PASS | `d1-dump-remote.jsonl`、`cases-pg-after-migration.jsonl` |

交叉验证（同一次运行，全部 `ok:true`）：`wrangler 写 → T1 Binding 读`、`T1 写 → wrangler 读`、
`T2A 驱动写 → wrangler 读`、`T2B 代理写 → wrangler 读`；隔离 A 看不到 B 的键（0/1）、B 看不到 A 的键（0/1）；
无 Token 访问 T1 返回 401。

## 三个最影响选型的发现

1. **A 的事务是静默空操作**（TX1/TX2，本地与真实 D1 一致失败）：`db.Transaction` 里插入后返回错误，函数报错但行仍在；`d1sql` 的 `Commit`/`Rollback` 都返回 nil。按硬条件，原版不得直接进业务模板。A 的 `Client.Batch` 在真实 D1 上原子（TX4 PASS：零行 UPDATE 不阻断后续 INSERT，且整批提交）。B 的 `Begin/BeginTx` 直接返回错误（TX1/TX2 PASS，安全拒绝）。最小修复：让 A 的 `BeginTx` 也直接报错，业务多写走 Batch。
2. **超过 2^53 的整数在真实 D1 上丢精度**（F05，A/B 都 FAIL，原因不同）：A 静默舍入（2^53+1 → 2^53，MaxInt64 无法转回 int64）；B 在绑定阶段显式拒绝。两者都不能存 2^53 以上的整数，必须用 TEXT 或限幅——静默舍入比拒绝更危险。
3. **约束错误无法映射成业务错误码**：A 只有主键重复映射为 `gorm.ErrDuplicatedKey`，唯一/外键/NOT NULL 退化为带 SQL 文本的驱动错误；B 经代理全部塌缩成 `unexpected status code: 500`（F07 FAIL）。业务只能依赖 `RETURNING`/影响行数判断冲突，不能依赖错误类型。

补充：50 并发抢同一时段，本地 D1 上 1 成功 49 冲突；同一幂等键并发重试只留 1 行；「提交成功但响应丢失」后同键重试仍只留 1 行（F13 在 T2A 与 T2B 上都 PASS）。

## 时延（同一台测试机，均经宿主 HTTP 代理）

| 路径 | 操作 | n | p50 | p95 | max |
|---|---|---|---|---|---|
| T1 | /healthz（不碰库） | 30 | 709.6 | 738.8 | 743.7 |
| T1 | /active（Binding 索引读） | 30 | 879.4 | 926.3 | 944.8 |
| T1 | /control get（Binding 读） | 30 | 876.0 | 913.2 | 919.4 |
| T2A | /raw `SELECT 1` | 30 | 1307.4 | 1333.8 | 1359.6 |
| T2A | /raw 索引计数 | 30 | 1299.6 | 1350.7 | 1415.5 |
| T3 | /healthz（容器在跑，不碰库） | 1 | — | — | 824.7 |
| T3 | /slots 读，worker → 容器 → D1 | 30 | 926.9 | 993.1 | 1011.5 |
| T3 | 冷启动首响应（容器已停） | 3 | 1069 | 1117 | 1117 |

解读：
- `/healthz` 710 ms 是本机到 Cloudflare 的网络下限，D1 查询只在此之上加约 170 ms。
- T2A 走 `api.cloudflare.com` 管理 API，比 `workers.dev` 边缘路径每请求多约 420 ms；这是传输路径差异，不能单独归因于驱动。
- 以「暖请求 p95 < 800 ms」为目标，本机测试点的 `/healthz` 已 739 ms，Binding 读 926 ms，REST 1.3 s——**从中国大陆网络出发，任何路径都达不到 800 ms**，瓶颈在网络位置而非驱动或 ORM。
- 冷启动已测（T3，平台托管容器）：1026 / 1069 / 1117 ms，见上表。仍未测：同区域对照、n=100 的 p99、多实例并发调度。
- T3 拆解：容器路径的 926.9 ms ≈ 710（本机→边缘）+ 115（边缘→DO→容器）+ 100（容器在 sjc07 → D1 在 APAC/HKG）。ORM 与容器跳转都不贵，贵的是跨太平洋，而容器没有区域选择，只能反向把 D1 放到容器所在区。

## 评分（仅 A 与 B 之间，未测项记 NA，不按通过计）

| 维度 | 权重 | A v0.4.0 | B v0.0.14 |
|---|---|---|---|
| 业务与边界正确性 | 30 | 16（3/5：事务需围栏、错误翻译不全） | 20（4/5：安全拒绝且 Batch 缺失） |
| PG 可迁移性 | 20 | 12（3/5） | 8（2/5：time 与 Batch 缺口） |
| 真实容器链路与运维 | 15 | NA | NA |
| 时延与稳定性 | 15 | 6（2/5：REST 1.3 s） | 7（两者同量级） |
| 维护与许可证 | 10 | 8（MIT、活跃、自带迁移器） | 6（BSD-3、beta、需自建代理） |
| 成本可预测性 | 10 | 8 | 8 |
| **合计（不含 NA）** | 90 | **50** | **49** |

「真实容器链路与运维」仍记 NA：T3 已把平台侧跑通（托管容器、镜像拉取、`enableInternet:false`、
冷启动），但容器里跑的是自写 SQL 通道而非 A/B 驱动，该维度不区分两者，因此不改变 50:49 的差距。

两者总分差 1 分，按 7.3「差距 ≤5 时选依赖更轻的」：A 是直接依赖 + Repository 封装，无需自建代理、无 proxy 证书与身份层，故选 A。B 的 500 错误塌缩需要改代理协议才能修，成本高于收益。

## 首选与退路

**首选（D1 演示）**：A + Repository 封装 + 显式迁移。
- 落地清单：`SkipDefaultTransaction: true`；只暴露 Repository 方法（无 `*gorm.DB`）；`Transaction` 通过接口隔离并在封装层直接报错；多写用 `d1sql.Client.Batch`；主键 TEXT；数值字段加 `<= 2^53` 校验；冲突判定只看 `RETURNING` 与 `RowsAffected`；错误按 SQLite 文本映射成业务码。
- 退出条件：T3 同区 p95 仍 > 800 ms；Batch 覆盖不了某个业务原子写；或某业务需要行锁/`FOR UPDATE`/`SERIALIZABLE`。

**退路（更稳）**：一个常驻 PostgreSQL（容器或低价托管），多 Demo 共用实例、按 schema 或库隔离。Go 代码零改动，事务、约束、错误类型、迁移全部回到 PG 语义。成本对比：Neon Launch 按 `$0.106/CU-hour`、最低无月费；PlanetScale PS-5 单节点 `$5/月`。轻量 Demo 场景下与 Cloudflare 的 `$5/月` 同量级，但省掉了驱动适配与事务围栏。

**pgd1 是否值得做**：不值得作为完整代理。真实用到的原生 SQL 只有建表、抢号、取消、幂等查询四种形状，GORM 覆盖其余；本轮没有出现「多个无法修改的 PG 客户端」，PG Wire Protocol 没有需求依据。若将来出现 5 个以上可等价改写的固定 SQL 模式，再考虑 AST 子集翻译，并且必须先列支持列表、未知语法直接报错。

## 投入二开的最小变更方案（仅当需要）

仓库 `cnb.cool/114514n/D1Driver`，基线 v0.4.0，MIT。
1. 提交一：在 `d1sql/conn.go` 的 `BeginTx` 返回 `errors.New("d1: interactive transactions are not supported; use Client.Batch")`，并补一个失败测试复现 TX1/TX2。
2. 提交二：`dialector.Translate` 补齐 UNIQUE/FOREIGN KEY/NOT NULL/CHECK 的映射，用 F07 的六类约束做回归。
3. 提交三：`Config` 增加 `MaxSafeInt` 校验，超范围在绑定阶段返回错误而不是交给 JSON 信道。
工作量约 1–2 人日，回归集就是本仓库的 F01–F13。

## 套餐与容器链路的现状（T3 已完成）

查询 Containers 接口时账号返回 `Deploying containers requires the Workers Paid plan`（原文与
脱敏命令见 `plan-check.md`），当时是 Workers Free。账号现已升级到 Paid，同一份部署被接受，
T3 因此从"未测"变成"已测"。三点结论：

1. **容器路线可用，但有两笔代价**：$5/月的最低订阅（已付），以及容器落点不可选——本次在
   sjc07/WNAM，而 D1 建在 APAC，每次查询多约 100 ms。要消除它只能把 D1 建到容器所在区；
   容器落点由平台决定，这条路径上没有旋钮可拧。
2. **冷启动不是障碍**：三轮 1026/1069/1117 ms，其中约 710 ms 是本机到边缘的网络；状态在 D1 里，
   容器销毁不影响业务（`active_after=1`）。
3. **Demo 阶段仍然不需要容器**。T1 已证明 Worker + D1 在 Free 套餐上完整可用；把 Go 业务编译进
   Worker 或改走 REST 驱动即可。容器只在"原样保留 Go/GORM 服务端进程"时才必要——T3 证明这条路
   走得通，但没证明它更快：926.9 ms 比同机 Binding 读的 879.4 ms 还慢。

Free 套餐的 D1 配额（本轮实测用量远低于此）：每天 500 万行读、10 万行写、总量 5 GB 存储、10 个库。
本次云端 T3 的容器用量落在 Paid 的包含额度内（见 `costs.md`）。


## 本地容器验证（T3-local，平台跑通之前的等价拓扑）

平台跑通之前先在本地搭了等价拓扑：真实 Docker 容器（同一份 Go 源码）+ 本地 Worker 网关（同一份
`D1Gateway` 处理逻辑）+ workerd 本地 D1，拓扑与 Containers 的"容器 → 内部主机 → Worker →
Binding"一致。结果 16/16 通过：网关拒绝无 token 请求（403）、拒绝非 SELECT/INSERT/UPDATE
语句（400）、预约/幂等重放/幂等冲突/抢号/取消/再约全部符合预期、20 并发抢一个时段恰好 1 成功
19 冲突、容器到 D1 的 p50 30.9 ms、p95 49.5 ms；`docker restart` 后 boot_id 变化而数据仍在。

`t3-cloud.md` 现在补上了这份清单里的前四项——镜像拉取（镜像来自 Cloudflare registry）、放置（sjc07/WNAM）、`enableInternet:false` 的实际拦截（容器内 DNS 直接失败）、DO 生命周期与真实冷启动时长（三轮 1026–1117 ms）；剩下的只有计费未经账单核对。上面第 6 行的重启仍然是手动 `docker restart`，不是平台休眠唤醒。

另外记录一条工具事实：wrangler 4.176 的本地容器运行时在这台机器上起不来——镜像构建成功、
egress 边车 `cloudflare/proxy-everything` 起来了，但应用容器始终没有被创建，`start()` 之后
`getTcpPort()` 一直无人监听（lite/basic、开/关 internet、先注册 intercept 都试过），最终
`container did not become ready`。所以本地验证改用 Docker 直跑。

