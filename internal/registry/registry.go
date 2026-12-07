// Package registry 是 V3 M2 T4 的策略定义聚合登记读面与冠军冻结节存储
// （docs/design/v3-0-m2-implementation-design.md §3.5 / §6：`frozen_champions`
// 归 strategy 仓）。
//
// 边界：
//   - 定义身份（`definition_hash`）的派生全部在 `internal/definition`；本包只
//     调 `Build` / `Seal` 复算，**不自造第二套 hash**；
//   - 冻结节身份（`set_hash` / `freeze_id`）一律 `contracts/frozen` 契约复算
//     （`ComputeSetHash` / `ComputeFreezeID` / `Validate`），不自报、不缓存；
//   - 本包只存坐标，**不做**复核审批（approved 由 orchestration 拦，C-4）；
//   - 两张账表（`strategy_definition_aggregates` / `frozen_champions`）与 V2 的
//     `strategy_definitions` **互不引用、互不改写**；promote 门禁不动（V2 语义）。
//
// 冻结期写入拒（设计 §3.5）在本包守卫：活跃冻结节存在时，登记不同定义与
// deprecate 冻结版本一律 409 `strategy_frozen`；其余既有路由语义不变。
package registry

import (
	"context"
	"errors"
	"time"

	"github.com/ruoxizhnya/tellurion-contracts/frozen"
	"github.com/ruoxizhnya/tellurion-contracts/research"
	contractsstrategy "github.com/ruoxizhnya/tellurion-contracts/strategy"
)

// 哨兵族：每条 wire code 都有自己的哨兵（与 internal/asset/errors.go 同纪律）。
var (
	// ErrAggregateNotFound 是读面按 (strategy_id, definition_hash) 没找到登记行。
	ErrAggregateNotFound = errors.New("registry: definition aggregate not found")
	// ErrDefinitionNotRegistered 是冻结节指向了未登记的聚合（冻结节不得空指）。
	ErrDefinitionNotRegistered = errors.New("registry: freeze references an unregistered definition aggregate")
	// ErrDefinitionHashConflict 是同 definition_hash 撞上了不同载荷（hash 即内容，
	// 正常流程不可能发生；发生即存储损坏或 hash 语义被改）。
	ErrDefinitionHashConflict = errors.New("registry: definition hash is already registered with different content")
	// ErrRecomputeMismatch 是读面复算失败：存储的坐标或 JSON 被改过而 hash 没动。
	// 这是存储损坏的信号，必须 fail-closed，不得静默返回旧值。
	ErrRecomputeMismatch = errors.New("registry: stored definition failed recompute")
	// ErrFrozenSetMismatch 是冻结节与登记聚合的身份不一致（artifact / version）。
	ErrFrozenSetMismatch = errors.New("registry: freeze node does not match the registered aggregate")
	// ErrAlreadyFrozen 是同一策略已有活跃冻结节（同一时刻最多一个）。
	ErrAlreadyFrozen = errors.New("registry: strategy already has an active freeze")
	// ErrNotFrozen 是解冻时没有活跃冻结节。
	ErrNotFrozen = errors.New("registry: strategy has no active freeze")
	// ErrStrategyFrozen 是冻结期写入拒（登记不同定义 / deprecate 冻结版本）。
	ErrStrategyFrozen = errors.New("registry: strategy is frozen")
	// ErrUnfreezeAuditMissing 是解冻三件套（actor / reason / ref）缺一。
	ErrUnfreezeAuditMissing = errors.New("registry: unfreeze requires actor, reason and ref")
)

// Aggregate 是 `strategy.strategy_definition_aggregates` 的行形状：
// 聚合坐标 + 密封后的定义 JSON。append-only，按 definition_hash 幂等。
type Aggregate struct {
	// DefinitionHash 是聚合身份（64 位小写 hex，主键）。
	DefinitionHash string
	// StrategyID 是稳定策略 ID。
	StrategyID string
	// VersionHash 是显式 pin 的资产版本 hash。
	VersionHash string
	// ArtifactHash 是策略字节码 hash；"" = builtin（无独立字节码）。
	ArtifactHash string
	// ConfigHash 是参数包 hash。
	ConfigHash string
	// ProtocolRef / UniverseRef / LabelRef 是 M0 三元组引用。
	ProtocolRef research.ProtocolRef
	UniverseRef research.SpecRef
	LabelRef    research.SpecRef
	// SignalRefs 是信号引用（≥1）。
	SignalRefs []contractsstrategy.SignalRef
	// PortfolioRef 是组合策略三元组。
	PortfolioRef contractsstrategy.PolicyRef
	// RiskPolicyRef 是风控规则引用；nil = 未绑定。
	RiskPolicyRef *string
	// ExecutionRef / CostModelRef 是执行与费用口径引用。
	ExecutionRef string
	CostModelRef string
	// DefinitionJSON 是密封后的 contracts strategy.StrategyDefinition 的 JSON。
	DefinitionJSON []byte
	// CreatedAt 是登记时刻（append-only，读面字段）。
	CreatedAt time.Time
}

// Freeze 是 `strategy.frozen_champions` 的行形状：契约冻结节 + 解冻审计。
// 身份字段（Champion）只追加、永不可改；解冻只写 unfrozen_* 四列。
type Freeze struct {
	// StrategyID 是被冻结的策略。
	StrategyID string `json:"strategy_id"`
	// Champion 是冻结节（身份由 contracts 复算，不自报）。
	Champion frozen.Champion `json:"champion"`
	// UnfrozenAt 非空 = 已解冻（append-only 语义：解冻是审计，不是删行）。
	UnfrozenAt     *time.Time `json:"unfrozen_at,omitempty"`
	UnfrozenBy     string     `json:"unfrozen_by,omitempty"`
	UnfrozenReason string     `json:"unfrozen_reason,omitempty"`
	UnfrozenRef    string     `json:"unfrozen_ref,omitempty"`
}

// UnfreezeAudit 是解冻三件套：actor / reason / ref 全部必填（缺一即拒）。
type UnfreezeAudit struct {
	Actor  string
	Reason string
	Ref    string
}

// FrozenState 是冻结读面的报文：活跃冻结节（无则 null）+ 全量历史
// （冻结节只追加，旧冻结节永久可读）。
type FrozenState struct {
	Active  *Freeze  `json:"active"`
	History []Freeze `json:"history"`
}

// isLowerHex64 判断是否是 64 位小写 hex（与 contracts 同口径）。
func isLowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') {
			continue
		}
		return false
	}
	return true
}

// Store 是两张账表的读写端口。内存实现供单仓测试，PG 是生产实现
// （DDL 由 asset.PG.Migrate 统一执行，见 internal/asset/ddl.go）。
type Store interface {
	// SaveAggregate 登记聚合（append-only、幂等）：definition_hash 已存在时不写
	// 任何字节，返回 created=false（由调用方比对载荷决定幂等还是冲突）。
	SaveAggregate(ctx context.Context, agg Aggregate) (created bool, err error)
	// GetAggregate 按 (strategy_id, definition_hash) 读登记行。
	GetAggregate(ctx context.Context, strategyID, definitionHash string) (Aggregate, error)

	// SaveFreeze 追加冻结节（身份已由契约复算并校验）。
	SaveFreeze(ctx context.Context, f Freeze) error
	// ActiveFreeze 返回该策略当前的活跃冻结节；ok=false = 没有活跃冻结节。
	ActiveFreeze(ctx context.Context, strategyID string) (Freeze, bool, error)
	// Unfreeze 只允许写 unfrozen_* 四列（append-only 语义的列白名单，
	// 见 pgstore.go 的 unfreezeWritableColumns 与守卫测试）。
	Unfreeze(ctx context.Context, freezeID string, at time.Time, audit UnfreezeAudit) (Freeze, error)
	// ListFreezes 返回该策略的全量冻结节历史（含已解冻；冻结节永久可读）。
	ListFreezes(ctx context.Context, strategyID string) ([]Freeze, error)
}
