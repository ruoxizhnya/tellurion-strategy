// Package lifecycle 是策略退役生命周期的**记账与读面**（V3 M3c T12，D-6 裁决退役
// 状态机归 strategy）。
//
// 边界（设计 `v3-0-m3-implementation-design.md` §4.3 / §6 / §7 / §8.3）：
//
//   - 形状与边表**不在本包**：8 态、18 条合法边、`Transition.Validate` 的
//     身份 / 理由 / 批准人 / 证据 / 冻结点 / 指纹复算全部住 `contracts/lifecycle`
//     （本包只做 `type Transition = contractlifecycle.Transition` 别名，不自造第二套）；
//   - 本包只做**契约判不了的历史性判据**：`from` 是否等于该定义当前态、
//     `rollback_to` 是否真的在历史上出现过、`freeze_id` 是否真的存在于
//     `strategy.frozen_champions`（退役还要求属于同一个 `definition_hash`）；
//   - 当前态**不物化**：由最新迁移行派生（`ORDER BY decided_at DESC, transition_id DESC`）；
//     没有任何迁移行时按**隐式 `active`**（生命周期起点），派生来源标成 `bootstrap`；
//   - append-only：本包不提供 UPDATE / DELETE（守卫测试 `TestLifecycleStoreHasNoUpdateOrDelete`
//     钉住），重复 `transition_id` 由主键拒绝（`ErrDuplicateTransition`）；
//   - **没有任何后台自动迁移**：写入口只有 HTTP handler（守卫测试
//     `TestLifecycleAppendOnlyReachableFromHTTP` 钉住 `Append` 的调用点），本包没有
//     定时器 / 触发评估 / 启动期写行。
//
// 本包**不写** `strategy.frozen_champions`（写者是 `internal/registry`）：只按
// `freeze_id` 只读关联，用于退役 / 取代的存在性校验与读面回显。
package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"strings"

	contractlifecycle "github.com/ruoxizhnya/tellurion-contracts/lifecycle"

	"tellurion-strategy/internal/asset"
)

// Transition / State 是契约形状的**别名**（本仓不定义第二套；hash 算法与边表唯一
// 真相在 `contracts/lifecycle`）。
type (
	Transition = contractlifecycle.Transition
	State      = contractlifecycle.State
)

// 八态常量同样是契约的别名（新增状态 = 改设计 + 改契约，这里不增一行）。
const (
	StateActive       = contractlifecycle.StateActive
	StateWatch        = contractlifecycle.StateWatch
	StateReduced      = contractlifecycle.StateReduced
	StateSuspended    = contractlifecycle.StateSuspended
	StateRevalidating = contractlifecycle.StateRevalidating
	StateReactivated  = contractlifecycle.StateReactivated
	StateRetired      = contractlifecycle.StateRetired
	StateSuperseded   = contractlifecycle.StateSuperseded
)

// DerivedFromBootstrap 是「该定义还没有任何迁移行」时的派生来源标记：当前态按
// 隐式 `active` 回答（设计 §4.3 规则 2 的留白，见 docs/TASKS.md 的澄清登记）。
const DerivedFromBootstrap = "bootstrap"

// DerivedFromTransitionPrefix 是「当前态取自某条迁移行」的派生来源前缀。
const DerivedFromTransitionPrefix = "transition:"

// 哨兵族：每条 wire code 都有自己的哨兵（与 internal/registry/registry.go 同纪律）。
var (
	// ErrTransitionInvalid 是迁移行不满足契约形状 / 边表（`Validate` 失败）。
	ErrTransitionInvalid = errors.New("lifecycle: transition does not satisfy the contract")
	// ErrStateMismatch 是 `from` 不等于该定义当前态（派生自最新行 / 隐式 active）。
	ErrStateMismatch = errors.New("lifecycle: transition from_state is not the current state")
	// ErrTerminalState 是当前态已是终态（`retired` / `superseded` 无出边）。
	ErrTerminalState = errors.New("lifecycle: current state is terminal and has no outgoing edge")
	// ErrRollbackUnknown 是 `rollback_to` 不在该定义历史上出现过的状态里。
	ErrRollbackUnknown = errors.New("lifecycle: rollback_to never appeared in this definition's history")
	// ErrFreezeNotUsable 是退役 / 取代引用的 `freeze_id` 不存在，或存在但不属于该定义。
	ErrFreezeNotUsable = errors.New("lifecycle: freeze_id is missing from frozen_champions or belongs to another definition")
	// ErrDuplicateTransition 是重复的 `transition_id`（append-only 的主键拒绝，重放即拒）。
	ErrDuplicateTransition = errors.New("lifecycle: transition_id is already recorded")
	// ErrInvalidDefinitionHash 是 definition_hash 不是 64 位小写 hex。
	ErrInvalidDefinitionHash = errors.New("lifecycle: definition_hash must be 64 lowercase hex characters")
)

// FreezeRow 是 `strategy.frozen_champions` 的**只读**投影（读面回显与退役校验用）。
// 本包不改它的任何列语义，也不写这张表。
type FreezeRow struct {
	FreezeID       string  `json:"freeze_id"`
	StrategyID     string  `json:"strategy_id"`
	DefinitionHash string  `json:"definition_hash"`
	ArtifactHash   string  `json:"artifact_hash"`
	VersionHash    string  `json:"version_hash"`
	ApprovedBy     string  `json:"approved_by"`
	ApprovedAt     string  `json:"approved_at"`
	UnfrozenAt     *string `json:"unfrozen_at,omitempty"`
}

// Store 是迁移账的读写端口。**刻意没有 Update / Delete**：append-only 语义在接口
// 形状上就是不可违反的（守卫测试用反射钉住方法名）。
type Store interface {
	// Latest 返回该定义最新的一条迁移行；ok=false = 尚无迁移行（隐式 active）。
	Latest(ctx context.Context, definitionHash string) (t Transition, ok bool, err error)
	// AppendIfCurrent 在「最新行派生出的当前态仍等于 expectFrom」的前提下追加一行；
	// 否则返回 ErrStateMismatch（并发下由存储层在同一临界区内复核）。
	AppendIfCurrent(ctx context.Context, t Transition, expectFrom State) error
	// History 升序返回该定义的全部迁移行（不删不滤，终态后仍全量可读）。
	History(ctx context.Context, definitionHash string) ([]Transition, error)
	// TransitionExists 报告 `transition_id` 是否已被记录（append-only 的重放判据：
	// 同一 id 只允许出现一次）。
	TransitionExists(ctx context.Context, transitionID string) (bool, error)
	// Freezes 按 freeze_id 批量读冻结点（只读；不存在的 id 不出现在返回值里）。
	Freezes(ctx context.Context, freezeIDs []string) (map[string]FreezeRow, error)
}

// Service 是生命周期服务：契约校验 + 历史性校验 + 读面组装。
type Service struct {
	store Store
}

// NewService 装配服务。store 为空即装配错误（不得静默退回「无存储」）。
func NewService(store Store) (*Service, error) {
	if store == nil {
		return nil, fmt.Errorf("%w: lifecycle store is required", asset.ErrInvalidParameter)
	}
	return &Service{store: store}, nil
}

// Current 返回该定义当前态与派生来源。
//
// 没有迁移行 ⇒ `active` + `DerivedFromBootstrap`；否则取最新一行（`decided_at` 降序、
// 再按 `transition_id` 降序打破同秒平局）的 `to`，来源标记为 `transition:<id>`。
func (s *Service) Current(ctx context.Context, definitionHash string) (State, string, error) {
	if err := validateDefinitionHash(definitionHash); err != nil {
		return "", "", err
	}
	latest, ok, err := s.store.Latest(ctx, definitionHash)
	if err != nil {
		return "", "", err
	}
	if !ok {
		return contractlifecycle.StateActive, DerivedFromBootstrap, nil
	}
	return latest.To, DerivedFromTransitionPrefix + latest.TransitionID, nil
}

// History 升序返回全部迁移行（终态后不删不滤）。
func (s *Service) History(ctx context.Context, definitionHash string) ([]Transition, error) {
	if err := validateDefinitionHash(definitionHash); err != nil {
		return nil, err
	}
	rows, err := s.store.History(ctx, definitionHash)
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []Transition{} // 空历史必须是 []，不是 null
	}
	return rows, nil
}

// Append 追加一次迁移。
//
// 顺序：契约 `Validate`（边 / 身份 / 理由 / 批准人 / 证据 / 冻结点 / 指纹复算）→
// 历史性校验（`from` == 当前态、终态无出边、`rollback_to` 在历史上出现过、
// 退役 / 取代的 `freeze_id` 真实存在）→ 存储层在临界区内复核后落行（重复 id 即拒）。
func (s *Service) Append(ctx context.Context, t Transition) error {
	if err := t.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrTransitionInvalid, err)
	}
	// 重放排在历史性校验之前：同一条记录被重投时，正确答案是「这条已经记过」
	// （409 duplicate），而不是「from 不是当前态」——后者会误导调用方去改状态。
	exists, err := s.store.TransitionExists(ctx, t.TransitionID)
	if err != nil {
		return err
	}
	if exists {
		return fmt.Errorf("%w: transition_id %s", ErrDuplicateTransition, t.TransitionID)
	}
	history, err := s.History(ctx, t.DefinitionHash)
	if err != nil {
		return err
	}
	current, derivedFrom := deriveCurrent(history)
	if current.IsTerminal() {
		return fmt.Errorf("%w: definition %s is %s (%s)", ErrTerminalState, t.DefinitionHash, current, derivedFrom)
	}
	if t.From != current {
		return fmt.Errorf("%w: from=%q but the current state is %q (%s)", ErrStateMismatch, t.From, current, derivedFrom)
	}
	if t.RollbackTo != "" {
		if !rollbackTargetSeen(history, State(t.RollbackTo)) {
			return fmt.Errorf("%w: rollback_to=%q (history: %s)", ErrRollbackUnknown, t.RollbackTo, historyStates(history))
		}
	}
	if err := s.checkFreeze(ctx, t); err != nil {
		return err
	}
	return s.store.AppendIfCurrent(ctx, t, current)
}

// checkFreeze 校验退役 / 取代引用的冻结点真实存在：
//   - `retired`：冻结点必须存在**且属于该 definition_hash**（退役的是自己）；
//   - `superseded`：冻结点必须存在（可以是**后继定义**的冻结点；后继定义的
//     `definition_hash` 由 `evidence_refs` 里的 `strategy-definition://` 坐标携带，
//     v1 不加字段，见 docs/TASKS.md 澄清登记）。
//
// 其余边不强制冻结点（正常降级没有冻结点）。
func (s *Service) checkFreeze(ctx context.Context, t Transition) error {
	if !t.To.IsTerminal() {
		return nil
	}
	rows, err := s.store.Freezes(ctx, []string{t.FreezeID})
	if err != nil {
		return err
	}
	row, ok := rows[t.FreezeID]
	if !ok {
		return fmt.Errorf("%w: freeze_id %s is not in strategy.frozen_champions", ErrFreezeNotUsable, t.FreezeID)
	}
	if t.To == contractlifecycle.StateRetired && row.DefinitionHash != t.DefinitionHash {
		return fmt.Errorf("%w: freeze_id %s belongs to definition %s, not %s",
			ErrFreezeNotUsable, t.FreezeID, row.DefinitionHash, t.DefinitionHash)
	}
	return nil
}

// Snapshot 是读面报文：当前态 + 派生来源 + 合法去向 + 全量历史 + 关联冻结点。
type Snapshot struct {
	DefinitionHash     string       `json:"definition_hash"`
	State              State        `json:"state"`
	DerivedFrom        string       `json:"derived_from"`
	AllowedTransitions []State      `json:"allowed_transitions"`
	History            []Transition `json:"history"`
	Freezes            []FreezeRow  `json:"freezes"`
}

// Snapshot 组装读面：当前态由历史派生（不物化），迁移行与冻结点**全量**回显。
func (s *Service) Snapshot(ctx context.Context, definitionHash string) (Snapshot, error) {
	history, err := s.History(ctx, definitionHash)
	if err != nil {
		return Snapshot{}, err
	}
	current, derivedFrom := deriveCurrent(history)

	freezeIDs := make([]string, 0, len(history))
	for _, row := range history {
		if row.FreezeID != "" {
			freezeIDs = append(freezeIDs, row.FreezeID)
		}
	}
	out := Snapshot{
		DefinitionHash:     definitionHash,
		State:              current,
		DerivedFrom:        derivedFrom,
		AllowedTransitions: contractlifecycle.AllowedTransitions(current),
		History:            history,
		Freezes:            []FreezeRow{},
	}
	if len(freezeIDs) == 0 {
		return out, nil
	}
	rows, err := s.store.Freezes(ctx, freezeIDs)
	if err != nil {
		return Snapshot{}, err
	}
	for _, row := range history {
		if row.FreezeID == "" {
			continue
		}
		if freeze, ok := rows[row.FreezeID]; ok {
			out.Freezes = append(out.Freezes, freeze)
		}
	}
	return out, nil
}

// deriveCurrent 从历史派生当前态（升序历史；空历史 = 隐式 active）。
func deriveCurrent(history []Transition) (State, string) {
	if len(history) == 0 {
		return contractlifecycle.StateActive, DerivedFromBootstrap
	}
	last := history[len(history)-1]
	return last.To, DerivedFromTransitionPrefix + last.TransitionID
}

// rollbackTargetSeen 判断 `rollback_to` 是否在该定义历史上出现过：历史行的
// `to` / `from` 状态 ∪ 隐式起点 `active`（还没有任何迁移行时它就是当前态）。
func rollbackTargetSeen(history []Transition, target State) bool {
	if target == contractlifecycle.StateActive {
		return true
	}
	for _, row := range history {
		if row.From == target || row.To == target {
			return true
		}
	}
	return false
}

// historyStates 把历史里出现过的状态渲染成点名串（错误信息用）。
func historyStates(history []Transition) string {
	if len(history) == 0 {
		return string(contractlifecycle.StateActive) + " (implicit)"
	}
	seen := make(map[State]bool, len(history)*2)
	order := make([]State, 0, len(history)*2)
	add := func(state State) {
		if !seen[state] {
			seen[state] = true
			order = append(order, state)
		}
	}
	add(contractlifecycle.StateActive)
	for _, row := range history {
		add(row.From)
		add(row.To)
	}
	parts := make([]string, len(order))
	for i, state := range order {
		parts[i] = string(state)
	}
	return strings.Join(parts, " / ")
}

// validateDefinitionHash 校验 definition_hash 形状（64 位小写 hex；空串即拒）。
func validateDefinitionHash(definitionHash string) error {
	h := strings.TrimSpace(definitionHash)
	if len(h) != 64 {
		return fmt.Errorf("%w: got %q", ErrInvalidDefinitionHash, definitionHash)
	}
	for i := 0; i < len(h); i++ {
		c := h[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') {
			continue
		}
		return fmt.Errorf("%w: got %q", ErrInvalidDefinitionHash, definitionHash)
	}
	return nil
}
