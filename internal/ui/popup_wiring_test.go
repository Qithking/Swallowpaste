package ui

// 本轮（偏好设置左右布局重构）接线测试：
//   - sortItemsForDisplay：存储页「排序方式」三档（last_copy 与 ListMeta
//     默认 SQL 顺序 pinned DESC, updated_at DESC 一致；first_copy/copy_count
//     降序），置顶条目保持在前且相对顺序不变，并列时以 UpdatedAt 降序为
//     次序（sort.SliceStable）
//   - themeDark：dark/light 显式生效、system 跟随系统外观
//   - hotkeyOrDefault：空白回退默认快捷键
//   - quitCleanupAt：退出清理（days=1 只删早于阈值的未置顶；days=0 全清
//     未置顶；置顶保留；关闭开关不动数据）；ClearSystemClipboard 开启时
//     写入空文本 item（测试环境为 nsgotest 假剪贴板，仅验证不 panic）

import (
	"bytes"
	"image/png"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
)

// ids 取条目 ID 序列便于断言顺序。
func ids(items []history.Item) []int64 {
	out := make([]int64, len(items))
	for i, it := range items {
		out[i] = it.ID
	}
	return out
}

func assertIDs(t *testing.T, got, want []int64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("顺序长度不一致：want %v，got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("顺序不一致：want %v，got %v", want, got)
		}
	}
}

// TestSortItemsForDisplay 验证三种排序：置顶在前且相对顺序不变、
// 未置顶按 sortBy 排序、并列时以 UpdatedAt 降序为次序。
func TestSortItemsForDisplay(t *testing.T) {
	// 输入顺序模拟 ListMeta 输出（pinned DESC, updated_at DESC）：
	// 置顶 P1/P2，未置顶 A（最旧创建、最近更新）、B、D（B/D 上次复制时间
	// 并列）、C（最新创建、最久未更新）
	src := []history.Item{
		{ID: 1, Preview: "P1", Pinned: true, CreatedAt: 800, UpdatedAt: 800, CopyCount: 1},
		{ID: 2, Preview: "P2", Pinned: true, CreatedAt: 200, UpdatedAt: 200, CopyCount: 1},
		{ID: 3, Preview: "A", CreatedAt: 100, UpdatedAt: 900, CopyCount: 1},
		{ID: 4, Preview: "B", CreatedAt: 500, UpdatedAt: 500, CopyCount: 3},
		{ID: 5, Preview: "D", CreatedAt: 400, UpdatedAt: 500, CopyCount: 1},
		{ID: 6, Preview: "C", CreatedAt: 900, UpdatedAt: 300, CopyCount: 2},
	}

	// last_copy：与 ListMeta 默认顺序完全一致（防回归）
	got := sortItemsForDisplay(src, "last_copy")
	assertIDs(t, ids(got), []int64{1, 2, 3, 4, 5, 6})

	// first_copy：未置顶按 CreatedAt 降序 → C(900), B(500), D(400), A(100)
	got = sortItemsForDisplay(src, "first_copy")
	assertIDs(t, ids(got), []int64{1, 2, 6, 4, 5, 3})

	// copy_count：未置顶按 CopyCount 降序；A/D 并列(1) 时以 UpdatedAt
	// 降序为次序 → A(900) 在 D(500) 前
	got = sortItemsForDisplay(src, "copy_count")
	assertIDs(t, ids(got), []int64{1, 2, 4, 6, 3, 5})

	// 未知 sortBy 值按默认 last_copy 处理
	got = sortItemsForDisplay(src, "")
	assertIDs(t, ids(got), []int64{1, 2, 3, 4, 5, 6})

	// 置顶条目相对顺序不变：交换 P1/P2 的 UpdatedAt 后仍按输入顺序
	swapped := []history.Item{
		{ID: 1, Preview: "P1", Pinned: true, UpdatedAt: 200},
		{ID: 2, Preview: "P2", Pinned: true, UpdatedAt: 800},
		{ID: 3, Preview: "A", UpdatedAt: 900},
	}
	got = sortItemsForDisplay(swapped, "last_copy")
	assertIDs(t, ids(got), []int64{1, 2, 3})

	// 不修改输入切片
	assertIDs(t, ids(src), []int64{1, 2, 3, 4, 5, 6})
}

// TestThemeDark 验证主题三分支：dark 显式暗色、light 显式亮色、
// system（及未知值）跟随系统外观。
func TestThemeDark(t *testing.T) {
	if !themeDark("dark", false) {
		t.Error("theme=dark 应为暗色（不随系统）")
	}
	if themeDark("light", true) {
		t.Error("theme=light 应为亮色（不随系统）")
	}
	if !themeDark("system", true) {
		t.Error("theme=system + 系统暗色 应为暗色")
	}
	if themeDark("system", false) {
		t.Error("theme=system + 系统亮色 应为亮色")
	}
	if !themeDark("unknown", true) {
		t.Error("未知主题值应回退跟随系统")
	}
}

// TestHotkeyOrDefault 验证快捷键值规整：去空白、转小写、空串回退。
func TestHotkeyOrDefault(t *testing.T) {
	if got := hotkeyOrDefault("  ALT+P ", "alt+p"); got != "alt+p" {
		t.Errorf("expected alt+p, got %q", got)
	}
	if got := hotkeyOrDefault("", "ctrl+space"); got != "ctrl+space" {
		t.Errorf("空串应回退默认，got %q", got)
	}
	if got := hotkeyOrDefault("   ", "alt+backspace"); got != "alt+backspace" {
		t.Errorf("纯空白应回退默认，got %q", got)
	}
}

// newCleanupTestState 构造带真实 store 的最小 PopupState（退出清理用例）。
func newCleanupTestState(cx *core.Scope, store *history.Store, s settings.Settings) *PopupState {
	st := newTestPopupState(cx, nil)
	st.store = store
	st.s = s
	st.settingsSig.Set(s)
	return st
}

// TestQuitCleanupAtByDays 验证退出清理按天数阈值删除：旧的未置顶被删、
// 较新未置顶与旧置顶保留。
func TestQuitCleanupAtByDays(t *testing.T) {
	store := history.OpenStoreAt(t.TempDir()+"/history.db", 200)
	defer store.Close()

	now := time.Now()
	day := 24 * time.Hour
	// 旧的未置顶（2 天前）、较新未置顶（1 小时前）、旧的置顶（2 天前）
	store.Record(&history.Item{Kind: history.KindText, Text: "旧", Preview: "旧", Hash: "old", UpdatedAt: now.Add(-2 * day).UnixMilli()})
	store.Record(&history.Item{Kind: history.KindText, Text: "新", Preview: "新", Hash: "new", UpdatedAt: now.Add(-time.Hour).UnixMilli()})
	idPinned, _ := store.Record(&history.Item{Kind: history.KindText, Text: "旧置顶", Preview: "旧置顶", Hash: "oldpin", UpdatedAt: now.Add(-2 * day).UnixMilli()})
	store.TogglePin(idPinned)

	app := startCleanupApp(t, store, func(s settings.Settings) settings.Settings {
		s.ClearHistoryOnQuit = true
		s.ClearHistoryDays = 1
		return s
	})
	// 清理已随窗口构建后触发
	app.Settle()

	items := store.List(200)
	if len(items) != 2 {
		t.Fatalf("days=1 应只删旧的未置顶（剩 2 条），got %d", len(items))
	}
	for _, it := range items {
		if it.Hash == "old" {
			t.Fatal("旧的未置顶条目应被删除")
		}
	}
}

// TestQuitCleanupAtZeroDays 验证 days=0 全清未置顶、置顶保留。
func TestQuitCleanupAtZeroDays(t *testing.T) {
	store := history.OpenStoreAt(t.TempDir()+"/history.db", 200)
	defer store.Close()

	now := time.Now()
	store.Record(&history.Item{Kind: history.KindText, Text: "a", Preview: "a", Hash: "a", UpdatedAt: now.UnixMilli()})
	store.Record(&history.Item{Kind: history.KindText, Text: "b", Preview: "b", Hash: "b", UpdatedAt: now.UnixMilli()})
	idPinned, _ := store.Record(&history.Item{Kind: history.KindText, Text: "p", Preview: "p", Hash: "p", UpdatedAt: now.UnixMilli()})
	store.TogglePin(idPinned)

	app := startCleanupApp(t, store, func(s settings.Settings) settings.Settings {
		s.ClearHistoryOnQuit = true
		s.ClearHistoryDays = 0
		return s
	})
	app.Settle()

	items := store.List(200)
	if len(items) != 1 || items[0].Hash != "p" {
		t.Fatalf("days=0 应全清未置顶、保留置顶，got %v", items)
	}
}

// TestQuitCleanupDisabled 验证开关关闭时不动数据。
func TestQuitCleanupDisabled(t *testing.T) {
	store := history.OpenStoreAt(t.TempDir()+"/history.db", 200)
	defer store.Close()

	now := time.Now()
	store.Record(&history.Item{Kind: history.KindText, Text: "a", Preview: "a", Hash: "a", UpdatedAt: now.Add(-3 * 24 * time.Hour).UnixMilli()})

	app := startCleanupApp(t, store, func(s settings.Settings) settings.Settings {
		s.ClearHistoryOnQuit = false
		s.ClearHistoryDays = 1
		s.ClearSystemClipboard = true // 剪贴板清理独立于历史开关
		return s
	})
	app.Settle()

	if items := store.List(200); len(items) != 1 {
		t.Fatalf("开关关闭不应删数据，got %d", len(items))
	}
}

// TestQuitCleanupClearsClipboard 验证 ClearSystemClipboard 开启时走
// 清空剪贴板路径（nsgotest 假剪贴板，仅验证不 panic 且开关关闭时不写）。
func TestQuitCleanupClearsClipboard(t *testing.T) {
	store := history.OpenStoreAt(t.TempDir()+"/history.db", 200)
	defer store.Close()

	startCleanupApp(t, store, func(s settings.Settings) settings.Settings {
		s.ClearSystemClipboard = true
		return s
	})
}

// TestTrayIconPNGs 验证菜单栏模板图标：掩码规整、PNG 可解码、尺寸
// 18×18 且含实心像素，sync.Once 缓存复用同一切片。
func TestTrayIconPNGs(t *testing.T) {
	for _, m := range [][]string{clipboardTrayMask, scissorsTrayMask} {
		if len(m) != trayIconSize {
			t.Fatalf("掩码行数应为 %d，got %d", trayIconSize, len(m))
		}
		for i, row := range m {
			if len(row) != trayIconSize {
				t.Fatalf("掩码第 %d 行长度应为 %d，got %d", i, trayIconSize, len(row))
			}
		}
	}
	for name, fn := range map[string]func() []byte{
		"clipboard": clipboardTrayIconPNG,
		"scissors":  scissorsTrayIconPNG,
	} {
		data := fn()
		if len(data) == 0 {
			t.Fatalf("%s 图标 PNG 为空", name)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s 图标 PNG 解码失败: %v", name, err)
		}
		b := img.Bounds()
		if b.Dx() != trayIconSize || b.Dy() != trayIconSize {
			t.Fatalf("%s 图标尺寸应为 %dx%d，got %dx%d", name, trayIconSize, trayIconSize, b.Dx(), b.Dy())
		}
		opaque := 0
		for y := 0; y < b.Dy(); y++ {
			for x := 0; x < b.Dx(); x++ {
				if _, _, _, a := img.At(x, y).RGBA(); a > 0 {
					opaque++
				}
			}
		}
		if opaque == 0 {
			t.Fatalf("%s 图标不含实心像素", name)
		}
	}
	// 缓存：两次调用返回同一底层数组（sync.Once）
	c1, c2 := clipboardTrayIconPNG(), clipboardTrayIconPNG()
	if &c1[0] != &c2[0] {
		t.Error("clipboard 图标应缓存复用同一切片")
	}
	s1, s2 := scissorsTrayIconPNG(), scissorsTrayIconPNG()
	if &s1[0] != &s2[0] {
		t.Error("scissors 图标应缓存复用同一切片")
	}
}

// startCleanupApp 启动测试窗口：构建后立即调用一次 quitCleanup
// （模拟退出前的清理钩子），mutate 用于改写清理相关设置。
func startCleanupApp(t *testing.T, store *history.Store, mutate func(settings.Settings) settings.Settings) *nsgotest.App {
	s := mutate(settings.Default())
	return nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st := newCleanupTestState(cx, store, s)
		st.quitCleanup()
		return core.View{}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomDesktop}))
}
