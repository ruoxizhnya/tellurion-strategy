package lifecycle

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// 内存腿：契约边表 + 本仓历史性校验的可执行台账（不依赖 PG，本地默认跑）。
// 真库腿见 pgstore_test.go 的三条同名验收用例（无 DSN 时按本仓约定 skip）。

const (
	testDefinitionHash  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	testSuccessorHash   = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	testFreezeID        = "11111111111111111111111111111111"
	testSuccessorFreeze = "22222222222222222222222222222222"
)

func newMemoryService(t *testing.T) (*Service, *Memory) {
	t.Helper()
	store := NewMemory()
	store.SeedFreeze(FreezeRow{
		FreezeID:       testFreezeID,
		StrategyID:     "st_momentum",
		DefinitionHash: testDefinitionHash,
		VersionHash:    strings.Repeat("c", 64),
		ApprovedBy:     "alice",
		ApprovedAt:     "2026-12-01T00:00:00Z",
	})
	store.SeedFreeze(FreezeRow{
		FreezeID:       testSuccessorFreeze,
		StrategyID:     "st_momentum_v2",
		DefinitionHash: testSuccessorHash,
		VersionHash:    strings.Repeat("d", 64),
		ApprovedBy:     "alice",
		ApprovedAt:     "2026-12-05T00:00:00Z",
	})
	svc, err := NewService(store)
	require.NoError(t, err)
	return svc, store
}

// makeTransition 按契约算指纹（测试不自报 hash：Validate 会复算比对）。
func makeTransition(t *testing.T, definitionHash, id string, from, to State, opts ...func(*Transition)) Transition {
	t.Helper()
	tr := Transition{
		TransitionID:   id,
		DefinitionHash: definitionHash,
		From:           from,
		To:             to,
		Reason:         "监控判据命中的迁移理由",
		EvidenceRefs:   []string{"report://monitor/" + id},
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

func withDecidedAt(at string) func(*Transition) {
	return func(t *Transition) { t.DecidedAt = at }
}

func withFreeze(freezeID string) func(*Transition) {
	return func(t *Transition) { t.FreezeID = freezeID }
}

func withRollback(state State) func(*Transition) {
	return func(t *Transition) { t.RollbackTo = string(state) }
}

func id(n byte) string {
	return strings.Repeat(string([]byte{n}), 32)
}

// TestCurrentBootstrapsAsActive：没有迁移行时当前态是隐式 active（bootstrap 派生）。
func TestCurrentBootstrapsAsActive(t *testing.T) {
	svc, _ := newMemoryService(t)
	state, derivedFrom, err := svc.Current(context.Background(), testDefinitionHash)
	require.NoError(t, err)
	require.Equal(t, StateActive, state)
	require.Equal(t, DerivedFromBootstrap, derivedFrom)

	history, err := svc.History(context.Background(), testDefinitionHash)
	require.NoError(t, err)
	require.Empty(t, history)
	require.NotNil(t, history, "empty history must be [] not null")
}

// TestAppendDerivesCurrentFromLatest：当前态由最新行派生（不物化），历史升序。
func TestAppendDerivesCurrentFromLatest(t *testing.T) {
	svc, _ := newMemoryService(t)
	ctx := context.Background()
	first := makeTransition(t, testDefinitionHash, id('1'), StateActive, StateWatch, withDecidedAt("2026-12-08T10:00:00Z"))
	require.NoError(t, svc.Append(ctx, first))

	state, derivedFrom, err := svc.Current(ctx, testDefinitionHash)
	require.NoError(t, err)
	require.Equal(t, StateWatch, state)
	require.Equal(t, DerivedFromTransitionPrefix+first.TransitionID, derivedFrom)

	second := makeTransition(t, testDefinitionHash, id('2'), StateWatch, StateActive, withDecidedAt("2026-12-08T11:00:00Z"))
	require.NoError(t, svc.Append(ctx, second))

	history, err := svc.History(ctx, testDefinitionHash)
	require.NoError(t, err)
	require.Len(t, history, 2)
	require.Equal(t, first.TransitionID, history[0].TransitionID, "history is ascending")
	require.Equal(t, second.TransitionID, history[1].TransitionID)

	state, _, err = svc.Current(ctx, testDefinitionHash)
	require.NoError(t, err)
	require.Equal(t, StateActive, state)
}

// TestAppendRejectsHistoricalViolations 覆盖本仓才有的历史性校验（契约判不了的部分）。
func TestAppendRejectsHistoricalViolations(t *testing.T) {
	ctx := context.Background()

	t.Run("重复 transition_id 即拒", func(t *testing.T) {
		svc, _ := newMemoryService(t)
		tr := makeTransition(t, testDefinitionHash, id('1'), StateActive, StateWatch)
		require.NoError(t, svc.Append(ctx, tr))
		require.ErrorIs(t, svc.Append(ctx, tr), ErrDuplicateTransition)
	})

	t.Run("from 不等于当前态", func(t *testing.T) {
		svc, _ := newMemoryService(t)
		require.NoError(t, svc.Append(ctx, makeTransition(t, testDefinitionHash, id('1'), StateActive, StateWatch)))
		// 当前态已是 watch；这条 active → watch 是合法边但 from 已过期（重放）。
		err := svc.Append(ctx, makeTransition(t, testDefinitionHash, id('3'), StateActive, StateWatch,
			withDecidedAt("2026-12-08T10:00:01Z")))
		require.ErrorIs(t, err, ErrStateMismatch)
	})

	t.Run("跳级被契约边表拒", func(t *testing.T) {
		svc, _ := newMemoryService(t)
		err := svc.Append(ctx, makeTransition(t, testDefinitionHash, id('1'), StateActive, StateReduced))
		require.ErrorIs(t, err, ErrTransitionInvalid)
	})

	t.Run("终态出边被拒", func(t *testing.T) {
		svc, _ := newMemoryService(t)
		require.NoError(t, svc.Append(ctx, makeTransition(t, testDefinitionHash, id('1'), StateActive, StateRetired,
			withFreeze(testFreezeID))))
		err := svc.Append(ctx, makeTransition(t, testDefinitionHash, id('2'), StateRetired, StateWatch,
			withDecidedAt("2026-12-08T11:00:00Z")))
		require.ErrorIs(t, err, ErrTransitionInvalid)
	})

	t.Run("rollback_to 未在历史上出现过", func(t *testing.T) {
		svc, _ := newMemoryService(t)
		err := svc.Append(ctx, makeTransition(t, testDefinitionHash, id('1'), StateActive, StateWatch,
			withRollback(StateReduced)))
		require.ErrorIs(t, err, ErrRollbackUnknown)
	})

	t.Run("rollback_to 指回出现过的状态放行", func(t *testing.T) {
		svc, _ := newMemoryService(t)
		require.NoError(t, svc.Append(ctx, makeTransition(t, testDefinitionHash, id('1'), StateActive, StateWatch)))
		require.NoError(t, svc.Append(ctx, makeTransition(t, testDefinitionHash, id('2'), StateWatch, StateActive,
			withDecidedAt("2026-12-08T11:00:00Z"), withRollback(StateWatch))))
	})

	t.Run("退役的冻结点必须属于同一 definition", func(t *testing.T) {
		svc, _ := newMemoryService(t)
		err := svc.Append(ctx, makeTransition(t, testDefinitionHash, id('1'), StateActive, StateRetired,
			withFreeze(testSuccessorFreeze)))
		require.ErrorIs(t, err, ErrFreezeNotUsable)
	})

	t.Run("退役引用不存在的冻结点被拒", func(t *testing.T) {
		svc, _ := newMemoryService(t)
		err := svc.Append(ctx, makeTransition(t, testDefinitionHash, id('1'), StateActive, StateRetired,
			withFreeze(strings.Repeat("9", 32))))
		require.ErrorIs(t, err, ErrFreezeNotUsable)
	})

	t.Run("被取代可以引用后继定义的冻结点", func(t *testing.T) {
		svc, _ := newMemoryService(t)
		require.NoError(t, svc.Append(ctx, makeTransition(t, testDefinitionHash, id('1'), StateActive, StateSuperseded,
			withFreeze(testSuccessorFreeze))))
	})
}

// TestAppendRejectsAgentApprover：`agent:` 不得作批准人（契约层判，服务层原样上抛）。
func TestAppendRejectsAgentApprover(t *testing.T) {
	svc, _ := newMemoryService(t)
	tr := makeTransition(t, testDefinitionHash, id('1'), StateActive, StateWatch,
		func(tr *Transition) { tr.Approver = "agent:copilot" })
	// Approver 改了但指纹没重算 ⇒ 契约先报 hash 不一致；重算后报批准人非法。
	require.ErrorIs(t, svc.Append(context.Background(), tr), ErrTransitionInvalid)

	tr = makeTransition(t, testDefinitionHash, id('1'), StateActive, StateWatch,
		func(tr *Transition) { tr.Approver = "agent:copilot" })
	hash, err := tr.ComputeHash()
	require.NoError(t, err)
	tr.TransitionHash = hash
	require.ErrorIs(t, svc.Append(context.Background(), tr), ErrTransitionInvalid)
}

// TestSnapshotEchoesFreezes：读面把 freeze_id 关联成冻结点字段（只读回显）。
func TestSnapshotEchoesFreezes(t *testing.T) {
	svc, _ := newMemoryService(t)
	ctx := context.Background()
	require.NoError(t, svc.Append(ctx, makeTransition(t, testDefinitionHash, id('1'), StateActive, StateRetired,
		withFreeze(testFreezeID))))

	snapshot, err := svc.Snapshot(ctx, testDefinitionHash)
	require.NoError(t, err)
	require.Equal(t, StateRetired, snapshot.State)
	require.Empty(t, snapshot.AllowedTransitions, "terminal state has no outgoing edge")
	require.Len(t, snapshot.History, 1)
	require.Len(t, snapshot.Freezes, 1)
	require.Equal(t, testFreezeID, snapshot.Freezes[0].FreezeID)
	require.Equal(t, testDefinitionHash, snapshot.Freezes[0].DefinitionHash)
	require.Equal(t, testFreezeID, snapshot.History[0].FreezeID, "read face must not hide freeze_id after retirement")
}

// TestRejectsInvalidDefinitionHash：读面的定义 hash 形状判据（写面的同型判据由
// 契约 `Validate` 先一步给出，见 TestAppendRejectsHistoricalViolations）。
func TestRejectsInvalidDefinitionHash(t *testing.T) {
	svc, _ := newMemoryService(t)
	_, _, err := svc.Current(context.Background(), "not-a-hash")
	require.ErrorIs(t, err, ErrInvalidDefinitionHash)
	_, err = svc.History(context.Background(), strings.Repeat("A", 64))
	require.ErrorIs(t, err, ErrInvalidDefinitionHash, "uppercase hex is not the contract shape")
	_, err = svc.Snapshot(context.Background(), "")
	require.ErrorIs(t, err, ErrInvalidDefinitionHash)
}

// TestNewServiceRequiresStore：空存储不得静默退回「无存储」。
func TestNewServiceRequiresStore(t *testing.T) {
	_, err := NewService(nil)
	require.Error(t, err)
}
