package lifecycle

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"tellurion-strategy/internal/asset"
)

// 真库腿（V3 M3c T12 验收）：只在显式给出 DSN 时运行，CI 带 DSN 必跑；本地不设
// DSN 时按本仓约定 skip。
//
//	STRATEGY_TEST_DSN=postgres://postgres:postgres@127.0.0.1:5432/tellurion_strategy_m3c_test?sslmode=disable
//
// DDL 由 `asset.PG.Migrate` 统一执行（`internal/asset/ddl.go` 是 strategy schema
// 唯一建表真相；本包不建表）。**绝不指向部署库**。
func newPGFixture(t *testing.T) (*Service, *asset.PG) {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("STRATEGY_TEST_DSN"))
	if dsn == "" {
		t.Skip("STRATEGY_TEST_DSN is not set; skipping PostgreSQL integration tests")
	}
	ctx := context.Background()
	pg, err := asset.OpenPG(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pg.Close)
	// 连跑两次迁移：可重入（幂等）的最小自证；完整指纹比对见
	// internal/asset 的 TestPGMigrationsAreReplayable。
	require.NoError(t, pg.Migrate(ctx))
	require.NoError(t, pg.Migrate(ctx))
	// 只清本包**唯一写**的表；`frozen_champions` 归 internal/registry，本包只读，
	// 清它会踩到并行跑的兄弟包（CI 的 `go test ./...` 跨包并行）。冻结点用固定
	// id + ON CONFLICT DO NOTHING 播种，跨用例 / 跨轮次稳定。
	if _, err := pg.Pool().Exec(ctx, `DELETE FROM strategy.lifecycle_transitions`); err != nil {
		require.NoError(t, err)
	}
	store, err := NewPG(pg.Pool())
	require.NoError(t, err)
	svc, err := NewService(store)
	require.NoError(t, err)
	return svc, pg
}

// seedFreeze 直接写一行冻结点（模拟 M2 T4 的登记结果；本包只读这张表）。
func seedFreeze(t *testing.T, pg *asset.PG, freezeID, definitionHash, strategyID string) {
	t.Helper()
	_, err := pg.Pool().Exec(context.Background(), `
		INSERT INTO strategy.frozen_champions (
			freeze_id, strategy_id, definition_hash, artifact_hash, version_hash, protocol_ref,
			evidence_id, evidence_hash, review_refs, approved_by, approved_at, set_hash)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'[]'::jsonb,$9,now(),$10)
		ON CONFLICT DO NOTHING`,
		freezeID, strategyID, definitionHash, strings.Repeat("e", 64), strings.Repeat("f", 64),
		"protocol://p/v1", strings.Repeat("7", 32), strings.Repeat("8", 64),
		"alice", strings.Repeat("9", 64))
	require.NoError(t, err)
}

// TestLifecycleTransitionsAppendOnly：重复 transition_id 即拒、重放同一条边即拒、
// UPDATE / DELETE 路径在接口形状上不存在（反射守卫，见 guard_test.go）。
func TestLifecycleTransitionsAppendOnly(t *testing.T) {
	svc, _ := newPGFixture(t)
	ctx := context.Background()

	first := makeTransition(t, testDefinitionHash, id('1'), StateActive, StateWatch)
	require.NoError(t, svc.Append(ctx, first))

	// 同一 transition_id 原样重放 ⇒ 主键拒绝（append-only 的兜底）。
	require.ErrorIs(t, svc.Append(ctx, first), ErrDuplicateTransition)

	// 同一条边换个 id 重放 ⇒ from 已不等于当前态 ⇒ 拒。
	replay := makeTransition(t, testDefinitionHash, id('4'), StateActive, StateWatch,
		withDecidedAt("2026-12-08T10:00:01Z"))
	require.ErrorIs(t, svc.Append(ctx, replay), ErrStateMismatch)

	// append-only 在接口形状上不可违反：Store / Service 没有 Update / Delete。
	storeType := reflectTypeOfStore()
	assertNoDestructiveMethod(t, "Store", storeType)
	assertNoDestructiveMethod(t, "*Service", reflectTypeOfService())

	history, err := svc.History(ctx, testDefinitionHash)
	require.NoError(t, err)
	require.Len(t, history, 1, "rejected writes must not leave rows behind")
	require.Equal(t, first.TransitionID, history[0].TransitionID)
	require.Equal(t, first.TransitionHash, history[0].TransitionHash)
}

// TestRetiredKeepsOldEvidenceReadable：走到 retired 之后，全部迁移行与关联冻结点
// 仍然完整可读（不删不滤），且终态没有出边。
func TestRetiredKeepsOldEvidenceReadable(t *testing.T) {
	svc, pg := newPGFixture(t)
	ctx := context.Background()
	seedFreeze(t, pg, testFreezeID, testDefinitionHash, "st_momentum")

	steps := []Transition{
		makeTransition(t, testDefinitionHash, id('1'), StateActive, StateWatch, withDecidedAt("2026-12-08T10:00:00Z")),
		makeTransition(t, testDefinitionHash, id('2'), StateWatch, StateReduced, withDecidedAt("2026-12-08T11:00:00Z")),
		makeTransition(t, testDefinitionHash, id('3'), StateReduced, StateSuspended, withDecidedAt("2026-12-08T12:00:00Z")),
		makeTransition(t, testDefinitionHash, id('4'), StateSuspended, StateRevalidating, withDecidedAt("2026-12-08T13:00:00Z")),
		makeTransition(t, testDefinitionHash, id('5'), StateRevalidating, StateRetired,
			withDecidedAt("2026-12-08T14:00:00Z"), withFreeze(testFreezeID)),
	}
	for _, step := range steps {
		require.NoError(t, svc.Append(ctx, step))
	}

	snapshot, err := svc.Snapshot(ctx, testDefinitionHash)
	require.NoError(t, err)
	require.Equal(t, StateRetired, snapshot.State)
	require.Equal(t, DerivedFromTransitionPrefix+id('5'), snapshot.DerivedFrom)
	require.Empty(t, snapshot.AllowedTransitions, "retired is terminal: no outgoing edge")
	require.Len(t, snapshot.History, len(steps), "terminal state must not hide history rows")
	for i, step := range steps {
		require.Equal(t, step.TransitionID, snapshot.History[i].TransitionID)
		require.Equal(t, step.TransitionHash, snapshot.History[i].TransitionHash)
		require.Equal(t, step.EvidenceRefs, snapshot.History[i].EvidenceRefs)
	}
	require.Len(t, snapshot.Freezes, 1)
	require.Equal(t, testFreezeID, snapshot.Freezes[0].FreezeID)
	require.Equal(t, testDefinitionHash, snapshot.Freezes[0].DefinitionHash)
	require.Equal(t, testFreezeID, snapshot.History[len(steps)-1].FreezeID,
		"read face must not hide freeze_id after retirement")

	// 再读一次仍逐字一致（读面无状态、不删不滤）。
	again, err := svc.History(ctx, testDefinitionHash)
	require.NoError(t, err)
	require.Equal(t, snapshot.History, again)
}

// TestLifecycleRejectsIllegalEdge：跳级 / 终态出边 / from 不等于当前态 /
// rollback_to 未出现过，四条各一例（契约边表 + 历史性校验两层）。
func TestLifecycleRejectsIllegalEdge(t *testing.T) {
	ctx := context.Background()

	t.Run("跳级", func(t *testing.T) {
		svc, _ := newPGFixture(t)
		err := svc.Append(ctx, makeTransition(t, testDefinitionHash, id('1'), StateActive, StateReduced))
		require.ErrorIs(t, err, ErrTransitionInvalid)
	})

	t.Run("终态出边", func(t *testing.T) {
		svc, pg := newPGFixture(t)
		seedFreeze(t, pg, testFreezeID, testDefinitionHash, "st_momentum")
		require.NoError(t, svc.Append(ctx, makeTransition(t, testDefinitionHash, id('1'), StateActive, StateRetired,
			withFreeze(testFreezeID))))
		err := svc.Append(ctx, makeTransition(t, testDefinitionHash, id('2'), StateRetired, StateWatch,
			withDecidedAt("2026-12-08T11:00:00Z")))
		require.ErrorIs(t, err, ErrTransitionInvalid)
	})

	t.Run("from 不等于当前态", func(t *testing.T) {
		svc, _ := newPGFixture(t)
		require.NoError(t, svc.Append(ctx, makeTransition(t, testDefinitionHash, id('1'), StateActive, StateWatch)))
		// active → watch 是合法边，但当前态已经是 watch。
		err := svc.Append(ctx, makeTransition(t, testDefinitionHash, id('2'), StateActive, StateWatch,
			withDecidedAt("2026-12-08T10:00:01Z")))
		require.ErrorIs(t, err, ErrStateMismatch)
	})

	t.Run("rollback_to 未出现过", func(t *testing.T) {
		svc, _ := newPGFixture(t)
		err := svc.Append(ctx, makeTransition(t, testDefinitionHash, id('1'), StateActive, StateWatch,
			withRollback(StateReduced)))
		require.ErrorIs(t, err, ErrRollbackUnknown)
	})

	t.Run("退役的冻结点属于别的定义", func(t *testing.T) {
		svc, pg := newPGFixture(t)
		seedFreeze(t, pg, testSuccessorFreeze, testSuccessorHash, "st_momentum_v2")
		err := svc.Append(ctx, makeTransition(t, testDefinitionHash, id('1'), StateActive, StateRetired,
			withFreeze(testSuccessorFreeze)))
		require.ErrorIs(t, err, ErrFreezeNotUsable)
	})
}
