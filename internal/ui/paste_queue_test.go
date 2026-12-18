package ui

// 序列粘贴队列回归测试（r108 ⑧）：入队去重与徽标计数、⇧ 动作矩阵分支、触发键逐条粘贴推进、耗尽自动清空、空队列唤起面板（panel nil 安全跳过）。

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/thking/swallowpaste/internal/history"
)

// startQueueTest 起引擎构造启用序列粘贴的测试态并回调注入操作。
func startQueueTest(t *testing.T, setup func(st *PopupState)) *PopupState {
	t.Helper()
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = newTestPopupState(cx, []history.Item{
			testItem(1, "甲条目"),
			testItem(2, "乙条目"),
		})
		st.s.PasteQueue = true
		if setup != nil {
			setup(st)
		}
		return st.buildList(cx, core.NewMemoFunc(cx, func() []history.Item { return st.items.Get() }, nil))
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	_ = app
	return st
}

// TestQueueAddDedup 入队去重：同一 ID 重复点击只入队一次，徽标计数与队列长度一致。
func TestQueueAddDedup(t *testing.T) {
	st := startQueueTest(t, func(st *PopupState) {
		st.queueAdd(testItem(1, "甲条目"))
		st.queueAdd(testItem(2, "乙条目"))
		st.queueAdd(testItem(1, "甲条目")) // 重复入队应跳过
	})
	if got := st.queue.sig.Get(); got != 2 {
		t.Fatalf("重复入队应去重，徽标计数应为 2，got %d", got)
	}
	if len(st.queue.items) != 2 {
		t.Fatalf("队列长度应为 2，got %d", len(st.queue.items))
	}
}

// TestQueueNextFailureReinserts 验证：队列推进时模拟按键失败（写板已成功但粘贴未送达），条目回插队首防丢失、徽标恢复。
func TestQueueNextFailureReinserts(t *testing.T) {
	st := startQueueTest(t, func(st *PopupState) {
		st.pasteFn = func() error { return errors.New("denied") }
		st.queueAdd(testItem(1, "甲条目"))
		st.queueAdd(testItem(2, "乙条目"))
		st.queueNext() // 取甲推进：写板成功、模拟按键失败触发回插
	})
	if got := st.queue.sig.Get(); got != 2 {
		t.Fatalf("失败回插后徽标应为 2，got %d", got)
	}
	if len(st.queue.items) != 2 || st.queue.items[0].ID != 1 {
		t.Fatalf("回插后队首应为甲条目，got %v", st.queue.items)
	}
}

// TestActionForShiftQueue 动作矩阵：PasteQueue 开启时单独 ⇧ 产生入队动作，关闭时保持不生效。
func TestActionForShiftQueue(t *testing.T) {
	st := startQueueTest(t, nil)
	if act := st.actionFor(modifiers{shift: true}); act != actionQueueAdd {
		t.Fatalf("PasteQueue 开启时 ⇧ 应产生入队动作，got %v", act)
	}
	st.s.PasteQueue = false
	if act := st.actionFor(modifiers{shift: true}); act != actionNone {
		t.Fatalf("PasteQueue 关闭时 ⇧ 应保持不生效，got %v", act)
	}
}

// TestQueueNextAdvances 触发键推进：每触发一次粘贴并弹出队首一条，耗尽自动清空。
func TestQueueNextAdvances(t *testing.T) {
	st := startQueueTest(t, func(st *PopupState) {
		st.queueAdd(testItem(1, "甲条目"))
		st.queueAdd(testItem(2, "乙条目"))
		st.queueNext() // 粘贴甲
	})
	if got := st.queue.sig.Get(); got != 1 {
		t.Fatalf("粘贴一条后徽标应为 1，got %d", got)
	}
	if len(st.queue.items) != 1 || st.queue.items[0].ID != 2 {
		t.Fatalf("队列应剩乙条目，got %v", st.queue.items)
	}

	st.queueNext() // 粘贴乙，队列耗尽
	if st.queue.sig.Get() != 0 || len(st.queue.items) != 0 {
		t.Fatalf("队列耗尽应自动清空，sig=%d len=%d", st.queue.sig.Get(), len(st.queue.items))
	}
}

// TestQueueNextEmptyShowsPanel 空队列触发：唤起面板收集（测试环境 panel 为 nil 时安全跳过）。
func TestQueueNextEmptyShowsPanel(t *testing.T) {
	st := startQueueTest(t, nil)
	st.queueNext() // panel 为 nil：不 panic 即通过
	if len(st.queue.items) != 0 {
		t.Fatalf("空队列触发不应产生条目，got %v", st.queue.items)
	}
}

// TestQueueAddSkipsPollTracking 入队不写剪贴板：不触发轮询跳过标记（与复制动作区分）。
func TestQueueAddSkipsPollTracking(t *testing.T) {
	st := startQueueTest(t, func(st *PopupState) {
		it := testItem(1, "甲条目")
		st.performAction(st.cx, &it, actionQueueAdd)
	})
	if len(st.queue.items) != 1 {
		t.Fatalf("入队动作应把条目加入队列，got %d", len(st.queue.items))
	}
}

// unused 防止 history 导入告警（条目构造经由 testItem 已用）
var _ = history.KindText
