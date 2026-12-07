package definition_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/ruoxizhnya/tellurion-contracts/research"
	contractsstrategy "github.com/ruoxizhnya/tellurion-contracts/strategy"
	"github.com/stretchr/testify/require"

	contracts "github.com/ruoxizhnya/tellurion-contracts/engine"

	"tellurion-strategy/internal/asset"
	"tellurion-strategy/internal/definition"
)

// 固定的 64 位小写 hex 字面量：golden 用它们钉住字节，改动即换 hash。
const (
	hexVersion   = "a1b2c3d4e5f60718a1b2c3d4e5f60718a1b2c3d4e5f60718a1b2c3d4e5f60718"
	hexArtifact  = "b1b2c3d4e5f60718b1b2c3d4e5f60718b1b2c3d4e5f60718b1b2c3d4e5f60718"
	hexConfig    = "c1b2c3d4e5f60718c1b2c3d4e5f60718c1b2c3d4e5f60718c1b2c3d4e5f60718"
	hexProtocol  = "d1b2c3d4e5f60718d1b2c3d4e5f60718d1b2c3d4e5f60718d1b2c3d4e5f60718"
	hexUniverse  = "e1b2c3d4e5f60718e1b2c3d4e5f60718e1b2c3d4e5f60718e1b2c3d4e5f60718"
	hexLabel     = "f1b2c3d4e5f60718f1b2c3d4e5f60718f1b2c3d4e5f60718f1b2c3d4e5f60718"
	hexPortfolio = "0112233445566778011223344556677801122334455667780112233445566778"
)

// goldenInput 是 TestDefinitionGolden 的固定输入（builtin：无 artifact）。
//
// 值刻意全部不同：若 canonical 里少了/多了/串了某个字段，字面量比对必红。
func goldenInput() definition.Input {
	return definition.Input{
		StrategyID: "mom_v1",
		Version:    definition.VersionV1,
		AssetVersion: asset.Version{
			StrategyID:  "mom_v1",
			VersionHash: hexVersion,
			Carrier:     asset.CarrierBuiltin,
		},
		ProtocolRef: research.ProtocolRef{
			ProtocolID:  "proto-mom",
			Version:     "v1",
			ContentHash: hexProtocol,
		},
		UniverseRef: research.SpecRef{
			ID:          "universe_cn",
			Version:     "v1",
			ContentHash: hexUniverse,
		},
		LabelRef: research.SpecRef{
			ID:          "label_ret_5d",
			Version:     "v1",
			ContentHash: hexLabel,
		},
		SignalRefs: []contractsstrategy.SignalRef{
			{FactorID: "alpha_1d", Version: "v2"},
			{FactorID: "vol_20d", Version: "v1"},
		},
		PortfolioRef: contractsstrategy.PolicyRef{
			PolicyID:    "equal_v1",
			Version:     "v1",
			ContentHash: hexPortfolio,
		},
		ExecutionRef: "next_open",
		CostModelRef: "fees/ashare@v1",
		ConfigHash:   hexConfig,
	}
}

// TestDefinitionAssemblyFromAsset 从既有 asset.Version 装配成功，hash 形状合法。
func TestDefinitionAssemblyFromAsset(t *testing.T) {
	d, err := definition.Build(goldenInput())
	require.NoError(t, err)

	require.Equal(t, "mom_v1", d.StrategyID)
	require.Equal(t, definition.VersionV1, d.Version)
	require.Equal(t, hexVersion, d.VersionHash, "version_hash 必须原样取自 asset.Version")
	require.Equal(t, "", d.CodeArtifactHash, "builtin 无独立字节码")
	require.True(t, isLowerHex64(d.DefinitionHash), "definition_hash 必须是 64 位小写 hex，得到 %q", d.DefinitionHash)
	require.NoError(t, d.ValidateSealed())

	// nil 风控引用不能被「补」成空串以外的任何东西。
	require.Nil(t, d.RiskPolicyRef)
}

// TestDefinitionHashDeterministic 同输入两次同 hash；signal_refs 换顺序仍同 hash。
func TestDefinitionHashDeterministic(t *testing.T) {
	first, err := definition.Build(goldenInput())
	require.NoError(t, err)
	second, err := definition.Build(goldenInput())
	require.NoError(t, err)
	require.Equal(t, first.DefinitionHash, second.DefinitionHash)

	reordered := goldenInput()
	reordered.SignalRefs = []contractsstrategy.SignalRef{
		{FactorID: "vol_20d", Version: "v1"},
		{FactorID: "alpha_1d", Version: "v2"},
	}
	third, err := definition.Build(reordered)
	require.NoError(t, err)
	require.Equal(t, first.DefinitionHash, third.DefinitionHash,
		"signal_refs 按 factor_id 升序编码：换顺序不得换 hash")

	// 排序不得改写调用方切片。
	require.Equal(t, "vol_20d", reordered.SignalRefs[0].FactorID)
}

// TestDefinitionGolden 固定输入 → canonical 字节字面量 + hash 字面量。
//
// 字节与 hash 都是手写钉死的：字段序、键名、null 写法、空串 artifact hash 全在这里
// 被冻住。改任何一个都要先改设计文档（§2 / §3.2），再改这两条字面量。
func TestDefinitionGolden(t *testing.T) {
	const goldenCanonical = `{"strategy_id":"mom_v1","version":"v1","protocol_ref":{"protocol_id":"proto-mom","version":"v1","content_hash":"d1b2c3d4e5f60718d1b2c3d4e5f60718d1b2c3d4e5f60718d1b2c3d4e5f60718"},"universe_ref":{"id":"universe_cn","version":"v1","content_hash":"e1b2c3d4e5f60718e1b2c3d4e5f60718e1b2c3d4e5f60718e1b2c3d4e5f60718"},"label_ref":{"id":"label_ret_5d","version":"v1","content_hash":"f1b2c3d4e5f60718f1b2c3d4e5f60718f1b2c3d4e5f60718f1b2c3d4e5f60718"},"signal_refs":[{"factor_id":"alpha_1d","version":"v2"},{"factor_id":"vol_20d","version":"v1"}],"portfolio_ref":{"policy_id":"equal_v1","version":"v1","content_hash":"0112233445566778011223344556677801122334455667780112233445566778"},"risk_policy_ref":null,"execution_ref":"next_open","cost_model_ref":"fees/ashare@v1","code_artifact_hash":"","version_hash":"a1b2c3d4e5f60718a1b2c3d4e5f60718a1b2c3d4e5f60718a1b2c3d4e5f60718","config_hash":"c1b2c3d4e5f60718c1b2c3d4e5f60718c1b2c3d4e5f60718c1b2c3d4e5f60718"}`

	const goldenHash = "2374251919ccba44b8497521152b28ec6ddd27b853143b1551e4fb48675e84f8"

	d, err := definition.Build(goldenInput())
	require.NoError(t, err)

	bytes, err := definition.CanonicalBytes(d)
	require.NoError(t, err)
	require.Equal(t, goldenCanonical, string(bytes))

	// hash 独立核算过：sha256("tellurion.strategy.definition/v1\n" + 上面那串字节)。
	require.Equal(t, goldenHash, d.DefinitionHash)

	require.Equal(t, DomainStrategyDefinitionLiteral, definition.DomainStrategyDefinition,
		"域标签逐字节冻结：改它 = 历史 definition_hash 全失效")
}

// DomainStrategyDefinitionLiteral 是域标签的字面量（与设计 §3.3 逐字节一致）。
const DomainStrategyDefinitionLiteral = "tellurion.strategy.definition/v1"

// TestDefinitionRejectsEmptyVersionHash 空 version_hash 即拒（不给任何默认值）。
func TestDefinitionRejectsEmptyVersionHash(t *testing.T) {
	in := goldenInput()
	in.AssetVersion.VersionHash = ""

	_, err := definition.Build(in)
	require.Error(t, err)
	require.True(t, errors.Is(err, definition.ErrDefinitionIdentityUnavailable),
		"want ErrDefinitionIdentityUnavailable，得到 %v", err)
}

// TestDefinitionRejectsEmptyConfigHash 空 config_hash 不是「无参数」的合法表示。
func TestDefinitionRejectsEmptyConfigHash(t *testing.T) {
	in := goldenInput()
	in.ConfigHash = ""

	_, err := definition.Build(in)
	require.Error(t, err)
	require.True(t, errors.Is(err, definition.ErrDefinitionConfigIdentityMissing),
		"want ErrDefinitionConfigIdentityMissing，得到 %v", err)
}

// TestDefinitionArtifactMismatch artifact 与版本身份不一致即拒。
func TestDefinitionArtifactMismatch(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*definition.Input)
	}{
		{
			name: "artifact_hash 非 64 位小写 hex",
			mutate: func(in *definition.Input) {
				in.Artifact.ArtifactHash = "B1B2C3D4E5F60718"
			},
		},
		{
			name: "artifact strategy_id 与输入不符",
			mutate: func(in *definition.Input) {
				in.Artifact.StrategyID = "other_v1"
			},
		},
		{
			name: "artifact version_hash 与资产版本不符",
			mutate: func(in *definition.Input) {
				in.Artifact.VersionHash = hexArtifact
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := goldenInput()
			in.Artifact = &asset.Artifact{
				StrategyID:   "mom_v1",
				VersionHash:  hexVersion,
				ArtifactHash: hexArtifact,
				Carrier:      asset.CarrierWASM,
			}
			tc.mutate(&in)

			_, err := definition.Build(in)
			require.Error(t, err)
			require.True(t, errors.Is(err, definition.ErrDefinitionArtifactMismatch),
				"want ErrDefinitionArtifactMismatch，得到 %v", err)
		})
	}
}

// TestDefinitionBuiltinHasEmptyArtifactHash builtin（Artifact == nil）装配成功且 hash 为空串。
func TestDefinitionBuiltinHasEmptyArtifactHash(t *testing.T) {
	builtin, err := definition.Build(goldenInput())
	require.NoError(t, err)
	require.Equal(t, "", builtin.CodeArtifactHash)
	require.Contains(t, string(mustCanonical(t, builtin)), `"code_artifact_hash":""`)

	withArtifact := goldenInput()
	withArtifact.Artifact = &asset.Artifact{
		StrategyID:   "mom_v1",
		VersionHash:  hexVersion,
		ArtifactHash: hexArtifact,
		Carrier:      asset.CarrierWASM,
	}
	sealed, err := definition.Build(withArtifact)
	require.NoError(t, err)
	require.Equal(t, hexArtifact, sealed.CodeArtifactHash,
		"非 nil 时 code_artifact_hash 必须等于 Artifact.ArtifactHash")
	require.NotEqual(t, builtin.DefinitionHash, sealed.DefinitionHash,
		"字节码身份不同 ⇒ 聚合身份必须不同")
}

// TestAssetDefinitionUnchanged 钉住「本仓没改 asset.Definition / version_hash 口径」。
//
// 两条腿：①asset.Definition 字段集逐字不变；②复跑既有金标
// TestVersionHash_MatchesContractGoldenVector 的向量（期望值**原样照抄**，不改）。
func TestAssetDefinitionUnchanged(t *testing.T) {
	got := make([]string, 0, 11)
	typ := reflect.TypeOf(asset.Definition{})
	for i := 0; i < typ.NumField(); i++ {
		got = append(got, typ.Field(i).Name)
	}
	require.Equal(t, []string{
		"ID",
		"Carrier",
		"ABIVersion",
		"Scope",
		"Capability",
		"Entry",
		"ActiveVersionHash",
		"ActiveArtifactHash",
		"BaselineEstablished",
		"CreatedAt",
		"UpdatedAt",
	}, got, "asset.Definition 字段集被改动：M1 明令不改义该类型")

	// version_hash 金标（向量与期望值抄自 internal/asset/asset_test.go，未改动）。
	gotHash, err := asset.VersionHash(versionHashGoldenInput())
	require.NoError(t, err)
	require.Equal(t, "0e6ad53637ce43742804fe325d97b6799372fe03319f1020fc26f0d748d68412", gotHash,
		"version_hash 口径漂移：历史版本留痕全部失效")
}

// TestResolverRequiresExplicitVersionPin 读面必须显式 pin，不许「取最新版本」。
func TestResolverRequiresExplicitVersionPin(t *testing.T) {
	base := goldenInput()
	base.AssetVersion.VersionHash = ""
	_, err := definition.NewResolver(func(context.Context, string) (asset.Version, *asset.Artifact, error) {
		return asset.Version{}, nil, nil
	}, base)
	require.True(t, errors.Is(err, definition.ErrDefinitionIdentityUnavailable),
		"want ErrDefinitionIdentityUnavailable，得到 %v", err)

	_, err = definition.NewResolver(nil, goldenInput())
	require.True(t, errors.Is(err, definition.ErrDefinitionIdentityUnavailable))
}

// TestResolverRejectsVersionDrift 读回的版本与显式 pin 不一致即拒（不静默改用读回值）。
func TestResolverRejectsVersionDrift(t *testing.T) {
	drifted := asset.Version{StrategyID: "mom_v1", VersionHash: hexArtifact, Carrier: asset.CarrierBuiltin}
	r, err := definition.NewResolver(func(context.Context, string) (asset.Version, *asset.Artifact, error) {
		return drifted, nil, nil
	}, goldenInput())
	require.NoError(t, err)

	_, err = r.Resolve(context.Background(), "mom_v1")
	require.True(t, errors.Is(err, definition.ErrDefinitionVersionMismatch),
		"want ErrDefinitionVersionMismatch，得到 %v", err)
}

// TestResolverSealsFromSource 读面与 pin 一致时装配成功，且与直接 Build 同 hash。
func TestResolverSealsFromSource(t *testing.T) {
	pinned := asset.Version{StrategyID: "mom_v1", VersionHash: hexVersion, Carrier: asset.CarrierBuiltin}
	r, err := definition.NewResolver(func(context.Context, string) (asset.Version, *asset.Artifact, error) {
		return pinned, nil, nil
	}, goldenInput())
	require.NoError(t, err)

	got, err := r.Resolve(context.Background(), "mom_v1")
	require.NoError(t, err)
	want, err := definition.Build(goldenInput())
	require.NoError(t, err)
	require.Equal(t, want.DefinitionHash, got.DefinitionHash)

	_, err = r.Resolve(context.Background(), "")
	require.True(t, errors.Is(err, definition.ErrDefinitionIdentityUnavailable))
}

// TestDefinitionFailClosedSentinels 逐条钉住 fail-closed：每一类缺口都有自己的哨兵。
//
// 与上面按名字要求的用例互补：这里覆盖「引用缺字段 / 版本不支持 / 形状非法 /
// 资产版本串号」等分支，保证没有一条缺口会静默落成空串或默认值。
func TestDefinitionFailClosedSentinels(t *testing.T) {
	blankRisk := ""
	ref := research.SpecRef{ID: "universe_cn", Version: "v1", ContentHash: hexUniverse}
	proto := research.ProtocolRef{ProtocolID: "proto-mom", Version: "v1", ContentHash: hexProtocol}
	policy := contractsstrategy.PolicyRef{PolicyID: "equal_v1", Version: "v1", ContentHash: hexPortfolio}

	tests := []struct {
		name   string
		mutate func(*definition.Input)
		want   error
	}{
		{
			name:   "version 不是 v1",
			mutate: func(in *definition.Input) { in.Version = "v2" },
			want:   definition.ErrDefinitionVersionUnsupported,
		},
		{
			name:   "strategy_id 为空",
			mutate: func(in *definition.Input) { in.StrategyID = " " },
			want:   definition.ErrDefinitionIdentityUnavailable,
		},
		{
			name:   "version_hash 非 64 位小写 hex",
			mutate: func(in *definition.Input) { in.AssetVersion.VersionHash = strings.Repeat("A", 64) },
			want:   definition.ErrDefinitionShapeInvalid,
		},
		{
			name:   "资产版本的 strategy_id 与输入不符",
			mutate: func(in *definition.Input) { in.AssetVersion.StrategyID = "other_v1" },
			want:   definition.ErrDefinitionVersionMismatch,
		},
		{
			name:   "config_hash 非 64 位小写 hex",
			mutate: func(in *definition.Input) { in.ConfigHash = "too-short" },
			want:   definition.ErrDefinitionShapeInvalid,
		},
		{
			name: "protocol_ref 缺 content_hash",
			mutate: func(in *definition.Input) {
				in.ProtocolRef = research.ProtocolRef{ProtocolID: proto.ProtocolID, Version: proto.Version}
			},
			want: definition.ErrDefinitionRefMissing,
		},
		{
			name: "universe_ref 缺 id",
			mutate: func(in *definition.Input) {
				in.UniverseRef = research.SpecRef{Version: ref.Version, ContentHash: ref.ContentHash}
			},
			want: definition.ErrDefinitionRefMissing,
		},
		{
			name:   "label_ref 缺 version",
			mutate: func(in *definition.Input) { in.LabelRef = research.SpecRef{ID: ref.ID, ContentHash: ref.ContentHash} },
			want:   definition.ErrDefinitionRefMissing,
		},
		{
			name:   "signal_refs 为空",
			mutate: func(in *definition.Input) { in.SignalRefs = nil },
			want:   definition.ErrDefinitionRefMissing,
		},
		{
			name: "portfolio_ref 缺 content_hash",
			mutate: func(in *definition.Input) {
				in.PortfolioRef = contractsstrategy.PolicyRef{PolicyID: policy.PolicyID, Version: policy.Version}
			},
			want: definition.ErrDefinitionRefMissing,
		},
		{
			name:   "risk_policy_ref 是空白串",
			mutate: func(in *definition.Input) { in.RiskPolicyRef = &blankRisk },
			want:   definition.ErrDefinitionRefMissing,
		},
		{
			name:   "execution_ref 为空白",
			mutate: func(in *definition.Input) { in.ExecutionRef = " " },
			want:   definition.ErrDefinitionRefMissing,
		},
		{
			name:   "cost_model_ref 为空白",
			mutate: func(in *definition.Input) { in.CostModelRef = "" },
			want:   definition.ErrDefinitionRefMissing,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := goldenInput()
			tc.mutate(&in)

			_, err := definition.Build(in)
			require.Error(t, err)
			require.True(t, errors.Is(err, tc.want), "want %v，得到 %v", tc.want, err)
		})
	}

	// signal_refs 重复 factor_id 由形状 Validate 拒绝（不做「最新版本」解析）；
	// 形状判定的真相在 contracts，本仓不复述一份（故这里只断言拒绝，不断言专属哨兵）。
	dup := goldenInput()
	dup.SignalRefs = []contractsstrategy.SignalRef{
		{FactorID: "alpha_1d", Version: "v1"},
		{FactorID: "alpha_1d", Version: "v2"},
		{FactorID: "vol_20d", Version: "v1"},
	}
	_, err := definition.Build(dup)
	require.Error(t, err)
	require.Contains(t, err.Error(), `factor_id="alpha_1d"`, "得到 %v", err)

	// 非 nil 风控引用：canonical 写字符串而不是 null，且与 nil 版本不同 hash。
	bound := goldenInput()
	riskRef := "risk.rules@v1"
	bound.RiskPolicyRef = &riskRef
	sealed, err := definition.Build(bound)
	require.NoError(t, err)
	require.Contains(t, string(mustCanonical(t, sealed)), `"risk_policy_ref":"risk.rules@v1"`)
	unbound, err := definition.Build(goldenInput())
	require.NoError(t, err)
	require.NotEqual(t, unbound.DefinitionHash, sealed.DefinitionHash)
}

// TestResolverWrapsSourceError 读面报错必须原样包装上抛（不许吞成「没有版本」）。
func TestResolverWrapsSourceError(t *testing.T) {
	sentinel := errors.New("store: connection refused")
	r, err := definition.NewResolver(func(context.Context, string) (asset.Version, *asset.Artifact, error) {
		return asset.Version{}, nil, sentinel
	}, goldenInput())
	require.NoError(t, err)

	_, err = r.Resolve(context.Background(), "mom_v1")
	require.True(t, errors.Is(err, sentinel), "得到 %v", err)
}

// mustCanonical 是测试里的 canonical 字节取用（失败即停止）。
func mustCanonical(t *testing.T, d contractsstrategy.StrategyDefinition) []byte {
	t.Helper()
	bytes, err := definition.CanonicalBytes(d)
	require.NoError(t, err)
	return bytes
}

// isLowerHex64 复述「64 位小写 hex」判据（测试侧独立实现，不借被测代码）。
func isLowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	return strings.Trim(s, "0123456789abcdef") == ""
}

// versionHashGoldenInput 是 asset 金标向量的输入（与 internal/asset/asset_test.go 一致）。
func versionHashGoldenInput() contracts.StrategyVersionInput {
	return contracts.StrategyVersionInput{
		StrategyID: "s1",
		Carrier:    string(asset.CarrierWASM),
		ABIVersion: "on_bar/1",
		Scope:      contracts.ScopeSymbol,
		Entry:      "OnBar",
		Source:     "x",
	}
}
