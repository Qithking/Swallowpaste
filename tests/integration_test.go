package tests

// 跨包集成测试（黑盒）：只使用各包导出 API，验证包间契约。
// 单元测试留在各包内（Go 语言机制要求 _test.go 与被测代码同目录，白盒测试
// 需访问未导出标识符），本目录只放跨包端到端场景。

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/thking/swallowpaste/internal/history"
	"github.com/thking/swallowpaste/internal/settings"
)

// TestSettingsDriveStoreCapacity 集成场景：设置中的 MaxItems 驱动历史库容量。
// 验证 settings → history 的跨包契约：保存配置后读出的 MaxItems 传入
// OpenStoreAt，超量未置顶条目被裁剪且最新保留；关闭重开后数据持久化。
func TestSettingsDriveStoreCapacity(t *testing.T) {
	// HOME 重定向隔离真实用户配置（与 settings 包内测试同手法）
	dir := t.TempDir()
	oldHome := os.Getenv("HOME")
	os.Setenv("HOME", dir)
	t.Cleanup(func() { os.Setenv("HOME", oldHome) })

	s := settings.Default()
	s.MaxItems = 3
	if err := settings.Save(s); err != nil {
		t.Fatalf("保存设置: %v", err)
	}
	if loaded := settings.Load(); loaded.MaxItems != 3 {
		t.Fatalf("配置往返后 MaxItems 应为 3，实际 %d", loaded.MaxItems)
	}

	// 配置容量驱动历史库：写入 5 条只留最新 3 条
	dbPath := filepath.Join(t.TempDir(), "history.db")
	store := history.OpenStoreAt(dbPath, settings.Load().MaxItems)
	for i, text := range []string{"条目一", "条目二", "条目三", "条目四", "条目五"} {
		if _, err := store.Record(&history.Item{Kind: history.KindText, Text: text, Hash: text}); err != nil {
			t.Fatalf("写入条目 %d: %v", i+1, err)
		}
	}
	if got := len(store.List(100)); got != 3 {
		t.Errorf("MaxItems=3 时列表应裁剪为 3 条，实际 %d 条", got)
	}
	if items := store.List(1); len(items) == 0 || items[0].Text != "条目五" {
		t.Errorf("最新条目应为「条目五」，实际 %+v", items)
	}
	store.Close()

	// 重开同一库：持久化验证（黑盒契约：路径即库）
	reopened := history.OpenStoreAt(dbPath, 3)
	defer reopened.Close()
	if got := len(reopened.List(100)); got != 3 {
		t.Errorf("重开后应仍有 3 条持久化条目，实际 %d 条", got)
	}
}

// TestClearOlderThanKeepsPinned 集成场景：按天清除（对应设置项「退出时清除
// 历史记录」）只删旧数据，置顶与近期条目保留。
func TestClearOlderThanKeepsPinned(t *testing.T) {
	store := history.OpenStoreAt(filepath.Join(t.TempDir(), "history.db"), 10)
	defer store.Close()

	old := time.Now().Add(-48 * time.Hour).UnixMilli()
	recent := time.Now().UnixMilli()
	if _, err := store.Record(&history.Item{Kind: history.KindText, Text: "旧条目", Hash: "旧", CreatedAt: old, UpdatedAt: old}); err != nil {
		t.Fatalf("写入旧条目: %v", err)
	}
	// Record 的 pinned 列硬编码 0，置顶须经 TogglePin 设置（与 Store 语义一致）
	idPinned, err := store.Record(&history.Item{Kind: history.KindText, Text: "置顶条目", Hash: "置顶", CreatedAt: old, UpdatedAt: old})
	if err != nil {
		t.Fatalf("写入置顶条目: %v", err)
	}
	store.TogglePin(idPinned)
	if _, err := store.Record(&history.Item{Kind: history.KindText, Text: "新条目", Hash: "新", CreatedAt: recent, UpdatedAt: recent}); err != nil {
		t.Fatalf("写入新条目: %v", err)
	}

	if n, err := store.ClearOlderThan(time.Now().Add(-24 * time.Hour).UnixMilli()); err != nil || n != 1 {
		t.Fatalf("应清除 1 条旧条目，实际 %d 条（err=%v）", n, err)
	}
	if items := store.List(10); len(items) != 2 {
		t.Fatalf("置顶+新条目应保留，实际 %d 条", len(items))
	}
}
