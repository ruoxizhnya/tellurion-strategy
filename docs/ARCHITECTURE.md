---
status: active
last-verified: 2026-11-30
verified-by: 2026-11-30 文档复核（新增 v2 目标指针 / 目标增量节与本次治理修复；仅文档复核，未重验代码现状）；此前：文档对齐审计——端点计数校准（13 业务端点 + 2 探针）、contracts pin 升 `v0.9.0`、kit 依赖陈述纠正、剩余项归非目标、G4 收口后状态同步
---

# 架构 — tellurion-strategy

## 1. 定位

策略**资产**服务：定义 / 版本 / artifact / resolve。

它解决的是"策略的真相源在哪"——今天策略编译进二进制，改了要重新发版；未来 AI 生成的策略需要一个可版本化、可校验、可回滚的载体。**但执行不在这里**。

## 2. 分层

```
写侧（作者 / AI / CI）                读侧（引擎）
  create / source / build               resolve —— 解析 ref → 元数据
  validate / promote / deprecate        artifact —— 下载字节码
        │                                     │
        ↓                                     ↓
  strategy.strategy_definitions / _versions / _artifacts / _artifact_blobs / _build_jobs / _promotions
                    （DDL 唯一 owner = 本仓；_promotions 是 promote 审计，append-only）
```

## 3. 组件职责

| 组件 | 职责 | 不做 |
|---|---|---|
| 定义管理 | carrier / scope / capability / entry | 不解释策略逻辑 |
| 版本与 hash | canonical 化 + sha256 | 不改源码内容 |
| 编译（build） | 触发编译 job，产出 artifact | 不做运行时 |
| 校验（validate） | imports / 体积 / 内存 | 不做安全沙箱（那是 core） |
| 解析（resolve） | ref → 元数据；latest 结果按 TTL 缓存 | 不缓存字节码给引擎（引擎自己缓存） |
| 缓存（cache） | artifact 字节 L1 内存 LRU + L2 本地盘内容寻址；latest TTL 300s | 不改写 artifact / 不参与状态机 |

## 3.1 包布局（现状，2026-11-11）

```
cmd/
  assetservice/      进程入口：DSN → asset.OpenPG + PG.Migrate → httpapi.New + http.Server（127.0.0.1:8090，ADR-036）；
                     DSN 为空才用 Memory（日志标注非持久化）。`-compiler-bin` 非空时装配
                     internal/compilerclient（外部编译进程）；为空则 Compiler=nil，build 端点 503。
                     JWT_SECRET 决定鉴权闸；无 secret 只允许回环 / 显式 loopback-published（启动闸拒绝其余）
                     部署镜像两份：`Dockerfile`（lean，只装 assetservice ⇒ build 端点 503 fail-closed）与
                     `Dockerfile.service`（tinygo/tinygo:0.34.0 基底 + compiler + 构建期 toolchains.lock
                     ⇒ build 端点真编译；C6，2026-12-10）
  compiler/          进程入口：读一批 job JSON → internal/compilerjob.Queue → internal/compile.Runner
                     → 内部端点登记 artifact / 回写 running 与终态 → stdout / -report 输出逐作业终态与失败原因
internal/
  asset/             领域核心：模型 / VersionHash / Verify / WasmImports / ImportPolicyFor
                     / Store 端口 + Memory 与 PG 实现 / Migrations()（幂等 DDL）/ Service（9 端点语义）
                     / promotions.go（promote 审计端口 + PG/Memory 实现 + /readyz 的 PG Ready 检查）
                     / cache.go（L1 内存 LRU + L2 磁盘内容寻址 + latest TTL）
                     / builtin.go（14 个内置策略的 carrier=builtin 同步登记）
                     / elf.go（carrier=so 的导出符号表校验：entry 必须是已定义 GLOBAL/WEAK 符号）
  httpapi/           传输层：标准库 http.ServeMux，20 个业务端点（5 条公开读 + 8 条受保护写：
                     5 条资产写 create / source / build / validate / deprecate + `/promote` + 2 条 `/internal/*`
                     ；V3 M2 T4 的定义聚合登记 + freeze / unfreeze 与 2 条读面；V3 M3c T12 的生命周期读面
                     + 迁移写面）
                     + 2 个公开探针（/healthz /readyz）；policy.go 的 servedPolicy 给全部写端点挂
                     kit service-token 闸；auth.go 鉴权先于限流；limit.go 按身份令牌桶
  lifecycle/         V3 M3c T12 退役生命周期账：Store 端口（Latest / AppendIfCurrent / History /
                     TransitionExists / Freezes，**没有** Update / Delete）+ Memory 与 PG 实现 +
                     Service（契约 Validate + 本仓历史性校验 + 读面 Snapshot）。当前态由最新迁移行派生
                     （不物化），无迁移行时按隐式 active；冻结点只读 `strategy.frozen_champions`。
                     迁移写入口只有 HTTP handler（无定时器 / 无自动迁移，守卫测试钉住）
  compile/           Compile 门：Toolchain 执行器（-target=wasm-unknown、tinygo 强制 -no-debug、env 白名单、
                     toolchains.lock 二进制 sha256、超时、日志截断）
  compilerjob/       编译作业管线：Queue（批次排队 / 限并发 / 重试，状态词表与
                     strategy_build_jobs 同一套，终态可检索）→ 编译 → artifact_hash → 内部端点回填
                     + StatusReporter（running / 终态回写内部端点，error_code 归因）
  compilerclient/    资产服务侧的编译端口：实现 asset.Compiler + asset.BuildDispatcher，把作业写成
                     临时 job JSON 并启动 cmd/compiler；Compile 不可用（派发模式）。
                     子进程走 exec.CommandContext，存活上界 = min(批次预算, -compiler-process-timeout)，
                     默认 20m / 最大 1h（常量 DefaultProcessTimeout、MaxProcessTimeout）；到点杀掉进程并
                     回写 failed + compile_timeout，不留 running（G4 ②）。
doc.go               仓级包文档（无代码）
```

**依赖方向单一**：`cmd/*` → `internal/httpapi` → `internal/asset`；`cmd/compiler` → `internal/compilerjob` → `internal/compile`；
`cmd/assetservice` → `internal/compilerclient` → `internal/asset`（只走 `asset.Compiler` / `asset.BuildDispatcher` 端口）。
`internal/asset` 不 import `internal/compile` 与 `internal/compilerjob`（编译是本服务的外部能力，通过 `asset.Compiler` 端口注入）。
`internal/asset` 的存储依赖只有 `pgx`（PG 实现）；领域模型不出现 `pgx` 类型。

**事务边界**：`promote` / `deprecate` 的「artifact 状态 + definition 生效指针」在 Store 内单事务提交
（PG）或单锁内完成（Memory）；HTTP/Service 层不再分两步写。

**非目标**：`storage=url` 分支（只保留列）、`carrier=external` 的 hash 语义单独立文；两者不是欠账，`docs/TASKS.md` 当前无开放项。
（`version_hash` 的输入形状与域标签已于 G5 ③ 收编 contracts `v0.5.0`，现 pin `v0.9.0`；`internal/asset/hash.go` 不再持有本地定义。）

## 4. 三份契约（功能的边界就在这三份文件里）

| 维度 | 文件 | 回答什么问题 |
|---|---|---|
| 数据形状 | [`db-schema.md`](db-schema.md) | 本仓拥有哪些表？谁能写？ |
| 接口形状 | [`api-schema.md`](api-schema.md) | 对外暴露什么？错误码与幂等怎么做？ |
| 流向与顺序 | [`dataflow.md`](dataflow.md) | 数据怎么流？哪里 fail-closed？ |

## 5. 依赖方向

```
contracts（strategy_ref / ArtifactHash / HostABIContracts）  +  pgx（PG Store）
        ↑
tellurion-strategy  ──(HTTP 读)──►  core 引擎
        │
        ├──(exec)──►  cmd/compiler（独立进程）
        │                 └──(HTTP 内部端点)──►  tellurion-strategy（artifact 登记 / build job 状态回写）
        └── 依赖编译工具链（tinygo 0.34.0 镜像 / gcc）—— 只在 build 侧（cmd/compiler）
```

- **跨进程编译不引入反向依赖**：`cmd/assetservice` 只通过 `internal/compilerclient` 启动 `cmd/compiler`；
  编译进程只经 HTTP 内部端点回写，不直连 DB、不 import 资产服务实现。
- **contracts 现 pin `v0.9.0`**（2026-11-11，随 `CT-06-ALIAS-EXIT` 从 `v0.5.0` 升；`v0.4.0` 是 2026-10-24 首次发布这些符号的 tag，非伪版本）。`engine` 子包（package 名仍是 `contracts`）提供 `StrategyRef` /
  `ParseStrategyRef` / `ArtifactHash` / `HostABIContracts` / abi 哨兵，以及 QT-41b ④ 的编译·资产四哨兵
  （`ErrCompileFailed` / `ErrCompileUnavailable` / `ErrSourceTooLarge` / `ErrArtifactTooLarge`）—— 本仓**不复制**这些符号，
  四条只留同名别名（`internal/asset/errors.go`），HTTP 错误码表不变。本仓不使用 `contracts/market`，别名退役不影响本仓。
- **`pgx/v5` 只出现在存储实现**（`internal/asset/pgstore.go`）；领域模型与 HTTP 层不出现 `pgx` 类型。
- **`tellurion-kit` 只在传输层与进程入口使用**：`internal/httpapi`（service-token 校验、启动闸、限流）+ `cmd/assetservice`；
  kit 类型不泄进 `internal/asset` 领域模型。日志与 HTTP 其余部分仍用标准库（`net/http`、`log/slog`）。
- 禁止 `replace` 指向仓外路径、禁止提交 `go.work` —— 单仓必须能独立构建。

## 6. 关键决策

- [`adr/0001-资产服务不等于运行时.md`](adr/0001-资产服务不等于运行时.md)
- [`adr/0002-artifact-主键与生效字节的裁决.md`](adr/0002-artifact-主键与生效字节的裁决.md)（偏差 #1 七列 + artifact 主键 + 生效字节指针）
- [`adr/0003-存储缓存作业与产物可复现性.md`](adr/0003-存储缓存作业与产物可复现性.md)（PG / 两级缓存 / job 落库 / so 符号 / TinyGo `-no-debug`）

## 7. 非目标（明确不做）

- 不做策略运行时（逐 bar 出信号在 core 进程内）
- 不做回测
- 不做策略推荐 / 市场
- 不做信号存储

## 8. 分期与状态

| 阶段 | 内容 | 状态 |
|---|---|---|
| 腿 1 | DSL 资产化（零工具链）：`carrier=dsl` + `version_hash` + `strategy_ref` | ✅ `version_hash` / `strategy_ref` 解析已落地（2026-10-23） |
| 腿 2 | WASM：工具链 + PoC → go/no-go | ✅ 编译执行器 + 真 TinyGo 0.34.0 镜像已接、产物可复现（QT-41b）；跨进程装配与状态回写已收口（QT-41c） |
| X2 | 本仓完整落地（写 7 + 读 2 端点） | ✅ 13 个业务端点（5 条公开读 + 8 条受保护写：5 条资产写 + `/promote` + 2 条 `/internal/*`）+ 2 探针已实装；写侧 service token 闸已收紧（2026-11-12）；PG / 迁移 / 缓存 / 内置登记 / 跨进程编译闭环已落。`storage=url`、`carrier=external` hash 语义为**非目标**（2026-11-12 复核） |

## 9. v2.0 目标增量（目标，非现状）

> 本节只记**本仓在 v2.0 中会多做什么**，是目标而非现状；现行行为以上文与三份契约为准。v2.0 的唯一目标真相在 `tellurion-docs:docs/design/v2-0-target-architecture.md`，本仓不复制其正文；施工只认 `tellurion:docs/TASKS.md` 的工单，所需 ADR 未 `Accepted` 前不得当成已批准，未触发不建设。（2026-11-30 首增；2026-12-01 下推补齐「位置 / 契约边界 / 依赖方向 / 验收指向」四要素）

- **位置（v2 目标）**：策略**资产**层——登记通过精验的定义与版本、承载被冻结的 V1、管已审参数包版本；**执行不在这里**。v2.0 里本仓承担 4 组 `V-`（V-03 / V-25 / V-42 / V-43）的 7 个 `I-` 点，都是「身份与晋级」面，没有一个是算力或信号面。
- **本仓增量**：登记通过精验的定义与版本、被冻结的 V1；仅当 V2 触发时管理已审参数包及其版本。
- **对外契约边界**：形状来自 `contracts/engine`（`StrategyRef` / `ArtifactHash` / `HostABIContracts` / abi 与编译四哨兵，本仓只留同名别名不复制）；本仓自己的 HTTP 面见 `api-schema.md`。v2 目标**不新增执行面**：不接 core 的引擎，不写回测结果，编译腿仍只经 `cmd/compiler` 单向调用 + 内部端点回写。
- **依赖方向**：上游 `contracts`（现 pin 版本见 §5）+ `pgx`（只在 `internal/asset/pgstore.go`）+ `kit`（只在传输层与进程入口）；被 core 经 HTTP 读。v2 不改变，且不得引入 `replace` 或 `go.work`。
- **验收判据指向**：4 组 `V-` / 7 个 `I-` 点 / 6 条 `E-`，逐条见 §9.1。其中 `E-V43-1`、`E-V43-2` 在本仓当前记为**不可判定**（缺 `TestStagePromotion` 与上游 V1 五要素证据），不得写成通过，也不写成「暂缓」。
- **门禁关联**：P1d（冻结一个 V1）、P2b（challenger 参数包对照）。
- **不变边界**：不做参数优化、不跑回测、不计算信号；资产 ≠ 运行时。

### 9.1 本仓承担的 `V-` 与验收判据指向（指针，2026-12-01 下推）

> 只列 **ID 与落点**，不复述判据正文：判据原文 / 失败条件 / 命令以 `tellurion-docs:docs/design/v2-0-implementation-design.md` §3 为准，落地状态以 `tellurion-docs:docs/design/v2-0-landing-rate.md` 为准。`E-` 取自该点 `验收` 列与 §3 矩阵 `绑定 I-` 列的并集。

| V | 本仓 `I-` 点 | 验收 `E-` |
|---|---|---|
| V-03 | I-V03.P3 | E-V03-1 |
| V-25 | I-V25.P1、P6 | E-V25-1、E-V25-3 |
| V-42 | I-V42.P6 | E-V42-4 |
| V-43 | I-V43.P2、P3、P4 | E-V43-1、E-V43-2 |
