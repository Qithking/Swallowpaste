// appicon.go 测试：cachePath 路径安全（拒绝路径穿越）、findIconFile 取最大 .icns、扫描定位与持久化、PNG 集成测试（本机专用）。
// 用 setTableForTest/resetTableForTest 操控全局扫描表，避免测试触发真实扫描。
package appicon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCachePathRejectsTraversal(t *testing.T) {
	// 非法 bundle id（路径穿越、非法字符）必须拒绝，防止写任意文件
	for _, id := range []string{"../evil", "com.apple/../../x", "a b", "", "x\ny", "a;rm"} {
		if _, err := cachePath(id); err == nil {
			t.Errorf("cachePath(%q) should fail", id)
		}
	}
}

// TestPrimeAndApps（r159）：Prime 回填两表与就绪语义、Apps 未就绪返回 nil 且返回拷贝。
func TestPrimeAndApps(t *testing.T) {
	oldNames, oldApps := namesTable, appsTable
	defer func() { namesTable, appsTable = oldNames, oldApps }()
	namesTable, appsTable = nil, nil // 重置前置：隔离 TestScanLocateApp 等真扫描测试的预热污染（审查 c1）
	Prime(nil)
	if Apps() != nil {
		t.Fatal("空结果不应写入缓存")
	}
	Prime([]AppEntry{{BundleID: "com.test.app", Name: "测试应用"}})
	apps := Apps()
	if len(apps) != 1 || apps[0].BundleID != "com.test.app" {
		t.Fatalf("Prime 后 Apps 应返回列表，实际 %v", apps)
	}
	if Name("com.test.app") != "测试应用" {
		t.Fatalf("Prime 后 Name 应命中缓存，实际 %q", Name("com.test.app"))
	}
	apps[0].Name = "外部改写"
	if Apps()[0].Name != "测试应用" {
		t.Fatal("Apps 应返回拷贝，外部改写不应影响缓存")
	}
}

func TestCachePathValid(t *testing.T) {
	p, err := cachePath("com.apple.finder")
	if err != nil {
		t.Fatalf("cachePath: %v", err)
	}
	if !strings.HasSuffix(p, filepath.Join("dev.thking.swallowpaste", "appicons", "com.apple.finder.png")) {
		t.Errorf("unexpected cache path: %s", p)
	}
}

// TestIconCacheKey（r83）Windows 图标缓存键：exe 路径含 : \ 等字符不能作文件名，
// 键必须是路径哈希且稳定、无冲突前缀。
func TestIconCacheKey(t *testing.T) {
	a := `C:\Program Files\Google\Chrome\Application\chrome.exe`
	b := `C:\Program Files\Mozilla Firefox\firefox.exe`
	ka, kb := iconCacheKey(a), iconCacheKey(b)
	if ka == kb {
		t.Fatal("不同 exe 路径的缓存键不应相同")
	}
	if iconCacheKey(a) != ka {
		t.Fatal("同一路径的缓存键应稳定")
	}
	// 16 hex（SHA-256 前 8 字节），可安全作文件名
	if len(ka) != 16 || strings.ContainsAny(ka, `\/:*?"<>|`) {
		t.Fatalf("缓存键应长 16 且不含文件系统非法字符，got %q", ka)
	}
}

func TestFindIconFile(t *testing.T) {
	// 构造伪 .app：Resources 下两个 icns，取最大的
	root := t.TempDir()
	res := filepath.Join(root, "Test.app", "Contents", "Resources")
	if err := os.MkdirAll(res, 0o755); err != nil {
		t.Fatal(err)
	}
	small := filepath.Join(res, "small.icns")
	big := filepath.Join(res, "AppIcon.icns")
	if err := os.WriteFile(small, []byte("xx"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(big, []byte("xxxxxxxxxxxx"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := findIconFile(filepath.Join(root, "Test.app"))
	if err != nil {
		t.Fatalf("findIconFile: %v", err)
	}
	if got != big {
		t.Errorf("expected largest icns %s, got %s", big, got)
	}

	// 无 icns 的 app 应返回 nil 而不报错
	empty := filepath.Join(t.TempDir(), "Empty.app", "Contents", "Resources")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err = findIconFile(filepath.Join(t.TempDir(), "Empty.app"))
	if err != nil {
		t.Fatalf("findIconFile(empty): %v", err)
	}
	if got != "" {
		t.Errorf("expected empty icon path, got %s", got)
	}
}

// TestScanLocateApp / TestPNGIntegration 为 macOS 专属测试（osascript/sips 系统依赖），见 appicon_darwin_test.go。

// TestScanTablePersistence 验证扫描表持久化往返与损坏/缺失容错：全盘扫描是秒级子进程风暴，跨进程持久化后重启不再重建（面板秒开的关键）。
func TestScanTablePersistence(t *testing.T) {
	p := filepath.Join(t.TempDir(), "scan_table.json")
	table := map[string]string{
		"com.example.a": "/Applications/A.app",
		"com.example.b": "/System/Applications/B.app",
	}
	if err := saveScanTableTo(p, table); err != nil {
		t.Fatalf("saveScanTableTo: %v", err)
	}
	got := loadScanTableFrom(p)
	if len(got) != 2 {
		t.Fatalf("loadScanTableFrom returned %d entries, want 2", len(got))
	}
	if got["com.example.a"] != "/Applications/A.app" ||
		got["com.example.b"] != "/System/Applications/B.app" {
		t.Errorf("round-trip mismatch: %v", got)
	}

	// 损坏文件：返回空表不 panic
	if err := os.WriteFile(p, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := loadScanTableFrom(p); len(got) != 0 {
		t.Errorf("corrupt file should yield empty table, got %v", got)
	}
	// 不存在的文件：返回空表
	if got := loadScanTableFrom(filepath.Join(t.TempDir(), "missing.json")); len(got) != 0 {
		t.Errorf("missing file should yield empty table, got %v", got)
	}
}

// TestPNGWithReadyTableSkipsScan 验证表就绪时 PNG 不触发全盘扫描、快速返回（该 bundle 图标未生成时为 nil，行渲染不阻塞）。
func TestPNGWithReadyTableSkipsScan(t *testing.T) {
	setTableForTest(map[string]string{
		"com.test.seed": "/nonexistent/App.app", // 表命中但应用不存在 → 快速 nil
	})
	t.Cleanup(resetTableForTest)

	start := time.Now()
	data, err := PNG("com.test.seed")
	if err != nil {
		t.Fatalf("PNG: %v", err)
	}
	if data != nil {
		t.Errorf("图标未生成时应返回 nil，got %d bytes", len(data))
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("表就绪时 PNG 应快速返回（不触发扫描），耗时 %v", elapsed)
	}
}
