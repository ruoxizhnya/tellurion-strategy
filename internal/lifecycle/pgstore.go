package lifecycle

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

// PG 是 Store 的 PostgreSQL 实现，复用 asset.PG 的同一连接池（同一库、同一迁移
// 机制：DDL 由 `asset.PG.Migrate` 统一执行，见 internal/asset/ddl.go）。

// 两张表都归本仓 `strategy` schema：
//   - `strategy.lifecycle_transitions` 是本包**唯一写**的表，只 INSERT；
//   - `strategy.frozen_champions` 由 `internal/registry` 写，本包**只读**（Freezes）。
//
// append-only 纪律：本类型刻意没有 Update / Delete 方法（守卫测试用反射钉住），
// 重复 `transition_id` 由主键拒绝；`AppendIfCurrent` 在事务内用会话级 advisory
// lock 串行化同一 `definition_hash` 的写入，并把「当前态」复核放进同一临界区。
type PG struct {
	pool *pgxpool.Pool
}

// NewPG 复用 asset.PG 的连接池（不建第二连接、不建第二本账）。
func NewPG(pool *pgxpool.Pool) (*PG, error) {
	if pool == nil {
		return nil, fmt.Errorf("%w: lifecycle postgres pool is required", asset.ErrInvalidParameter)
	}
	return &PG{pool: pool}, nil
}

const transitionColumns = `transition_id, definition_hash, from_state, to_state, reason, evidence_refs,
	actor, approver, rollback_to, freeze_id, decided_at, transition_hash`

// Latest 返回该定义最新的一条迁移行。
//
// `decided_at` 是契约的 UTC 秒级 `Z` 字符串（TEXT 列），字典序即时间序；
// 同秒并列按 `transition_id` 降序打破（两条同秒迁移不可能有先后，取 id 大的
// 是确定性而不是猜测）。
func (p *PG) Latest(ctx context.Context, definitionHash string) (Transition, bool, error) {
	if err := ctx.Err(); err != nil {
		return Transition{}, false, err
	}
	row := p.pool.QueryRow(ctx, `
		SELECT `+transitionColumns+`
		  FROM strategy.lifecycle_transitions
		 WHERE definition_hash = $1
		 ORDER BY decided_at DESC, transition_id DESC
		 LIMIT 1`, definitionHash)
	t, err := scanTransition(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Transition{}, false, nil
	}
	if err != nil {
		return Transition{}, false, err
	}
	return t, true, nil
}

// AppendIfCurrent 在事务内复核当前态后追加一行。
//
// advisory lock 的键取 `definition_hash` 的哈希：同一定义的并发写入排队，
// 「读最新行 → 判 from → INSERT」因此是原子的（单用户实验室也守住 fork 的可能性）。
func (p *PG) AppendIfCurrent(ctx context.Context, t Transition, expectFrom State) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, t.DefinitionHash); err != nil {
		return err
	}
	current, err := currentLocked(ctx, tx, t.DefinitionHash)
	if err != nil {
		return err
	}
	if current != expectFrom {
		return fmt.Errorf("%w: current state changed to %q while appending", ErrStateMismatch, current)
	}
	refs, err := json.Marshal(nonNil(t.EvidenceRefs))
	if err != nil {
		return fmt.Errorf("%w: evidence_refs: %v", ErrTransitionInvalid, err)
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO strategy.lifecycle_transitions (
			transition_id, definition_hash, from_state, to_state, reason, evidence_refs,
			actor, approver, rollback_to, freeze_id, decided_at, transition_hash)
		VALUES ($1,$2,$3,$4,$5,$6::jsonb,$7,$8,$9,$10,$11,$12)`,
		t.TransitionID, t.DefinitionHash, string(t.From), string(t.To), t.Reason, string(refs),
		t.Actor, t.Approver, nullableText(t.RollbackTo), nullableText(t.FreezeID),
		t.DecidedAt, t.TransitionHash)
	if isUniqueViolation(err) {
		return fmt.Errorf("%w: transition_id %s", ErrDuplicateTransition, t.TransitionID)
	}
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// currentLocked 在事务内读当前态（无行 ⇒ 隐式 active）。
func currentLocked(ctx context.Context, tx pgx.Tx, definitionHash string) (State, error) {
	var to string
	err := tx.QueryRow(ctx, `
		SELECT to_state
		  FROM strategy.lifecycle_transitions
		 WHERE definition_hash = $1
		 ORDER BY decided_at DESC, transition_id DESC
		 LIMIT 1`, definitionHash).Scan(&to)
	if errors.Is(err, pgx.ErrNoRows) {
		return StateActive, nil
	}
	if err != nil {
		return "", err
	}
	return State(to), nil
}

// History 升序返回全部迁移行（终态后不删不滤）。
func (p *PG) History(ctx context.Context, definitionHash string) ([]Transition, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rows, err := p.pool.Query(ctx, `
		SELECT `+transitionColumns+`
		  FROM strategy.lifecycle_transitions
		 WHERE definition_hash = $1
		 ORDER BY decided_at, transition_id`, definitionHash)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Transition
	for rows.Next() {
		t, err := scanTransition(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// TransitionExists 报告 `transition_id` 是否已被记录（append-only 的重放判据）。
func (p *PG) TransitionExists(ctx context.Context, transitionID string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	var exists bool
	err := p.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM strategy.lifecycle_transitions WHERE transition_id = $1)`,
		transitionID).Scan(&exists)
	if err != nil {
		return false, err
	}
	return exists, nil
}

// Freezes 按 freeze_id 批量读冻结点（只读投影；不存在的 id 静默缺席）。
func (p *PG) Freezes(ctx context.Context, freezeIDs []string) (map[string]FreezeRow, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make(map[string]FreezeRow, len(freezeIDs))
	if len(freezeIDs) == 0 {
		return out, nil
	}
	rows, err := p.pool.Query(ctx, `
		SELECT trim(freeze_id), strategy_id, trim(definition_hash), artifact_hash, version_hash,
		       approved_by, approved_at, unfrozen_at
		  FROM strategy.frozen_champions
		 WHERE trim(freeze_id) = ANY($1)`, freezeIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			row      FreezeRow
			approved time.Time
			unfrozen *time.Time
		)
		if err := rows.Scan(&row.FreezeID, &row.StrategyID, &row.DefinitionHash, &row.ArtifactHash,
			&row.VersionHash, &row.ApprovedBy, &approved, &unfrozen); err != nil {
			return nil, err
		}
		row.ApprovedAt = approved.UTC().Format(time.RFC3339)
		if unfrozen != nil {
			at := unfrozen.UTC().Format(time.RFC3339)
			row.UnfrozenAt = &at
		}
		out[row.FreezeID] = row
	}
	return out, rows.Err()
}

// scanTransition 读一行迁移（`rollback_to` / `freeze_id` 可空，读回空串）。
func scanTransition(row pgx.Row) (Transition, error) {
	var (
		t        Transition
		from, to string
		refs     []byte
		rollback *string
		freeze   *string
	)
	err := row.Scan(&t.TransitionID, &t.DefinitionHash, &from, &to, &t.Reason, &refs,
		&t.Actor, &t.Approver, &rollback, &freeze, &t.DecidedAt, &t.TransitionHash)
	if err != nil {
		return Transition{}, err
	}
	t.From = State(from)
	t.To = State(to)
	t.RollbackTo = derefText(rollback)
	t.FreezeID = derefText(freeze)
	if err := json.Unmarshal(refs, &t.EvidenceRefs); err != nil {
		return Transition{}, fmt.Errorf("lifecycle: transition %s evidence_refs: %w", t.TransitionID, err)
	}
	return t, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// nullableText 把空串编码成 SQL NULL（`rollback_to` / `freeze_id` 列可空）。
func nullableText(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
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
