package lifecycle

import (
	"context"
	"sort"
	"strings"
	"sync"
)

// Memory 是 Store 的内存实现（并发安全、出入深拷贝）。语义与 PG 逐条对齐：
// 最新行派生当前态、`AppendIfCurrent` 在同一把锁内复核、重复 `transition_id` 即拒、
// 历史只增不减。
//
// 它没有 `frozen_champions` 表：冻结点由 `SeedFreeze` 注入（只读投影），生产腿
// 走 `PG` 直读同一 schema 的 `frozen_champions`。
type Memory struct {
	mu          sync.RWMutex
	transitions map[string]Transition // by transition_id
	freezes     map[string]FreezeRow  // by freeze_id
}

// NewMemory 返回空存储。
func NewMemory() *Memory {
	return &Memory{
		transitions: make(map[string]Transition),
		freezes:     make(map[string]FreezeRow),
	}
}

// SeedFreeze 注入一条冻结点只读投影（内存实现的冻结点来源；不写任何表）。
func (m *Memory) SeedFreeze(row FreezeRow) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.freezes[row.FreezeID] = row
}

// Latest 返回该定义最新的一条迁移行（`decided_at` 降序，再按 `transition_id` 降序）。
func (m *Memory) Latest(_ context.Context, definitionHash string) (Transition, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rows := m.historyLocked(definitionHash)
	if len(rows) == 0 {
		return Transition{}, false, nil
	}
	return rows[len(rows)-1], true, nil
}

// AppendIfCurrent 在锁内复核当前态后追加；当前态已变 ⇒ ErrStateMismatch。
func (m *Memory) AppendIfCurrent(_ context.Context, t Transition, expectFrom State) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.transitions[t.TransitionID]; ok {
		return ErrDuplicateTransition
	}
	current, _ := deriveCurrent(m.historyLocked(t.DefinitionHash))
	if current != expectFrom {
		return ErrStateMismatch
	}
	m.transitions[t.TransitionID] = cloneTransition(t)
	return nil
}

// History 升序返回全部迁移行（不删不滤）。
func (m *Memory) History(_ context.Context, definitionHash string) ([]Transition, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rows := m.historyLocked(definitionHash)
	out := make([]Transition, len(rows))
	for i, row := range rows {
		out[i] = cloneTransition(row)
	}
	return out, nil
}

// TransitionExists 报告 `transition_id` 是否已被记录。
func (m *Memory) TransitionExists(_ context.Context, transitionID string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.transitions[transitionID]
	return ok, nil
}

// Freezes 按 freeze_id 批量读冻结点（不存在的 id 静默缺席，由调用方判存在性）。
func (m *Memory) Freezes(_ context.Context, freezeIDs []string) (map[string]FreezeRow, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[string]FreezeRow, len(freezeIDs))
	for _, id := range freezeIDs {
		if row, ok := m.freezes[strings.TrimSpace(id)]; ok {
			row := row
			if row.UnfrozenAt != nil {
				at := *row.UnfrozenAt
				row.UnfrozenAt = &at
			}
			out[row.FreezeID] = row
		}
	}
	return out, nil
}

// historyLocked 返回该定义的迁移行升序副本（调用方持锁）。
func (m *Memory) historyLocked(definitionHash string) []Transition {
	out := make([]Transition, 0, len(m.transitions))
	for _, row := range m.transitions {
		if row.DefinitionHash == definitionHash {
			out = append(out, cloneTransition(row))
		}
	}
	sortTransitions(out)
	return out
}

// sortTransitions 按 (decided_at, transition_id) 升序——契约的 `decided_at` 是
// UTC 秒级 `Z` 字符串，字典序即时间序（与 PG 的 TEXT 列排序同口径）。
func sortTransitions(rows []Transition) {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].DecidedAt != rows[j].DecidedAt {
			return rows[i].DecidedAt < rows[j].DecidedAt
		}
		return rows[i].TransitionID < rows[j].TransitionID
	})
}

func cloneTransition(t Transition) Transition {
	cp := t
	cp.EvidenceRefs = append([]string(nil), t.EvidenceRefs...)
	return cp
}
