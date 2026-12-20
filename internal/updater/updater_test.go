// Package updater 的纯逻辑测试：版本比较、资产选择、平台分类、进度格式化。
package updater

import (
	"testing"
)

// TestNewerSemver 版本比较：有新版报新、相等或更旧不报、空基准任何已发布版本都算新。
// beta 排序：0.1.3-beta.2 > 0.1.3-beta.1 > 0.1.3 > 0.1.2
func TestNewerSemver(t *testing.T) {
	for _, tc := range []struct {
		latest, cur string
		want        bool
	}{
		// 基础比较
		{"v0.1.2", "0.1.0", true},
		{"v0.1.2", "0.1.2", false},
		{"v0.1.2", "0.2.0", false},
		{"v0.1.2", "1.0.0", false},
		{"v0.1.2", "", true},
		{"v0.1.3", "0.1.2", true},
		{"v0.2.0", "0.1.9", true},
		{"v1.0.0", "0.9.9", true},
		// beta vs stable：stable 优先于 beta（beta 用户可升至正式版，消除停更死区）
		{"v0.1.3-beta.1", "0.1.3", false},
		{"v0.1.3", "0.1.3-beta.1", true},
		{"v0.1.3-beta", "0.1.3", false},
		// beta 数字比较
		{"v0.1.3-beta.2", "0.1.3-beta.1", true},
		{"v0.1.3-beta.1", "0.1.3-beta.2", false},
		{"v0.1.3-beta.1", "0.1.3-beta.1", false},
		{"v0.1.3-beta", "0.1.3-beta.0", false}, // -beta 等价 -beta.0
		// beta 跨主版本号
		{"v0.1.3-beta.1", "0.1.2", true},
		{"v0.1.2", "0.1.3-beta.1", false},
		// 非 beta 预发布后缀按 beta.0 兜底：主段定胜负不漏弹，不新于同号 stable
		{"v0.1.4-rc.1", "0.1.3", true},
		{"v0.1.4-rc.1", "0.1.4", false},
		{"v0.1.4-alpha", "0.1.3", true},
		// beta 序号带尾巴截断（beta.2-rc → beta.2）
		{"v0.1.3-beta.2-rc", "0.1.3-beta.1", true},
		// 完整排序验证：0.1.3 > 0.1.3-beta.2 > 0.1.3-beta.1 > 0.1.2
		{"v0.1.3", "0.1.3-beta.2", true},
		{"v0.1.3-beta.2", "0.1.3-beta.1", true},
		{"v0.1.3-beta.1", "0.1.2", true},
	} {
		if got := NewerSemver(tc.latest, tc.cur); got != tc.want {
			t.Errorf("NewerSemver(%q, %q) = %v，want %v", tc.latest, tc.cur, got, tc.want)
		}
	}
}

// TestSemverParts 版本段解析：非数字段截断，缺段补 0。
func TestSemverParts(t *testing.T) {
	if got := semverParts("v1.2.3-beta"); got != [3]int{1, 2, 3} {
		t.Errorf("semverParts(v1.2.3-beta) = %v，want [1 2 3]", got)
	}
	if got := semverParts("2.1"); got != [3]int{2, 1, 0} {
		t.Errorf("semverParts(2.1) = %v，want [2 1 0]", got)
	}
	if got := semverParts("v0.1.0"); got != [3]int{0, 1, 0} {
		t.Errorf("semverParts(v0.1.0) = %v，want [0 1 0]", got)
	}
	if got := semverParts("v0.1.3-beta.2"); got != [3]int{0, 1, 3} {
		t.Errorf("semverParts(v0.1.3-beta.2) = %v，want [0 1 3]", got)
	}
}

// TestClassifyAsset 文件名到平台标识的分类。
func TestClassifyAsset(t *testing.T) {
	for _, tc := range []struct {
		name string
		want string
	}{
		{"swallowpaste-v0.1.3-macos-universal.dmg", "macos_universal"},
		{"swallowpaste-v0.1.3-macos_universal.dmg", "macos_universal"},
		{"swallowpaste-v0.1.3-windows-x64-setup.exe", "windows_x64"},
		{"swallowpaste-v0.1.3-windows_x64-setup.exe", "windows_x64"},
		{"swallowpaste-v0.1.3-windows-arm64-setup.exe", "windows_arm64"},
		{"swallowpaste-v0.1.3-windows_arm64-setup.exe", "windows_arm64"},
		{"swallowpaste-v0.1.3-linux_x64.zip", "linux_x64"},
		{"swallowpaste-v0.1.3-linux_arm64.zip", "linux_arm64"},
		{"swallowpaste-v0.1.4-macos-universal-to-windows-x64-converter.zip", ""},
		{"SWALLOWPASTE-v0.1.3-MACOS-UNIVERSAL.DMG", "macos_universal"},
		{"unknown-file.txt", ""},
	} {
		if got := classifyAsset(tc.name); got != tc.want {
			t.Errorf("classifyAsset(%q) = %q，want %q", tc.name, got, tc.want)
		}
	}
}

// TestSelectAsset 从发布信息中选择当前平台的资产。
func TestSelectAsset(t *testing.T) {
	info := &ReleaseInfo{
		TagName: "v0.1.3",
		Assets: []Asset{
			{Name: "macos.dmg", URL: "https://example.com/macos.dmg", Size: 14000000, Platform: "macos_universal"},
			{Name: "win-x64.exe", URL: "https://example.com/win.exe", Size: 15000000, Platform: "windows_x64"},
			{Name: "linux.zip", URL: "https://example.com/linux.zip", Size: 8000000, Platform: "linux_x64"},
		},
	}
	asset, ok := SelectAsset(info)
	if !ok {
		t.Fatal("应找到当前平台的资产")
	}
	// 在 macOS 测试环境下应选中 macos_universal
	want := currentPlatformAsset()
	if asset.Platform != want {
		t.Errorf("选中平台 %q，want %q", asset.Platform, want)
	}
}

// TestSelectAssetNotFound 无匹配平台时返回 false。
func TestSelectAssetNotFound(t *testing.T) {
	info := &ReleaseInfo{
		TagName: "v0.1.3",
		Assets: []Asset{
			{Name: "other.zip", Platform: "unknown"},
		},
	}
	_, ok := SelectAsset(info)
	if ok {
		t.Fatal("无匹配资产时应返回 false")
	}
}

// TestFormatProgress 进度文本格式化。
func TestFormatProgress(t *testing.T) {
	// 已知值断言
	if got := FormatProgress(0, 0); got != "0 B" {
		t.Errorf("FormatProgress(0,0) = %q，want %q", got, "0 B")
	}
	if got := FormatProgress(1024, 0); got != "1.0 KB" {
		t.Errorf("FormatProgress(1024,0) = %q，want %q", got, "1.0 KB")
	}
	// 带百分比
	got := FormatProgress(5*1024*1024, 20*1024*1024)
	if got != "5.0 MB / 20.0 MB (25%)" {
		t.Errorf("FormatProgress(5MB,20MB) = %q，want %q", got, "5.0 MB / 20.0 MB (25%)")
	}
}

// TestFormatBytes 字节数格式化。
func TestFormatBytes(t *testing.T) {
	if got := formatBytes(500); got != "500 B" {
		t.Errorf("formatBytes(500) = %q，want %q", got, "500 B")
	}
	if got := formatBytes(2048); got != "2.0 KB" {
		t.Errorf("formatBytes(2048) = %q，want %q", got, "2.0 KB")
	}
}
