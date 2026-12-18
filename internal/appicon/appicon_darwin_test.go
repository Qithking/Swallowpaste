//go:build darwin

// macOS 专属集成测试（r85 自 appicon_test.go 拆出）：依赖 osascript/sips/本机安装的应用，
// 仅 darwin 构建执行，不影响 Linux/Windows 测试运行。
package appicon

import (
	"os"
	"testing"
	"time"
)

// TestScanProjections 验证扫描结果双投影语义（r160 立项）：表同 id 保首见路径、列表按显示名排序。
func TestScanProjections(t *testing.T) {
	ents := []scanEntry{
		{"/A1", "com.a", "Alpha"},
		{"/A2", "com.a", "Alpha2"},
		{"/B", "com.b", "Beta"},
	}
	tbl := projectTable(ents)
	if tbl["com.a"] != "/A1" || tbl["com.b"] != "/B" || len(tbl) != 2 {
		t.Fatalf("projectTable 同 id 应保首个路径：%v", tbl)
	}
	apps := projectApps(ents)
	if len(apps) != 3 || apps[0].Name != "Alpha" || apps[2].Name != "Beta" {
		t.Fatalf("projectApps 应按显示名排序：%v", apps)
	}
}

// TestScanLocateApp 验证本地应用目录扫描可定位 bundle id；osascript 需向目标应用发 Apple 事件且未授权返回 -1743，故优先本地扫描。
func TestScanLocateApp(t *testing.T) {
	if _, err := os.Stat("/Applications/Microsoft Edge.app"); err != nil {
		t.Skip("本机未安装 Microsoft Edge.app，跳过")
	}
	// 表异步构建（秒级）：条件等待表就绪，绝不固定 sleep
	WarmupAll()
	var got string
	deadline := time.After(60 * time.Second)
waiting:
	for {
		if got = scanLocateApp("com.microsoft.edgemac"); got == "/Applications/Microsoft Edge.app" {
			break waiting
		}
		select {
		case <-deadline:
			t.Fatalf("scanLocateApp(com.microsoft.edgemac) = %q, want /Applications/Microsoft Edge.app", got)
		case <-time.After(50 * time.Millisecond):
		}
	}
	if got := scanLocateApp("bogus.bundle.not.installed"); got != "" {
		t.Fatalf("未安装的 bundle id 应返回空串：got %q", got)
	}
}

// TestPNGIntegration 本机集成测试（osascript/sips）：Finder 图标可取到合法 PNG 并落缓存；扫描表异步构建，用就绪回调条件等待，首轮 PNG 允许 nil。
func TestPNGIntegration(t *testing.T) {
	WarmupAll()

	var data []byte
	deadline := time.After(60 * time.Second)
waiting:
	for {
		data, _ = PNG("com.apple.finder")
		if len(data) > 0 {
			break waiting
		}
		// 测试二进制无渲染链驱动 WarmPNG：miss 后主动触发异步生成（pngWarming 去重），r100 后 PNG 只读缓存
		WarmPNG("com.apple.finder")
		select {
		case <-deadline:
			t.Fatal("timeout waiting for icon resolution")
		case <-time.After(50 * time.Millisecond):
			// 轮询重试（条件等待，非固定 sleep）：表/图标就绪后必然命中
		}
	}
	if len(data) == 0 {
		t.Fatal("expected non-empty PNG data")
	}
	// PNG 魔数校验
	if string(data[:8]) != "\x89PNG\r\n\x1a\n" {
		t.Fatalf("not a PNG file")
	}
	// 二次调用应命中缓存
	data2, err := PNG("com.apple.finder")
	if err != nil {
		t.Fatalf("PNG cached: %v", err)
	}
	if string(data) != string(data2) {
		t.Error("cached PNG differs from first result")
	}
}
