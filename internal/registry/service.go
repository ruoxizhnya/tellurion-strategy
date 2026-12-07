package registry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/frozen"
	"github.com/ruoxizhnya/tellurion-contracts/research"
	contractsstrategy "github.com/ruoxizhnya/tellurion-contracts/strategy"

	"tellurion-strategy/internal/asset"
	"tellurion-strategy/internal/definition"
)

// Service 是定义聚合登记读面与冠军冻结点背后的服务语义。
type Service struct {
	store  Store
	assets *asset.Service
	now    func() time.Time
}

// NewService 装配服务。assets 提供 `definition.Resolver` 的读面注入
// （VersionFor / ArtifactForVersion，全部显式 pin、无 latest）。
func NewService(store Store, assets *asset.Service) (*Service, error) {
	if store == nil {
		return nil, fmt.Errorf("%w: registry store is required", asset.ErrInvalidParameter)
	}
	if assets == nil {
		return nil, fmt.Errorf("%w: asset service is required (definition recompute needs an asset read face)", asset.ErrInvalidParameter)
	}
	return &Service{
		store:  store,
		assets: assets,
		now:    func() time.Time { return time.Now().UTC() },
	}, nil
}

// WithNow 覆盖时钟（测试注入；生产用 UTC 墙钟）。
func (s *Service) WithNow(now func() time.Time) *Service {
	if now != nil {
		s.now = now
	}
	return s
}

// RegisterInput 是登记请求的坐标字段（`definition.Input` 除 `AssetVersion` /
// `Artifact` 之外的全部字段；`VersionHash` 必填 = 显式 pin，禁 latest）。
type RegisterInput struct {
	Version       string
	VersionHash   string
	ProtocolRef   research.ProtocolRef
	UniverseRef   research.SpecRef
	LabelRef      research.SpecRef
	SignalRefs    []contractsstrategy.SignalRef
	PortfolioRef  contractsstrategy.PolicyRef
	RiskPolicyRef *string
	ExecutionRef  string
	CostModelRef  string
	ConfigHash    string
}

// RegisterDefinition 装配并登记一个密封的策略定义聚合。
//
// 流程：资产读面读回显式 pin 的版本 → `definition.Resolver.Resolve` 密封 →
// 冻结期写入拒 → 同 hash 幂等 / 冲突判定 → 落行。
// reused=true 表示同 definition_hash 同载荷重登记（幂等 200）。
func (s *Service) RegisterDefinition(ctx context.Context, strategyID string, in RegisterInput) (Aggregate, bool, error) {
	strategyID = strings.TrimSpace(strategyID)
	if strategyID == "" {
		return Aggregate{}, false, fmt.Errorf("%w: strategy id is required", asset.ErrInvalidParameter)
	}
	pin := strings.TrimSpace(in.VersionHash)
	base := definition.Input{
		StrategyID:    strategyID,
		Version:       strings.TrimSpace(in.Version),
		AssetVersion:  asset.Version{VersionHash: pin},
		ProtocolRef:   in.ProtocolRef,
		UniverseRef:   in.UniverseRef,
		LabelRef:      in.LabelRef,
		SignalRefs:    append([]contractsstrategy.SignalRef(nil), in.SignalRefs...),
		PortfolioRef:  in.PortfolioRef,
		RiskPolicyRef: in.RiskPolicyRef,
		ExecutionRef:  in.ExecutionRef,
		CostModelRef:  in.CostModelRef,
		ConfigHash:    in.ConfigHash,
	}

	// Source 回调（照 internal/definition/resolver.go 的形状包一层）：读回显式
	// pin 的版本；builtin 无独立字节码（nil artifact），wasm / so 必须有 artifact
	// 且版本多工具链时拒绝歧义（不给「随便挑一个」的口子）。
	source := func(ctx context.Context, sid string) (asset.Version, *asset.Artifact, error) {
		v, err := s.assets.VersionFor(ctx, sid, pin)
		if err != nil {
			return asset.Version{}, nil, err
		}
		if v.Carrier == asset.CarrierBuiltin {
			return v, nil, nil
		}
		a, err := s.assets.ArtifactForVersion(ctx, sid, pin, "")
		if err != nil {
			return asset.Version{}, nil, err
		}
		return v, &a, nil
	}
	resolver, err := definition.NewResolver(source, base)
	if err != nil {
		return Aggregate{}, false, err
	}
	sealed, err := resolver.Resolve(ctx, strategyID)
	if err != nil {
		return Aggregate{}, false, err
	}

	// 冻结期写入拒（设计 §3.5）：活跃冻结节存在时，同 definition_hash 的重登记
	// 幂等放行，不同定义一律拒——冻结锁的是策略身份，不是「不许写表」。
	if active, ok, err := s.store.ActiveFreeze(ctx, strategyID); err != nil {
		return Aggregate{}, false, err
	} else if ok && active.Champion.DefinitionHash != sealed.DefinitionHash {
		return Aggregate{}, false, fmt.Errorf("%w: strategy %s is frozen on definition %s; refusing to register a different definition",
			ErrStrategyFrozen, strategyID, active.Champion.DefinitionHash)
	}

	payload, err := json.Marshal(sealed)
	if err != nil {
		return Aggregate{}, false, fmt.Errorf("%w: sealed definition does not marshal: %v", asset.ErrInvalidDefinition, err)
	}
	agg := Aggregate{
		DefinitionHash: sealed.DefinitionHash,
		StrategyID:     strategyID,
		VersionHash:    sealed.VersionHash,
		ArtifactHash:   sealed.CodeArtifactHash,
		ConfigHash:     sealed.ConfigHash,
		ProtocolRef:    in.ProtocolRef,
		UniverseRef:    in.UniverseRef,
		LabelRef:       in.LabelRef,
		SignalRefs:     append([]contractsstrategy.SignalRef(nil), sealed.SignalRefs...),
		PortfolioRef:   sealed.PortfolioRef,
		RiskPolicyRef:  sealed.RiskPolicyRef,
		ExecutionRef:   sealed.ExecutionRef,
		CostModelRef:   sealed.CostModelRef,
		DefinitionJSON: payload,
	}
	created, err := s.store.SaveAggregate(ctx, agg)
	if err != nil {
		return Aggregate{}, false, err
	}
	if !created {
		// 同 hash 同载荷 ⇒ 幂等；不同 shape 撞同 hash 不可能（hash 即内容），
		// 撞上即存储损坏——逐字比对，不等 ⇒ 409。
		existing, err := s.store.GetAggregate(ctx, strategyID, sealed.DefinitionHash)
		if err != nil {
			return Aggregate{}, false, err
		}
		if !sameDefinitionJSON(existing.DefinitionJSON, payload) {
			return Aggregate{}, false, fmt.Errorf("%w: definition %s", ErrDefinitionHashConflict, sealed.DefinitionHash)
		}
		return existing, true, nil
	}
	return agg, false, nil
}

// Definition 是读面：按 (strategy_id, definition_hash) 返回**复算过的**密封定义。
//
// 复算 = 用存储的坐标字段重建 `Input` → `definition.Build` → definition_hash
// 必须逐字等于存储值，且重算结果与存储 JSON 语义一致。不等 ⇒ 503
// `definition_recompute_mismatch`：这是存储损坏的信号，不得静默返回。
func (s *Service) Definition(ctx context.Context, strategyID, definitionHash string) (contractsstrategy.StrategyDefinition, error) {
	strategyID = strings.TrimSpace(strategyID)
	definitionHash = strings.TrimSpace(definitionHash)
	if strategyID == "" || definitionHash == "" {
		return contractsstrategy.StrategyDefinition{}, fmt.Errorf("%w: strategy id and definition_hash are required", asset.ErrInvalidParameter)
	}
	agg, err := s.store.GetAggregate(ctx, strategyID, definitionHash)
	if err != nil {
		return contractsstrategy.StrategyDefinition{}, err
	}
	return s.recompute(agg)
}

// recompute 从聚合行坐标复算密封定义（登记与读面共用同一派生路径）。
func (s *Service) recompute(agg Aggregate) (contractsstrategy.StrategyDefinition, error) {
	in := definition.Input{
		StrategyID:    agg.StrategyID,
		Version:       definition.VersionV1,
		AssetVersion:  asset.Version{StrategyID: agg.StrategyID, VersionHash: agg.VersionHash},
		ProtocolRef:   agg.ProtocolRef,
		UniverseRef:   agg.UniverseRef,
		LabelRef:      agg.LabelRef,
		SignalRefs:    append([]contractsstrategy.SignalRef(nil), agg.SignalRefs...),
		PortfolioRef:  agg.PortfolioRef,
		RiskPolicyRef: agg.RiskPolicyRef,
		ExecutionRef:  agg.ExecutionRef,
		CostModelRef:  agg.CostModelRef,
		ConfigHash:    agg.ConfigHash,
	}
	if agg.ArtifactHash != "" {
		// 非 builtin：重建的 artifact 身份必须与版本一致（Build 会逐项核对）。
		in.Artifact = &asset.Artifact{
			StrategyID:   agg.StrategyID,
			VersionHash:  agg.VersionHash,
			ArtifactHash: agg.ArtifactHash,
		}
	}
	sealed, err := definition.Build(in)
	if err != nil {
		return contractsstrategy.StrategyDefinition{}, fmt.Errorf("%w: recompute from stored coordinates failed: %v", ErrRecomputeMismatch, err)
	}
	if sealed.DefinitionHash != agg.DefinitionHash {
		return contractsstrategy.StrategyDefinition{}, fmt.Errorf("%w: recomputed definition_hash %s does not equal the stored %s",
			ErrRecomputeMismatch, sealed.DefinitionHash, agg.DefinitionHash)
	}
	payload, err := json.Marshal(sealed)
	if err != nil {
		return contractsstrategy.StrategyDefinition{}, fmt.Errorf("%w: recomputed definition does not marshal: %v", ErrRecomputeMismatch, err)
	}
	if !sameDefinitionJSON(agg.DefinitionJSON, payload) {
		return contractsstrategy.StrategyDefinition{}, fmt.Errorf("%w: stored definition_json differs from the recomputed definition", ErrRecomputeMismatch)
	}
	return sealed, nil
}

// FreezeInput 是冻结节请求字段（不含 freeze_id / set_hash：两个身份一律契约复算）。
type FreezeInput struct {
	DefinitionHash string
	ArtifactHash   string
	VersionHash    string
	ProtocolRef    string
	EvidenceID     string
	EvidenceHash   string
	ReviewRefs     []string
	ApprovedBy     string
	ApprovedAt     string
}

// Freeze 追加一个冠军冻结节。
//
// 身份链：`ComputeSetHash` → `ComputeFreezeID` → `Validate`（全部 contracts
// frozen，不自造）→ 校验冻结节指到**已登记**的聚合且 artifact / version 与登记
// 行一致 → 活跃冻结节唯一 → 落行。
func (s *Service) Freeze(ctx context.Context, strategyID string, in FreezeInput) (frozen.Champion, error) {
	strategyID = strings.TrimSpace(strategyID)
	if strategyID == "" {
		return frozen.Champion{}, fmt.Errorf("%w: strategy id is required", asset.ErrInvalidParameter)
	}
	champion := frozen.Champion{
		DefinitionHash: strings.TrimSpace(in.DefinitionHash),
		ArtifactHash:   strings.TrimSpace(in.ArtifactHash),
		VersionHash:    strings.TrimSpace(in.VersionHash),
		ProtocolRef:    strings.TrimSpace(in.ProtocolRef),
		EvidenceID:     strings.TrimSpace(in.EvidenceID),
		EvidenceHash:   strings.TrimSpace(in.EvidenceHash),
		ReviewRefs:     normalizeReviewRefs(in.ReviewRefs),
		ApprovedBy:     strings.TrimSpace(in.ApprovedBy),
		ApprovedAt:     strings.TrimSpace(in.ApprovedAt),
	}
	// 身份一律契约复算：任何一项拼不出来（空 / 形状非法）都在这里或 Validate
	// 里 fail-closed，不得自报。
	setHash, err := champion.ComputeSetHash()
	if err != nil {
		return frozen.Champion{}, fmt.Errorf("%w: %v", asset.ErrInvalidParameter, err)
	}
	champion.SetHash = setHash
	freezeID, err := frozen.ComputeFreezeID(setHash, champion.ApprovedBy, champion.ApprovedAt)
	if err != nil {
		return frozen.Champion{}, fmt.Errorf("%w: %v", asset.ErrInvalidParameter, err)
	}
	champion.FreezeID = freezeID
	if err := champion.Validate(); err != nil {
		return frozen.Champion{}, fmt.Errorf("%w: %v", asset.ErrInvalidParameter, err)
	}

	// 冻结节必须指到已登记的聚合（不得空指），且 artifact / version 与登记行一致。
	agg, err := s.store.GetAggregate(ctx, strategyID, champion.DefinitionHash)
	if err != nil {
		if isNotFound(err) {
			return frozen.Champion{}, fmt.Errorf("%w: definition %s is not registered for strategy %s",
				ErrDefinitionNotRegistered, champion.DefinitionHash, strategyID)
		}
		return frozen.Champion{}, err
	}
	if agg.ArtifactHash != champion.ArtifactHash || agg.VersionHash != champion.VersionHash {
		return frozen.Champion{}, fmt.Errorf("%w: freeze points at (version=%s, artifact=%s) but the registered aggregate is (version=%s, artifact=%s)",
			ErrFrozenSetMismatch, champion.VersionHash, champion.ArtifactHash, agg.VersionHash, agg.ArtifactHash)
	}

	if _, ok, err := s.store.ActiveFreeze(ctx, strategyID); err != nil {
		return frozen.Champion{}, err
	} else if ok {
		return frozen.Champion{}, fmt.Errorf("%w: strategy %s already has an active freeze", ErrAlreadyFrozen, strategyID)
	}

	if err := s.store.SaveFreeze(ctx, Freeze{StrategyID: strategyID, Champion: champion}); err != nil {
		return frozen.Champion{}, err
	}
	return champion, nil
}

// Unfreeze 解冻活跃冻结节：actor / reason / ref 三件必填（缺一 ⇒ 400
// unfreeze_audit_missing），无活跃冻结节 ⇒ 409 not_frozen。身份列不可变：
// 存储层只允许写 unfrozen_* 四列（列白名单 + 守卫测试钉住）。
func (s *Service) Unfreeze(ctx context.Context, strategyID string, audit UnfreezeAudit) (Freeze, error) {
	audit.Actor = strings.TrimSpace(audit.Actor)
	audit.Reason = strings.TrimSpace(audit.Reason)
	audit.Ref = strings.TrimSpace(audit.Ref)
	if audit.Actor == "" || audit.Reason == "" || audit.Ref == "" {
		return Freeze{}, ErrUnfreezeAuditMissing
	}
	active, ok, err := s.store.ActiveFreeze(ctx, strategyID)
	if err != nil {
		return Freeze{}, err
	}
	if !ok {
		return Freeze{}, fmt.Errorf("%w: strategy %s has no active freeze", ErrNotFrozen, strategyID)
	}
	return s.store.Unfreeze(ctx, active.Champion.FreezeID, s.now().UTC(), audit)
}

// FrozenState 返回冻结读面：active（无则 null）+ 全量历史。
func (s *Service) FrozenState(ctx context.Context, strategyID string) (FrozenState, error) {
	rows, err := s.store.ListFreezes(ctx, strings.TrimSpace(strategyID))
	if err != nil {
		return FrozenState{}, err
	}
	state := FrozenState{History: []Freeze{}} // 空历史必须是 []，不是 null
	for i := range rows {
		if rows[i].UnfrozenAt == nil {
			if state.Active != nil {
				// 部分唯一索引 / 内存守卫保证至多一个活跃行；读到两个即存储损坏。
				return FrozenState{}, fmt.Errorf("%w: strategy %s has more than one active freeze", ErrRecomputeMismatch, strategyID)
			}
			state.Active = &rows[i]
		}
		state.History = append(state.History, rows[i])
	}
	return state, nil
}

// GuardDeprecate 是冻结期写入拒的 deprecate 守卫（设计 §3.5）：活跃冻结节存在
// 且 path hash == 冻结节 version_hash ⇒ 409 strategy_frozen。其余版本的
// deprecate 与全部 V2 语义不受影响（边界写进 docs/api-schema.md）。
func (s *Service) GuardDeprecate(ctx context.Context, strategyID, versionHash string) error {
	active, ok, err := s.store.ActiveFreeze(ctx, strings.TrimSpace(strategyID))
	if err != nil {
		return err
	}
	if ok && active.Champion.VersionHash == strings.TrimSpace(versionHash) {
		return fmt.Errorf("%w: version %s is covered by freeze %s", ErrStrategyFrozen, versionHash, active.Champion.FreezeID)
	}
	return nil
}

// normalizeReviewRefs 把复核坐标规范化为「去重升序」（与 contracts 的编码语义
// 一致：书写顺序不是语义）。冻结节身份按规范化后的坐标派生。
func normalizeReviewRefs(refs []string) []string {
	if len(refs) == 0 {
		return []string{}
	}
	sorted := append([]string(nil), refs...)
	for i := range sorted {
		sorted[i] = strings.TrimSpace(sorted[i])
	}
	sort.Strings(sorted)
	out := sorted[:0]
	for i, ref := range sorted {
		if i > 0 && ref == sorted[i-1] {
			continue
		}
		out = append(out, ref)
	}
	return out
}

// sameDefinitionJSON 判定两份定义 JSON 语义相等（经同一 Go marshaler 重编码后
// 逐字节比）：PG JSONB 会重排版，逐字节比原文会把存储实现误判成损坏。
func sameDefinitionJSON(a, b []byte) bool {
	var left, right contractsstrategy.StrategyDefinition
	if err := json.Unmarshal(a, &left); err != nil {
		return false
	}
	if err := json.Unmarshal(b, &right); err != nil {
		return false
	}
	la, err := json.Marshal(left)
	if err != nil {
		return false
	}
	ra, err := json.Marshal(right)
	if err != nil {
		return false
	}
	return bytes.Equal(la, ra)
}

// isNotFound 判定存储返回的是「没有这行」。
func isNotFound(err error) bool { return errors.Is(err, ErrAggregateNotFound) }
