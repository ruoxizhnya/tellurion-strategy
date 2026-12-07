package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"tellurion-strategy/internal/asset"
)

// PG 是 Store 的 PostgreSQL 实现（strategy schema 的两张 V3 M2 T4 账表的唯一
// 写者），照 internal/asset/pgstore.go 的风格：与 Memory 语义逐条对齐，DDL 由
// asset.PG.Migrate 统一执行（internal/asset/ddl.go），本包不建表。
//
// append-only 纪律：
//   - aggregates 只 INSERT（ON CONFLICT DO NOTHING），永不 UPDATE / DELETE；
//   - frozen_champions 的解冻 UPDATE 由 unfreezeWritableColumns **列白名单**
//     生成语句：身份列根本进不了 SQL，守卫测试（TestUnfreezeSQLTouchesOnlyAuditColumns）
//     钉住白名单不得扩。
type PG struct {
	pool *pgxpool.Pool
}

// NewPG 复用 asset.PG 的连接池（同一库、同一迁移机制，不建第二连接）。
func NewPG(pool *pgxpool.Pool) (*PG, error) {
	if pool == nil {
		return nil, fmt.Errorf("%w: registry postgres pool is required", asset.ErrInvalidParameter)
	}
	return &PG{pool: pool}, nil
}

// unfreezeWritableColumns 是解冻 UPDATE 的**列白名单**（append-only 语义的
// 守卫点）。冻结节身份列（freeze_id / strategy_id / definition_hash /
// artifact_hash / version_hash / protocol_ref / evidence_* / review_refs /
// approved_* / set_hash）与 created_at 永不可写：解冻是追加审计，不是改行。
// 扩这个清单 = 改 append-only 语义 = 必须先改设计文档与守卫测试。
var unfreezeWritableColumns = []string{"unfrozen_at", "unfrozen_by", "unfrozen_reason", "unfrozen_ref"}

// unfreezeSQL 由白名单生成 UPDATE 语句：SET 子句只能出现白名单里的列。
func unfreezeSQL() string {
	sets := make([]string, len(unfreezeWritableColumns))
	for i, col := range unfreezeWritableColumns {
		sets[i] = fmt.Sprintf("%s = $%d", col, i+2)
	}
	return "UPDATE strategy.frozen_champions SET " + strings.Join(sets, ", ") +
		" WHERE freeze_id = $1 AND unfrozen_at IS NULL"
}

const aggregateColumns = `definition_hash, strategy_id, version_hash, artifact_hash, config_hash,
	protocol_ref, universe_ref, label_ref, signal_refs, portfolio_ref, risk_policy_ref,
	execution_ref, cost_model_ref, definition_json, created_at`

// SaveAggregate 登记聚合：append-only，同 hash 不写任何字节（幂等键）。
func (p *PG) SaveAggregate(ctx context.Context, agg Aggregate) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := validateAggregateRow(agg); err != nil {
		return false, err
	}
	protocolRef, err := json.Marshal(agg.ProtocolRef)
	if err != nil {
		return false, fmt.Errorf("%w: protocol_ref: %v", asset.ErrInvalidDefinition, err)
	}
	universeRef, err := json.Marshal(agg.UniverseRef)
	if err != nil {
		return false, fmt.Errorf("%w: universe_ref: %v", asset.ErrInvalidDefinition, err)
	}
	labelRef, err := json.Marshal(agg.LabelRef)
	if err != nil {
		return false, fmt.Errorf("%w: label_ref: %v", asset.ErrInvalidDefinition, err)
	}
	signalRefs, err := json.Marshal(nonNil(agg.SignalRefs))
	if err != nil {
		return false, fmt.Errorf("%w: signal_refs: %v", asset.ErrInvalidDefinition, err)
	}
	portfolioRef, err := json.Marshal(agg.PortfolioRef)
	if err != nil {
		return false, fmt.Errorf("%w: portfolio_ref: %v", asset.ErrInvalidDefinition, err)
	}
	riskPolicyRef := nullableText(agg.RiskPolicyRef)
	tag, err := p.pool.Exec(ctx, `
		INSERT INTO strategy.strategy_definition_aggregates (
			definition_hash, strategy_id, version_hash, artifact_hash, config_hash,
			protocol_ref, universe_ref, label_ref, signal_refs, portfolio_ref, risk_policy_ref,
			execution_ref, cost_model_ref, definition_json)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,$10::jsonb,$11,$12,$13,$14::jsonb)
		ON CONFLICT (definition_hash) DO NOTHING`,
		agg.DefinitionHash, agg.StrategyID, agg.VersionHash, agg.ArtifactHash, agg.ConfigHash,
		string(protocolRef), string(universeRef), string(labelRef), string(signalRefs), string(portfolioRef), riskPolicyRef,
		agg.ExecutionRef, agg.CostModelRef, string(agg.DefinitionJSON))
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// GetAggregate 按 (strategy_id, definition_hash) 读登记行（CHAR 列 trim 读回）。
func (p *PG) GetAggregate(ctx context.Context, strategyID, definitionHash string) (Aggregate, error) {
	if err := ctx.Err(); err != nil {
		return Aggregate{}, err
	}
	var (
		agg       Aggregate
		protocol  string
		universe  string
		label     string
		signals   []byte
		portfolio []byte
		risk      *string
	)
	err := p.pool.QueryRow(ctx, `
		SELECT `+aggregateColumns+`
		  FROM strategy.strategy_definition_aggregates
		 WHERE strategy_id = $1 AND trim(definition_hash) = $2`,
		strategyID, definitionHash).
		Scan(&agg.DefinitionHash, &agg.StrategyID, &agg.VersionHash, &agg.ArtifactHash, &agg.ConfigHash,
			&protocol, &universe, &label, &signals, &portfolio, &risk,
			&agg.ExecutionRef, &agg.CostModelRef, &agg.DefinitionJSON, &agg.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Aggregate{}, fmt.Errorf("%w: (strategy=%s, definition=%s)", ErrAggregateNotFound, strategyID, definitionHash)
	}
	if err != nil {
		return Aggregate{}, err
	}
	agg.DefinitionHash = strings.TrimSpace(agg.DefinitionHash)
	if err := json.Unmarshal([]byte(protocol), &agg.ProtocolRef); err != nil {
		return Aggregate{}, fmt.Errorf("registry: aggregate %s protocol_ref: %w", agg.DefinitionHash, err)
	}
	if err := json.Unmarshal([]byte(universe), &agg.UniverseRef); err != nil {
		return Aggregate{}, fmt.Errorf("registry: aggregate %s universe_ref: %w", agg.DefinitionHash, err)
	}
	if err := json.Unmarshal([]byte(label), &agg.LabelRef); err != nil {
		return Aggregate{}, fmt.Errorf("registry: aggregate %s label_ref: %w", agg.DefinitionHash, err)
	}
	if err := json.Unmarshal(signals, &agg.SignalRefs); err != nil {
		return Aggregate{}, fmt.Errorf("registry: aggregate %s signal_refs: %w", agg.DefinitionHash, err)
	}
	if err := json.Unmarshal(portfolio, &agg.PortfolioRef); err != nil {
		return Aggregate{}, fmt.Errorf("registry: aggregate %s portfolio_ref: %w", agg.DefinitionHash, err)
	}
	agg.RiskPolicyRef = risk
	return agg, nil
}

const freezeColumns = `freeze_id, strategy_id, trim(definition_hash), artifact_hash, version_hash,
	protocol_ref, trim(evidence_id), trim(evidence_hash), review_refs, approved_by, approved_at,
	trim(set_hash), unfrozen_at, unfrozen_by, unfrozen_reason, unfrozen_ref`

// SaveFreeze 追加冻结节；活跃唯一由部分唯一索引兜底（并发收口成 already_frozen）。
func (p *PG) SaveFreeze(ctx context.Context, f Freeze) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(f.StrategyID) == "" {
		return fmt.Errorf("%w: freeze needs a strategy id", asset.ErrInvalidDefinition)
	}
	if f.Champion.FreezeID == "" || f.Champion.SetHash == "" {
		return fmt.Errorf("%w: freeze identity (freeze_id / set_hash) must be computed before SaveFreeze", asset.ErrInvalidDefinition)
	}
	refs, err := json.Marshal(nonNilStrings(f.Champion.ReviewRefs))
	if err != nil {
		return fmt.Errorf("%w: review_refs: %v", asset.ErrInvalidDefinition, err)
	}
	approvedAt, err := time.Parse(time.RFC3339, f.Champion.ApprovedAt)
	if err != nil {
		return fmt.Errorf("%w: approved_at: %v", asset.ErrInvalidDefinition, err)
	}
	_, err = p.pool.Exec(ctx, `
		INSERT INTO strategy.frozen_champions (
			freeze_id, strategy_id, definition_hash, artifact_hash, version_hash,
			protocol_ref, evidence_id, evidence_hash, review_refs, approved_by, approved_at, set_hash)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,$10,$11,$12)`,
		f.Champion.FreezeID, f.StrategyID, f.Champion.DefinitionHash, f.Champion.ArtifactHash,
		f.Champion.VersionHash, f.Champion.ProtocolRef, f.Champion.EvidenceID, f.Champion.EvidenceHash,
		string(refs), f.Champion.ApprovedBy, approvedAt, f.Champion.SetHash)
	if isUniqueViolation(err) {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.ConstraintName == "frozen_champions_active_strategy_idx" {
			return fmt.Errorf("%w: strategy %s", ErrAlreadyFrozen, f.StrategyID)
		}
		// freeze_id 主键撞行：同身份 = 同 (set_hash, approved_by, approved_at)，
		// 比对 set_hash 收口成幂等；不等即 hash 语义被改，fail-closed。
		existing, getErr := p.getFreeze(ctx, f.Champion.FreezeID)
		if getErr != nil {
			return getErr
		}
		if existing.Champion.SetHash != f.Champion.SetHash || existing.StrategyID != f.StrategyID {
			return fmt.Errorf("%w: freeze_id %s is already recorded with different content",
				ErrFrozenSetMismatch, f.Champion.FreezeID)
		}
		return nil
	}
	return err
}

// ActiveFreeze 返回活跃冻结节；至多一行（部分唯一索引保证），读到多行即损坏。
func (p *PG) ActiveFreeze(ctx context.Context, strategyID string) (Freeze, bool, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT `+freezeColumns+`
		  FROM strategy.frozen_champions
		 WHERE strategy_id = $1 AND unfrozen_at IS NULL`, strategyID)
	if err != nil {
		return Freeze{}, false, err
	}
	defer rows.Close()
	var found *Freeze
	for rows.Next() {
		f, err := scanFreeze(rows)
		if err != nil {
			return Freeze{}, false, err
		}
		if found != nil {
			return Freeze{}, false, fmt.Errorf("%w: strategy %s has more than one active freeze", ErrRecomputeMismatch, strategyID)
		}
		found = &f
	}
	if err := rows.Err(); err != nil {
		return Freeze{}, false, err
	}
	if found == nil {
		return Freeze{}, false, nil
	}
	return *found, true, nil
}

// Unfreeze 只允许写白名单四列（语句由 unfreezeSQL 生成）；身份列不可变。
func (p *PG) Unfreeze(ctx context.Context, freezeID string, at time.Time, audit UnfreezeAudit) (Freeze, error) {
	if err := ctx.Err(); err != nil {
		return Freeze{}, err
	}
	tag, err := p.pool.Exec(ctx, unfreezeSQL(), freezeID, at.UTC(), audit.Actor, audit.Reason, audit.Ref)
	if err != nil {
		return Freeze{}, err
	}
	if tag.RowsAffected() == 0 {
		return Freeze{}, fmt.Errorf("%w: freeze %s is not active", ErrNotFrozen, freezeID)
	}
	return p.getFreeze(ctx, freezeID)
}

// ListFreezes 返回全量历史（含已解冻；冻结节永久可读）。
func (p *PG) ListFreezes(ctx context.Context, strategyID string) ([]Freeze, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rows, err := p.pool.Query(ctx, `
		SELECT `+freezeColumns+`
		  FROM strategy.frozen_champions
		 WHERE strategy_id = $1
		 ORDER BY approved_at, freeze_id`, strategyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Freeze
	for rows.Next() {
		f, err := scanFreeze(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (p *PG) getFreeze(ctx context.Context, freezeID string) (Freeze, error) {
	row := p.pool.QueryRow(ctx, `
		SELECT `+freezeColumns+`
		  FROM strategy.frozen_champions
		 WHERE freeze_id = $1`, freezeID)
	f, err := scanFreeze(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Freeze{}, fmt.Errorf("%w: freeze %s", ErrNotFrozen, freezeID)
	}
	return f, err
}

func scanFreeze(row pgx.Row) (Freeze, error) {
	var (
		f         Freeze
		refs      []byte
		approved  time.Time
		unfrozen  *time.Time
		unfrozenB *string
		unfrozenR *string
		unfrozenX *string
	)
	err := row.Scan(&f.Champion.FreezeID, &f.StrategyID, &f.Champion.DefinitionHash, &f.Champion.ArtifactHash,
		&f.Champion.VersionHash, &f.Champion.ProtocolRef, &f.Champion.EvidenceID, &f.Champion.EvidenceHash,
		&refs, &f.Champion.ApprovedBy, &approved, &f.Champion.SetHash,
		&unfrozen, &unfrozenB, &unfrozenR, &unfrozenX)
	if err != nil {
		return Freeze{}, err
	}
	f.Champion.FreezeID = strings.TrimSpace(f.Champion.FreezeID)
	if err := json.Unmarshal(refs, &f.Champion.ReviewRefs); err != nil {
		return Freeze{}, fmt.Errorf("registry: freeze %s review_refs: %w", f.Champion.FreezeID, err)
	}
	// 契约口径：RFC3339 UTC 秒级、Z 结尾。写入侧已由 Validate 收口成规范形，
	// 这里格式化回同一形态（秒级写入不会带出小数秒）。
	f.Champion.ApprovedAt = approved.UTC().Format(time.RFC3339)
	if unfrozen != nil {
		t := unfrozen.UTC()
		f.UnfrozenAt = &t
	}
	f.UnfrozenBy = derefText(unfrozenB)
	f.UnfrozenReason = derefText(unfrozenR)
	f.UnfrozenRef = derefText(unfrozenX)
	return f, nil
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func nonNilStrings(s []string) []string { return nonNil(s) }

// nullableText 把「未绑定风控」编码成 SQL NULL（列可空；读面回 nil 指针）。
func nullableText(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func derefText(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
