package model

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	contractmodel "github.com/ruoxizhnya/tellurion-contracts/model"

	"tellurion-strategy/internal/lifecycle"
)

// 内存腿：制品 / 校准 / 服务配置的 append-only 与「再训练 / 回退 / 退役复用八态」的
// 可执行台账（不依赖 PG，本地默认跑）。真库腿见 pgstore_test.go 的同名验收用例。

const (
	testDefA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	testDefB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	testDefC = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"

	testArtifactID1 = "11111111111111111111111111111111"
	testArtifactID2 = "22222222222222222222222222222222"
	testCalibID     = "33333333333333333333333333333333"
	testPolicyID    = "44444444444444444444444444444444"
	testFreezeA     = "55555555555555555555555555555555"
	testFreezeB     = "66666666666666666666666666666666"
)

func newFixture(t *testing.T) (*Service, *Memory, *lifecycle.Service) {
	t.Helper()
	lcStore := lifecycle.NewMemory()
	for _, seed := range []struct {
		freezeID string
		def      string
	}{
		{testFreezeA, testDefA},
		{testFreezeB, testDefB},
	} {
		lcStore.SeedFreeze(lifecycle.FreezeRow{
			FreezeID:       seed.freezeID,
			StrategyID:     "st_model",
			DefinitionHash: seed.def,
			VersionHash:    strings.Repeat("c", 64),
			ApprovedBy:     "alice",
			ApprovedAt:     "2026-12-01T00:00:00Z",
		})
	}
	transitions, err := lifecycle.NewService(lcStore)
	require.NoError(t, err)
	store := NewMemory()
	svc, err := NewService(store, transitions)
	require.NoError(t, err)
	return svc, store, transitions
}

// makeArtifact 按契约算制品身份（测试不自报 hash：Validate 会复算比对）。
func makeArtifact(t *testing.T, definitionHash, artifactID string, opts ...func(*contractmodel.ModelArtifactRef)) contractmodel.ModelArtifactRef {
	t.Helper()
	ref := contractmodel.ModelArtifactRef{
		ArtifactID:     artifactID,
		DefinitionHash: definitionHash,
		ModelFamily:    contractmodel.FamilyGBDT,
		CodeRef:        "model-code://tellurion/model/train@v1",
		WeightsRef:     "model-weights://bucket/models/weights.bin",
		Format:         "onnx",
		TrainDataRef:   "data-pit://snapshot/2026-12-01",
		TrainedAt:      "2026-12-08T00:00:00Z",
	}
	for _, opt := range opts {
		opt(&ref)
	}
	hash, err := ref.ComputeArtifactHash()
	require.NoError(t, err)
	ref.ArtifactHash = hash
	return ref
}

func makePolicy(t *testing.T, opts ...func(*contractmodel.FallbackPolicy)) contractmodel.FallbackPolicy {
	t.Helper()
	p := contractmodel.FallbackPolicy{
		PolicyID:      testPolicyID,
		OnUnavailable: contractmodel.FallbackBaseline,
		OnDrift:       contractmodel.FallbackBaseline,
		OnRetrainFail: contractmodel.FallbackBaseline,
	}
	for _, opt := range opts {
		opt(&p)
	}
	hash, err := p.ComputeContentHash()
	require.NoError(t, err)
	p.ContentHash = hash
	return p
}

func makeCalibration(t *testing.T, artifactHash string, opts ...func(*contractmodel.CalibrationRecord)) contractmodel.CalibrationRecord {
	t.Helper()
	rec := contractmodel.CalibrationRecord{
		CalibrationID: testCalibID,
		ArtifactHash:  artifactHash,
		Method:        contractmodel.CalibrationMethodIsotonic,
		Params:        contractmodel.Extension{"bins": "16"},
	}
	for _, opt := range opts {
		opt(&rec)
	}
	hash, err := rec.ComputeCalibrationHash()
	require.NoError(t, err)
	rec.CalibrationHash = hash
	return rec
}

func makeServing(t *testing.T, artifactHash, calibrationID, fallbackRef string, opts ...func(*contractmodel.ServingConfig)) contractmodel.ServingConfig {
	t.Helper()
	cfg := contractmodel.ServingConfig{
		ArtifactHash:      artifactHash,
		CalibrationID:     calibrationID,
		FallbackPolicyRef: fallbackRef,
		DeterminismSeed:   7,
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	id, err := cfg.ComputeServingID()
	require.NoError(t, err)
	cfg.ServingID = id
	return cfg
}

func fallbackRef(p contractmodel.FallbackPolicy) string {
	return "model-fallback://" + p.PolicyID + "/" + p.ContentHash
}

// makeTransition 按契约算迁移指纹（测试不自报 hash）。
func makeTransition(t *testing.T, definitionHash string, from, to lifecycle.State, opts ...func(*lifecycle.Transition)) lifecycle.Transition {
	t.Helper()
	tr := lifecycle.Transition{
		TransitionID:   strings.Repeat("7", 32),
		DefinitionHash: definitionHash,
		From:           from,
		To:             to,
		Reason:         "模型制品版本演进",
		EvidenceRefs:   []string{"report://model/lifecycle"},
		Actor:          "alice",
		Approver:       "bob",
		DecidedAt:      "2026-12-08T10:00:00Z",
	}
	for _, opt := range opts {
		opt(&tr)
	}
	hash, err := tr.ComputeHash()
	require.NoError(t, err)
	tr.TransitionHash = hash
	return tr
}

func withTransitionID(id string) func(*lifecycle.Transition) {
	return func(tr *lifecycle.Transition) { tr.TransitionID = id }
}

func withDecidedAt(at string) func(*lifecycle.Transition) {
	return func(tr *lifecycle.Transition) { tr.DecidedAt = at }
}

func withEvidence(refs ...string) func(*lifecycle.Transition) {
	return func(tr *lifecycle.Transition) { tr.EvidenceRefs = append(tr.EvidenceRefs, refs...) }
}

func withFreeze(freezeID string) func(*lifecycle.Transition) {
	return func(tr *lifecycle.Transition) { tr.FreezeID = freezeID }
}

func withRollback(state lifecycle.State) func(*lifecycle.Transition) {
	return func(tr *lifecycle.Transition) { tr.RollbackTo = string(state) }
}

// TestModelArtifactAppendOnly：制品只追加、不覆盖；同一身份重登即拒；改字节不换 hash 被拒。
func TestModelArtifactAppendOnly(t *testing.T) {
	svc, _, _ := newFixture(t)
	ctx := context.Background()

	first := makeArtifact(t, testDefA, testArtifactID1)
	require.NoError(t, svc.RegisterArtifact(ctx, first))

	// 同一身份原样重登 ⇒ 主键拒绝（append-only 的存储级兜底）。
	require.ErrorIs(t, svc.RegisterArtifact(ctx, first), ErrDuplicateArtifact)

	// 同一 artifact_hash 但权重坐标被改（改了字节却没换 hash）⇒ 形状层先拒。
	tampered := first
	tampered.WeightsRef = "model-weights://bucket/models/weights-v2.bin"
	require.ErrorIs(t, svc.RegisterArtifact(ctx, tampered), ErrArtifactInvalid)

	// 第二版制品（不同内容 ⇒ 不同 hash）可追加，旧行不被覆盖。
	second := makeArtifact(t, testDefA, testArtifactID2, func(ref *contractmodel.ModelArtifactRef) {
		ref.TrainedAt = "2026-12-08T06:00:00Z"
		ref.WeightsRef = "model-weights://bucket/models/weights-v2.bin"
	})
	require.NotEqual(t, first.ArtifactHash, second.ArtifactHash)
	require.NoError(t, svc.RegisterArtifact(ctx, second))

	rows, err := svc.Artifacts(ctx, testDefA)
	require.NoError(t, err)
	require.Len(t, rows, 2, "append-only: both versions must stay readable")

	stored, err := svc.Artifact(ctx, testDefA, first.ArtifactHash)
	require.NoError(t, err)
	require.Equal(t, first, stored, "the superseded version must not be rewritten by a later append")

	// 未知身份读回 ⇒ 点名 ErrArtifactUnknown（不返回零值冒充存在）。
	_, err = svc.Artifact(ctx, testDefA, second.ArtifactHash[:63]+"0")
	require.ErrorIs(t, err, ErrArtifactUnknown)

	empty, err := svc.Artifacts(ctx, testDefC)
	require.NoError(t, err)
	require.NotNil(t, empty, "empty history must be [] not null")
	require.Empty(t, empty)
}

// TestModelArtifactShapeIsContractOwned：族类 / 格式 / 定义身份的形状判据一律走契约
// （本仓不自造第二份词表）。
func TestModelArtifactShapeIsContractOwned(t *testing.T) {
	svc, _, _ := newFixture(t)
	ctx := context.Background()

	unknownFamily := makeArtifact(t, testDefA, testArtifactID1, func(ref *contractmodel.ModelArtifactRef) {
		ref.ModelFamily = "xgboost"
	})
	require.ErrorIs(t, svc.RegisterArtifact(ctx, unknownFamily), ErrArtifactInvalid)

	pluginFormat := makeArtifact(t, testDefA, testArtifactID1, func(ref *contractmodel.ModelArtifactRef) {
		ref.Format = "plugin"
	})
	require.ErrorIs(t, svc.RegisterArtifact(ctx, pluginFormat), ErrArtifactInvalid)

	badDefinition := makeArtifact(t, strings.ToUpper(testDefA), testArtifactID1)
	require.ErrorIs(t, svc.RegisterArtifact(ctx, badDefinition), ErrArtifactInvalid)

	// 形状不过时一行都不落。
	rows, err := svc.Artifacts(ctx, testDefA)
	require.NoError(t, err)
	require.Empty(t, rows)
}

// TestCalibrationHashReproducible：校准指纹由契约复算、引用必须指向已登记制品、重复即拒。
func TestCalibrationHashReproducible(t *testing.T) {
	svc, _, _ := newFixture(t)
	ctx := context.Background()

	artifact := makeArtifact(t, testDefA, testArtifactID1)
	require.NoError(t, svc.RegisterArtifact(ctx, artifact))

	rec := makeCalibration(t, artifact.ArtifactHash)
	require.NoError(t, svc.RegisterCalibration(ctx, rec))

	rows, err := svc.Calibrations(ctx, artifact.ArtifactHash)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	want, err := rows[0].ComputeCalibrationHash()
	require.NoError(t, err)
	require.Equal(t, want, rows[0].CalibrationHash, "calibration_hash must stay recomputable from storage")

	require.ErrorIs(t, svc.RegisterCalibration(ctx, rec), ErrDuplicateCalibration)

	unknownArtifact := makeCalibration(t, strings.Repeat("d", 64))
	require.ErrorIs(t, svc.RegisterCalibration(ctx, unknownArtifact), ErrArtifactUnknown)

	badMethod := makeCalibration(t, artifact.ArtifactHash, func(rec *contractmodel.CalibrationRecord) {
		rec.Method = "temperature"
	})
	require.ErrorIs(t, svc.RegisterCalibration(ctx, badMethod), ErrCalibrationInvalid)
}

// TestServingConfigRequiresKnownRefs：服务配置的四个引用都必须真实存在且可对齐。
func TestServingConfigRequiresKnownRefs(t *testing.T) {
	svc, _, _ := newFixture(t)
	ctx := context.Background()

	artifact := makeArtifact(t, testDefA, testArtifactID1)
	require.NoError(t, svc.RegisterArtifact(ctx, artifact))
	rec := makeCalibration(t, artifact.ArtifactHash)
	require.NoError(t, svc.RegisterCalibration(ctx, rec))
	policy := makePolicy(t)
	require.NoError(t, svc.RegisterFallbackPolicy(ctx, policy))

	unknownCalibration := makeServing(t, artifact.ArtifactHash, strings.Repeat("e", 32), fallbackRef(policy))
	require.ErrorIs(t, svc.RegisterServing(ctx, unknownCalibration), ErrCalibrationUnknown)

	unknownArtifact := makeServing(t, strings.Repeat("f", 64), rec.CalibrationID, fallbackRef(policy))
	require.ErrorIs(t, svc.RegisterServing(ctx, unknownArtifact), ErrArtifactUnknown)

	// 坐标里的 content_hash 与已登记策略不符 ⇒ 视为引用了另一份策略，拒。
	mismatched := makeServing(t, artifact.ArtifactHash, rec.CalibrationID,
		"model-fallback://"+policy.PolicyID+"/"+strings.Repeat("1", 64))
	require.ErrorIs(t, svc.RegisterServing(ctx, mismatched), ErrFallbackPolicyMismatch)

	ok := makeServing(t, artifact.ArtifactHash, rec.CalibrationID, fallbackRef(policy),
		func(cfg *contractmodel.ServingConfig) { cfg.DeterminismSeed = 0 })
	require.NoError(t, svc.RegisterServing(ctx, ok), "seed 0 is an explicit seed, not a missing one")

	rows, err := svc.Servings(ctx, artifact.ArtifactHash)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, ok.ServingID, rows[0].ServingID)
	require.Equal(t, int64(0), rows[0].DeterminismSeed)

	require.ErrorIs(t, svc.RegisterServing(ctx, ok), ErrDuplicateServing)
	require.ErrorIs(t, svc.RegisterFallbackPolicy(ctx, policy), ErrDuplicateFallbackPolicy)
}

// TestRetrainAndRollbackUseLifecycleEdges：再训练 / 回退 / 退役全部落
// `strategy.lifecycle_transitions`（复用八态），制品身份只进 evidence_refs 坐标。
func TestRetrainAndRollbackUseLifecycleEdges(t *testing.T) {
	ctx := context.Background()

	t.Run("再训练＝新制品版本＋旧定义的 superseded 边", func(t *testing.T) {
		svc, _, transitions := newFixture(t)
		old := makeArtifact(t, testDefA, testArtifactID1)
		next := makeArtifact(t, testDefB, testArtifactID2, func(ref *contractmodel.ModelArtifactRef) {
			ref.TrainedAt = "2026-12-08T06:00:00Z"
		})
		require.NoError(t, svc.RegisterArtifact(ctx, old))
		require.NoError(t, svc.RegisterArtifact(ctx, next))

		tr := makeTransition(t, testDefA, lifecycle.StateActive, lifecycle.StateSuperseded,
			withFreeze(testFreezeB),
			withEvidence(ArtifactCoordinate(testDefA, old.ArtifactHash), ArtifactCoordinate(testDefB, next.ArtifactHash)))
		require.NoError(t, svc.Retrain(ctx, RetrainRequest{
			PreviousArtifactHash: old.ArtifactHash,
			Next:                 next,
			Transition:           tr,
		}))

		history, err := transitions.History(ctx, testDefA)
		require.NoError(t, err)
		require.Len(t, history, 1)
		require.Equal(t, lifecycle.StateSuperseded, history[0].To)
		require.Contains(t, history[0].EvidenceRefs, ArtifactCoordinate(testDefA, old.ArtifactHash))
		require.Contains(t, history[0].EvidenceRefs, ArtifactCoordinate(testDefB, next.ArtifactHash))

		// 再训练不覆盖旧制品：旧版本仍可读、新版本另起一行。
		storedOld, err := svc.Artifact(ctx, testDefA, old.ArtifactHash)
		require.NoError(t, err)
		require.Equal(t, old, storedOld)
		storedNext, err := svc.Artifact(ctx, testDefB, next.ArtifactHash)
		require.NoError(t, err)
		require.Equal(t, next, storedNext)
	})

	t.Run("再训练的目标态必须是 superseded", func(t *testing.T) {
		svc, _, _ := newFixture(t)
		old := makeArtifact(t, testDefA, testArtifactID1)
		next := makeArtifact(t, testDefB, testArtifactID2)
		require.NoError(t, svc.RegisterArtifact(ctx, old))
		require.NoError(t, svc.RegisterArtifact(ctx, next))
		tr := makeTransition(t, testDefA, lifecycle.StateActive, lifecycle.StateWatch,
			withEvidence(ArtifactCoordinate(testDefA, old.ArtifactHash), ArtifactCoordinate(testDefB, next.ArtifactHash)))
		err := svc.Retrain(ctx, RetrainRequest{PreviousArtifactHash: old.ArtifactHash, Next: next, Transition: tr})
		require.ErrorIs(t, err, ErrNotSuperseding)
	})

	t.Run("再训练必须产出新定义身份", func(t *testing.T) {
		svc, _, _ := newFixture(t)
		old := makeArtifact(t, testDefA, testArtifactID1)
		next := makeArtifact(t, testDefA, testArtifactID2)
		require.NoError(t, svc.RegisterArtifact(ctx, old))
		require.NoError(t, svc.RegisterArtifact(ctx, next))
		tr := makeTransition(t, testDefA, lifecycle.StateActive, lifecycle.StateSuperseded,
			withFreeze(testFreezeB),
			withEvidence(ArtifactCoordinate(testDefA, old.ArtifactHash), ArtifactCoordinate(testDefA, next.ArtifactHash)))
		err := svc.Retrain(ctx, RetrainRequest{PreviousArtifactHash: old.ArtifactHash, Next: next, Transition: tr})
		require.ErrorIs(t, err, ErrRetrainSameDefinition)
	})

	t.Run("再训练的迁移行必须带两个制品坐标", func(t *testing.T) {
		svc, _, _ := newFixture(t)
		old := makeArtifact(t, testDefA, testArtifactID1)
		next := makeArtifact(t, testDefB, testArtifactID2)
		require.NoError(t, svc.RegisterArtifact(ctx, old))
		require.NoError(t, svc.RegisterArtifact(ctx, next))
		tr := makeTransition(t, testDefA, lifecycle.StateActive, lifecycle.StateSuperseded,
			withFreeze(testFreezeB), withEvidence(ArtifactCoordinate(testDefA, old.ArtifactHash)))
		err := svc.Retrain(ctx, RetrainRequest{PreviousArtifactHash: old.ArtifactHash, Next: next, Transition: tr})
		require.ErrorIs(t, err, ErrEvidenceCoordinateMissing)
	})

	t.Run("再训练的旧制品必须已登记", func(t *testing.T) {
		svc, _, _ := newFixture(t)
		next := makeArtifact(t, testDefB, testArtifactID2)
		require.NoError(t, svc.RegisterArtifact(ctx, next))
		tr := makeTransition(t, testDefA, lifecycle.StateActive, lifecycle.StateSuperseded,
			withFreeze(testFreezeB),
			withEvidence(ArtifactCoordinate(testDefA, strings.Repeat("8", 64)), ArtifactCoordinate(testDefB, next.ArtifactHash)))
		err := svc.Retrain(ctx, RetrainRequest{
			PreviousArtifactHash: strings.Repeat("8", 64), Next: next, Transition: tr})
		require.ErrorIs(t, err, ErrArtifactUnknown)
	})

	t.Run("回退不得跳级（suspended → active）", func(t *testing.T) {
		svc, _, transitions := newFixture(t)
		artifact := makeArtifact(t, testDefA, testArtifactID1)
		require.NoError(t, svc.RegisterArtifact(ctx, artifact))
		driveToSuspended(t, transitions, testDefA)

		jump := makeTransition(t, testDefA, lifecycle.StateSuspended, lifecycle.StateActive,
			withTransitionID(strings.Repeat("8", 32)), withDecidedAt("2026-12-08T13:00:00Z"),
			withRollback(lifecycle.StateWatch),
			withEvidence(ArtifactCoordinate(testDefA, artifact.ArtifactHash)))
		err := svc.Rollback(ctx, RollbackRequest{TargetArtifactHash: artifact.ArtifactHash, Transition: jump})
		require.ErrorIs(t, err, ErrIllegalEdge,
			"suspended → active is not in the frozen edge table: rollback must walk a legal edge")
	})

	t.Run("回退走合法边并指向历史非终态", func(t *testing.T) {
		svc, _, transitions := newFixture(t)
		artifact := makeArtifact(t, testDefA, testArtifactID1)
		require.NoError(t, svc.RegisterArtifact(ctx, artifact))
		driveToSuspended(t, transitions, testDefA)

		rollback := makeTransition(t, testDefA, lifecycle.StateSuspended, lifecycle.StateRevalidating,
			withTransitionID(strings.Repeat("8", 32)), withDecidedAt("2026-12-08T13:00:00Z"),
			withRollback(lifecycle.StateWatch),
			withEvidence(ArtifactCoordinate(testDefA, artifact.ArtifactHash)))
		require.NoError(t, svc.Rollback(ctx, RollbackRequest{TargetArtifactHash: artifact.ArtifactHash, Transition: rollback}))

		history, err := transitions.History(ctx, testDefA)
		require.NoError(t, err)
		require.Len(t, history, 4)
		require.Equal(t, lifecycle.StateRevalidating, history[3].To)
		require.Equal(t, string(lifecycle.StateWatch), history[3].RollbackTo)
	})

	t.Run("回退必须给回退锚、目标制品与坐标", func(t *testing.T) {
		svc, _, transitions := newFixture(t)
		artifact := makeArtifact(t, testDefA, testArtifactID1)
		require.NoError(t, svc.RegisterArtifact(ctx, artifact))
		driveToSuspended(t, transitions, testDefA)

		noAnchor := makeTransition(t, testDefA, lifecycle.StateSuspended, lifecycle.StateRevalidating,
			withTransitionID(strings.Repeat("8", 32)), withDecidedAt("2026-12-08T13:00:00Z"),
			withEvidence(ArtifactCoordinate(testDefA, artifact.ArtifactHash)))
		require.ErrorIs(t, svc.Rollback(ctx, RollbackRequest{TargetArtifactHash: artifact.ArtifactHash, Transition: noAnchor}),
			ErrRollbackTargetMissing)

		unknownTarget := makeTransition(t, testDefA, lifecycle.StateSuspended, lifecycle.StateRevalidating,
			withTransitionID(strings.Repeat("8", 32)), withDecidedAt("2026-12-08T13:00:00Z"),
			withRollback(lifecycle.StateWatch),
			withEvidence(ArtifactCoordinate(testDefA, strings.Repeat("8", 64))))
		require.ErrorIs(t, svc.Rollback(ctx, RollbackRequest{
			TargetArtifactHash: strings.Repeat("8", 64), Transition: unknownTarget}), ErrArtifactUnknown)

		noCoordinate := makeTransition(t, testDefA, lifecycle.StateSuspended, lifecycle.StateRevalidating,
			withTransitionID(strings.Repeat("8", 32)), withDecidedAt("2026-12-08T13:00:00Z"),
			withRollback(lifecycle.StateWatch))
		require.ErrorIs(t, svc.Rollback(ctx, RollbackRequest{TargetArtifactHash: artifact.ArtifactHash, Transition: noCoordinate}),
			ErrEvidenceCoordinateMissing)
	})

	t.Run("退役必须是终态 retired 且带本定义制品坐标", func(t *testing.T) {
		svc, _, transitions := newFixture(t)
		artifact := makeArtifact(t, testDefA, testArtifactID1)
		require.NoError(t, svc.RegisterArtifact(ctx, artifact))

		notRetiring := makeTransition(t, testDefA, lifecycle.StateActive, lifecycle.StateWatch,
			withEvidence(ArtifactCoordinate(testDefA, artifact.ArtifactHash)))
		require.ErrorIs(t, svc.Retire(ctx, RetireRequest{ArtifactHash: artifact.ArtifactHash, Transition: notRetiring}),
			ErrNotRetiring)

		retireA := makeTransition(t, testDefA, lifecycle.StateActive, lifecycle.StateRetired,
			withFreeze(testFreezeA), withEvidence(ArtifactCoordinate(testDefA, artifact.ArtifactHash)))
		require.NoError(t, svc.Retire(ctx, RetireRequest{ArtifactHash: artifact.ArtifactHash, Transition: retireA}))

		history, err := transitions.History(ctx, testDefA)
		require.NoError(t, err)
		require.Len(t, history, 1)
		require.Equal(t, lifecycle.StateRetired, history[0].To)
	})
}

// driveToSuspended 把一个定义走到 suspended（active → watch → reduced → suspended）。
func driveToSuspended(t *testing.T, transitions *lifecycle.Service, definitionHash string) {
	t.Helper()
	ctx := context.Background()
	steps := []lifecycle.Transition{
		makeTransition(t, definitionHash, lifecycle.StateActive, lifecycle.StateWatch,
			withTransitionID(strings.Repeat("1", 32)), withDecidedAt("2026-12-08T10:00:00Z")),
		makeTransition(t, definitionHash, lifecycle.StateWatch, lifecycle.StateReduced,
			withTransitionID(strings.Repeat("2", 32)), withDecidedAt("2026-12-08T11:00:00Z")),
		makeTransition(t, definitionHash, lifecycle.StateReduced, lifecycle.StateSuspended,
			withTransitionID(strings.Repeat("3", 32)), withDecidedAt("2026-12-08T12:00:00Z")),
	}
	for _, step := range steps {
		require.NoError(t, transitions.Append(ctx, step))
	}
}

// TestServiceRequiresPorts：空存储 / 空生命周期端口即装配错误（不得静默降级）。
func TestServiceRequiresPorts(t *testing.T) {
	_, err := NewService(nil, nil)
	require.Error(t, err)

	transitions, err := lifecycle.NewService(lifecycle.NewMemory())
	require.NoError(t, err)
	_, err = NewService(nil, transitions)
	require.Error(t, err)
	_, err = NewService(NewMemory(), nil)
	require.Error(t, err)
}
