---
status: active
last-verified: 2026-12-08
verified-by: 2026-12-08 V3 M4 T2 施工并收口（`STRAT-V3-M4-MODEL-LIFECYCLE`：四张模型账 + 复用八态做再训练 / 回退 / 退役，contracts pin 升 `v0.32.0`）。此前：2026-12-08 V3 M3c T12 收口（`STRAT-V3-M3C-LIFECYCLE`，contracts pin 升 `v0.31.0`）；2026-12-01 v2.0 W3 策略侧两单施工并收口（`STRATEGY-V2-W3-V25-P1-BASELINE-IDENTITY` `b868bb6`、`STRATEGY-V2-W3-V25-P6-SHADOW-GATE` `175b1cf`；证据 `reports/v2/COVERAGE.d/w3-v25-baseline-shadow-gate.md`；`STRATEGY-V2-W5-V43-STAGE-GATE` 挂起，三条重开条件均不成立）；此前：2026-12-01 v2.0 W3 策略侧立单；2026-11-30 `STRATEGY-V2-P1D-*` 两单重开条件复核（均不成立：`EVIDENCE-REGISTRATION` 的 ①③ 未满足、② 已满足；`FROZEN-V1-IDENTITY` 前置未落地）；此前：2026-11-30 v2.0 门禁立单（P1d 拆两条：`STRATEGY-V2-P1D-EVIDENCE-REGISTRATION` 与 `STRATEGY-V2-P1D-FROZEN-V1-IDENTITY`，均 ⏸ 等 P1b/P1c；身份先立、core 冻结节后对拍，避免跨仓循环）；同批订正 `docs/api-schema.md` 的 W5/W6/W7 三行陈旧表述（`active_version_hash` 列、`strategy_artifacts` 表与状态机、`/versions` 读面均已存在）；此前：2026-11-13 `STRATEGY-CI-GATES` 施工收口（CI 起 `postgres:16` + 迁移步 + 覆盖率门 72，实测 total 77.6%；见 `completed-2026-11-13`）；此前：2026-11-13 五角审查档 4 立单（只立单不施工）——新立 `STRATEGY-CI-GATES`；此前：2026-11-12 `X-LOW-CLEANUP` strategy 腿——`Dockerfile` 产物名由退役的 `strategy-service` 改为 `assetservice`，镜像实建 + 入口实跑通过；2026-11-12 跨仓伞三腿——`X-DEP-BUMP-CONSUMERS`（kit `v0.2.0 → v0.5.0`、`go` 1.26.11、pgx 随 MVS 到 `v5.11.0`，CI 增 `govulncheck` 门，降版破坏验证复红、还原复绿；同日补 Dockerfile 工具链到 `golang:1.26.11-alpine`）、`X-AGENTS-DEPENDENCY-TABLE`（`AGENTS.md` §1/§4 按实际 `go.mod` 订正 contracts v0.10.0 / kit v0.5.0 / pgx v5.11.0）、`X-CI-RACE-STATICCHECK`（CI 补 `-race` 与 `staticcheck`；存量 1 条 `fixture.register` 测试死字段清理；`-race` 用 Docker golang:1.26 全量跑通 EXIT=0）；2026-11-12 第二轮补鉴权第 3 态（无 secret + 显式 `AUTH_INSECURE_EXPOSURE=loopback-published` ⇒ 任何绑定放开写面，启动 WARN 点名写面无鉴权 + 实际绑定地址；回环未声明仍 503，非回环未声明拒启），ADR-0005 / api-schema / runbook / README / AGENTS 已同步，三态实测矩阵与破坏验证通过；`STRAT-COMPOSE-AUTH-INJECT` 必要性改为条件性（仅统一栈注入 `JWT_SECRET` 时才需要 token）。2026-11-12 收口 `STRAT-WRITE-AUTH-ROLLOUT` 跨仓两步走——agent 侧带 token 能力先发布（`tellurion-agent@a59631e`），随后本仓把 5 条资产写端点并入 `servedPolicy`（`policy.go:20-29`，路由改 `requireAuth`），四判据 + 破坏验证通过；读端点仍公开（`TestReadRoutesRemainPublic` 钉住）；正文与施工记录已移入归档「续档（2026-11-12 收口）」。同时按实测立 `STRAT-COMPOSE-AUTH-INJECT`（⏸ 等 core compose 批次）：统一栈 ai-service 段缺 `STRATEGY_ASSET_URL` / `STRATEGY_ASSET_TOKEN`，strategy 段 `JWT_SECRET` 已就位（`tellurion/docker-compose.yml:474`）——原单「strategy 段补 JWT_SECRET」按实测订正。2026-11-12 裁决 A 第一步——订正「10 条公开端点」措辞为 **5 读 + 5 写**（ADR-0005 / api-schema / README / AGENTS / ARCHITECTURE / doc.go / policy.go 注释），并立跨仓单 `STRAT-WRITE-AUTH-ROLLOUT`。2026-11-12 收口 W7 三单（`STRAT-GRACEFUL-SHUTDOWN` 优雅停机 + 有界 drain；`STRAT-AUTH-ADR` 新增 ADR-0005 并订正「10 条读端点」措辞为 5 读 5 写；`STRAT-READYZ-PROBE` 探针改 HTTP `/readyz`）——正文与施工记录已移入归档「续档（2026-11-12 收口）」。2026-11-11 全面审查 W7 台账立单（A5 授权）——新立 3 条六字段单（`STRAT-GRACEFUL-SHUTDOWN` / `STRAT-AUTH-ADR` / `STRAT-READYZ-PROBE`），证据坐标引 ODR-072 / ODR-069（`tellurion-docs:docs/archive/odr/`）；其中 `STRAT-READYZ-PROBE` 系 W5-F6 归属订正（原 ODR 误记 analytics，实测 `nc -z 8090` 属本仓）；该轮只立单不修复。此前 SVC-STRAT-G3 收口（2026-11-10：主任裁决 A，按已落边界重写验收——内置策略走本地 registry 不联网、非空 `strategy_ref` 走本仓 resolve + 审批闸门、promote 由 agent/操作者直连本仓、旧 DB 注册表已删；原 ①/⑤ 作废，详见 ADR-0004）；此前 SVC-STRAT-G3 复核（2026-11-10：原文 ①/⑤ 与 core 本地 registry 裁决冲突，曾维持 ⛔ 并升级为待主任裁决）；SVC-STRAT-G3-B 读面收口（2026-11-10：`ResolveResult` 增 `status` + `GET /api/strategies/{id}/promotions` 审计读端点；Memory/PG 双腿全绿、两条破坏验证真做真还原）；SVC-STRAT-G4 真回写面停机 + 卡死 job 人工收口演练（2026-11-10，真 PG 16.15 + 真服务 `:18090` + 替身编译进程：非零退出自动 failed / 无终态回写留 running / 重启后仍 running / 内部端点收口 200 且同终态幂等、回退 running 409；库与临时件已清，0 代码改动）；SVC-STRAT-G4 PG 腿（2026-11-10，`tellurion_strategy_test` 全绿含迁移重放指纹 `10f6ee39…2954`）；QT-41c 收口 QT-41b 余项——编译进程状态回写内部端点 + `internal/compilerclient` + `cmd/assetservice` 外部编译器装配；2026-11-12 收口 `STRAT-COMPOSE-AUTH-INJECT`（core `0892bbc`）：统一栈 ai-service 段补齐 `STRATEGY_ASSET_URL` / `STRATEGY_ASSET_TOKEN`（token 为空占位、条件必需），真起 ai-service 已确认读到变量且空 token 显式 warn 401 —— 原文与施工记录移入归档。2026-11-12 二轮补正（core 新提交，未推送）：ai-service 的 `STRATEGY_ASSET_URL` 缺省改为 `http://strategy:8090`（Linux Docker 默认不解析 `host.docker.internal`），宿主网关改为调用方显式覆盖，core compose 注释 + `deploy/README.md` 记下这条差异；带真 service token 的 `create 201 → source 200` 已在隔离 strategy（:18090、内存存储、临时 secret）实测，错 secret 签的 token 与无 token 均 401，隔离 ai-service 日志 `token_configured=true` 且容器内 `strategy:8090/healthz` 200；agent copilot 自动登记链（LLM 配额）仍未触发。
completed-2026-11-13: `STRATEGY-CI-GATES` ✅（提交见 `git log --grep STRATEGY-CI-GATES`；实测库侧 14 条 SKIP→PASS、覆盖率 77.6% → 门 72%），原文与施工记录在 `docs/archive/tasks-archive-2026-11.md`
---

# TASKS — tellurion-strategy 未完成项

> **归档说明（2026-11-11）**：本文件已瘦身为「只装未做的事」。2026-11-10 及以前已收口（✅）的任务原文、施工记录、验收输出与破坏验证，已逐字移入 [`docs/archive/tasks-archive-2026-11.md`](archive/tasks-archive-2026-11.md)；该文件顶部有「检索索引」表（ID / 标题 / 收口日期 / commit / 证据链接）。检索：`grep -n "<任务ID或commit>" docs/archive/tasks-archive-2026-11.md`。
>
> 状态：`⬜ 待做` / `🔶 进行中` / `⛔ 阻塞（有未解除前置）` / `⏸ 挂起（外部依赖或已裁决暂不实施；**不计入开放项**，重开须另立单并满足该条「重开条件」）` / `✅ 完成（附日期，随即移入归档）`

## 一、未做 / 挂起 / 外部依赖

#### 2026-11-13 五角审查 · 档 4（已收口）

> `STRATEGY-CI-GATES` 已 ✅（2026-11-13），原文与施工记录在归档「2026-11-13 收口」节，索引见归档顶部检索表。

**其余无未做 / 挂起 / 外部依赖项**（截至 2026-11-13）。已收口单的正文与施工记录全部在归档文件里；新增工作一律另立单。

#### 2026-11-30 v2.0 门禁任务单（只立单不施工）

> 来源：`tellurion-docs:docs/design/v2-0-target-architecture.md` §4/§6。本仓目标增量 = 登记通过精验的定义与版本、被冻结的 V1；仅在 V2 触发时管已审参数包。

### STRATEGY-V2-P1D-EVIDENCE-REGISTRATION · 精验凭证登记（promote 前必须有通过凭证） [P2] ⏸

> 档 5（v2 门禁）· 来源：v2 目标 §6 P1d + §4 · 依赖：P1b / P1c 通过 + 5+1 verdict 的跨仓形状

- **① 目标**：让「通过精验」在资产面有可查询的登记凭证：`promote` 之前必须引用一份**已通过的 5+1 verdict**，拿不出凭证就拒绝提升。
- **② 上下文（实测）**：`validate` 只是静态 / 结构校验（`internal/asset/validate.go:164`，builtin 走结构契约），**不消费 5+1 verdict**；`promote` 现只校验 artifact hash 与状态位（`internal/asset/service.go` 的 promote 路径）；verdict 由 `tellurion-agent` 产出，今天没有跨仓形状（agent 私有 JSON + ui 复刻类型）。
- **③ 要求**：① 定义 verdict 引用形状（最小集：`verdict_id`、六维结论与 `unassessed` 标记、`NumTrials/FailedTrials`、生成时间、产生它的 run 三 hash），**落在本仓资产表的只读引用字段**，不复制 verdict 全文；② `promote` 增加硬门：无引用 / 引用 verdict 非 `pass` / 含 `unassessed` 关键维 ⇒ 409，错误码明确（如 `evidence_missing` / `evidence_not_passed`）；③ 登记可失效：引用 run 的结果被标记无效或超期 ⇒ 该版本转 `evidence_stale`，不可再作 V1；④ 提供只读读面：按版本 hash 取回引用与当前状态。
- **④ 约束与非目标**：不做参数优化、不跑回测、不计算信号（目标 §4）；**不重建验证框架**（目标 §5.3）；不把 verdict 全文存进资产库（只存引用 + 摘要 hash）；**verdict 形状是否进 `contracts` 由是否 ≥2 仓共享决定**，当前只有 core 冻结要读，先不加契约。
- **⑤ 验收**（可机械执行）：① `go test ./internal/asset -run 'TestPromote_RequiresPassedEvidence|TestPromote_RejectsUnassessed|TestEvidence_StaleAfterInvalidRun' -count=1` PASS（无引用 409 `evidence_missing`；verdict 未通过 409 `evidence_not_passed`；引用 run 失效后状态为 `evidence_stale`）；② 破坏验证：把门禁判断临时短路为 true ⇒ 用例 ① 的前两条红；③ 读面：`GET /api/assets/{id}/versions/{v2}` 返回 `evidence{verdict_id, run_hashes, status}`。
- **⑥ 边界**：登记字段、`promote` 门与读面在本仓；verdict 产出归 `tellurion-agent`；冻结与对照口径归 `tellurion`（`CORE-V2-P1D-FREEZE-V1`）。
- **⑦ 待裁设计点（2026-11-30 施工前复核发现，未裁不得开工）**：③ 只定义了「只读引用字段 + 只读读面」，**没有定义谁写这条引用**——写入面缺省，门禁就无法区分「真凭证」与「自填凭证」。三条候选与各自风险：
  - **A. 本仓内部端点写**（对齐既有 `RegisterArtifact` 内部回填形态）：调用方（agent / orchestration）凭内部凭据登记引用。风险 = 内部端点若与 public 面共用鉴权，等于把门禁降级成「谁都能写」；须明确内部凭据来源与「登记只接受不可自证的 verdict 三元组 + 摘要 hash」。
  - **B. `promote` body 携带 `verdict_id`**：最省事，但 **public `promote` 自证**——调用方编一个 `verdict_id` 就能过门，门禁形同虚设，且与 ④「不复制 verdict 全文」冲突（要么信字符串、要么回查 agent）。
  - **C. orchestration 提交时携带**：口径最干净（凭证随产物链路走），但把门禁依赖压到跨仓时序上，本仓无法独立验证；需先定「orchestration 缺字段时是拒收还是留空」。
  - 共性硬约束：无论选哪条，**`promote` 不得接受请求方自报的 `pass` 结论**，只能引用本仓已登记、且能回溯到产生它的 run 三 hash 的记录。
- **重开条件**（三条同时满足才可解挂）：① P1b 通过（verdict 有真实产出，非 fixture）；② P1c 通过；③ ⑦ 的写入面已裁决并落进本条目（三选一并写明内部凭据来源）。未满足任一条即维持 ⏸，不得以「先做字段后补写入面」方式分段开工。
- **最近复核（2026-11-30）：不成立（①③ 未满足，②已满足）**。① P1b **未通过**：其上游 `AGENT-S2-HYPOTHESIS-SOURCE` ⏸（等 `CORE-S1-EXIT-EVIDENCE`），core `CORE-V2-P1D-FREEZE-V1` 的挂起理由同样指向这条链；② P1c **已通过**（`ANALYTICS-V2-P1C-ROLLING-CORRELATION` ✅ 2026-11-30，`4e4eaee`）；③ ⑦ 写入面**仍未裁决**。三条须同时满足 ⇒ 维持 ⏸，不得分段开工。

### STRATEGY-V2-P1D-FROZEN-V1-IDENTITY · 冻结 V1 的资产侧身份（不可变、可对账） [P2] ⏸

> 档 5（v2 门禁）· 来源：v2 目标 §6 P1d · 依赖：`STRATEGY-V2-P1D-EVIDENCE-REGISTRATION` 先落地（本仓内顺序，不依赖 core）

- **① 目标**：让被冻结的 V1 在资产面有一个**不可变身份**：同一 `(strategy_id, version_hash, artifact_hash)` 永远指向同一份已精验资产，且能与 core 的冻结节逐字段对账。
- **② 上下文（实测）**：全仓无 frozen / V1 / champion 任何落点（grep 仅 1 条注释）；`active_version_hash` 列与 `SetActive` 已存在（`internal/asset/store.go:125`），但"活动版本"不等于"冻结基线"。
- **③ 要求**：① 复用既有身份字段（`active_version_hash` + `active_artifact_hash`），**不新增平行概念**；② 新增 `frozen_v1` 标记与冻结节：记录版本 hash、artifact hash、精验 verdict 引用、冻结时间；③ 冻结后该版本**禁止再被覆盖或删除**（写路径显式 409）；④ 提供 `GET /api/assets/v1` 返回冻结节，供 core `docs/v1-champion.md` 对账。
- **④ 约束与非目标**：不做参数包、不做选包 / 保持 / 防抖（V2 才做）；不改 `active` 语义（活动版本可继续演进，冻结基线独立）。
- **⑤ 验收**（可机械执行）：① `go test ./internal/asset -run 'TestFrozenV1_IdentityImmutable|TestFrozenV1_CannotOverwrite|TestFrozenV1_ReadAfterRestart' -count=1` PASS（重复冻结同一身份幂等；覆盖被拒 409；重启后读面一致）；② 破坏验证：把 `frozen_v1` 覆盖检查去掉 ⇒ 用例 ② 红；③ 读面 `GET /api/assets/v1` 返回六元组（strategy_id / version_hash / artifact_hash / evidence_verdict_id / frozen_at / identity_hash），字段可直接被 core 的冻结节对拍（对拍用例在 `tellurion:CORE-V2-P1D-FREEZE-V1`，本仓不反向依赖 core）。
- **⑥ 边界**：资产侧身份与不可变性在本仓；冻结节与对照口径归 core；改 V1 必须新立单。

> **不立项**：已审参数包及其版本（仅 V2 触发时做，需「动态选包、隐私、校准与回退」ADR Accepted，**2026-11-30 口径 = 该 ADR 判定不起草、立项条件见目标 §9**）；参数优化 / 回测（非目标）。

> **最近复核（2026-11-30）**：本单前置 `STRATEGY-V2-P1D-EVIDENCE-REGISTRATION` 仍 ⏸（其 ①③ 未满足）⇒ 本单维持 ⏸（仓内顺序：前置先落地）。

#### 2026-12-01 v2.0 W3 任务单（策略侧）

> 来源：`tellurion-docs:docs/design/v2-0-implementation-design.md` §1 V-25、§2.2 W3 ⑥、§3 E-V25-1/E-V25-3。本仓在 W3 的施工腿只有 V-25 的 P1/P6；`I-V43` 在本仓的 P2/P4 属 §2.2 W5 且依赖未成立，另立挂起条目见本节末。

### STRATEGY-V2-W3-V25-P1-BASELINE-IDENTITY · 影子对照的基线身份（四项齐备、内容寻址、可追溯） [P1] ✅

> 档 5（v2 门禁）· 来源：v2 实现设计 §1 `I-V25.P1` + §2.2 W3 ⑥ + §3 `E-V25-1` · 依赖：无（本仓先行）

- **① 目标**：给出影子对照的**基线身份**值类型：策略版本 + 参数包 + 数据快照 + 引擎版本四项齐备才成立；同一内容只对应一个身份 hash，缺任一项即「基线缺失，不可比较」。
- **② 上下文（实测）**：本仓只有 `internal/asset/hash.go:41` 的 `VersionHash` / `hash.go:68` 的 `ArtifactHash`（策略源码与字节码的内容寻址），**没有**基线身份；`promotions.go:16` 只有 promote 审计；运行口径锁（`run_context.go`）在 core，不在本仓。
- **③ 要求**：① `BaselineIdentity` 承载四项：`strategy_id` + `version_hash`（+`artifact_hash`，builtin 允许为空）+ 参数包引用（id + hash）+ 数据快照引用（id + hash）+ 引擎版本；② `Validate` 对四项做 fail-closed 校验（hash 形状、必填、未知留空一律拒）；③ `IdentityHash()` 用**固定域标签 + 定长前缀编码**做内容寻址（同内容同 hash、任一项变则 hash 变）；④ 提供与当前 active 的两个 hash 比对的方法，供 P6 门禁判「基线条目就是线上那一条」。
- **④ 约束与非目标**：**不承载任何因子**（ADR-045 D1/D2：因子账本唯一权威在 core `pkg/mining`，本仓只承载策略制品）；**不建参数包生命周期、不做选包/保持/防抖**（V2 触发才做，参见 `STRATEGY-V2-P1D-FROZEN-V1-IDENTITY` 的「不立项」）；不建基线库表、不做基线读面（首个切片只落值类型 + hash，登记在 P6 的审计引用列）；不产出 Δ 报告（归 analytics `I-V25.P5`）；不校验参数包/快照内容本身（本仓只认引用与 hash）。
- **⑤ 验收**（可机械执行）：① `go test ./internal/asset -run TestBaselineIdentity -count=1 -v` PASS（四项齐备才成立；缺任一腿拒绝；同内容 hash 稳定、逐项改字段 hash 变；`MatchesActive` 只认同版本同 artifact）；② 破坏验证：在独立 worktree / `%TEMP%` 副本里把域标签或编码字段序临时改一处 ⇒ 用例红，逐字节还原后复绿。
- **⑥ 边界**：身份值与 hash 在本仓 `internal/asset/baseline.go`；口径锁定（同窗口/同标的池/成本/撮合）归 core `pkg/backtest`（`I-V25.P2`）；Δ 报告与预注册指标归 analytics（`I-V25.P3/P5`）；影子任务与证据账本归 orchestration（`I-V25.P4`）。域标签暂住本仓：跨仓只**携带**身份 hash，不要求他仓重算；若日后 analytics 必须重算，按 contracts 收编流程迁走（不在本单范围）。
- **收口（2026-12-01，`b868bb6`）**：`baseline.go` 落地四项 fail-closed 校验 + 域标签内容寻址 hash（`EstablishedAt` 不进身份）+ `MatchesActive`；参数包/快照「只存引用 + hash、不进因子账本」写进类型注释。`go test ./internal/asset -run TestBaselineIdentity -v` PASS；`%TEMP%` 副本删快照腿 ⇒ 红、还原 ⇒ 绿；函数覆盖 100%。证据：`reports/v2/COVERAGE.d/w3-v25-baseline-shadow-gate.md`。

### STRATEGY-V2-W3-V25-P6-SHADOW-GATE · 晋级影子门禁（未达标 / 样本内比较拒绝替换线上基线） [P1] ✅

> 档 5（v2 门禁）· 来源：v2 实现设计 §1 `I-V25.P6` + §2.2 W3 ⑥ + §3 `E-V25-3` · 依赖：`STRATEGY-V2-W3-V25-P1-BASELINE-IDENTITY`（本仓内先行）

- **① 目标**：让「替换线上基线」这件事必须拿出**样本外、预注册指标达标、基线与当前线上一致**的对照凭证；拿不出或不合格一律拒绝替换，通过后仍需人工（`X-Actor`）发起 promote——门禁不自动上线。
- **② 上下文（实测）**：`internal/asset/service.go:504` 的 `Promote` 只校验 artifact 状态位（`validated`）与工具链；`promotions.go:16` 只有审计三件套（人/时间/结论），**没有任何对照凭证入口**；`strategy_promotions` 表只有六列（`ddl.go:106`）。
- **③ 要求**：① promote 请求可携带 `shadow` 凭证（Δ 报告坐标 + 比较口径 + 基线身份 + 候选身份 + 逐条预注册指标结果）；② **存在线上基线（`active_version_hash` 非空）且候选与线上不同**时，无凭证拒绝替换；③ 凭证必须：口径为样本外（样本内直接拒）、基线条目与当前 active 两个 hash 一致、候选项与本次 promote 目标一致、每条指标带 `metric_caliber_id` 与置信区间且全部已判达标（任一未达标记拒）；④ 无线上基线时视为建立基线：不比较，携带凭证反而拒绝（无基线可比较，不接受假对照）；⑤ 通过后在 `strategy_promotions` 审计行追加 `baseline_identity_hash` + `shadow_report_ref` 两列，供回溯「凭哪份对照上的线」；⑥ 新拒绝语义进 `api-schema.md` 的错误码表（409 分码），不借 `invalid_transition` 冒充。
- **④ 约束与非目标**：**不计算** Δ 指标、**不定义**阈值与预注册口径（归 analytics `I-V25.P3/P5`），本仓只判「是否已判定达标」与身份/口径自洽；不建证据账本（归 orchestration `I-V43.P5`）；不做自动上线、不做候选排队；不把参数包状态塞进因子账本（ADR-045 D8）；不校验 Δ 报告内容真实性（本仓无报告生产与回查面，重开条件见证据登记文件）。
- **前置依赖（跨仓，2026-12-01 实测未落地）**：`I-V25.P3` 预注册指标在 analytics 侧尚无落地，真实 Δ 报告（`I-V25.P5`）也未到达 ⇒ 本单只做**门禁消费面**（不产默认阈值）；在该依赖成立前，替换线上基线一律 `shadow_evidence_missing` fail-closed，**不得**对外声称「影子对照已跑通」。
- **⑤ 验收**（可机械执行）：① `go test ./internal/asset -run TestShadowGate -count=1 -v` PASS（无凭证替换 ⇒ 拒；样本内 ⇒ 拒；任一指未达标 ⇒ 拒；基线与当前 active 不符 ⇒ 拒；候选与 promote 目标不符 ⇒ 拒；四腿样本外且全达标 ⇒ 放行并回写状态；无基线时携带凭证 ⇒ 拒）；② 破坏验证：把门禁判断临时短路为放行 ⇒ 用例红，逐字节还原后复绿；③ 审计列落值：真 PG 上 promote 后读回 `baseline_identity_hash` / `shadow_report_ref` 与凭证一致（无 DSN 时该腿按设计 skip，CI 带 DSN 必跑）。
- **⑥ 边界**：门禁判定与审计引用在本仓 `internal/asset/promotions.go` + `service.go` + `ddl.go`；Δ 报告、阈值、预注册指标归 analytics；同口径运行 spec 归 core；证据账本归 orchestration；`I-V43` 的分级门禁（V2/V3 不可判）不在本单。
- **收口（2026-12-01，`175b1cf`）**：`guardBaselineReplacement` 接入 `Promote`（builtin 与 wasm/so 两条路径都在写 active 之前判）；`strategy_definitions.baseline_established` 区分首次建立 / 历史断档（用户裁决：清空 active 后重建一律 `baseline_history_gap`）；`promote` body 增可选 `shadow`，8 个领域码进 api-schema；审计两列 + 读面回显。`TestShadowGate`（12 子例）/`TestShadowGate_PG`（真库）/`TestPromoteShadowGateHTTP` 全 PASS；`%TEMP%` 副本短路门禁 ⇒ 红、还原 ⇒ 绿；全仓覆盖率 78.1%（floor 72%）。证据同上文件。

### STRATEGY-V2-W5-V43-STAGE-GATE · 分级准入的策略制品腿（V2 门禁 / 晋级回退单调性） [P2] ⏸（P2 不可判分支已落地，P4 未做）

> 档 5（v2 门禁）· 来源：v2 实现设计 §1 `I-V43.P2/P4` + §2.2 W5 ⑥/⑨ + §3 `E-V43-1/E-V43-2` · 依赖：`I-V42.P1~P3`（路由/参数包判定口径）

- **① 目标**：策略制品侧的分级准入——V2 参数包门禁在缺少被门禁对象时**判不可判、保持原级**，晋级/回退按阶段单调（不跳级、不借回退绕过）。
- **② 上下文（实测，2026-12-01）**：本仓无参数包本体（`STRATEGY-V2-P1D-FROZEN-V1-IDENTITY` 明写「不做参数包」，ADR-045 D8 也不进因子账本）；core 侧前置**已齐**：`internal/champion/stage_gate.go`（`dec0f0f` + 本轮五要素补记）、`pkg/router/enable.go`（`c5295c0`）；orch 证据账本已具备（`I-V43.P5` 复用）。**原台账把「V2 参数包存在」当成施工前置，与设计相反** —— 设计 `I-V43.P2` 的原话是「无参数包⇒不可判，保持原级」，即门禁**本就该在没有参数包时建成并只走不可判分支**。
- **③ 要求**：① `internal/asset/v2_gate.go` 三态（`passed` / `rejected` / `undecidable`），参数包缺失或无身份 hash ⇒ `undecidable` 并点名 `v2_parameter_pack`；身份在场但判定口径（质量/可解释/校准，`I-V42.P1~P3`）未落地 ⇒ 仍 `undecidable` 并点名 `v2_gate_criteria`；`Promote()` 只认 `passed`。**已完成**。② `promotions.go` 增阶段单调：跳级与回退绕过拒绝（`I-V43.P4`）。**未做**。③ 证据引用沿用既有 `baseline_identity_hash`/`shadow_report_ref` 形态扩展，不另立第三本账（ADR-045 D8）。
- **④ 约束与非目标**：不在本仓造参数包；不做 V3 训练链路（`I-V43.P3` 挂起）；不改 core 冻结节（归 `I-V44.P6`/`I-V43.P6`）；V2 参数包的判定口径不在这里发明（归 `I-V42.P1~P3`），口径未落地前不返回 `passed`。
- **⑤ 验收**：`go test ./internal/asset -run TestV2GateUndecidable -count=1` PASS —— 它只证明**不可判分支**（参数包缺席、无身份 hash、身份在场但口径未落地三条都 `undecidable` 且 `Promote()==false`），**不证明判定分支**；`TestStagePromotion`（P4）未建。**E-V43-1 / E-V43-2 在本仓当前是「不可判定」**：E-V43-1 需要 P2 的判定分支可用 + core V1 五要素**验收证据**（E-V44-1/2/3）产出 + P3 解挂；E-V43-2 需要 P4。按验收矩阵通则，**不可判定期间不得记为通过，也不得写成「暂缓」**——要写成「不可判定（缺 X、Y）」，缺什么点名什么。
- **⑥ 边界**：策略制品侧门禁在本仓；V1 门禁与身份冻结归 core（`I-V43.P1/P6`、`I-V44.P6`）；证据账本归 orchestration（`I-V43.P5`）。
- **状态与解挂条件（2026-12-01 复核后重写）**：
  - 已成立：core `stage_gate.go` + `pkg/router/enable.go` 落地（原重开条件①）；
  - 已落地但只覆盖不可判分支：本仓 `v2_gate.go`（原重开条件②从「施工前置」改为「**判定分支的验证前置**」——等 `I-V42.P1~P3` 给出判定口径、参数包身份存在后，再补 `TestV2Gate` 判定分支）；
  - 仍未成立：V1 五要素**验收证据**（`E-V44-1/2/3`）未产出 ⇒ V1 未冻结，V2/V3 不得启动（设计 §2.2 W3 备注；core 侧五要素**门禁**已由 `TestV1Gate` 落地，但它只拦不生成证据）；`I-V43.P4` 未做。
  - 因此本单**保持 ⏸**，剩余工作是「P4 阶段单调」与「等 V1 验收证据 / P2 判定口径」，不是「等参数包存在才开工」。
- **最近复核（2026-12-01）**：设计原文判读 + 不可判分支落地；`E-V43-1/E-V43-2` 在本仓仍**不可判定**，不得声称通过。

## 二、V3.0 M3c 施工单（2026-12-08，已授权）

> 来源：`tellurion-docs:docs/design/v3-0-m3-implementation-design.md` §4.3 / §7 / §8.3 / §9.3 T12；用户 2026-12-08 授权 M3（D-6 退役账归本仓）。只在本仓建生命周期账，不建第二本证据账。

### STRAT-V3-M3C-LIFECYCLE · 策略退役八态生命周期账 + 读面 + 冻结节互引 [P0] ✅（2026-12-08）

- **① 目标**：新增 append-only `strategy.lifecycle_transitions` 与纯转移校验、只读读面；当前态由最新迁移行派生（不物化）；与 M2 `strategy.frozen_champions` 互引（设计 §4.3、§8.3）。
- **② 上下文**：M2 T4 已落 `strategy.frozen_champions`（`internal/asset/ddl.go:181`，`freeze_id` / `definition_hash` / 解冻四列）；DDL 唯一入口 `internal/asset/ddl.go`；迁移历史与解冻审计已有先例（`internal/registry/pgstore.go`）；纯转移模式参照 core `pkg/state/transition.go`（纯函数 + 显式边表 + 缺边拒绝）。
- **③ 要求**：① DDL：`strategy.lifecycle_transitions`（`transition_id` 主键，`definition_hash` 索引，append-only，含 `from/to/reason/evidence_refs/actor/approver/rollback_to/freeze_id/decided_at/transition_hash`）；② 纯转移校验：只允许设计 §8.3 边、`from` 必须等于该定义最新行派生态、`agent:` 身份不得作 approver、`retired/superseded` 为终态无出边；③ 读面：按 `definition_hash` 取当前态与历史；④ 与 `frozen_champions` 互引：退役 / 取代必须带 `freeze_id`，终态后旧证据、旧冻结节、旧迁移行永久可读；⑤ 无自动迁移链路（只有人类 API 触发）。
- **④ 约束与非目标**：不做自动休眠 / 降权 / 退役；不删迁移行、不改历史行；不写 `run.run_evidence`（唯一权威是本表，D-7）；不改 `frozen_champions` 既有列语义；不复制 core 状态机实现。
- **⑤ 验收**：`go build ./...` / `go vet ./...` / `gofmt -l .` 空 / `go test ./... -count=1 -p 1` 全绿；真库腿（仓内 PG 套件，带 DSN）实跑迁移幂等与 append-only；`TestLifecycleTransitionsAppendOnly`、`TestRetiredKeepsOldEvidenceReadable`、`TestLifecycleRejectsIllegalEdge`。破坏验证 3 条（自动休眠 / 删除旧行 / 退役删证据），独立 worktree 真做。
- **⑥ 边界**：生命周期账与读面在本仓；触发评估与事件归 orchestration；运行时证据归 core；契约形状 pin 待 `CT-V3-M3-LIFECYCLE-SHAPES` 发 tag 后升级。

**交付（2026-12-08，T12 完成）**

- **契约 pin**：`tellurion-contracts` `v0.28.0` → **`v0.31.0`**（`lifecycle` 包：8 态 / 18 条边 / `Transition` 12 字段 / 严格 `ParseTransition`）。`replace` 与 `go.work` 均无。
- **DDL**：`internal/asset/ddl.go` 数组末尾追加 `CREATE TABLE IF NOT EXISTS strategy.lifecycle_transitions`（13 列，逐一对齐契约 json 字段；`from`/`to` 是 SQL 关键字故列名 `from_state`/`to_state`）+ `lifecycle_transitions_definition_idx (definition_hash, decided_at DESC)`。既有语句一字未改。
- **代码**：新增 `internal/lifecycle/`（`Store` 端口 `Latest` / `AppendIfCurrent` / `History` / `TransitionExists` / `Freezes`；`Memory` 与 `PG` 两实现；`Service` 做契约 `Validate` + 历史性校验 + 读面 `Snapshot`）；`internal/httpapi` 新增两条端点（`GET /api/strategy-lifecycle/{definition_hash}` 公开读、`POST /api/strategy-lifecycle/{definition_hash}/transitions` service-only 写）与 7 个领域码；`cmd/assetservice` 装配（有 PG 池走 PG，否则内存）。
- **验收证据**（本地 PG 16.15，库 `tellurion_strategy_m3c_test`，**非部署库**）：`go build ./...` / `go vet ./...` 通过，`gofmt -l .` 无输出；`go test ./... -count=1 -p 1` 全绿（带 DSN），覆盖率 **78.0%**（地板 72%）。真库腿实跑：`TestLifecycleTransitionsAppendOnly` / `TestRetiredKeepsOldEvidenceReadable` / `TestLifecycleRejectsIllegalEdge` 全 PASS；迁移幂等由 `internal/asset` 的 `TestPGMigrationsAreReplayable` 覆盖（新表进指纹，连跑两次不变）。
- **破坏验证 3 条（独立 worktree，已还原）**：① `Current` 里自动 `Append` ⇒ `TestLifecycleAppendOnlyReachableFromHTTP` 红；② 给 store 加 `Delete` 并被终态路径调用 ⇒ `TestLifecycleStoreHasNoUpdateOrDelete` 红；③ 退役跳过 `frozen_champions` 存在性校验 ⇒ `TestLifecycleRejectsIllegalEdge`（退役冻结点属于别的定义）与 `TestAppendRejectsHistoricalViolations` 红。
- **偏差 / 澄清**：
  1. **端点前缀**用 `/api/strategy-lifecycle/...` 而非 `.../strategy-definitions/lifecycle/...`——后者与既有 `{id}/frozen-state` 在 Go 1.22 mux 里对 `/api/strategy-definitions/lifecycle/frozen-state` 判不出更具体者，注册期 panic。
  2. **隐式 `active`**：某定义还没有任何迁移行时 `Current` 回答 `active` + `derived_from=bootstrap`（设计留白）；首条迁移的 `from` 必须是 `active`。
  3. **`superseded` 的冻结点归属**：只校验 `freeze_id` 存在，不校验 `definition_hash`（后继定义的 hash 由 `evidence_refs` 的 `strategy-definition://` 坐标携带，v1 不加字段）；`retired` 则必须同定义。
  4. **append-only 兜底**：单角色部署下 `REVOKE UPDATE/DELETE` 无意义，改为「接口不给 Update/Delete（反射守卫）+ 主键拒绝重放 + `AppendIfCurrent` 事务内 advisory lock 复核当前态」。
  5. **CI 加 `-p 1`**：库侧用例共享同一 `strategy` schema，跨包并行会互相污染（T12 实测：`internal/registry` 夹具清 `frozen_champions` 时并行跑的 `internal/lifecycle` 读到空表 → 假红）。`go test` 两步都加 `-p 1`，与 tellurion-agent 同口径。
  6. `ErrTerminalState`（409）是**防线二**：正常情况契约边表先以 400 拒掉终态出边，该分支只在契约未来加出边时生效。
- **未做**：不写 `run.run_evidence`（D-7）、不写 `risk.*`、不做触发评估（orchestration T13）、不写 `frozen_champions`。


## 三、V3.0 M4 施工单（2026-12-08，已授权）

> 来源：`tellurion-docs:docs/design/v3-0-m4-implementation-design.md` §5 / §6 / §7 / §8.1 / §10 T2 与 §4.0 第 1 条；用户 2026-12-08 批准 D-1~D-8。本仓只落「模型的存储 + 生命周期复用」，不建第二套状态机、不建第二库。

### STRAT-V3-M4-MODEL-LIFECYCLE · 模型制品 / 校准 / 服务配置存储 + 复用八态做再训练 / 回退 / 退役 [P0] ✅（2026-12-08）

- **① 目标**：模型制品、校准、回退策略、服务配置四类事实在 `strategy` schema 有 append-only 账；再训练 / 回退 / 退役**复用** `strategy.lifecycle_transitions` 的八态，不新增状态、不建第二张状态表。
- **② 上下文**：M3c T12 已落 `internal/lifecycle`（`Store` / `Memory` / `PG` / `Service`，`Append` 做契约边表 + 历史性校验）与 `strategy.lifecycle_transitions`（`internal/asset/ddl.go`）；M2 T4 已落 `frozen_champions`；契约 `tellurion-contracts@v0.32.0` 新增纯形状包 `model`（五形状 + `Validate` + `Compute*` + 严格 `Parse*`，设计 §5 / §6）。DDL 唯一入口仍是 `internal/asset/ddl.go`。
- **③ 要求**：① 四张账表 append-only，重登同一身份即拒；② 制品身份绑定 `definition_hash`，校准 / 服务配置 / 回退策略的引用必须真实存在且对齐（坐标 hash = 已登记 `content_hash`）；③ 再训练＝新 `definition_hash` 下的新制品行 + 旧定义 `superseded` 边；回退＝目标制品已登记 + `rollback_to` 历史非终态 + 边在边表内（不得 `suspended → active` 跳级）；退役＝`retired` 终态；三者的迁移行 `evidence_refs` 必须带 `model-artifact://<definition_hash>/<artifact_hash>` 坐标；④ 一律复用 contracts `Validate`（未知族类 / 未知方法 / 未知回退动作 / 改字节不换 hash 全拒）；⑤ 无 HTTP 端点、无后台循环（本单只落存储层）。
- **④ 约束与非目标**：不改义 `asset.Definition`；不做训练 / 推理 / 评估（core / orchestration / analytics）；不写 `ModelEvaluation`（owner = orchestration，D-7 走 `run.run_evidence`）；不新建库、不跨 schema 写、不新增主键状态列；不加 `replace` / `go.work`。
- **⑤ 验收**：`go build ./...` / `go vet ./...` / `gofmt -l .`（空）/ `go test ./... -count=1 -p 1` 全绿；真库腿（`STRATEGY_TEST_DSN`）实跑；用例 `TestModelArtifactAppendOnly` / `TestCalibrationHashReproducible` / `TestRetrainAndRollbackUseLifecycleEdges` / `TestServingConfigRequiresKnownRefs` + 真库同名 `TestPG_*`；破坏验证 3 条（覆盖旧制品 / 删迁移行仍放行 / 回退跳级）在 `%TEMP%` 副本真做。
- **⑥ 边界**：存储与生命周期复用在本仓 `internal/model` + `internal/asset/ddl.go`；训练与推理归 core（T4）、预注册与评估调度归 orchestration（T3）、扣费后增量与漂移报告归 analytics（T5）、形状归 contracts（T1）。

**交付（2026-12-08）**

- **契约 pin**：`tellurion-contracts` `v0.31.0` → **`v0.32.0`**（`model` 包五形状 + `Validate` / `Compute*` / 严格 `Parse*`）。`replace` 与 `go.work` 均无。
- **DDL**：`internal/asset/ddl.go` 数组末尾追加四条建表 + 三条索引（`model_artifacts` / `model_calibrations` / `model_fallback_policies` / `model_serving_configs`）。既有语句一字未改。
- **代码**：新增 `internal/model/`（`model.go`：`Store` 端口、`Service`、`Transitioner` 端口、哨兵族、`ArtifactCoordinate`；`memory.go`；`pgstore.go`；`guard_test.go`；`model_test.go`；`pgstore_test.go`）。`Service` 只做契约 `Validate` + 引用自洽 + 复用 `lifecycle.Service.Append`。
- **守卫调整（有意、已登记）**：`internal/lifecycle/guard_test.go` 的 `TestLifecycleAppendOnlyReachableFromHTTP` 允许文件列表从 1 个扩到 2 个（新增 `internal/model/model.go`，D-4 直接后果），并按**文件**去重（一个入口文件内可有多处 `Append`：`Retrain` / `Rollback` / `Retire`）；新增 `internal/model` 的 `TestModelLifecycleVerbsAreNotAutoInvoked` 保证这三个动词在仓内**零生产调用点**且无 ticker / timer / goroutine。
- **验收证据**（本地 PG 16，隔离库 `tellurion_strategy_m4_test`，**非部署库**）：`go build ./...` / `go vet ./...` 通过、`gofmt -l .` 无输出；`go test ./... -count=1 -p 1`（带 DSN）全绿；`internal/model` 带 DSN 2 条真库用例 PASS（无 DSN 时 SKIP）。
- **破坏验证 3 条（`%TEMP%` 副本，已逐字节还原）**：① 放开制品覆盖（删 memory 的两道重复校验）⇒ `TestModelArtifactAppendOnly` 红（`Expected error … but got nil`）；② `Retrain` 直接返回 nil（等价于删掉迁移行仍放行）⇒ `TestRetrainAndRollbackUseLifecycleEdges/再训练＝…` 红（history 0 条）；③ 关掉回退边检查（`if false && …`）⇒ `TestRetrainAndRollbackUseLifecycleEdges/回退不得跳级` 红（拿到的错误退化为 `lifecycle: transition does not satisfy the contract`，本包 `ErrIllegalEdge` 判据失守）。还原后 SHA256 与改前逐字节一致、用例复绿。
- **未做 / 未验证**：不加 HTTP 端点（消费方未到位，另立单）；`ModelEvaluation` 不落本仓（owner = orchestration）；`-race` 与 CI 未跑（本机未跑，按口径记「未跑」）；真栈 e2e 未跑。

## 四、跨仓指针（不在本仓，勿双写）

| 事项 | 去哪 |
|---|---|
| 执行侧闸门与 `strategy_ref` 消费 | `tellurion:docs/TASKS.md` |
| 版本输入与 hash 契约 | `tellurion-contracts:docs/TASKS.md` |
| 编排侧提交 | `tellurion-orchestration:docs/TASKS.md` |

## 维护本文件

- **新增单**：写全六字段；六字段里必须显式引用**冻结契约的路径与节号**（契约仓的包路径、设计文档的节号），不许写"参考相关实现"。
- **派工前先证伪前提**：读码核对工单写的前提；不符就停下回报 + 给拆法，不硬做、不扩范围。
- **跨仓引用写 `repo:path`**（如 `tellurion:docs/TASKS.md`），不做可点击相对链接。
- **顺序纪律**：同一波次内撞同一批文件的单按单号串行，一单一 commit。
