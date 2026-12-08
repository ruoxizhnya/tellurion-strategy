---
status: active
last-verified: 2026-12-08
verified-by: V3 M4 T2——新增模型账链路（制品 / 校准 / 回退策略 / 服务配置四表 append-only；再训练 / 回退 / 退役复用 `lifecycle_transitions`，制品身份只进 `evidence_refs` 坐标，无后台自动迁移）。此前：V3 M3c T12——新增生命周期迁移链路（唯一写入口是 HTTP handler，无定时器 / 无自动迁移；历史性校验 + advisory lock + append-only INSERT；冻结点只读）。此前：I-V25.P6 影子门禁接入 promote 主链路——替换线上基线先过 `guardBaselineReplacement`（写 active 之前，409 分码拒绝、审计不落行），放行后审计落 `baseline_identity_hash` / `shadow_report_ref`；失败模式表补三行。此前：2026-11-11 文档对齐审计——contracts pin 记 `v0.9.0`（`version_hash` 域标签自 `v0.5.0` 起收编，值不变）；主链路与编译支线复核无变化
---

# Dataflow — tellurion-strategy

> 目的：把「数据从哪来、在谁手里变形、到哪去」写死。**任何跨仓数据交换都必须能在本图上找到一条边**；找不到 = 这段代码在偷偷建第二条路。

## 1. 主链路

```
作者 / AI pipeline / CI
        │  POST source / build / validate / promote
        ↓
  tellurion-strategy  ── 写 strategy.* ──►  （schema 唯一 owner）
        │  GET resolve / artifact（读侧只这两个）
        ↓
      core 引擎  ── 按 artifact_hash 缓存（永不失效）──►  执行（进程内 WASM host）

编译支线（QT-41b / QT-41c，独立进程）：
  job JSON 批次 ──► cmd/compiler
                     ├─ internal/compilerjob.Queue（queued → running → succeeded | failed；
                     │    -workers 限并发、-max-attempts 重试、终态带 error 可检索）
                     ├─ internal/compile.Runner（toolchain，-target=wasm-unknown）
                     └─ POST /internal/strategies/{id}/artifacts
                        （base64 字节 + hash 自证 + imports 自证）

  资产服务的 POST /api/strategies/{id}/build 是另一条入口（QT-41c 已接线）：
    POST build ──► 资产服务落 strategy_build_jobs（queued）
              ──► internal/compilerclient.DispatchBuild：写临时 job JSON（含 job_id）
                  → 启动 cmd/compiler 独立进程 → 立刻回 202 {job_id}
    cmd/compiler ──► 首次尝试前 POST /internal/.../builds/{job_id}（running）
                 ──► 编译 + 登记 artifact（仍是内部 artifacts 端点）
                 ──► 终态 POST /internal/.../builds/{job_id}（succeeded + artifact_hash / failed + error_code）
    GET /api/strategies/{id}/builds/{job_id} 全程可见 queued → running → succeeded | failed。
  未装配编译器（`-compiler-bin` 为空）⇒ build 端点 fail-closed 503 compile_unavailable，
  与「编译失败」（作业 failed + error_code）可区分。
```

## 2. 关键时序

0. 启动（`cmd/assetservice`）：`PG.Migrate`（幂等 DDL）→ `RegisterBuiltins`（14 个内置策略的**出厂种子**：
   单事务「建定义 → 登记出厂版本 → 置 `active_version_hash`」，`carrier=builtin`、无 artifact（ADR-0006/0007）；
   G 裁决：保留 core 的 init 注册，不做全量迁移）→ 开始监听。
   已存在且有人动过（有 active 版本或任版本行）只核对形状、不覆盖；仅「定义在、从未有版本与 active」的
   旧库形态会被补齐；同名不同 carrier/scope/entry = 启动失败。
1. `POST /api/strategies` 建定义（`carrier` / `abi_version` / `scope` / `capability` / `entry`）
2. `PUT .../source` 上传源码 → `VersionHash`（canonical 化后 sha256；六项输入与域 `tellurion.strategy_version_hash.v1` 自 contracts `v0.5.0` 起收编，现 pin `v0.9.0`，G5 ③）→ 登记 `strategy_versions`
3. 资产服务的 `POST .../build` → 先落 `strategy_build_jobs`（queued）→ 若 `asset.Compiler` 实现
   `BuildDispatcher`（QT-41c 的 `internal/compilerclient`）则派发独立编译进程并立刻 202；否则在进程内
   `runBuild`。`GET .../builds/{job_id}` 轮询：`queued → running → succeeded | failed`，终态带
   `artifact_hash`（成功）或 `error_code` + `error`（失败）。**未装配编译器**（`-compiler-bin` 为空）时
   build 端点仍 503 `compile_unavailable`，不落悬空作业。
3a. `cmd/compiler` 子进程走 `exec.CommandContext`，存活上界 = min(批次预算, `-compiler-process-timeout`，默认 20m、
   最大 1h)。到点杀进程并由 `compilerclient` 回写 `failed + error_code=compile_timeout`——**不许留在 running**；
   回写本身失败则按第 6 类失败（回写失败）由 runbook 人工收口。七类失败语义见 `docs/api-schema.md` §2.2。
3b. 独立编译进程：`cmd/compiler -job … [-job …]` → `compilerjob.Queue`（`-workers` 限并发、`-max-attempts` 重试）
   → 首次尝试前经内部端点上报 `running`，终态上报 `succeeded` / `failed`（带错误归因码）；同时经内部
   artifacts 端点登记 artifact。状态词表与 `strategy_build_jobs.state` 同一套；作业可带资产服务签发的
   `job_id` 作记录主键。上报 running 失败按可重试处理且不占用编译尝试次数。
4. `POST .../versions/{hash}/validate` → `Verify`：storage 分支 / 空字节 / 8 MiB / size 一致 / sha256 / abi 可解析 / memory 上限 / imports 白名单
   → wasm 再验 import section；so 再验导出符号表（`entry` 必须是已定义 GLOBAL/WEAK 符号）→ `built→validated`
5. `POST .../versions/{hash}/promote` → **先过影子门禁**（I-V25.P6，`guardBaselineReplacement`）→ 写
   `active_version_hash` + `active_artifact_hash`（`validated→promoted`）
   - **替换线上基线**（当前 active 非空且与候选不同）必须携带 `shadow` 对照：口径 `out_of_sample`、
     基线条目 = 当前 active、候选项 = 本次 promote 目标、每条预注册指标 `met=true`；任一不成立 409 分码拒绝，
     active 指针不动、审计行不写。
   - **首次建立基线**（从未建立过、当前无 active）不比较；建立过基线但 active 已空（deprecate / 被改状态）
     一律 409 `baseline_history_gap`，不允许静默重建。
   - 放行后审计行落 `baseline_identity_hash`（基线身份四项的内容寻址 hash）+ `shadow_report_ref`（Δ 报告坐标）；
     阈值、显著性与 Δ 报告内容**不在本仓**（analytics `I-V25.P3/P5`），本仓只判「是否已判达标」与身份自洽。
6. 回测时：`GET .../resolve?ref=id@hash|latest|裸hash` → 元数据 → `GET .../artifact` 拉字节码（ETag = `artifact_hash`）
7. 引擎按 `artifact_hash` 缓存：**同 hash 第二次不再请求**
8. 服务侧缓存（E/F 裁决，2026-10-24 落地）：
   - artifact 字节：L1 内存 LRU → L2 本地磁盘内容寻址（`<dir>/<hash[:2]>/<hash>`）→ 回源 PG；L2 读出必须重算 sha256 与文件名一致，
     不一致当 miss 并删文件。artifact **永不失效**（同 hash 同内容），只按容量驱逐。
   - `resolve?ref=latest`：结果按 strategy_id 缓存 **TTL 300s**；`promote` / `deprecate` 成功后在同一进程内主动失效
     （响应已携带新 hash，不引 webhook / msgbus）。
9. 生命周期迁移（V3 M3c T12，2026-12-08）：**只有人类 / 操作面** `POST /api/strategy-lifecycle/{definition_hash}/transitions`
   → 契约 `lifecycle.ParseTransition`（严格解码 + `Validate`）→ `internal/lifecycle.Service.Append` 做历史性校验
   （`from` == 由最新迁移行派生的当前态；`rollback_to` 在历史上出现过；`retired`/`superseded` 的 `freeze_id` 存在，
   退役还要求同 `definition_hash`——只读 `strategy.frozen_champions`）→ 事务内 `pg_advisory_xact_lock(definition_hash)`
   复核当前态 → INSERT `strategy.lifecycle_transitions`（append-only）。
   **没有定时器、没有触发评估、启动期不写行**（守卫测试 `TestLifecycleAppendOnlyReachableFromHTTP` 钉住 `Append` 只有两处入口：
   本 handler，以及 V3 M4 T2 起的模型再训练 / 回退 / 退役动词——后者是库 API，没有任何生产调用点，
   由 `internal/model` 的 `TestModelLifecycleVerbsAreNotAutoInvoked` 钉住）；
   触发评估归 orchestration（T13），运行时证据归 core（`run.run_evidence`，D-7：本表才是唯一权威）。
   读面 `GET /api/strategy-lifecycle/{definition_hash}` 由历史派生当前态（不物化），终态后历史与冻结点全量可读。
10. 模型账（V3 M4 T2，2026-12-08）：`internal/model.Service` 是四张账的唯一写者，**没有 HTTP 端点**
   （本单只落存储与生命周期复用；端点随消费方到位再立单）。
   - `RegisterArtifact` → contracts `model.ModelArtifactRef.Validate`（族类五值 / 坐标 / 格式禁 `plugin` / `artifact_hash` 复算）
     → INSERT `strategy.model_artifacts`（`(definition_hash, artifact_hash)` 与 `artifact_id` 双唯一，重登即拒）。
     制品**只追加**：新版本是新行，旧行不覆盖（再训练的第二半见下）。
   - `RegisterCalibration` → `CalibrationRecord.Validate` → 被校准制品必须已登记 → INSERT `strategy.model_calibrations`。
   - `RegisterFallbackPolicy` → `FallbackPolicy.Validate`（三个 `on_*` 闭集，空值即拒）→ INSERT `strategy.model_fallback_policies`。
   - `RegisterServing` → `ServingConfig.Validate` → 制品 / 校准必须已登记 → 坐标 `model-fallback://<policy_id>/<content_hash>`
     必须与已登记策略逐字对齐 → INSERT `strategy.model_serving_configs`。
   - `Retrain` / `Rollback` / `Retire` **写的是 `strategy.lifecycle_transitions`**（`internal/lifecycle.Service.Append`，
     边表 / 当前态 / 冻结点归属由它裁决）：再训练＝新 `definition_hash` 下的新制品行 + 对旧定义发 `superseded` 边；
     回退＝目标历史制品必须已登记 + `rollback_to` 指向历史非终态 + 边必须在边表里（`suspended → active` 跳级拒）；
     退役＝`retired` 终态 + 本定义制品坐标。三者的迁移行 `evidence_refs` 必须携带
     `model-artifact://<definition_hash>/<artifact_hash>` 坐标（本包 `ArtifactCoordinate`）——制品身份**不升成主键列、
     不建第二张状态表**（设计 §4.0 第 1 条）。
   - **没有任何后台循环**：三个动词在本仓零生产调用点，改状态只能由人类显式请求（守卫测试
     `TestModelLifecycleVerbsAreNotAutoInvoked` + `internal/lifecycle` 的同名守卫）。

## 3. 失败模式（每一处 fail-closed 都要能指名）

| 失败点 | 症状 | 兜底 |
|---|---|---|
| 服务停机 | 回测跑不了 | 已缓存 hash 照跑（验收项）：服务侧的 L2 内容寻址缓存跨进程重启复用；字节回源不可用时，已缓存 hash 仍按原字节返回 |
| 缓存被篡改 | 跑错字节码 | L1 是进程内副本；L2 读出重算 sha256，与文件名不符即删并 miss，绝不返回 |
| latest 指针已变但缓存未过期 | 5 分钟内跑旧版本 | promote / deprecate 同进程主动失效；跨进程最多 300s（F 裁决的显式取舍） |
| 源码改但 hash 没变 | 版本混乱 | canonical 化规则固定；`VersionHash` 输入集冻结 |
| 校验被绕过 | 跑不可信字节码 | `promote` 只能从 `validated` 出发，`built`/`rejected` 一律 409 |
| 用样本内 / 未达标对照替换线上基线 | 线上换成没被证明更好的版本 | 影子门禁（I-V25.P6）在写 active 前拒绝：`shadow_evidence_missing` / `shadow_in_sample` / `shadow_metrics_not_met` / `shadow_baseline_mismatch` / `shadow_candidate_mismatch` / `shadow_baseline_missing` / `baseline_history_gap` 全部 409，审计不落行 |
| 基线被清空后静默重建 | 无对照的版本直接上线 | `strategy_definitions.baseline_established` 记住「曾建过基线」，deprecate 后不回滚 ⇒ 重建一律 `baseline_history_gap` |
| 无 active 版本 | 引擎静默用内置策略 | **禁止**：404 `no_active_version` |
| 版本 hash 不存在 | 引擎回退 latest | **禁止**：404 `version_not_found` |
| 同版本多工具链且未指定 | 服务替调用方猜 | 409 `ambiguous_artifact` |
| 字节被篡改 | 跑错字节码 | 下载前 `ArtifactHash` 校验；`X-Artifact-Hash` 与 ETag 同源 |
| 编译服务回填撒谎 | 登记错 artifact | 内部端点重算 sha256 + 重解析 imports，不符 409 `artifact_invalid` |
| 编译失败 / 工具链抖动 | 单作业失败（坏 job 不带走整批） | `compilerjob.Queue` 按 `-max-attempts` 重试；确定性失败（形状 / 超限 / hash 不符 / 服务未配）立即终态不重试；终态 `failed` 带 `job_id` + `attempts` + `error` 可检索 |
| 子进程挂死（锁 / 镜像 / 网络解析） | job 永远停在 `running`，调用方无限等 | `exec.CommandContext` + `-compiler-process-timeout`（默认 20m，最大 1h）杀进程 → 回写 `failed + compile_timeout`；回写失败按下一行处理 |
| 回写面不可达（内部端点停机 / 鉴权坏） | 编译器已结束但 job 停在 `queued` / `running` | running 上报重试 3 次；终态上报失败只记日志；调用方按「进程上界 + 2min」停滞阈值判死，按 `docs/runbook.md` 人工收口为 `failed` |
| 重试会拖长批次 | 排队作业相互等待 | `-workers` 控并发；批次 ctx 预算按 `ceil(N/workers) × maxAttempts × (timeout+backoff) + 1min` 计算，超时按失败收口 |

## 4. 不变量（可被测试钉住的）

1. `version_hash` 只由源码内容 + 定义字段决定（同输入同 hash）。
2. `artifact_hash` 只由字节码决定。
3. `promote` / `deprecate` 不改历史 artifact 字节行。
4. 停机后，已缓存 artifact 的回测结果与在线时逐位一致。
5. `resolve` 返回的 `artifact_hash` 与 `artifact` 端点 `X-Artifact-Hash` 恒等。
6. 模型制品 / 校准 / 回退策略 / 服务配置**只追加**：同身份重登被主键拒，历史行不被覆盖（`TestModelArtifactAppendOnly`）。
7. 模型生命周期没有第二套状态机：再训练 / 回退 / 退役只落 `strategy.lifecycle_transitions`，
   制品身份只以 `evidence_refs` 坐标出现（`TestRetrainAndRollbackUseLifecycleEdges`）。
8. 回退不得跳级：`suspended → active` 被拒（契约边表 + 本包 fail-fast，`ErrIllegalEdge`）。

## 5. 与契约文档的关系

- 表结构 → `docs/db-schema.md`
- 接口形状 → `docs/api-schema.md`
- 本文件只讲**流向与顺序**，不重复字段定义。
