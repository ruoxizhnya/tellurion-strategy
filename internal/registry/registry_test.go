package registry

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/frozen"
	"github.com/ruoxizhnya/tellurion-contracts/research"
	contractsstrategy "github.com/ruoxizhnya/tellurion-contracts/strategy"
	"github.com/stretchr/testify/require"

	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"

	"tellurion-strategy/internal/asset"
	"tellurion-strategy/internal/definition"
)

// 固定 64 位小写 hex 夹具（登记坐标用；golden 语义由 internal/definition 钉）。
const (
	hexConfig    = "c1b2c3d4e5f60718c1b2c3d4e5f60718c1b2c3d4e5f60718c1b2c3d4e5f60718"
	hexProtocol  = "d1b2c3d4e5f60718d1b2c3d4e5f60718d1b2c3d4e5f60718d1b2c3d4e5f60718"
	hexUniverse  = "e1b2c3d4e5f60718e1b2c3d4e5f60718e1b2c3d4e5f60718e1b2c3d4e5f60718"
	hexLabel     = "f1b2c3d4e5f60718f1b2c3d4e5f60718f1b2c3d4e5f60718f1b2c3d4e5f60718"
	hexPortfolio = "0112233445566778011223344556677801122334455667780112233445566778"
)

// newFixture 起一个 wasm 策略（带真实 artifact：frozen.Champion 要求
// artifact_hash 是非空 64 hex，builtin 的空串指不进冻结节）+ 登记服务。
func newFixture(t *testing.T) (*Service, *asset.Service, string, string) {
	t.Helper()
	ctx := context.Background()
	assets, err := asset.New(asset.Options{Store: asset.NewMemory()})
	require.NoError(t, err)
	def, err := assets.CreateDefinition(ctx, asset.CreateDefinitionRequest{
		Carrier:    asset.CarrierWASM,
		ABIVersion: "on_bar/2",
		Scope:      contracts.ScopeMarket,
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

	svc, err := NewService(NewMemory(), assets)
	require.NoError(t, err)
	return svc, assets, def.ID, version.VersionHash
}

// ─── 最小 wasm 夹具（与 internal/httpapi 的测试夹具同构造）─────────

func wasmWithImports(imports ...string) []byte {
	var payload []byte
	payload = appendULEB(payload, uint64(len(imports)))
	for _, imp := range imports {
		module, field, ok := strings.Cut(imp, ".")
		if !ok {
			module, field = imp, "fn"
		}
		payload = appendName(payload, module)
		payload = appendName(payload, field)
		payload = append(payload, 0x00)  // kind: func
		payload = appendULEB(payload, 0) // typeidx
	}
	out := []byte("\x00asm")
	var version [4]byte
	binary.LittleEndian.PutUint32(version[:], 1)
	out = append(out, version[:]...)
	out = append(out, 2) // import section
	out = appendULEB(out, uint64(len(payload)))
	return append(out, payload...)
}

func appendULEB(dst []byte, v uint64) []byte {
	for {
		b := byte(v & 0x7f)
		v >>= 7
		if v != 0 {
			b |= 0x80
		}
		dst = append(dst, b)
		if v == 0 {
			break
		}
	}
	return dst
}

func appendName(dst []byte, name string) []byte {
	dst = appendULEB(dst, uint64(len(name)))
	return append(dst, name...)
}

// registerInput 是合法登记坐标（builtin：无 artifact）。
func registerInput(versionHash string) RegisterInput {
	return RegisterInput{
		Version:     definition.VersionV1,
		VersionHash: versionHash,
		ProtocolRef: research.ProtocolRef{ProtocolID: "proto-mom", Version: "v1", ContentHash: hexProtocol},
		UniverseRef: research.SpecRef{ID: "universe_cn", Version: "v1", ContentHash: hexUniverse},
		LabelRef:    research.SpecRef{ID: "label_ret_5d", Version: "v1", ContentHash: hexLabel},
		SignalRefs: []contractsstrategy.SignalRef{
			{FactorID: "alpha_1d", Version: "v2"},
			{FactorID: "vol_20d", Version: "v1"},
		},
		PortfolioRef: contractsstrategy.PolicyRef{PolicyID: "equal_v1", Version: "v1", ContentHash: hexPortfolio},
		ExecutionRef: "next_open",
		CostModelRef: "fees/ashare@v1",
		ConfigHash:   hexConfig,
	}
}

// freezeInput 是合法冻结节请求（指向已登记聚合的坐标）。
func freezeInput(agg Aggregate) FreezeInput {
	return FreezeInput{
		DefinitionHash: agg.DefinitionHash,
		ArtifactHash:   agg.ArtifactHash,
		VersionHash:    agg.VersionHash,
		ProtocolRef:    "orchestration.research/protocol/m2-t4/v1",
		EvidenceID:     strings.Repeat("b", 32),
		EvidenceHash:   strings.Repeat("a", 64),
		ReviewRefs: []string{
			"report://analytics/m2/investment#1",
			"report://analytics/m2/technical#1",
		},
		ApprovedBy: "dave.approver",
		ApprovedAt: "2026-12-07T12:00:00Z",
	}
}

// TestRegisterAndReadRecompute 登记 → 读面复算相等（验收 #1）。
func TestRegisterAndReadRecompute(t *testing.T) {
	svc, _, id, versionHash := newFixture(t)
	ctx := context.Background()

	agg, reused, err := svc.RegisterDefinition(ctx, id, registerInput(versionHash))
	require.NoError(t, err)
	require.False(t, reused)
	require.True(t, isLowerHex64(agg.DefinitionHash))
	require.True(t, isLowerHex64(agg.ArtifactHash), "wasm 聚合必须带真实制品指纹")

	def, err := svc.Definition(ctx, id, agg.DefinitionHash)
	require.NoError(t, err)
	require.Equal(t, agg.DefinitionHash, def.DefinitionHash, "读面复算出的 hash 必须逐字等于存储值")
	require.Equal(t, versionHash, def.VersionHash)
	require.Equal(t, definition.VersionV1, def.Version)
	require.Equal(t, "next_open", def.ExecutionRef)
	require.NoError(t, def.ValidateSealed())
}

// TestRegisterIsIdempotentForSamePayload 同 hash 同载荷重登记 ⇒ 幂等（验收 #3）。
func TestRegisterIsIdempotentForSamePayload(t *testing.T) {
	svc, _, id, versionHash := newFixture(t)
	ctx := context.Background()

	first, _, err := svc.RegisterDefinition(ctx, id, registerInput(versionHash))
	require.NoError(t, err)
	second, reused, err := svc.RegisterDefinition(ctx, id, registerInput(versionHash))
	require.NoError(t, err)
	require.True(t, reused, "同 hash 同载荷必须幂等")
	require.Equal(t, first.DefinitionHash, second.DefinitionHash)
}

// TestRegisterRejectsConflictingPayload 同 hash 不同载荷 ⇒ definition_hash_conflict。
func TestRegisterRejectsConflictingPayload(t *testing.T) {
	svc, _, id, versionHash := newFixture(t)
	ctx := context.Background()

	_, _, err := svc.RegisterDefinition(ctx, id, registerInput(versionHash))
	require.NoError(t, err)

	// 同 hash 撞不同载荷正常不可能（hash 即内容）；这里直接改存储里的 JSON
	// 模拟「hash 语义被改 / 存储损坏」，登记面必须 409 而不是幂等。
	mem := svc.store.(*Memory)
	for hash, agg := range mem.aggregates {
		var def contractsstrategy.StrategyDefinition
		require.NoError(t, json.Unmarshal(agg.DefinitionJSON, &def))
		def.ExecutionRef = "tampered"
		payload, err := json.Marshal(def)
		require.NoError(t, err)
		agg.DefinitionJSON = payload
		mem.aggregates[hash] = agg
	}
	_, _, err = svc.RegisterDefinition(ctx, id, registerInput(versionHash))
	require.ErrorIs(t, err, ErrDefinitionHashConflict)
}

// TestReadDetectsTamperedStorage 读面必须复算：篡改存储 JSON / 坐标列 ⇒
// definition_recompute_mismatch（验收 #2；破坏验证 ① 的红源）。
func TestReadDetectsTamperedStorage(t *testing.T) {
	svc, _, id, versionHash := newFixture(t)
	ctx := context.Background()

	agg, _, err := svc.RegisterDefinition(ctx, id, registerInput(versionHash))
	require.NoError(t, err)

	t.Run("篡改定义JSON", func(t *testing.T) {
		mem := svc.store.(*Memory)
		stored := mem.aggregates[agg.DefinitionHash]
		var def contractsstrategy.StrategyDefinition
		require.NoError(t, json.Unmarshal(stored.DefinitionJSON, &def))
		def.CostModelRef = "fees/tampered@v9"
		payload, err := json.Marshal(def)
		require.NoError(t, err)
		stored.DefinitionJSON = payload
		mem.aggregates[agg.DefinitionHash] = stored

		_, err = svc.Definition(ctx, id, agg.DefinitionHash)
		require.ErrorIs(t, err, ErrRecomputeMismatch)
	})

	t.Run("篡改坐标列", func(t *testing.T) {
		mem := svc.store.(*Memory)
		stored := mem.aggregates[agg.DefinitionHash]
		stored.CostModelRef = "fees/tampered@v9"
		mem.aggregates[agg.DefinitionHash] = stored

		_, err = svc.Definition(ctx, id, agg.DefinitionHash)
		require.ErrorIs(t, err, ErrRecomputeMismatch)
	})
}

// TestReadRejectsUnknownDefinition 未登记 ⇒ definition_not_found。
func TestReadRejectsUnknownDefinition(t *testing.T) {
	svc, _, id, _ := newFixture(t)
	_, err := svc.Definition(context.Background(), id, strings.Repeat("9", 64))
	require.ErrorIs(t, err, ErrAggregateNotFound)
}

// TestFreezeLifecycle 冻结 → 重复冻结 409 → 解冻缺审计 400 → 解冻后可再冻结
// （验收 #4）。
func TestFreezeLifecycle(t *testing.T) {
	svc, _, id, versionHash := newFixture(t)
	ctx := context.Background()
	agg, _, err := svc.RegisterDefinition(ctx, id, registerInput(versionHash))
	require.NoError(t, err)

	champion, err := svc.Freeze(ctx, id, freezeInput(agg))
	require.NoError(t, err)
	require.Len(t, champion.FreezeID, 32)
	require.True(t, isLowerHex64(champion.SetHash))
	require.NoError(t, champion.Validate(), "冻结节身份必须通过契约复算")

	_, err = svc.Freeze(ctx, id, freezeInput(agg))
	require.ErrorIs(t, err, ErrAlreadyFrozen, "活跃冻结节已存在必须 409")

	// 解冻三件套缺一 ⇒ unfreeze_audit_missing。
	for _, tc := range []struct{ actor, reason, ref string }{
		{"", "维护", "ticket://ops/1"},
		{"alice", "", "ticket://ops/1"},
		{"alice", "维护", ""},
	} {
		_, err = svc.Unfreeze(ctx, id, UnfreezeAudit{Actor: tc.actor, Reason: tc.reason, Ref: tc.ref})
		require.ErrorIs(t, err, ErrUnfreezeAuditMissing)
	}

	unfrozen, err := svc.Unfreeze(ctx, id, UnfreezeAudit{Actor: "alice", Reason: "换协议", Ref: "ticket://ops/42"})
	require.NoError(t, err)
	require.NotNil(t, unfrozen.UnfrozenAt)
	require.Equal(t, "alice", unfrozen.UnfrozenBy)
	// 身份列不可变：解冻只写审计四列。
	require.Equal(t, champion.SetHash, unfrozen.Champion.SetHash)
	require.Equal(t, champion.FreezeID, unfrozen.Champion.FreezeID)
	require.Equal(t, champion.DefinitionHash, unfrozen.Champion.DefinitionHash)

	_, err = svc.Unfreeze(ctx, id, UnfreezeAudit{Actor: "alice", Reason: "again", Ref: "x://1"})
	require.ErrorIs(t, err, ErrNotFrozen, "无活跃冻结节必须 409")

	// 解冻后可再冻结（换批准时刻 ⇒ 新身份；同一批准时刻 ⇒ freeze_id 撞行幂等）。
	again := freezeInput(agg)
	again.ApprovedAt = "2026-12-07T13:00:00Z"
	champion2, err := svc.Freeze(ctx, id, again)
	require.NoError(t, err)
	require.NotEqual(t, champion.FreezeID, champion2.FreezeID)
}

// TestFrozenStateHistory 冻结节只追加：解冻后旧冻结节仍在 history 里可读。
func TestFrozenStateHistory(t *testing.T) {
	svc, _, id, versionHash := newFixture(t)
	ctx := context.Background()
	agg, _, err := svc.RegisterDefinition(ctx, id, registerInput(versionHash))
	require.NoError(t, err)

	state, err := svc.FrozenState(ctx, id)
	require.NoError(t, err)
	require.Nil(t, state.Active)
	require.Empty(t, state.History)

	first, err := svc.Freeze(ctx, id, freezeInput(agg))
	require.NoError(t, err)
	secondIn := freezeInput(agg)
	secondIn.ApprovedAt = "2026-12-07T13:00:00Z"
	_, err = svc.Freeze(ctx, id, secondIn)
	require.ErrorIs(t, err, ErrAlreadyFrozen)

	_, err = svc.Unfreeze(ctx, id, UnfreezeAudit{Actor: "alice", Reason: "r", Ref: "x://1"})
	require.NoError(t, err)
	second, err := svc.Freeze(ctx, id, secondIn)
	require.NoError(t, err)

	state, err = svc.FrozenState(ctx, id)
	require.NoError(t, err)
	require.NotNil(t, state.Active)
	require.Equal(t, second.FreezeID, state.Active.Champion.FreezeID)
	require.Len(t, state.History, 2, "旧冻结节永久可读")
	require.Equal(t, first.FreezeID, state.History[0].Champion.FreezeID)
}

// TestFreezeRejectsUnregisteredAggregate 冻结节指向未登记定义 ⇒ 409（验收 #7）；
// 指向已登记聚合但 artifact/version 不一致 ⇒ frozen_set_mismatch（不得空指）。
func TestFreezeRejectsUnregisteredAggregate(t *testing.T) {
	svc, _, id, versionHash := newFixture(t)
	ctx := context.Background()

	// 未登记：形状合法但不在账上，直接拒。
	in := freezeInput(Aggregate{DefinitionHash: strings.Repeat("9", 64)})
	in.VersionHash = strings.Repeat("f", 64)
	in.ArtifactHash = strings.Repeat("e", 64)
	_, err := svc.Freeze(ctx, id, in)
	require.ErrorIs(t, err, ErrDefinitionNotRegistered)

	// 已登记但坐标不一致：拒绝空指。
	agg, _, err := svc.RegisterDefinition(ctx, id, registerInput(versionHash))
	require.NoError(t, err)
	mismatched := freezeInput(agg)
	mismatched.VersionHash = strings.Repeat("f", 64)
	_, err = svc.Freeze(ctx, id, mismatched)
	require.ErrorIs(t, err, ErrFrozenSetMismatch)

	mismatchedArtifact := freezeInput(agg)
	mismatchedArtifact.ArtifactHash = strings.Repeat("e", 64)
	_, err = svc.Freeze(ctx, id, mismatchedArtifact)
	require.ErrorIs(t, err, ErrFrozenSetMismatch)
}

// TestFreezeRejectsInvalidShape 冻结节形状/身份缺口 fail-closed（契约复算）。
func TestFreezeRejectsInvalidShape(t *testing.T) {
	svc, _, id, versionHash := newFixture(t)
	ctx := context.Background()
	agg, _, err := svc.RegisterDefinition(ctx, id, registerInput(versionHash))
	require.NoError(t, err)

	bad := freezeInput(agg)
	bad.ReviewRefs = bad.ReviewRefs[:1] // 复核坐标 < 2
	_, err = svc.Freeze(ctx, id, bad)
	require.ErrorIs(t, err, asset.ErrInvalidParameter)

	bad = freezeInput(agg)
	bad.ApprovedAt = "2026-12-07 12:00:00" // 非 RFC3339
	_, err = svc.Freeze(ctx, id, bad)
	require.ErrorIs(t, err, asset.ErrInvalidParameter)
}

// TestFrozenRegistrationGuard 冻结期写入拒：登记不同定义 409 / 同 hash 放行
// （验收 #5；破坏验证 ③ 的红源）。
func TestFrozenRegistrationGuard(t *testing.T) {
	svc, _, id, versionHash := newFixture(t)
	ctx := context.Background()
	agg, _, err := svc.RegisterDefinition(ctx, id, registerInput(versionHash))
	require.NoError(t, err)
	_, err = svc.Freeze(ctx, id, freezeInput(agg))
	require.NoError(t, err)

	// 不同定义（换 config_hash ⇒ 换 definition_hash）⇒ strategy_frozen。
	different := registerInput(versionHash)
	different.ConfigHash = strings.Repeat("2", 64)
	_, _, err = svc.RegisterDefinition(ctx, id, different)
	require.ErrorIs(t, err, ErrStrategyFrozen)

	// 同 hash 重登记（幂等放行）。
	_, reused, err := svc.RegisterDefinition(ctx, id, registerInput(versionHash))
	require.NoError(t, err)
	require.True(t, reused)
}

// TestFrozenDeprecateGuard 冻结期 deprecate 冻结版本 ⇒ 409（验收 #6）；
// 其余版本不受影响（V2 语义边界）。
func TestFrozenDeprecateGuard(t *testing.T) {
	svc, _, id, versionHash := newFixture(t)
	ctx := context.Background()
	agg, _, err := svc.RegisterDefinition(ctx, id, registerInput(versionHash))
	require.NoError(t, err)
	_, err = svc.Freeze(ctx, id, freezeInput(agg))
	require.NoError(t, err)

	require.ErrorIs(t, svc.GuardDeprecate(ctx, id, versionHash), ErrStrategyFrozen)
	require.NoError(t, svc.GuardDeprecate(ctx, id, strings.Repeat("3", 64)))
}

// TestUnfreezeSQLTouchesOnlyAuditColumns 守卫测试（破坏验证 ② 的红源）：
// 解冻 UPDATE 的列白名单必须恰好是审计四列；SET 子句一个身份列都不许出现。
func TestUnfreezeSQLTouchesOnlyAuditColumns(t *testing.T) {
	allowed := map[string]bool{
		"unfrozen_at":     true,
		"unfrozen_by":     true,
		"unfrozen_reason": true,
		"unfrozen_ref":    true,
	}
	require.Len(t, unfreezeWritableColumns, len(allowed), "白名单不得增删列")
	for _, col := range unfreezeWritableColumns {
		require.True(t, allowed[col], "白名单列 %q 不在允许集合里（append-only 语义被改）", col)
	}

	stmt := unfreezeSQL()
	setClause := stmt[strings.Index(stmt, "SET ")+4 : strings.Index(stmt, " WHERE")]
	for _, assignment := range strings.Split(setClause, ", ") {
		col := strings.TrimSpace(strings.SplitN(assignment, " =", 2)[0])
		require.True(t, allowed[col], "解冻 UPDATE 的 SET 子句不允许出现列 %q（完整语句：%s）", col, stmt)
	}
}

// TestMemoryUnfreezeKeepsIdentityColumns 内存实现的行为守卫：解冻后身份列逐字不变。
func TestMemoryUnfreezeKeepsIdentityColumns(t *testing.T) {
	svc, _, id, versionHash := newFixture(t)
	ctx := context.Background()
	agg, _, err := svc.RegisterDefinition(ctx, id, registerInput(versionHash))
	require.NoError(t, err)
	champion, err := svc.Freeze(ctx, id, freezeInput(agg))
	require.NoError(t, err)

	before := svc.store.(*Memory).freezes[champion.FreezeID]
	_, err = svc.Unfreeze(ctx, id, UnfreezeAudit{Actor: "alice", Reason: "r", Ref: "x://1"})
	require.NoError(t, err)
	after := svc.store.(*Memory).freezes[champion.FreezeID]

	require.Equal(t, before.Champion, after.Champion)
	require.Equal(t, before.StrategyID, after.StrategyID)
	require.Nil(t, before.UnfrozenAt)
	require.NotNil(t, after.UnfrozenAt)
	require.Equal(t, "alice", after.UnfrozenBy)
}

// TestNormalizeReviewRefs 复核坐标规范化：去重升序；身份随规范化后的坐标派生。
func TestNormalizeReviewRefs(t *testing.T) {
	refs := normalizeReviewRefs([]string{
		"report://z#1", "report://a#1", "report://z#1", " report://m#1 ",
	})
	require.Equal(t, []string{"report://a#1", "report://m#1", "report://z#1"}, refs)
	require.Empty(t, normalizeReviewRefs(nil))

	// 规范化后的输入必须过 Champion.Validate（升序 + 去重）。
	champion := frozen.Champion{
		DefinitionHash: strings.Repeat("9", 64),
		ArtifactHash:   strings.Repeat("8", 64),
		VersionHash:    strings.Repeat("c", 64),
		ProtocolRef:    "proto://m2",
		EvidenceID:     strings.Repeat("b", 32),
		EvidenceHash:   strings.Repeat("a", 64),
		ReviewRefs:     normalizeReviewRefs([]string{"report://z#1", "report://a#1"}),
		ApprovedBy:     "dave",
		ApprovedAt:     "2026-12-07T12:00:00Z",
	}
	require.Error(t, champion.Validate(), "去重后少于两份复核必须被契约拒")
}

// TestServiceRejectsNilDeps 装配 fail-closed。
func TestServiceRejectsNilDeps(t *testing.T) {
	_, err := NewService(nil, nil)
	require.Error(t, err)
	assets, err := asset.New(asset.Options{Store: asset.NewMemory()})
	require.NoError(t, err)
	_, err = NewService(NewMemory(), assets)
	require.NoError(t, err)
}

// 时间夹具：服务时钟可注入（Unfreeze 的 unfrozen_at）。
func TestUnfreezeUsesInjectedClock(t *testing.T) {
	svc, _, id, versionHash := newFixture(t)
	ctx := context.Background()
	agg, _, err := svc.RegisterDefinition(ctx, id, registerInput(versionHash))
	require.NoError(t, err)
	_, err = svc.Freeze(ctx, id, freezeInput(agg))
	require.NoError(t, err)

	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	svc.WithNow(func() time.Time { return now })
	unfrozen, err := svc.Unfreeze(ctx, id, UnfreezeAudit{Actor: "a", Reason: "r", Ref: "x://1"})
	require.NoError(t, err)
	require.NotNil(t, unfrozen.UnfrozenAt)
	require.True(t, unfrozen.UnfrozenAt.Equal(now))
}
