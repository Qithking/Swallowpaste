// Package ui 的「关于」窗口与检查更新纯逻辑测试：版本基准、版本比较与展示标签。
package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

// TestCurrentVersionFrom 版本基准取自应用身份（nsgo build 经 ldflags 注入 nsgo.yaml 的 version）：
// 发布构建（非 Development）用注入版本；开发构建（nsgo dev / go build）与无版本字段返回空串。
// 回归背景：旧实现读 debug.ReadBuildInfo，nsgo build 下恒为 (devel)，检查更新的比较基准断链为 0.0.0。
func TestCurrentVersionFrom(t *testing.T) {
	release := core.AppInfo{ID: "dev.thking.swallowpaste", Version: "0.1.2", Development: false}
	if got := currentVersionFrom(release); got != "0.1.2" {
		t.Fatalf("发布构建应取注入版本 0.1.2，got %q", got)
	}
	if got := currentVersionFrom(core.AppInfo{Version: "0.1.2", Development: true}); got != "" {
		t.Fatalf("开发构建应返回空串，got %q", got)
	}
	if got := currentVersionFrom(core.AppInfo{Development: false}); got != "" {
		t.Fatalf("无版本字段应返回空串，got %q", got)
	}
}

// TestCurrentVersionDevBuild 当前测试进程由 go test 构建（开发构建）：无版本标签。
func TestCurrentVersionDevBuild(t *testing.T) {
	if got := currentVersion(); got != "" {
		t.Fatalf("开发构建下 currentVersion 应为空串，got %q", got)
	}
	if label := currentVersionLabel(); label != "开发版" {
		t.Fatalf("开发构建下标签应为「开发版」，got %q", label)
	}
}

// TestNewerSemver GitHub tag 与当前版本比较：有新版报新、相等或更旧不报、空基准（开发构建）任何已发布版本都算新。
func TestNewerSemver(t *testing.T) {
	for _, tc := range []struct {
		latest, cur string
		want        bool
	}{
		{"v0.1.2", "0.1.0", true},
		{"v0.1.2", "0.1.2", false},
		{"v0.1.2", "0.2.0", false},
		{"v0.1.2", "1.0.0", false},
		{"v0.1.2", "", true},
	} {
		if got := newerSemver(tc.latest, tc.cur); got != tc.want {
			t.Errorf("newerSemver(%q, %q) = %v，want %v", tc.latest, tc.cur, got, tc.want)
		}
	}
}

// TestSemverParts 版本段解析：非数字段截断（预发布标签取数字主段），缺段补 0。
func TestSemverParts(t *testing.T) {
	if got := semverParts("v1.2.3-beta"); got != [3]int{1, 2, 3} {
		t.Errorf("semverParts(v1.2.3-beta) = %v，want [1 2 3]", got)
	}
	if got := semverParts("2.1"); got != [3]int{2, 1, 0} {
		t.Errorf("semverParts(2.1) = %v，want [2 1 0]", got)
	}
}
