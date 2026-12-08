---
status: active
last-verified: 2026-12-08
verified-by: V3 M4 T2——新增四张 append-only 模型账表（`strategy.model_artifacts` / `model_calibrations` / `model_fallback_policies` / `model_serving_configs`）+ 三条索引；模型生命周期**不建第二套状态机**（复用 `strategy.lifecycle_transitions`，制品身份只进迁移行的 `evidence_refs` 坐标）。此前：2026-12-08 V3 M3c T12——新增 `strategy.lifecycle_transitions`（退役生命周期迁移账，append-only、`transition_id` 主键、`(definition_hash, decided_at DESC)` 索引；当前态由最新行派生不物化）；一条数组末尾的可重入新建语句 + 一条索引，已落地语句一字未改。此前：2026-12-07 V3 M2 T4 两张账表
---

# DB Schema — tellurion-strategy

> **所有权声明**：本仓**拥有 `strategy` schema 的 DDL**：策略定义、版本、artifact 元数据、字节码、编译作业、promote 审计、
> V3 M2 T4 的定义聚合登记账与冠军冻结节账（`strategy_definition_aggregates` / `frozen_champions`）、
> V3 M3c T12 的退役生命周期迁移账（`lifecycle_transitions`）、
> V3 M4 T2 的四张模型账（`model_artifacts` / `model_calibrations` / `model_fallback_policies` / `model_serving_configs`）。是这十三张表的唯一写者。
> 上级依据：`tellurion:docs/design/qt-decoupling/data-service-contract-and-ownership.md` §1 —— **DDL 只有一个 owner**，同一个 PG 实例、每服务一个 schema，将来拆库是"按 schema 搬走"而不是重写。
> 本文件是本仓表结构的**唯一真相源**：代码里的建表语句与它不一致时，**改代码**；要改表结构，先改本文件（结构级变更还要立 ADR）。

## 1. 归属表

| 表 | 内容 | 现状 |
|---|---|---|
| `strategy.strategy_definitions` | 定义（原 `strategies` 升级）：`carrier` / `abi_version` / `scope` / `capability` / `entry` / `active_version_hash` / **`active_artifact_hash`** / **`baseline_established`** | 改造（7 新列，见 §5 裁决）；`baseline_established` 于 2026-12-01 追加（I-V25.P6） |
| `strategy.strategy_versions` | 源码版本：`version_hash`（内容寻址）/ `source` / `carrier` / `abi_version` / `scope` / `entry` | 新建 |
| `strategy.strategy_artifacts` | artifact 元数据：`version_hash` + `artifact_hash` / `size_bytes` / `memory_limit_bytes` / `imports` / `toolchain` / `status` / `storage` / `compile_log` / `built_by` | 新建（主键 `(strategy_id, artifact_hash)`，见 §5 裁决） |
| `strategy.strategy_artifact_blobs` | 字节码本体（本地栈 BYTEA，8 MiB 上限；`storage='url'` 未实现） | 新建 |
| `strategy.strategy_build_jobs` | 编译作业：`job_id` / `version_hash` / `toolchain` / `state` / `artifact_hash` / **`error_code`** / `error` / `finished_at` | 新建（2026-10-24；job 跨重启可查）；`error_code` 于 2026-10-25 追加 |
| `strategy.strategy_promotions` | promote 审计（append-only）：`strategy_id` / `version_hash` / `artifact_hash` / `actor` / `outcome` / `decided_at` / **`baseline_identity_hash`** / **`shadow_report_ref`** | 新建（2026-11-07，SVC-STRAT-G1）；两列门禁留痕于 2026-12-01 追加（I-V25.P6） |
| `strategy.strategy_definition_aggregates` | V3 M2 T4 定义聚合登记账（append-only、按 `definition_hash` 幂等）：`definition_hash` PK / 坐标列（`strategy_id` / `version_hash` / `artifact_hash` / `config_hash` / `protocol_ref` / `universe_ref` / `label_ref` / `signal_refs` JSONB / `portfolio_ref` JSONB / `risk_policy_ref` / `execution_ref` / `cost_model_ref`）/ **`definition_json` JSONB**（密封后的 contracts `strategy.StrategyDefinition`）/ `created_at`；索引 `(strategy_id, definition_hash)` | 新建（2026-12-07，V3 M2 T4）。表名与 V2 的 `strategy_definitions` **刻意不同**：本表是 definition_hash（聚合身份）账，不是 V2 参数包门禁那本账——两表互不引用、互不改写。写者 `internal/registry.PG` |
| `strategy.frozen_champions` | V3 M2 T4 冠军冻结节（append-only + 解冻审计）：`freeze_id` CHAR(32) PK / `strategy_id` / `definition_hash` / `artifact_hash` / `version_hash` / `protocol_ref` / `evidence_id` / `evidence_hash` / `review_refs` JSONB / `approved_by` / `approved_at` / **`set_hash`** / `unfrozen_at` / `unfrozen_by` / `unfrozen_reason` / `unfrozen_ref`；部分唯一索引 `(strategy_id) WHERE unfrozen_at IS NULL`（同一策略同时最多一个活跃冻结节） | 新建（2026-12-07，V3 M2 T4；存储 owner 归 strategy，设计 §6）。身份（`set_hash` / `freeze_id`）一律 contracts `frozen` 复算，不自报。写者 `internal/registry.PG` |
| `strategy.lifecycle_transitions` | V3 M3c T12 退役生命周期迁移账（append-only）：`transition_id` TEXT PK / `definition_hash` / `from_state` / `to_state` / `reason` / `evidence_refs` JSONB / `actor` / `approver` / `rollback_to` / `freeze_id` / `decided_at`（TEXT，契约的 UTC 秒级 `Z` 字符串）/ `transition_hash` / `created_at`；索引 `(definition_hash, decided_at DESC)` | 新建（2026-12-08，V3 M3c T12；D-6 裁决八态状态机归 strategy）。**列与 contracts `lifecycle.Transition` 的 json 字段一一对应**（`from` / `to` 是 SQL 关键字，列名加 `_state` 后缀）；**当前态不物化**，由最新行派生（`ORDER BY decided_at DESC, transition_id DESC`），无任何行时为隐式 `active`。写者 `internal/lifecycle.PG`；**本包不写** `frozen_champions`，只按 `freeze_id` 只读关联 |
| `strategy.model_artifacts` | V3 M4 T2 模型制品账（append-only）：`(definition_hash, artifact_hash)` PK / `artifact_id`（CHAR(32)，UNIQUE）/ `model_family`（五值 CHECK）/ `code_ref` / `weights_ref` / `format` / `train_data_ref` / `trained_at`（TEXT，契约的 UTC 秒级 `Z` 字符串）/ `extension` JSONB / `created_at`；索引 `(artifact_hash)` | 新建（2026-12-08，V3 M4 T2；设计 §5.1 / §7 / D-2）。`definition_hash` 与 `artifact_hash` **语义分离**（前者是被绑定的策略定义身份、后者是制品内容身份）；**不设 `definition_hash` 外键**——制品可以先于定义登记落行；**没有状态列**：再训练 / 回退 / 退役复用 `lifecycle_transitions`。写者 `internal/model.PG` |
| `strategy.model_calibrations` | V3 M4 T2 校准账（append-only）：`calibration_id` CHAR(32) PK / `artifact_hash` / `method`（`platt`/`isotonic`/`none` CHECK）/ `params` JSONB / `calibration_hash` / `created_at`；索引 `(artifact_hash)` | 新建（2026-12-08，设计 §5.2）。`calibration_hash` 一律 contracts `model.CalibrationRecord.ComputeCalibrationHash` 复算；`params` 是确定性字符串键值表（键只允许 `[a-z0-9_]`） |
| `strategy.model_fallback_policies` | V3 M4 T2 回退策略账（append-only）：`policy_id` CHAR(32) PK / `on_unavailable` / `on_drift` / `on_retrain_fail` / `content_hash` / `created_at` | 新建（2026-12-08，设计 §5.5）。三个 `on_*` 的闭集（`baseline` / `reject` / `last_known_good:<64hex>`）**不在 DDL 里复制**——闭集判定归 contracts `model.FallbackPolicy.Validate`（避免第二份词表）；「不得静默保持当前输出」由那道 `Validate` 拒空值 |
| `strategy.model_serving_configs` | V3 M4 T2 服务配置账（append-only）：`serving_id` CHAR(64) PK / `artifact_hash` / `calibration_id` / `fallback_policy_ref`（`model-fallback://<policy_id>/<content_hash>`）/ `determinism_seed` BIGINT / `created_at`；索引 `(artifact_hash)` | 新建（2026-12-08，设计 §5.3）。`serving_id` 由 contracts `ComputeServingID` 派生；`determinism_seed` 必填（`0` 也是合法显式 seed，「无 seed 不得上线」由形状承担）；坐标里的 hash 必须等于已登记策略的 `content_hash`（服务层校验，`ErrFallbackPolicyMismatch`） |
| `quant.external_signals` | 外部模型信号注入（`content_hash` 幂等去重，`SignalStrategy` 按 `as_of` 拉取） | **不属本仓** · owner = **core strategy-runtime 模块**（与 H5 裁决的 `quant.strategy_state` 同源，SPEC-R-02）；DDL 在 `tellurion:pkg/storage/postgres.go`（Migration 048），写者 `tellurion:pkg/strategy/signal_store.go` |
约束：
- `strategy_definitions`：`(active_version_hash IS NULL) = (active_artifact_hash IS NULL)` 是建表语句里的旧约束，
  已由追加迁移 `strategy_definitions_active_ck` **取代**（ADR-0006，2026-11-12）：允许
  `active_version_hash IS NOT NULL AND active_artifact_hash IS NULL AND carrier = 'builtin'`——builtin 的实现编译在
  二进制里，版本级激活本来就没有 artifact。wasm / so 仍要求两者同时出现；清空（deprecate）仍要求两者一起清。
- `strategy_versions`：`PRIMARY KEY (strategy_id, version_hash)`。
- `strategy_artifacts`：`PRIMARY KEY (strategy_id, artifact_hash)` + `UNIQUE (strategy_id, version_hash, toolchain)`；
  字节相同即同一 artifact（内容寻址优先），同版本同工具链不允许第二份字节。
- `strategy_artifact_blobs`：`PRIMARY KEY (strategy_id, artifact_hash)` + `octet_length(bytes) <= 8388608`。
- `strategy_build_jobs`：`PRIMARY KEY (id)` + `state IN ('queued','running','succeeded','failed')`；
  `(strategy_id, version_hash)` 外键指向版本行；`finished_at` 只在终态写入。
  `error_code` 是**机器可读归因码**（`compile_failed` / `compile_unavailable` / `payload_too_large` / `artifact_invalid` / `compile_timeout`），
  非空判定由服务层做（成功作业写空串），`NOT NULL DEFAULT ''` 保证旧行可读。
- `strategy_promotions`：`PRIMARY KEY (id)`（BIGSERIAL）+ `actor <> ''` + `outcome <> ''`；
  **不设外键**——策略/版本被删也不能连带抹掉审计；只追加，不 UPDATE / DELETE。
  写者只有 `internal/asset.PG.RecordPromotion`（HTTP 层在 promote 成功后调用，缺 `X-Actor` 时不写）。
  `baseline_identity_hash CHAR(64) NOT NULL DEFAULT ''` 与 `shadow_report_ref TEXT NOT NULL DEFAULT ''`
  是 I-V25.P6 的门禁留痕（依据哪条基线身份 / 哪份 Δ 报告）；建立基线的首推没有对照，两列为空串。
- `strategy_definitions.baseline_established BOOLEAN NOT NULL DEFAULT false` 标记「曾经建立过线上基线」：
  `promote` / 出厂种子置 active 即 true，`deprecate` 清 active **不回滚**。影子门禁用它区分「首次建立基线
  （免比较）」与「历史基线断档（必须显式拒绝）」。迁移前已被清空 active 的旧行无法回溯（列默认 false），
  由调用方显式带对照凭证 promote 一次即可转入新口径。
- `strategy_definition_aggregates`（V3 M2 T4，2026-12-07）：`PRIMARY KEY (definition_hash)`（append-only，
  同 hash 不写第二字节；同 hash 不同载荷 = 存储损坏，读面复算 503 `definition_recompute_mismatch`）。
  `protocol_ref` / `universe_ref` / `label_ref` 三元组以 JSON 文本存 TEXT 列；`risk_policy_ref` NULL = 未绑定；
  `definition_json` JSONB 是密封后的 contracts `strategy.StrategyDefinition`（含自身 `definition_hash`）。
  读面**必须复算**：存储坐标重建 `Input` → `definition.Build` → definition_hash 逐字比对存储值。
- `frozen_champions`（V3 M2 T4，2026-12-07）：`PRIMARY KEY (freeze_id)`（32 位小写 hex，由
  `set_hash + approved_by + approved_at` 契约派生）；`set_hash` / `freeze_id` 一律 contracts `frozen` 复算。
  append-only + 解冻审计：UPDATE 只允许写 `unfrozen_at` / `unfrozen_by` / `unfrozen_reason` / `unfrozen_ref`
  四列（SQL 由列白名单生成，`internal/registry/pgstore.go` 的 `unfreezeWritableColumns` + 守卫测试
  `TestUnfreezeSQLTouchesOnlyAuditColumns` 钉住）；身份列永不可改，解冻是追加审计不是删行。
  部分唯一索引 `frozen_champions_active_strategy_idx ON (strategy_id) WHERE unfrozen_at IS NULL`
  保证同一策略同时最多一个活跃冻结节；旧冻结节永久可读（`approved_at` TIMESTAMPTZ 与契约的
  RFC3339 UTC 秒级 Z 结尾一一对应，写入侧已由 `frozen.Champion.Validate` 收口）。
- `lifecycle_transitions`（V3 M3c T12，2026-12-08）：`PRIMARY KEY (transition_id)`；append-only。
  索引 `lifecycle_transitions_definition_idx (definition_hash, decided_at DESC)` 服务于「当前态派生」。
  **append-only 的兜底方式（设计取舍，登记在案）**：单角色部署下 `REVOKE UPDATE, DELETE` 无意义，
  因此改为 ① store 接口**不提供** UPDATE / DELETE 方法（守卫测试 `TestLifecycleStoreHasNoUpdateOrDelete`
  用反射钉住），② 重复 `transition_id` 由主键拒绝（`409 lifecycle_transition_duplicate`），
  ③ `AppendIfCurrent` 在事务内用 `pg_advisory_xact_lock(hashtextextended(definition_hash,0))` 复核
  「最新行派生的当前态仍等于 `from`」后落行（并发也不会 fork）。
  `decided_at` 是 TEXT 而不是 TIMESTAMPTZ：契约要求逐字保存 UTC 秒级 `Z` 字符串，字典序即时间序。
  **终态后旧行与旧冻结点永久可读**（读面不删不滤）。
- 模型四账（V3 M4 T2，2026-12-08）：四张表都**只追加**，没有 UPDATE / DELETE 路径
  （store 接口不给改写动词，守卫测试 `TestModelStoreHasNoUpdateOrDelete` 用反射钉住；
  另有源码扫描 `TestModelPackageHasNoDestructiveWrite` 拦「实现里顺手删 / 顺手覆盖」）。
  除了主键拒绝重写同一身份，另有三条服务层引用校验：
  `model_calibrations` 的 `artifact_hash` 必须已登记（`ErrArtifactUnknown`）、
  `model_serving_configs` 的 `artifact_hash` / `calibration_id` 必须已登记
  （`ErrArtifactUnknown` / `ErrCalibrationUnknown`）、`fallback_policy_ref` 的 `policy_id`
  必须已登记且坐标里的 hash 必须等于该行的 `content_hash`（`ErrFallbackPolicyUnknown` /
  `ErrFallbackPolicyMismatch`）。读面**必须复算**：制品 / 校准 / 回退策略 / 服务配置读回都走
  contracts `Validate`，存储行与自身指纹不符即 `ErrArtifactInvalid` / `ErrCalibrationInvalid` /
  `ErrFallbackPolicyInvalid` / `ErrServingInvalid`。
  **再训练 / 回退 / 退役不在这些表里**：复用 `strategy.lifecycle_transitions`（八态、append-only），
  制品身份只进迁移行的 `evidence_refs` 坐标 `model-artifact://<definition_hash>/<artifact_hash>`
  （`internal/model.ArtifactCoordinate`），**没有状态列、没有第二张状态表**（设计 §4.0 第 1 条 / D-4）。
- `version_hash` 由**源码 canonical 化后 sha256**派生，内容改必须改 hash。
  输入六项与域标签由 contracts `v0.5.0` 起提供（`StrategyVersionInput` / `DomainStrategyVersionHash`，G5 ③ 收编；现 pin `v0.9.0`），
  本仓不再定义第二份；域字符串逐字节未变，**历史 `version_hash` 全部仍然有效**。

### 1.1 K5 对照表：`strategy.strategy_definitions` vs core `strategies`（SVC-STRAT-G2 ③）

> 这张表是 K5 的答卷，也是 `tellurion:SVC-CORE-STRAT-RETIRE` 的前置。**逐列/逐语义**对照，
> 出处写到行；结论列写「已对齐 / 待对齐 / 本仓不承担」，不许用「大体一致」。
> **已收口（2026-11-09）**：同一逻辑概念（策略定义）曾在 core `quant.strategies`
> （`tellurion:pkg/storage/strategies.go`）与本仓 `strategy.strategy_definitions`（`internal/asset/pgstore.go`）各有一个写者。
> core 的 `strategies` 表与资产注册腿已于 2026-11-09 随 `SVC-CORE-STRAT-RETIRE` 退役（DDL、`pkg/storage/strategies.go`、
> `pkg/strategy/db.go` 全删，`internal/repoguard/strategy_definitions_retired_test.go` 反向护栏在位）——本仓是**唯一写者**。
> 下表保留退役前的逐列对照，作为迁移与口径核对的历史依据。

| 维度 | core `strategies`（2026-11-09 退役前） | 本仓 `strategy.strategy_definitions`（目标态） | 出处 | 结论 |
|---|---|---|---|---|
| schema / 表名 | `public.strategies`（Migration 011 未带 schema，依赖 search_path） | `strategy.strategy_definitions` | `tellurion:docs/migrations/011_add_strategies_table.sql:4`；`internal/asset/ddl.go:27` | 已收口（core 表退役，本仓唯一写者） |
| 主键与业务键 | `id SERIAL` + `strategy_id VARCHAR(50) UNIQUE` | `id TEXT PRIMARY KEY`（就是 strategy_id） | `tellurion:docs/migrations/011_add_strategies_table.sql:5-6`；`internal/asset/ddl.go:28` | 已对齐（业务键同义） |
| 名称/描述 | `name` / `description` | **无**（入口是 `entry`；名称属展示层） | `tellurion:docs/migrations/011_add_strategies_table.sql:7-8`；`internal/asset/ddl.go:29-38` | 已收口（core 表退役；名称属展示层，本仓不承担） |
| 参数 | `params JSONB NOT NULL DEFAULT '{}'` | `capability JSONB`（能力声明，不是运行参数） | `tellurion:docs/migrations/011_add_strategies_table.sql:10`；`internal/asset/ddl.go:32` | 语义不同（不迁移） |
| 类型 | `strategy_type VARCHAR(30)` | **无**；由 `carrier`（builtin/dsl/wasm/so/external）+ `abi_version` 表达 | `tellurion:docs/migrations/011_add_strategies_table.sql:9`；`internal/asset/ddl.go:29-30` | 已收口（`carrier` / `abi_version` 表达；core 侧概念随表退役） |
| 启用/停用 | `is_active BOOLEAN`，删除=**软删**（`UPDATE ... SET is_active=FALSE`，行仍在） | **无删除**：定义行只增不删；「生效」由 `active_version_hash` / `active_artifact_hash` 表达；下线走 `deprecate`（版本级） | `tellurion:pkg/storage/strategies.go:106-116`；`internal/asset/ddl.go:34-38`；`internal/asset/service.go` 的 `Deprecate` | 语义不同（行消失 vs 版本下线）——**K5 的核心差异** |
| 版本概念 | **无**：一条 `strategy_id` 一行，参数原地覆盖（`ON CONFLICT DO UPDATE`） | 版本链：`strategy_versions` 按 `(strategy_id, version_hash)` 多行；`active_version_hash` 指向当前 | `tellurion:pkg/storage/strategies.go:12-31`（已删）；`internal/asset/ddl.go:41-45` | 已收口（core 无版本概念且表已退役，无迁移对象） |
| 内容寻址 | **无** `version_hash` / `artifact_hash` | `version_hash` = 源码 canonical sha256（域 + 六输入由 contracts 定义）；`artifact_hash` = 字节 sha256 | `internal/asset/hash.go`；`docs/api-schema.md` §2 | 本仓新增能力（core 无对应列） |
| 内置策略 | `SeedStrategies` 播种 **3 条**（momentum / value / quality） | 启动出厂种子 **14 条**：定义 + 出厂版本 + `active_version_hash`（无 artifact，`entry`=策略名；ADR-0007） | `tellurion:pkg/storage/strategies.go`（已删）；`internal/asset/builtin.go` | 历史差异（3 vs 14）已随退役收口，见下 |
| 写者（今天） | `SaveStrategyConfig`（upsert）/ `DeleteStrategyConfig`（软删）/ `SeedStrategies`（启动种子）；另 `cmd/analysis/setup.go:336` 调 Seed | 只有本仓：`internal/asset.PG` 的 `CreateDefinition` / `Promote` / `Deprecate` / 内置登记；**零**写 `quant.strategies` | `tellurion:pkg/storage/strategies.go`（已删）；`internal/asset/pgstore.go:57,393,420` | 已收口（core 已删表停写，本仓唯一写者） |
| 时间戳 | `created_at` / `updated_at`（`NOW()`，upsert 时刷新 `updated_at`） | `created_at` / `updated_at`（`now()`；本仓不改写 `created_at`） | `tellurion:docs/migrations/011_add_strategies_table.sql:12-13`；`internal/asset/ddl.go:36-37` | 已对齐 |

**内置策略 3 vs 14 的处置（已收口，2026-11-09）**：core 不再为任何内置策略保留配置行——`SeedStrategies` 播种的
momentum / value / quality 本就属于 core 引擎 registry 的内置集，DB 行只是可被覆盖的副本；运行时参数 = registry 默认值 +
QT-20 的 run 级参数投递。本仓登记 14 条 `carrier=builtin` 是**可解析的资产**面，不是对 core 配置行的迁移。
判定与证据见 `tellurion:docs/archive/tasks-archive-2026-11.md` 的 `SVC-CORE-STRAT-RETIRE`「内置策略 3 与 14 的判定」。

## 2. 只读输入（不属于本仓，禁止写入）

| 数据 | 真实 owner |
|---|---|
| 回测结果、指标 | core / `run` |
| 行情与因子值 | `tellurion-data` |
| 规则快照 | `tellurion-risk` |

本仓**不写**这些表；解析只产出"引擎要加载什么"，不产出信号。

## 3. 红线

1. **不算信号**：本仓只回答"这份 artifact 是什么"，执行与出信号在 core。
2. **promote 不覆盖 artifact 行**：历史回测必须能按旧 hash 复现。
3. **无 active 版本 = fail-closed**：解析失败绝不回退到"本地内置同名策略"。
4. **`scope` 必须参与 `version_hash`**：同源码不同 scope 行为不同。
5. 字节码不可信：体积 / 内存 / imports 三项校验不过 → 不 promote。

## 4. 建表与迁移

**现状（必须先知道）**：core 的迁移是「**启动时按序执行一组幂等 DDL**」——唯一真相是 `pkg/storage/postgres.go` 的 `migrationStatements()` 数组（`migrate()` 在服务启动时逐条跑）；**没有版本表、没有 down、没有执行记录**（有意取舍，理由见 core 的 `migrations/README.md`）。`migrations/`（14 个）与 `docs/migrations/`（25 个）里的 `.sql` 是**历史镜像，不执行**——改它们不会改库。

**本仓约定**（从建仓第一天执行）：

- **执行机制已定（取向 ①，2026-10-23）**：Go 数组 + 启动执行、幂等、无版本表 —— 语句本体在
  `internal/asset/ddl.go` 的 `migrationStatements`，由 `asset.Migrations()` 交出副本。
  **执行入口已接线（2026-10-24）**：`cmd/assetservice` 在 DSN 非空时先 `asset.OpenPG` → `PG.Migrate(ctx)`
  再监听；DSN 为空才退回 `Memory`（日志明确标注非持久化）。PG 实现见 `internal/asset/pgstore.go`。
- 不另建 `migrations/*.sql`：本仓 DDL 的唯一真相是上面那个 Go 数组；`.sql` 会把真相劈成两份。
- **只前滚**：已合并的迁移不改；修错靠新增一条。
- **2026-10-25（QT-41c）**：`strategy_build_jobs` 追加 `error_code`，迁移是数组末尾的一条
  `ALTER TABLE strategy.strategy_build_jobs ADD COLUMN IF NOT EXISTS error_code TEXT NOT NULL DEFAULT ''`；
  已落地的建表语句**一字未改**，空库 / 既有库都能重入执行。
- **2026-11-07（SVC-STRAT-G1）**：新增 `strategy_promotions`（append-only 审计），迁移是数组末尾的
  `CREATE TABLE IF NOT EXISTS strategy.strategy_promotions (...)`；无外键、无回填，空库 / 既有库都可重入。
- **2026-12-01（I-V25.P6 影子门禁）**：数组末尾追加三条可重入迁移——`strategy_definitions` 加
  `baseline_established BOOLEAN NOT NULL DEFAULT false`，`strategy_promotions` 加
  `baseline_identity_hash CHAR(64) NOT NULL DEFAULT ''` 与 `shadow_report_ref TEXT NOT NULL DEFAULT ''`。
  已落地建表语句一字未改；无回填（见 §1 约束里对旧行的说明）。
- **2026-11-09（SVC-CORE-STRAT-RETIRE）**：core 侧 Migration 011 的 `strategies` 建表与两条索引已退役（不在 core
  `migrationStatements()` 里）；`docs/migrations/011_add_strategies_table.sql` 仅作历史镜像保留、不执行。本仓 DDL 不受影响。
- **2026-12-08（V3 M3c T12）**：数组末尾追加 `CREATE TABLE IF NOT EXISTS strategy.lifecycle_transitions`
  + `CREATE INDEX IF NOT EXISTS lifecycle_transitions_definition_idx`；已落地语句一字未改，空库 / 既有库都可重入
  （`TestPGMigrationsAreReplayable` 连跑两次指纹不变）。
- **2026-12-08（V3 M4 T2）**：数组末尾追加四条 `CREATE TABLE IF NOT EXISTS`（`strategy.model_artifacts` /
  `model_calibrations` / `model_fallback_policies` / `model_serving_configs`）+ 三条
  `CREATE INDEX IF NOT EXISTS`（`model_artifacts_artifact_idx` / `model_calibrations_artifact_idx` /
  `model_serving_configs_artifact_idx`）；已落地语句一字未改，空库 / 既有库都可重入。
- 每条必须可重入（`IF NOT EXISTS` / `IF EXISTS`），且能在空库上一次跑完。
- 跨 schema 取数只走**只读视图或 API**；出现 `join` 别人的表就是边界腐化的第一信号。
- 结构变更的同步义务：本文件 + `docs/ARCHITECTURE.md` 的「数据归属」节必须同一次提交里更新。

## 5. 已裁决

- **A（对象存储 vs BYTEA，2026-10-21）**：本地栈 PostgreSQL `BYTEA`，**单 blob ≤ 8 MiB 且超限 fail-loud**（不静默截断、不落本地盘）；`storage='url'` **只保留列分支、不实现**（将来的逃逸阀）。源文 `tellurion:docs/design/qt-decoupling/strategy-asset-service-api.md` 的裁决记录。
- **#1 新列 6 vs 7（2026-10-23）**：**补 `active_artifact_hash` 第 7 列**，并用 `CHECK ((active_version_hash IS NULL) = (active_artifact_hash IS NULL))`
  钉住「要么都没有、要么都有」。理由：resolve 要能不查 artifact 行就回答「当前生效的是哪个字节」；靠 `status='promoted'` 反查在两工具链场景下不唯一。
  裁决落 `docs/adr/0002-artifact-主键与生效字节的裁决.md`。
- **builtin 的版本级激活（2026-11-12）**：追加迁移把上述 CHECK 换成具名的 `strategy_definitions_active_ck`，
  为 `carrier='builtin'` 放行「有 `active_version_hash`、无 `active_artifact_hash`」。理由与替代方案见
  `docs/adr/0006-builtin无artifact激活路径.md`；wasm / so 的「两者同时出现」未被放宽。
- **内置策略出厂种子（2026-11-13，F6）**：`RegisterBuiltins` 在单事务里为 14 个内置策略写
  「定义 + 出厂版本 + `active_version_hash`」，`strategy_promotions` 追加 `actor=factory-seed` 的审计；
  已存在且有人动过（有 active 或任版本行）整条跳过，只有「定义在、无版本、无 active」的旧库形态被补齐。
  根因与判据见 `docs/adr/0007-内置策略出厂种子.md`。
- **artifact 主键（2026-10-23，同上 ADR）**：`PRIMARY KEY (strategy_id, artifact_hash)` + `UNIQUE (strategy_id, version_hash, toolchain)`。
  同源码 × 两工具链 → 两行可分别追溯；同字节跨工具链不产生第二行（内容寻址优先，谁编译的以该行 `toolchain` 为准，
  不允许同一份字节出现两条互相矛盾的「编译来源」）。

## 6. 待定

- **同版本多工具链的 promote 语义**：当前 active 指针只记一个 `artifact_hash`（即「此刻生效的是哪份字节」），
  「同版本另一工具链后来也 promote」会覆盖指针。是否需要「多内核各持一个 active」，取决于 NT 侧接入形态（未决 C）。
