package registry

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	contractsstrategy "github.com/ruoxizhnya/tellurion-contracts/strategy"

	"tellurion-strategy/internal/asset"
)

// Memory 是 Store 的内存实现（并发安全、按行深拷贝出入），照 asset.Memory 的
// 行形状建模两张账表。解冻在单锁内只改 unfrozen_* 四个字段——append-only
// 语义在实现结构上就是不可违反的（守卫测试另在 SQL 白名单上钉住 PG 侧）。
type Memory struct {
	mu         sync.RWMutex
	aggregates map[string]Aggregate // by definition_hash
	freezes    map[string]Freeze    // by freeze_id
}

// NewMemory 返回空存储。
func NewMemory() *Memory {
	return &Memory{
		aggregates: make(map[string]Aggregate),
		freezes:    make(map[string]Freeze),
	}
}

// SaveAggregate 登记聚合；definition_hash 已存在时不写任何字节（幂等键）。
func (m *Memory) SaveAggregate(_ context.Context, agg Aggregate) (bool, error) {
	if err := validateAggregateRow(agg); err != nil {
		return false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.aggregates[agg.DefinitionHash]; ok {
		return false, nil
	}
	cp := cloneAggregate(agg)
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now().UTC()
	}
	m.aggregates[cp.DefinitionHash] = cp
	return true, nil
}

// GetAggregate 按 (strategy_id, definition_hash) 读登记行。
func (m *Memory) GetAggregate(_ context.Context, strategyID, definitionHash string) (Aggregate, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	agg, ok := m.aggregates[strings.TrimSpace(definitionHash)]
	if !ok || agg.StrategyID != strings.TrimSpace(strategyID) {
		return Aggregate{}, fmt.Errorf("%w: (strategy=%s, definition=%s)", ErrAggregateNotFound, strategyID, definitionHash)
	}
	return cloneAggregate(agg), nil
}

// SaveFreeze 追加冻结节；同 freeze_id 幂等（同 set_hash），活跃唯一由本层守卫。
func (m *Memory) SaveFreeze(_ context.Context, f Freeze) error {
	if strings.TrimSpace(f.StrategyID) == "" {
		return fmt.Errorf("%w: freeze needs a strategy id", asset.ErrInvalidDefinition)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.freezes[f.Champion.FreezeID]; ok {
		if existing.StrategyID == f.StrategyID && existing.Champion.SetHash == f.Champion.SetHash {
			return nil
		}
		return fmt.Errorf("%w: freeze_id %s is already recorded with different content", ErrFrozenSetMismatch, f.Champion.FreezeID)
	}
	for _, other := range m.freezes {
		if other.StrategyID == f.StrategyID && other.UnfrozenAt == nil {
			return fmt.Errorf("%w: strategy %s", ErrAlreadyFrozen, f.StrategyID)
		}
	}
	m.freezes[f.Champion.FreezeID] = cloneFreeze(f)
	return nil
}

// ActiveFreeze 返回活跃冻结节；同一策略至多一行活跃（SaveFreeze 已守卫）。
func (m *Memory) ActiveFreeze(_ context.Context, strategyID string) (Freeze, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, f := range m.freezes {
		if f.StrategyID == strings.TrimSpace(strategyID) && f.UnfrozenAt == nil {
			return cloneFreeze(f), true, nil
		}
	}
	return Freeze{}, false, nil
}

// Unfreeze 只写 unfrozen_* 四个字段：身份列（Champion / StrategyID）在实现上
// 根本不在赋值面里——白名单放开任何一个身份列都必须改这段代码，守卫测试会红。
func (m *Memory) Unfreeze(_ context.Context, freezeID string, at time.Time, audit UnfreezeAudit) (Freeze, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.freezes[strings.TrimSpace(freezeID)]
	if !ok || f.UnfrozenAt != nil {
		return Freeze{}, fmt.Errorf("%w: freeze %s is not active", ErrNotFrozen, freezeID)
	}
	unfrozenAt := at.UTC()
	f.UnfrozenAt = &unfrozenAt
	f.UnfrozenBy = audit.Actor
	f.UnfrozenReason = audit.Reason
	f.UnfrozenRef = audit.Ref
	m.freezes[freezeID] = f
	return cloneFreeze(f), nil
}

// ListFreezes 返回全量历史（含已解冻），按批准时刻、再按 freeze_id 排序。
func (m *Memory) ListFreezes(_ context.Context, strategyID string) ([]Freeze, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []Freeze
	for _, f := range m.freezes {
		if f.StrategyID == strings.TrimSpace(strategyID) {
			out = append(out, cloneFreeze(f))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Champion.ApprovedAt != out[j].Champion.ApprovedAt {
			return out[i].Champion.ApprovedAt < out[j].Champion.ApprovedAt
		}
		return out[i].Champion.FreezeID < out[j].Champion.FreezeID
	})
	return out, nil
}

// validateAggregateRow 是写入前的形状后盾（服务层已构造完整；这里兜住漏判）。
func validateAggregateRow(agg Aggregate) error {
	if !isLowerHex64(agg.DefinitionHash) {
		return fmt.Errorf("%w: definition_hash %q is not a 64-hex identity", asset.ErrInvalidDefinition, agg.DefinitionHash)
	}
	if strings.TrimSpace(agg.StrategyID) == "" || strings.TrimSpace(agg.VersionHash) == "" {
		return fmt.Errorf("%w: aggregate needs a strategy id and a version hash", asset.ErrInvalidDefinition)
	}
	if len(agg.DefinitionJSON) == 0 {
		return fmt.Errorf("%w: aggregate needs the sealed definition JSON", asset.ErrInvalidDefinition)
	}
	return nil
}

func cloneAggregate(agg Aggregate) Aggregate {
	cp := agg
	cp.DefinitionJSON = append([]byte(nil), agg.DefinitionJSON...)
	cp.SignalRefs = append([]contractsstrategy.SignalRef(nil), agg.SignalRefs...)
	return cp
}

func cloneFreeze(f Freeze) Freeze {
	cp := f
	refs := append([]string(nil), f.Champion.ReviewRefs...)
	cp.Champion.ReviewRefs = refs
	if f.UnfrozenAt != nil {
		unfrozen := *f.UnfrozenAt
		cp.UnfrozenAt = &unfrozen
	}
	return cp
}
