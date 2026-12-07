package registry

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"tellurion-strategy/internal/asset"
)

// PG 集成测试只在显式给出 DSN 时运行（CI 里没有库就该 skip，而不是假绿）。
// 例：STRATEGY_TEST_DSN=postgres://postgres:postgres@127.0.0.1:5432/tellurion_strategy_test?sslmode=disable
// DDL 由 asset.PG.Migrate 统一执行（internal/asset/ddl.go 的两张 T4 表）。
//
// 资产读面（VersionFor / ArtifactForVersion）走内存 asset.Service——它只回答
// 版本/制品身份，被测对象是 registry 的 PG 存储腿。
func newPGFixture(t *testing.T) (*Service, *asset.PG) {
	t.Helper()
	dsn := os.Getenv("STRATEGY_TEST_DSN")
	if strings.TrimSpace(dsn) == "" {
		t.Skip("STRATEGY_TEST_DSN is not set; skipping PostgreSQL integration tests")
	}
	ctx := context.Background()
	pg, err := asset.OpenPG(ctx, dsn)
	if err != nil {
		t.Fatalf("OpenPG: %v", err)
	}
	t.Cleanup(pg.Close)
	if err := pg.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	reg, err := NewPG(pg.Pool())
	if err != nil {
		t.Fatalf("NewPG(registry): %v", err)
	}
	if _, err := pg.Pool().Exec(ctx, `DELETE FROM strategy.frozen_champions`); err != nil {
		t.Fatalf("clean frozen_champions: %v", err)
	}
	if _, err := pg.Pool().Exec(ctx, `DELETE FROM strategy.strategy_definition_aggregates`); err != nil {
		t.Fatalf("clean aggregates: %v", err)
	}
	svc, err := NewService(reg, newMemoryAssetService(t))
	require.NoError(t, err)
	return svc, pg
}

func newMemoryAssetService(t *testing.T) *asset.Service {
	t.Helper()
	assets, err := asset.New(asset.Options{Store: asset.NewMemory()})
	require.NoError(t, err)
	return assets
}

// TestPG_AggregateRoundTrip 登记行经 JSONB 重排版后读回仍语义相等，复算绿。
func TestPG_AggregateRoundTrip(t *testing.T) {
	svc, _ := newPGFixture(t)
	ctx := context.Background()
	svcID, versionHash := registerWasmStrategy(t, svc)

	agg, reused, err := svc.RegisterDefinition(ctx, svcID, registerInput(versionHash))
	require.NoError(t, err)
	require.False(t, reused)

	// 同 hash 第二次写入不落新字节（append-only 幂等）。
	created, err := svc.store.SaveAggregate(ctx, agg)
	require.NoError(t, err)
	require.False(t, created)

	// 读面复算：PG 腿与内存腿同一语义。
	def, err := svc.Definition(ctx, svcID, agg.DefinitionHash)
	require.NoError(t, err)
	require.Equal(t, agg.DefinitionHash, def.DefinitionHash)

	// 未登记 ⇒ not found。
	_, err = svc.store.GetAggregate(ctx, svcID, strings.Repeat("9", 64))
	require.ErrorIs(t, err, ErrAggregateNotFound)
}

// TestPG_FreezeLifecycle 冻结节在真库上的生命周期与活跃唯一。
func TestPG_FreezeLifecycle(t *testing.T) {
	svc, _ := newPGFixture(t)
	ctx := context.Background()
	svcID, versionHash := registerWasmStrategy(t, svc)
	agg, _, err := svc.RegisterDefinition(ctx, svcID, registerInput(versionHash))
	require.NoError(t, err)

	champion, err := svc.Freeze(ctx, svcID, freezeInput(agg))
	require.NoError(t, err)
	require.NoError(t, champion.Validate())

	_, err = svc.Freeze(ctx, svcID, freezeInput(agg))
	require.ErrorIs(t, err, ErrAlreadyFrozen)

	// 解冻三件套缺一拒；身份列不可变（UPDATE 白名单只碰 unfrozen_*）。
	_, err = svc.Unfreeze(ctx, svcID, UnfreezeAudit{})
	require.ErrorIs(t, err, ErrUnfreezeAuditMissing)
	unfrozen, err := svc.Unfreeze(ctx, svcID, UnfreezeAudit{Actor: "alice", Reason: "换协议", Ref: "ticket://ops/42"})
	require.NoError(t, err)
	require.Equal(t, champion.SetHash, unfrozen.Champion.SetHash)
	require.Equal(t, champion.FreezeID, unfrozen.Champion.FreezeID)
	require.Equal(t, "换协议", unfrozen.UnfrozenReason)

	// approved_at 经 TIMESTAMPTZ 往返后仍是契约规范形（RFC3339 UTC 秒级 Z 结尾）。
	require.Equal(t, "2026-12-07T12:00:00Z", unfrozen.Champion.ApprovedAt)

	_, err = svc.Unfreeze(ctx, svcID, UnfreezeAudit{Actor: "a", Reason: "r", Ref: "x://1"})
	require.ErrorIs(t, err, ErrNotFrozen)

	again := freezeInput(agg)
	again.ApprovedAt = "2026-12-07T13:00:00Z"
	_, err = svc.Freeze(ctx, svcID, again)
	require.NoError(t, err, "解冻后可再冻结")

	state, err := svc.FrozenState(ctx, svcID)
	require.NoError(t, err)
	require.NotNil(t, state.Active)
	require.Len(t, state.History, 2)
}

// TestPG_UnfreezeKeepsIdentityColumns 真库上验证身份列不可变：解冻后逐字比对，
// 身份列一个字节都不变。
func TestPG_UnfreezeKeepsIdentityColumns(t *testing.T) {
	svc, pg := newPGFixture(t)
	ctx := context.Background()
	svcID, versionHash := registerWasmStrategy(t, svc)
	agg, _, err := svc.RegisterDefinition(ctx, svcID, registerInput(versionHash))
	require.NoError(t, err)
	champion, err := svc.Freeze(ctx, svcID, freezeInput(agg))
	require.NoError(t, err)

	row := func() string {
		var identity string
		err := pg.Pool().QueryRow(ctx, `
			SELECT trim(definition_hash) || '|' || artifact_hash || '|' || version_hash
			       || '|' || trim(evidence_id) || '|' || trim(evidence_hash)
			       || '|' || approved_by || '|' || trim(set_hash)
			  FROM strategy.frozen_champions WHERE freeze_id = $1`, champion.FreezeID).
			Scan(&identity)
		require.NoError(t, err)
		return identity
	}
	before := row()
	_, err = svc.Unfreeze(ctx, svcID, UnfreezeAudit{Actor: "alice", Reason: "r", Ref: "x://1"})
	require.NoError(t, err)
	require.Equal(t, before, row(), "解冻不得改动任何身份列")
}

// registerWasmStrategy 在夹具的资产腿上建策略 + 版本 + artifact（同内存腿），
// 返回 (strategy_id, version_hash)。
func registerWasmStrategy(t *testing.T, svc *Service) (string, string) {
	t.Helper()
	ctx := context.Background()
	assets := svc.assets
	def, err := assets.CreateDefinition(ctx, asset.CreateDefinitionRequest{
		Carrier:    asset.CarrierWASM,
		ABIVersion: "on_bar/2",
		Scope:      "market",
		Entry:      "OnBar",
	})
	require.NoError(t, err)
	version, err := assets.PutSource(ctx, def.ID, "package strategy")
	require.NoError(t, err)

	wasm := wasmWithImports("env.get_bar")
	_, err = assets.RegisterArtifact(ctx, asset.Artifact{
		StrategyID:       def.ID,
		VersionHash:      version.VersionHash,
		ArtifactHash:     asset.ArtifactHash(wasm),
		Carrier:          asset.CarrierWASM,
		ABIVersion:       "on_bar/2",
		Toolchain:        "test-toolchain",
		MemoryLimitBytes: asset.MaxMemoryLimitBytes,
		Imports:          []string{"env.get_bar"},
		Status:           asset.StatusBuilt,
		Storage:          asset.StorageInline,
		Bytes:            wasm,
	})
	require.NoError(t, err)
	return def.ID, version.VersionHash
}
