# v2.0 W3 策略侧证据登记（I-V25.P1 / P6）

- 日期：2026-12-01
- 设计来源：`tellurion-docs:docs/design/v2-0-implementation-design.md` §1 V-25、§2.2 W3 ⑥、§3 `E-V25-1` / `E-V25-3`
- 本仓台账：`docs/TASKS.md` → `STRATEGY-V2-W3-V25-P1-BASELINE-IDENTITY`、`STRATEGY-V2-W3-V25-P6-SHADOW-GATE`
- 提交：`b868bb6`（P1 基线身份）、`175b1cf`（P6 门禁 + api/db/dataflow 文档）
- 覆盖率门：本仓 `AGENTS.md` 的总覆盖率下限 **72%**（未放宽）；本次全仓实测 **78.1%**（`asset` 包 77.8%）

## [T] I-V25.P1 / E-V25-1 · 基线身份

命令与结果：

```
go test ./internal/asset -run TestBaselineIdentity -count=1 -v     # PASS
```

子用例：四项齐备才成立（8 个缺腿/坏形状逐条拒）、builtin 允许空 artifact、内容寻址（同内容同 hash；
`EstablishedAt` 不进 hash；逐字段改动即换 hash）、`MatchesActive` 只认同策略版本 + 同 artifact。

破坏验证（独立副本 `%TEMP%\ts-p1-mut`，不改工作树）：把 `DataSnapshot` 两腿从 `IdentityHash` 的编码中删掉
（等价于「身份丢了快照整腿」）⇒ 用例红（`snapshot: identity hash unchanged after mutation`）；
逐字节还原 `baseline.go` 后复绿。

覆盖率（全仓 profile）：`baseline.go` 的 `Validate` / `IdentityHash` / `MatchesActive` / `writeCanonicalField`
均为 **100.0%**。

## [T] I-V25.P6 / E-V25-3 · 晋级影子门禁

命令与结果：

```
go test ./internal/asset -run TestShadowGate -count=1 -v                                     # PASS
STRATEGY_TEST_DSN=…@127.0.0.1:15432/strategy_w3_verify go test ./internal/asset \
    -run 'TestShadowGate' -count=1 -v                                                        # PASS（含 _PG 子测）
go test ./internal/httpapi -run TestPromoteShadowGateHTTP -count=1 -v                         # PASS
```

子树覆盖的拒绝族（每条都断言 active 指针不动）：无凭证替换、样本内、任一指标未达标、基线不是线上那一条、
候选不是 promote 目标、跨策略凭证、凭证形状不合法（空 `report_ref` / 未知口径 / 无指标 / 缺口径 id /
CI 反向 / 重复指标 / 缺快照）、无基线却带凭证、**建过基线后 active 被清空再 promote**（`baseline_history_gap`）、
builtin 替换同门禁、样本外四腿全达标放行。

真库腿（`TestShadowGate_PG`）：`promote` 后 `strategy_definitions.baseline_established=true` 从 PG 读回；
`strategy_promotions.baseline_identity_hash`（CHAR(64) trim）/ `shadow_report_ref` 写入与读回一致。

HTTP 腿（`TestPromoteShadowGateHTTP`）：无凭证替换 → 409 `shadow_evidence_missing` 且审计**不落行**；
带完整凭证 → 200；`GET /promotions` 读面同时返回 `baseline_identity_hash` 与 `shadow_report_ref`。

破坏验证（独立副本 `%TEMP%\ts-p6-mut`）：`guardBaselineReplacement` 首行短路成 `return nil` ⇒
`TestShadowGate` 红（无凭证替换被放行）；逐字节还原后复绿。

覆盖率（全仓 profile）：`promotions.go` 新增/改动函数 —— `ShadowComparison.Validate` **95.8%**、
`guardBaselineReplacement` **100.0%**、`finiteFloat` **100.0%**；全仓 total **78.1%**（floor 72%）。

## 门禁依赖与重开条件（本仓不声称通过的部分）

- `E-V25-1` / `E-V25-3` 只覆盖**本仓腿**；跨仓腿均未落地，按设计标注：
  - `I-V25.P2`（同口径运行 spec，core `pkg/backtest`）未施工 ⇒ 本仓无法验证「对照与线上同口径」，
    只校验凭证自报的 `metric_caliber_id` 与口径枚举；**重开条件**：P2 落地后补 spec hash 回查。
  - `I-V25.P3`（预注册指标，analytics）未落地 ⇒ 按裁决本仓**不产默认阈值**，门禁只消费 `met` 标记；
    真实 Δ 报告到达前，替换路径以 `shadow_evidence_missing` fail-closed（不是「已通过」）。
    本单已把该依赖登记进台账 P6 条目的 ④。
  - `I-V25.P4`（影子任务，orchestration）/ `I-V25.P5`（Δ 报告，analytics）未落地 ⇒ `report_ref` 只落坐标，
    不校验报告内容真实性；**重开条件**：P5 落地后补「报告回查」（按报告坐标取回并核对指标值）。
- `I-V43` 在本仓 **W3 无施工腿**：P2/P4 属 §2.2 W5；实测 core 无 `pkg/router/gate.go`、
  `internal/champion/stage_gate.go`、`reports/v2/E-V43-1/` ⇒ `E-V43-1/E-V43-2` 在本仓**不声称通过**，
  挂起条目见台账 `STRATEGY-V2-W5-V43-STAGE-GATE`（三条重开条件）。

## 未在本机覆盖（CI 执行）

- `staticcheck`：本机未安装。
- `go test -race`：本机无 cgo（`-race requires cgo`）。
- 其余按 `AGENTS.md`：`gofmt -l .` 空、`go build ./...` / `go vet ./...` / `go test ./...`（含 DSN）全绿。

`[R]` none：本单两项判据均为 `[T]`，无 `[R]`/`[Q]` 产物；本仓未接入 `internal/repoguard`，不加新门禁。
