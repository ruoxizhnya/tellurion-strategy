package definition

import (
	"context"
	"fmt"
	"strings"

	contractsstrategy "github.com/ruoxizhnya/tellurion-contracts/strategy"

	"tellurion-strategy/internal/asset"
)

// Source 是 Resolver 的唯一读面注入：给出「已解析的资产身份」。
//
// 生产实现把 `asset.Service` 的 resolve 语义（按显式 `version_hash` / `artifact_hash`
// 查表，`carrier=builtin` 只按版本查）包一层；测试注入闭包，**单测不依赖 PG**。
// 回调签名里没有「latest」这个概念：版本必须由调用方显式 pin（见 `Resolver.Resolve`）。
type Source func(ctx context.Context, strategyID string) (asset.Version, *asset.Artifact, error)

// Resolver 把「已解析的资产身份」装配成 `StrategyDefinition`。
//
// 它不新造「取最新版本」逻辑：`base.AssetVersion.VersionHash` 必须显式给出，
// 读面返回的版本与之不一致即拒绝（`ErrDefinitionVersionMismatch`）。这直接落
// 设计 §5.1 不变量 3 与 §4.2 规则 1「不得回退到最新定义」。
type Resolver struct {
	source Source
	base   Input
}

// NewResolver 装配解析器。
//
// base 提供除 `AssetVersion` / `Artifact` 之外的全部坐标（策略 ID、各 ref、
// `config_hash` 等）；`base.AssetVersion.VersionHash` 是**显式 pin**，不能为空。
func NewResolver(source Source, base Input) (*Resolver, error) {
	if source == nil {
		return nil, fmt.Errorf("%w: 缺少读面注入（没有读面就没有身份来源）",
			ErrDefinitionIdentityUnavailable)
	}
	if strings.TrimSpace(base.AssetVersion.VersionHash) == "" {
		return nil, fmt.Errorf("%w: base.AssetVersion.VersionHash 为空（必须显式 pin，"+
			"禁止 latest 兜底）", ErrDefinitionIdentityUnavailable)
	}
	return &Resolver{source: source, base: base}, nil
}

// Resolve 读回资产身份并装配密封的 `StrategyDefinition`。
//
// 读回的 `version_hash` 必须等于显式 pin：不一致时拒绝而不是「按读回的为准」，
// 避免调用方以为在装配 A 版、实际拿到 B 版。
func (r *Resolver) Resolve(ctx context.Context, strategyID string) (contractsstrategy.StrategyDefinition, error) {
	var zero contractsstrategy.StrategyDefinition

	if r == nil || r.source == nil {
		return zero, fmt.Errorf("%w: resolver 未注入读面", ErrDefinitionIdentityUnavailable)
	}
	if strings.TrimSpace(strategyID) == "" {
		return zero, fmt.Errorf("%w: strategy_id 为空", ErrDefinitionIdentityUnavailable)
	}

	pinned := r.base.AssetVersion.VersionHash
	version, artifact, err := r.source(ctx, strategyID)
	if err != nil {
		return zero, fmt.Errorf("definition: 读回资产身份失败：%w", err)
	}
	if version.VersionHash != pinned {
		return zero, fmt.Errorf("%w: 显式 pin=%s，读回=%s（不做 latest 兜底）",
			ErrDefinitionVersionMismatch, pinned, version.VersionHash)
	}

	in := r.base
	in.StrategyID = strategyID
	in.AssetVersion = version
	in.Artifact = artifact
	return Build(in)
}
