package ui

// 忽略名单与敏感名单编辑补充单测：生成器类型/正则/来源应用三清单的增改删重置、
// 非法与重复拒绝、敏感规则开关初始化，以及轮询过滤入口 IgnoredSource/Types/Content/Sensitive。

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/thking/swallowpaste/internal/clipboard"
	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
)

func newListsTestPopup(t *testing.T) (*PopupState, *nsgotest.App) {
	t.Helper()
	isolateUserConfigDir(t)
	var st *PopupState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = &PopupState{
			cx:       cx,
			s:        settings.Default(),
			prefsSig: core.NewSignal(cx, 1),
		}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
	app.Settle()
	return st, app
}

func TestIgnoredPasteboardTypeList(t *testing.T) {
	st, _ := newListsTestPopup(t)

	if err := st.addIgnoredPasteboardType("  "); err != errIgnoreEmpty {
		t.Fatalf("空白条目应拒绝，got %v", err)
	}
	if err := st.addIgnoredPasteboardType("com.example.Type"); err != nil {
		t.Fatalf("追加失败: %v", err)
	}
	if err := st.addIgnoredPasteboardType("com.example.Type"); err != errIgnoreDup {
		t.Fatalf("重复应拒绝，got %v", err)
	}
	if len(st.s.IgnoredPasteboardTypes) != len(settings.Default().IgnoredPasteboardTypes)+1 {
		t.Fatalf("名单长度不符: %v", st.s.IgnoredPasteboardTypes)
	}

	// 行内编辑：正常改名 / 与其他条目重复拒绝 / 越界拒绝
	if err := st.setIgnoredPasteboardType(0, "com.example.Renamed"); err != nil {
		t.Fatalf("行内编辑失败: %v", err)
	}
	if st.s.IgnoredPasteboardTypes[0] != "com.example.Renamed" {
		t.Fatalf("编辑未生效: %v", st.s.IgnoredPasteboardTypes)
	}
	last := len(st.s.IgnoredPasteboardTypes) - 1
	if err := st.setIgnoredPasteboardType(0, st.s.IgnoredPasteboardTypes[last]); err != errIgnoreDup {
		t.Fatalf("编辑成他人重复值应拒绝，got %v", err)
	}
	if err := st.setIgnoredPasteboardType(99, "x.Type"); err != errIgnoreEmpty {
		t.Fatalf("越界编辑应拒绝，got %v", err)
	}

	// 删除与越界 no-op
	st.removeIgnoredPasteboardType(0)
	if len(st.s.IgnoredPasteboardTypes) == 0 {
		t.Fatal("删除后不应为空")
	}
	st.removeIgnoredPasteboardType(-1)
	st.removeIgnoredPasteboardType(999)

	// 重置恢复默认两个瞬态类型
	st.resetIgnoredPasteboardTypes()
	if len(st.s.IgnoredPasteboardTypes) != len(settings.Default().IgnoredPasteboardTypes) {
		t.Fatalf("重置应恢复默认清单，got %v", st.s.IgnoredPasteboardTypes)
	}
}

func TestIgnoredPatternList(t *testing.T) {
	st, _ := newListsTestPopup(t)

	if err := st.addIgnoredPattern("["); err == nil {
		t.Fatal("非法正则应拒绝")
	}
	if err := st.addIgnoredPattern("(?i)secret-\\d+"); err != nil {
		t.Fatalf("合法正则应接受: %v", err)
	}
	if err := st.addIgnoredPattern("(?i)secret-\\d+"); err != errIgnoreDup {
		t.Fatalf("重复正则应拒绝，got %v", err)
	}
	if err := st.setIgnoredPattern(0, "("); err == nil {
		t.Fatal("行内编辑非法正则应拒绝")
	}
	if err := st.setIgnoredPattern(0, "new-pattern"); err != nil {
		t.Fatalf("行内编辑合法正则失败: %v", err)
	}
	if st.s.IgnoredPatterns[0] != "new-pattern" {
		t.Fatalf("编辑未生效: %v", st.s.IgnoredPatterns)
	}
	st.removeIgnoredPattern(0)
	if len(st.s.IgnoredPatterns) != 0 {
		t.Fatalf("删除后应为空，got %v", st.s.IgnoredPatterns)
	}
	st.resetIgnoredPatterns() // 清空路径幂等
}

func TestSensitiveListAndRules(t *testing.T) {
	st, _ := newListsTestPopup(t)

	if err := st.addSensitiveSourceApp("com.test.secret"); err != nil {
		t.Fatalf("追加敏感来源失败: %v", err)
	}
	if !st.sensitiveSourceAppExists("com.test.secret") {
		t.Fatal("新增来源应命中存在性检查")
	}
	if err := st.addSensitiveSourceApp("com.test.secret"); err != errIgnoreDup {
		t.Fatalf("重复来源应拒绝，got %v", err)
	}
	st.removeSensitiveSourceAppAt(len(st.s.SensitiveSourceApps) - 1)
	if st.sensitiveSourceAppExists("com.test.secret") {
		t.Fatal("删除后不应命中")
	}
	// 边界越界 no-op
	st.removeSensitiveSourceAppAt(99)

	// 重置恢复预置密码管理器名单
	st.resetSensitiveSourceApps()
	if len(st.s.SensitiveSourceApps) != len(settings.Default().SensitiveSourceApps) {
		t.Fatalf("重置应恢复默认敏感来源名单，got %v", st.s.SensitiveSourceApps)
	}

	// 规则开关：nil map 自动初始化为默认全启用，再按需关闭
	st.s.SensitiveRules = nil
	st.setSensitiveRule(clipboard.SensitiveRuleHex32, false)
	if st.s.SensitiveRules[clipboard.SensitiveRuleHex32] {
		t.Fatal("规则应被关闭")
	}
	st.setSensitiveRule(clipboard.SensitiveRuleHex32, true)
	if !st.s.SensitiveRules[clipboard.SensitiveRuleHex32] {
		t.Fatal("规则应被开启")
	}
}

func TestPollerFilters(t *testing.T) {
	st, _ := newListsTestPopup(t)

	// 忽略来源
	st.addIgnoredSourceApp("com.test.ignored")
	if !st.IgnoredSource("com.test.ignored") || st.IgnoredSource("com.test.other") {
		t.Fatal("忽略来源判定不符")
	}
	st.removeIgnoredSourceApp("com.test.ignored")
	st.removeIgnoredSourceAppAt(99)
	st.resetIgnoredSourceApps()

	// 忽略生成器类型
	if !st.IgnoredTypes([]string{"com.typeit4me.clipping"}) {
		t.Fatal("默认瞬态类型应命中忽略清单")
	}
	if st.IgnoredTypes([]string{"public.utf8-plain-text"}) {
		t.Fatal("普通类型不应命中")
	}

	// 忽略内容正则（含缓存重编译）
	_ = st.addIgnoredPattern("^TOPSECRET")
	if !st.IgnoredContent(history.Item{Kind: history.KindText, Text: "TOPSECRET-1"}) {
		t.Fatal("命中正则应返回 true")
	}
	if st.IgnoredContent(history.Item{Kind: history.KindText, Text: "normal"}) {
		t.Fatal("未命中正则应返回 false")
	}

	// 敏感处置：总开关关闭 → 不处置；开启后丢弃优先；再切换为打码；两者都关不处置
	it := history.Item{Kind: history.KindText, Text: "1234567890123"}
	if hit, drop := st.Sensitive(it); hit || drop {
		t.Fatal("总开关关闭时不应处置")
	}
	st.s.SensitiveEnabled = true
	if hit, drop := st.Sensitive(it); !hit || !drop {
		t.Fatalf("开启后应命中并丢弃（默认 SensitiveDrop），got hit=%v drop=%v", hit, drop)
	}
	st.s.SensitiveDrop = false
	st.s.SensitiveMask = true
	if hit, drop := st.Sensitive(it); !hit || drop {
		t.Fatalf("打码模式应命中但不丢弃，got hit=%v drop=%v", hit, drop)
	}
	st.s.SensitiveMask = false
	if hit, _ := st.Sensitive(it); hit {
		t.Fatal("丢弃与打码均关闭时不应处置")
	}
}
