//go:build darwin

package updater

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewInstallerType(t *testing.T) {
	if inst := NewInstaller(); inst == nil {
		t.Fatal("NewInstaller 不应返回 nil")
	}
}

// TestInstallMissingDMGFails 不存在的 dmg：挂载失败路径应返回包装错误，不 panic。
func TestInstallMissingDMGFails(t *testing.T) {
	err := NewInstaller().Install(filepath.Join(t.TempDir(), "nonexistent.dmg"))
	if err == nil || !strings.Contains(err.Error(), "挂载 dmg 失败") {
		t.Fatalf("不存在 dmg 应报「挂载 dmg 失败」，got %v", err)
	}
}

// TestParseMountPointFallbackBranches 覆盖无 tab 回退与 /Volumes 位于中间列的解析分支。
func TestParseMountPointFallbackBranches(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want string
	}{
		{
			name: "无 tab：空格分列时回退到 /Volumes/ 起始到行尾",
			out:  "/dev/disk1 Apple_HFS /Volumes/NoTab\n",
			want: "/Volumes/NoTab",
		},
		{
			name: "/Volumes 位于中间列（末尾列不是挂载点）",
			out:  "/dev/disk1\t/Volumes/Mid\tApple_HFS\n",
			want: "/Volumes/Mid",
		},
		{
			name: "行内嵌 /Volumes 文本但字段均不以它开头",
			out:  "mount from /Volumes/Embedded ok\textra\n",
			want: "/Volumes/Embedded ok",
		},
		{
			name: "多行仅最后一行含挂载点",
			out:  "header line\ndetail line\n/dev/disk9s2\tApple_HFS\t/Volumes/Last\n",
			want: "/Volumes/Last",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := parseMountPoint(c.out); got != c.want {
				t.Fatalf("parseMountPoint(%q) = %q, want %q", c.out, got, c.want)
			}
		})
	}
}

func TestNewRestarterType(t *testing.T) {
	if _, ok := NewRestarter().(*macRestarter); !ok {
		t.Fatalf("NewRestarter 应返回 *macRestarter，got %T", NewRestarter())
	}
}

// installFakeHDIUtil 在临时目录放置假 hdiutil（输出由 FAKE_HDIUTIL_OUT 指定、恒成功），
// 并把该目录置于 PATH 首位，从而在无真机挂载的 CI 上覆盖 Install 的挂载后分支。
func installFakeHDIUtil(t *testing.T, out string) {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
echo "$FAKE_HDIUTIL_OUT"
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "hdiutil"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_HDIUTIL_OUT", out)
}

// TestInstallMountPointUnknown 挂载输出不含 /Volumes/：应立即报「无法确定 dmg 挂载点」，不进入查找 .app。
func TestInstallMountPointUnknown(t *testing.T) {
	installFakeHDIUtil(t, "hdiutil: attach failed")
	err := NewInstaller().Install(filepath.Join(t.TempDir(), "x.dmg"))
	if err == nil || !strings.Contains(err.Error(), "无法确定 dmg 挂载点") {
		t.Fatalf("无挂载点应报「无法确定 dmg 挂载点」，got %v", err)
	}
}

// TestInstallNoAppInDMG 挂载点存在但目录中无 .app：报「dmg 内未找到 .app」。
func TestInstallNoAppInDMG(t *testing.T) {
	installFakeHDIUtil(t, "/dev/disk9s2\tApple_HFS\t/Volumes/SwallowpasteNonexistentTest")
	err := NewInstaller().Install(filepath.Join(t.TempDir(), "x.dmg"))
	if err == nil || !strings.Contains(err.Error(), "dmg 内未找到 .app") {
		t.Fatalf("空挂载点应报「dmg 内未找到 .app」，got %v", err)
	}
}

// TestRestartWaitStepsInCommand 重启接力命令中的等待上限与 restartWaitSteps 联动（防漂移）。
func TestRestartWaitStepsInCommand(t *testing.T) {
	cmd := restartCmd()
	if !strings.Contains(cmd, "[ $i -lt 30 ]") {
		t.Fatalf("restartCmd 等待上限应与 restartWaitSteps=30 一致: %s", cmd)
	}
}
