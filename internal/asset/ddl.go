package asset

// DDL 是本仓对 strategy schema 的唯一建表语句（迁移机制按 docs/db-schema.md §4
// 取向 ①：Go 数组 + 启动执行，幂等、无版本表）。
//
// 纪律（与 core 的 migrationStatements 同规则）：
//   - 只前滚、每条可重入（IF NOT EXISTS），空库一次跑完；
//   - 已落地语句不改，修错靠追加一条；
//   - 结构变了本文件与 docs/db-schema.md 必须同一次提交。
//
// 两处主键裁决（2026-10-23，docs/adr/0002）：
//   - strategy_artifacts 主键是 (strategy_id, artifact_hash)，不是
//     (strategy_id, version_hash)——同源码 × 两工具链必须两行（QT-41b ③-③）；
//   - definition 补 active_artifact_hash 第 7 列（对表偏差 #1），否则「当前生效
//     的是哪个字节」在两工具链下无法回答。

// Migrations 返回建表语句副本（调用方拿到的是拷贝，改不动本包常量）。
func Migrations() []string {
	out := make([]string, len(migrationStatements))
	copy(out, migrationStatements)
	return out
}

var migrationStatements = []string{
	`CREATE SCHEMA IF NOT EXISTS strategy`,

	`CREATE TABLE IF NOT EXISTS strategy.strategy_definitions (
		id                   TEXT PRIMARY KEY,
		carrier              TEXT NOT NULL CHECK (carrier IN ('builtin','dsl','wasm','so','external')),
		abi_version          TEXT NOT NULL DEFAULT '',
		scope                TEXT NOT NULL CHECK (scope IN ('market','symbol')),
		capability           JSONB NOT NULL DEFAULT '{}'::jsonb,
		entry                TEXT NOT NULL,
		active_version_hash  CHAR(64),
		active_artifact_hash CHAR(64),
		created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
		updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
		CHECK ((active_version_hash IS NULL) = (active_artifact_hash IS NULL))
	)`,

	`CREATE TABLE IF NOT EXISTS strategy.strategy_versions (
		strategy_id  TEXT NOT NULL REFERENCES strategy.strategy_definitions(id) ON DELETE CASCADE,
		version_hash CHAR(64) NOT NULL,
		source       TEXT NOT NULL,
		carrier      TEXT NOT NULL,
		abi_version  TEXT NOT NULL DEFAULT '',
		scope        TEXT NOT NULL,
		entry        TEXT NOT NULL,
		created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
		PRIMARY KEY (strategy_id, version_hash)
	)`,

	`CREATE TABLE IF NOT EXISTS strategy.strategy_artifacts (
		strategy_id        TEXT NOT NULL,
		artifact_hash      CHAR(64) NOT NULL,
		version_hash       CHAR(64) NOT NULL,
		carrier            TEXT NOT NULL,
		abi_version        TEXT NOT NULL,
		toolchain          TEXT NOT NULL,
		size_bytes         BIGINT NOT NULL CHECK (size_bytes >= 0),
		memory_limit_bytes BIGINT NOT NULL CHECK (memory_limit_bytes > 0),
		imports            TEXT[] NOT NULL DEFAULT '{}',
		status             TEXT NOT NULL CHECK (status IN ('built','validated','promoted','rejected','deprecated')),
		storage            TEXT NOT NULL DEFAULT 'inline' CHECK (storage IN ('inline','url')),
		compile_log        TEXT NOT NULL DEFAULT '',
		built_by           TEXT NOT NULL DEFAULT '',
		created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
		PRIMARY KEY (strategy_id, artifact_hash),
		UNIQUE (strategy_id, version_hash, toolchain),
		FOREIGN KEY (strategy_id, version_hash)
			REFERENCES strategy.strategy_versions(strategy_id, version_hash) ON DELETE CASCADE
	)`,

	`CREATE TABLE IF NOT EXISTS strategy.strategy_artifact_blobs (
		strategy_id   TEXT NOT NULL,
		artifact_hash CHAR(64) NOT NULL,
		bytes         BYTEA NOT NULL CHECK (octet_length(bytes) <= 8388608),
		PRIMARY KEY (strategy_id, artifact_hash),
		FOREIGN KEY (strategy_id, artifact_hash)
			REFERENCES strategy.strategy_artifacts(strategy_id, artifact_hash) ON DELETE CASCADE
	)`,

	// build job 持久化（QT-41 未落项 #2）：进程内 registry 一重启就丢，
	// job_id 也就无从查询。状态取值与 asset.BuildJob 的常量一一对应。
	`CREATE TABLE IF NOT EXISTS strategy.strategy_build_jobs (
		id            TEXT PRIMARY KEY,
		strategy_id   TEXT NOT NULL REFERENCES strategy.strategy_definitions(id) ON DELETE CASCADE,
		version_hash  CHAR(64) NOT NULL,
		toolchain     TEXT NOT NULL,
		state         TEXT NOT NULL CHECK (state IN ('queued','running','succeeded','failed')),
		artifact_hash CHAR(64) NOT NULL DEFAULT '',
		error         TEXT NOT NULL DEFAULT '',
		created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
		finished_at   TIMESTAMPTZ,
		FOREIGN KEY (strategy_id, version_hash)
			REFERENCES strategy.strategy_versions(strategy_id, version_hash) ON DELETE CASCADE
	)`,

	// QT-41c：作业失败归因码（机器可读）。只追加一条可重入迁移，
	// 不动上面已落地的建表语句；file 级 error 仍是人读文案。
	`ALTER TABLE strategy.strategy_build_jobs
		ADD COLUMN IF NOT EXISTS error_code TEXT NOT NULL DEFAULT ''`,

	// SVC-STRAT-G1：promote 审计（人 / 时间 / 结论）。append-only，不设外键
	// ——策略被删也不能连带抹掉「谁在什么时候批过」。
	`CREATE TABLE IF NOT EXISTS strategy.strategy_promotions (
		id            BIGSERIAL PRIMARY KEY,
		strategy_id   TEXT NOT NULL,
		version_hash  CHAR(64) NOT NULL,
		artifact_hash CHAR(64) NOT NULL,
		actor         TEXT NOT NULL CHECK (actor <> ''),
		outcome       TEXT NOT NULL CHECK (outcome <> ''),
		decided_at    TIMESTAMPTZ NOT NULL DEFAULT now()
	)`,

	// ADR-0006（2026-11-12）：builtin 走无 artifact 的版本级激活，允许「有
	// active_version_hash、无 active_artifact_hash」。旧 CHECK 把两者绑死，使
	// builtin 永远拿不到 active 版本。先删旧约束（建表语句里的自动命名），再按
	// 名字建带语义的新约束；DO 块整体可重入，重复启动不会失败。
	`DO $$
	BEGIN
		ALTER TABLE strategy.strategy_definitions
			DROP CONSTRAINT IF EXISTS strategy_definitions_check;
		IF NOT EXISTS (
			SELECT 1 FROM pg_constraint
			 WHERE conrelid = 'strategy.strategy_definitions'::regclass
			   AND conname = 'strategy_definitions_active_ck'
		) THEN
			ALTER TABLE strategy.strategy_definitions
				ADD CONSTRAINT strategy_definitions_active_ck CHECK (
					(active_version_hash IS NULL AND active_artifact_hash IS NULL)
					OR (active_version_hash IS NOT NULL AND active_artifact_hash IS NOT NULL)
					OR (active_version_hash IS NOT NULL AND active_artifact_hash IS NULL AND carrier = 'builtin')
				);
		END IF;
	END $$`,

	// I-V25.P6（2026-12-01）：基线是否**曾经**建立。promote / 出厂种子置 active
	// 即 true，deprecate 清 active **不回滚**——影子门禁用它区分「首次建立基线
	// （免比较）」与「历史基线断档（必须显式拒绝）」，见 docs/TASKS.md。
	`ALTER TABLE strategy.strategy_definitions
		ADD COLUMN IF NOT EXISTS baseline_established BOOLEAN NOT NULL DEFAULT false`,

	// I-V25.P6：晋级审计补两项门禁留痕——依据哪条基线身份、哪份 Δ 报告。
	// 建立基线的首推没有对照，两列为空串（不是 NULL：读面与对账都按字符串比）。
	`ALTER TABLE strategy.strategy_promotions
		ADD COLUMN IF NOT EXISTS baseline_identity_hash CHAR(64) NOT NULL DEFAULT ''`,
	`ALTER TABLE strategy.strategy_promotions
		ADD COLUMN IF NOT EXISTS shadow_report_ref TEXT NOT NULL DEFAULT ''`,

	// V3 M2 T4（2026-12-07，docs/design/v3-0-m2-implementation-design.md §3.5 / §6）：
	// 策略定义聚合登记账（append-only、按 definition_hash 幂等）。表名与 V2 的
	// strategy_definitions **刻意不同**：本表是 definition_hash（聚合身份）账，
	// 不是 V2 参数包门禁那本账——两表互不引用、互不改写。
	// protocol_ref / universe_ref / label_ref 三元组以 JSON 文本存 TEXT 列；
	// definition_json 是密封后的 contracts strategy.StrategyDefinition。
	`CREATE TABLE IF NOT EXISTS strategy.strategy_definition_aggregates (
		definition_hash CHAR(64) PRIMARY KEY,
		strategy_id     TEXT NOT NULL,
		version_hash    TEXT NOT NULL,
		artifact_hash   TEXT NOT NULL DEFAULT '',
		config_hash     TEXT NOT NULL,
		protocol_ref    TEXT NOT NULL,
		universe_ref    TEXT NOT NULL,
		label_ref       TEXT NOT NULL,
		signal_refs     JSONB NOT NULL,
		portfolio_ref   JSONB NOT NULL,
		risk_policy_ref TEXT,
		execution_ref   TEXT NOT NULL,
		cost_model_ref  TEXT NOT NULL,
		definition_json JSONB NOT NULL,
		created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
	)`,
	`CREATE INDEX IF NOT EXISTS strategy_definition_aggregates_strategy_idx
		ON strategy.strategy_definition_aggregates (strategy_id, definition_hash)`,

	// V3 M2 T4：冠军冻结节账（append-only + 解冻审计）。身份（set_hash /
	// freeze_id）一律契约复算；解冻只允许写 unfrozen_* 四列（列白名单见
	// internal/registry/pgstore.go 的 unfreezeWritableColumns）。部分唯一索引
	// 保证同一策略同时最多一个活跃冻结节。
	`CREATE TABLE IF NOT EXISTS strategy.frozen_champions (
		freeze_id       CHAR(32) PRIMARY KEY,
		strategy_id     TEXT NOT NULL,
		definition_hash CHAR(64) NOT NULL,
		artifact_hash   TEXT NOT NULL,
		version_hash    TEXT NOT NULL,
		protocol_ref    TEXT NOT NULL,
		evidence_id     CHAR(32) NOT NULL,
		evidence_hash   CHAR(64) NOT NULL,
		review_refs     JSONB NOT NULL,
		approved_by     TEXT NOT NULL,
		approved_at     TIMESTAMPTZ NOT NULL,
		set_hash        CHAR(64) NOT NULL,
		unfrozen_at     TIMESTAMPTZ,
		unfrozen_by     TEXT,
		unfrozen_reason TEXT,
		unfrozen_ref    TEXT
	)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS frozen_champions_active_strategy_idx
		ON strategy.frozen_champions (strategy_id) WHERE unfrozen_at IS NULL`,

	// V3 M3c T12（2026-12-08，docs/design/v3-0-m3-implementation-design.md §4.3 / §7 / §8.3；
	// D-6 裁决退役状态机归 strategy）：生命周期迁移账，append-only。列逐一对齐
	// contracts `lifecycle.Transition` 的 json 字段（`from` / `to` 是 SQL 关键字，
	// 列名加 `_state` 后缀；`decided_at` 存契约的 UTC 秒级 `Z` 字符串，逐字一致）。
	//
	// append-only 在 DDL 层**没有** REVOKE UPDATE/DELETE（单角色部署下无效）：
	// 兜底是 store 接口不提供 UPDATE/DELETE 方法（守卫测试钉住）+ 主键拒绝重放
	// 同一 `transition_id`。当前态不物化，由最新行派生（下面的复合索引服务于它）。
	`CREATE TABLE IF NOT EXISTS strategy.lifecycle_transitions (
		transition_id   TEXT PRIMARY KEY,
		definition_hash TEXT NOT NULL,
		from_state      TEXT NOT NULL,
		to_state        TEXT NOT NULL,
		reason          TEXT NOT NULL,
		evidence_refs   JSONB NOT NULL,
		actor           TEXT NOT NULL,
		approver        TEXT NOT NULL,
		rollback_to     TEXT,
		freeze_id       TEXT,
		decided_at      TEXT NOT NULL,
		transition_hash TEXT NOT NULL,
		created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
	)`,
	`CREATE INDEX IF NOT EXISTS lifecycle_transitions_definition_idx
		ON strategy.lifecycle_transitions (definition_hash, decided_at DESC)`,

	// V3 M4 T2（2026-12-08，docs/design/v3-0-m4-implementation-design.md §5 / §7 / §8.1；
	// D-2 / D-4 裁决：形状在 contracts `model`，存储与生命周期复用落本仓）：
	// 模型制品 / 校准 / 回退策略 / 服务配置四张账，全部 **append-only**。
	//
	//   - 制品主键 `(definition_hash, artifact_hash)`：`definition_hash` 是被绑定的策略
	//     定义身份、`artifact_hash` 是制品内容身份，两者**语义分离、不许混同**（§4.0 第 1 条）；
	//   - 生命周期**不建第二套状态机**：再训练 / 回退 / 退役复用
	//     `strategy.lifecycle_transitions`，`artifact_hash` 写进迁移行的 `evidence_refs`
	//     坐标（`model-artifact://<definition_hash>/<artifact_hash>`），本组表**没有**
	//     状态列、也没有主键迁移列；
	//   - append-only 在 DDL 层同样没有 REVOKE UPDATE/DELETE（单角色部署下无效）：
	//     兜底是 store 接口不给 UPDATE / DELETE（守卫测试钉住）+ 主键拒绝重写同一身份。
	//
	// 制品不设 `definition_hash` 外键：定义聚合账（V3 M2 T4）与生命周期账同样不设——
	// 制品可能在定义登记之前先落（训练产物先于定义登记），加外键只会把「先有字节后有定义」
	// 的合法顺序变成硬耦合。
	`CREATE TABLE IF NOT EXISTS strategy.model_artifacts (
		definition_hash CHAR(64) NOT NULL,
		artifact_hash   CHAR(64) NOT NULL,
		artifact_id     CHAR(32) NOT NULL,
		model_family    TEXT NOT NULL CHECK (model_family IN ('gbdt','dl','generative_feature','router','distilled')),
		code_ref        TEXT NOT NULL CHECK (code_ref <> ''),
		weights_ref     TEXT NOT NULL CHECK (weights_ref <> ''),
		format          TEXT NOT NULL CHECK (format <> ''),
		train_data_ref  TEXT NOT NULL CHECK (train_data_ref <> ''),
		trained_at      TEXT NOT NULL CHECK (trained_at <> ''),
		extension       JSONB NOT NULL DEFAULT '{}'::jsonb,
		created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
		PRIMARY KEY (definition_hash, artifact_hash),
		UNIQUE (artifact_id)
	)`,
	`CREATE INDEX IF NOT EXISTS model_artifacts_artifact_idx
		ON strategy.model_artifacts (artifact_hash)`,

	// 校准引用被校准制品的 `artifact_hash`（内容身份，跨定义唯一寻址由索引服务）。
	// `calibration_hash` 由 contracts `model.CalibrationRecord.ComputeCalibrationHash` 复算，
	// 本仓不自报。
	`CREATE TABLE IF NOT EXISTS strategy.model_calibrations (
		calibration_id   CHAR(32) NOT NULL PRIMARY KEY,
		artifact_hash    CHAR(64) NOT NULL,
		method           TEXT NOT NULL CHECK (method IN ('platt','isotonic','none')),
		params           JSONB NOT NULL DEFAULT '{}'::jsonb,
		calibration_hash CHAR(64) NOT NULL,
		created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
	)`,
	`CREATE INDEX IF NOT EXISTS model_calibrations_artifact_idx
		ON strategy.model_calibrations (artifact_hash)`,

	// 回退策略：三个触发点的去向是**闭集字符串**（`baseline` / `reject` /
	// `last_known_good:<64hex>`），闭集判定归 contracts `model.FallbackPolicy.Validate`
	// （DDL 不复制那张词表，避免第二份真相）。
	`CREATE TABLE IF NOT EXISTS strategy.model_fallback_policies (
		policy_id       CHAR(32) NOT NULL PRIMARY KEY,
		on_unavailable  TEXT NOT NULL,
		on_drift        TEXT NOT NULL,
		on_retrain_fail TEXT NOT NULL,
		content_hash    CHAR(64) NOT NULL,
		created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
	)`,

	// 服务配置 = 制品 + 校准 + 回退策略坐标 + 确定性 seed。`determinism_seed` 的
	// 「必填」由形状承担（int64，0 也是合法显式 seed），存量上只记 BIGINT。
	`CREATE TABLE IF NOT EXISTS strategy.model_serving_configs (
		serving_id          CHAR(64) NOT NULL PRIMARY KEY,
		artifact_hash       CHAR(64) NOT NULL,
		calibration_id      CHAR(32) NOT NULL,
		fallback_policy_ref TEXT NOT NULL CHECK (fallback_policy_ref <> ''),
		determinism_seed    BIGINT NOT NULL,
		created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
	)`,
	`CREATE INDEX IF NOT EXISTS model_serving_configs_artifact_idx
		ON strategy.model_serving_configs (artifact_hash)`,
}
