package model

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	contractmodel "github.com/ruoxizhnya/tellurion-contracts/model"

	"tellurion-strategy/internal/asset"
	"tellurion-strategy/internal/lifecycle"
)

// 真库腿（V3 M4 T2 验收）：只在显式给出 DSN 时运行，CI 带 DSN 必跑；本地不设 DSN 时
// 按本仓约定 skip。
//
//	STRATEGY_TEST_DSN=postgres://postgres:postgres@127.0.0.1:5432/tellurion_strategy_m4_test?sslmode=disable
//
// DDL 由 `asset.PG.Migrate` 统一执行（`internal/asset/ddl.go` 是 strategy schema 唯一
// 建表真相；本包不建表）。**绝不指向部署库**。
func newPGFixture(t *testing.T) (*Service, *asset.PG, *lifecycle.Service) {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("STRATEGY_TEST_DSN"))
	if dsn == "" {
		t.Skip("STRATEGY_TEST_DSN is not set; skipping PostgreSQL integration tests")
	}
	ctx := context.Background()
	pg, err := asset.OpenPG(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pg.Close)
	// 连跑两次迁移：可重入（幂等）的最小自证；完整指纹比对见 internal/asset 的
	// TestPGMigrationsAreReplayable。
	require.NoError(t, pg.Migrate(ctx))
	require.NoError(t, pg.Migrate(ctx))
	// 只清本包与生命周期包**共用的写表**；`frozen_champions` 归 internal/registry，
	// 用固定 id + ON CONFLICT DO NOTHING 播种（跨用例 / 跨轮次稳定）。
	for _, table := range []string{
		"strategy.model_artifacts",
		"strategy.model_calibrations",
		"strategy.model_fallback_policies",
		"strategy.model_serving_configs",
		"strategy.lifecycle_transitions",
	} {
		_, err := pg.Pool().Exec(ctx, "TRUNCATE "+table)
		require.NoError(t, err)
	}
	seedFreezes(t, pg)

	modelPG, err := NewPG(pg.Pool())
	require.NoError(t, err)
	transitionsPG, err := lifecycle.NewPG(pg.Pool())
	require.NoError(t, err)
	transitions, err := lifecycle.NewService(transitionsPG)
	require.NoError(t, err)
	svc, err := NewService(modelPG, transitions)
	require.NoError(t, err)
	return svc, pg, transitions
}

// seedFreezes 直接写两行冻结点（模拟 M2 T4 的登记结果；本包只读这张表）。
func seedFreezes(t *testing.T, pg *asset.PG) {
	t.Helper()
	for _, seed := range []struct {
		freezeID   string
		def        string
		strategyID string
	}{
		{testFreezeA, testDefA, "st_model_a"},
		{testFreezeB, testDefB, "st_model_b"},
	} {
		_, err := pg.Pool().Exec(context.Background(), `
			INSERT INTO strategy.frozen_champions (
				freeze_id, strategy_id, definition_hash, artifact_hash, version_hash, protocol_ref,
				evidence_id, evidence_hash, review_refs, approved_by, approved_at, set_hash)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'[]'::jsonb,$9,now(),$10)
			ON CONFLICT DO NOTHING`,
			seed.freezeID, seed.strategyID, seed.def, strings.Repeat("e", 64), strings.Repeat("f", 64),
			"protocol://p/v1", strings.Repeat("7", 32), strings.Repeat("8", 64),
			"alice", strings.Repeat("9", 64))
		require.NoError(t, err)
	}
}

// TestPG_ModelArtifactAppendOnly：真库上制品 / 校准 / 回退策略 / 服务配置都只追加。
func TestPG_ModelArtifactAppendOnly(t *testing.T) {
	svc, _, _ := newPGFixture(t)
	ctx := context.Background()

	first := makeArtifact(t, testDefA, testArtifactID1, func(ref *contractmodel.ModelArtifactRef) {
		ref.Extension = contractmodel.Extension{"trees": "400"}
	})
	require.NoError(t, svc.RegisterArtifact(ctx, first))
	require.ErrorIs(t, svc.RegisterArtifact(ctx, first), ErrDuplicateArtifact)

	second := makeArtifact(t, testDefA, testArtifactID2, func(ref *contractmodel.ModelArtifactRef) {
		ref.TrainedAt = "2026-12-08T06:00:00Z"
		ref.WeightsRef = "model-weights://bucket/models/weights-v2.bin"
	})
	require.NoError(t, svc.RegisterArtifact(ctx, second))

	rows, err := svc.Artifacts(ctx, testDefA)
	require.NoError(t, err)
	require.Len(t, rows, 2, "append-only: both versions must stay readable")

	stored, err := svc.Artifact(ctx, testDefA, first.ArtifactHash)
	require.NoError(t, err)
	require.Equal(t, first, stored, "JSONB round trip must keep extension and identity")

	policy := makePolicy(t)
	require.NoError(t, svc.RegisterFallbackPolicy(ctx, policy))
	require.ErrorIs(t, svc.RegisterFallbackPolicy(ctx, policy), ErrDuplicateFallbackPolicy)
	readPolicy, err := svc.FallbackPolicy(ctx, policy.PolicyID)
	require.NoError(t, err)
	require.Equal(t, policy, readPolicy)

	rec := makeCalibration(t, first.ArtifactHash)
	require.NoError(t, svc.RegisterCalibration(ctx, rec))
	require.ErrorIs(t, svc.RegisterCalibration(ctx, rec), ErrDuplicateCalibration)
	calibrations, err := svc.Calibrations(ctx, first.ArtifactHash)
	require.NoError(t, err)
	require.Len(t, calibrations, 1)
	require.Equal(t, rec, calibrations[0])

	serving := makeServing(t, first.ArtifactHash, rec.CalibrationID, fallbackRef(policy))
	require.NoError(t, svc.RegisterServing(ctx, serving))
	require.ErrorIs(t, svc.RegisterServing(ctx, serving), ErrDuplicateServing)
	servings, err := svc.Servings(ctx, first.ArtifactHash)
	require.NoError(t, err)
	require.Len(t, servings, 1)
	require.Equal(t, serving, servings[0])
}

// TestPG_RetrainAndRollbackUseLifecycleEdges：真库上再训练 / 回退走
// `strategy.lifecycle_transitions`（不建第二张状态表），制品身份只进 evidence_refs。
func TestPG_RetrainAndRollbackUseLifecycleEdges(t *testing.T) {
	svc, _, transitions := newPGFixture(t)
	ctx := context.Background()

	old := makeArtifact(t, testDefA, testArtifactID1, func(ref *contractmodel.ModelArtifactRef) {
		ref.Extension = contractmodel.Extension{"trees": "400"}
	})
	next := makeArtifact(t, testDefB, testArtifactID2)
	require.NoError(t, svc.RegisterArtifact(ctx, old))
	require.NoError(t, svc.RegisterArtifact(ctx, next))

	retrain := makeTransition(t, testDefA, lifecycle.StateActive, lifecycle.StateSuperseded,
		withFreeze(testFreezeB),
		withEvidence(ArtifactCoordinate(testDefA, old.ArtifactHash), ArtifactCoordinate(testDefB, next.ArtifactHash)))
	require.NoError(t, svc.Retrain(ctx, RetrainRequest{
		PreviousArtifactHash: old.ArtifactHash,
		Next:                 next,
		Transition:           retrain,
	}))

	history, err := transitions.History(ctx, testDefA)
	require.NoError(t, err)
	require.Len(t, history, 1)
	require.Equal(t, lifecycle.StateSuperseded, history[0].To)
	require.Contains(t, history[0].EvidenceRefs, ArtifactCoordinate(testDefA, old.ArtifactHash))

	// 再训练不覆盖旧制品：真库里旧行仍在。
	storedOld, err := svc.Artifact(ctx, testDefA, old.ArtifactHash)
	require.NoError(t, err)
	require.Equal(t, old, storedOld)

	// 回退：先把 testDefB 走到 suspended，再验跳级被拒、合法边放行。
	driveToSuspended(t, transitions, testDefB)
	jump := makeTransition(t, testDefB, lifecycle.StateSuspended, lifecycle.StateActive,
		withTransitionID(strings.Repeat("8", 32)), withDecidedAt("2026-12-08T13:00:00Z"),
		withRollback(lifecycle.StateWatch),
		withEvidence(ArtifactCoordinate(testDefB, next.ArtifactHash)))
	require.ErrorIs(t, svc.Rollback(ctx, RollbackRequest{TargetArtifactHash: next.ArtifactHash, Transition: jump}),
		ErrIllegalEdge)

	rollback := makeTransition(t, testDefB, lifecycle.StateSuspended, lifecycle.StateRevalidating,
		withTransitionID(strings.Repeat("8", 32)), withDecidedAt("2026-12-08T13:00:00Z"),
		withRollback(lifecycle.StateWatch),
		withEvidence(ArtifactCoordinate(testDefB, next.ArtifactHash)))
	require.NoError(t, svc.Rollback(ctx, RollbackRequest{TargetArtifactHash: next.ArtifactHash, Transition: rollback}))

	historyB, err := transitions.History(ctx, testDefB)
	require.NoError(t, err)
	require.Len(t, historyB, 4)
	require.Equal(t, lifecycle.StateRevalidating, historyB[3].To)
}
