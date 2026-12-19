//go:build darwin

// Package updater 的 macOS 安装器测试（r81）：hdiutil attach 挂载点解析。
// 背景：-quiet 会吞掉 stdout 导致挂载点解析为空，安装时报「dmg 内未找到 .app」；
// 修复后按真实输出格式（tab 分列，挂载点为 /Volumes/ 行的行尾列）解析。
package updater

import (
	"regexp"
	"strings"
	"testing"
)

// TestParseMountPoint 覆盖真机实测的 hdiutil attach 输出格式。
func TestParseMountPoint(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want string
	}{
		{
			name: "空输出（-quiet 吞掉的场景，修复前根因）",
			out:  "",
			want: "",
		},
		{
			name: "GPT dmg 双行：分区表行挂载点为空 + 数据分区行",
			out:  "/dev/disk5          \tGUID_partition_scheme         \t\n/dev/disk5s1        \tApple_HFS                     \t/Volumes/R81Probe\n",
			want: "/Volumes/R81Probe",
		},
		{
			name: "单行输出",
			out:  "/dev/disk4s1\tApple_HFS\t/Volumes/Swallowpaste\n",
			want: "/Volumes/Swallowpaste",
		},
		{
			name: "卷名含空格（取到行尾，不被空格截断）",
			out:  "/dev/disk4s1\tApple_HFS\t/Volumes/Swallowpaste 2\n",
			want: "/Volumes/Swallowpaste 2",
		},
		{
			name: "无 /Volumes 行（挂载失败等异常输出）",
			out:  "hdiutil: attach failed\n",
			want: "",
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

// r97：重启接力命令必须含「等旧进程消失」守卫与 open 启动，防止 open -a 只激活
// 退出中的旧实例导致无法重启。
func TestRestartCmd(t *testing.T) {
	cmd := restartCmd()
	if !strings.Contains(cmd, `pgrep -f "Swallowpaste.app/Contents/Mac[O]S"`) {
		t.Errorf("restartCmd 缺少旧进程退出守卫: %s", cmd)
	}
	if !strings.Contains(cmd, "open -a \"Swallowpaste\"") {
		t.Errorf("restartCmd 缺少 open 启动: %s", cmd)
	}
	if !strings.Contains(cmd, "sleep 0.3") {
		t.Errorf("restartCmd 缺少轮询等待: %s", cmd)
	}
}

// 守卫模式不得匹配 sh 接力进程自身的命令行（sh -c 的整段脚本就是被扫描的命令行之一，
// 自匹配使「等旧进程退出」轮询恒真空转满 9 秒，用户先手动打开导致自动重启失效）。
func TestRestartCmdNotSelfMatch(t *testing.T) {
	cmd := restartCmd()
	i := strings.Index(cmd, `pgrep -f "`)
	if i < 0 {
		t.Fatal("restartCmd 缺少 pgrep 守卫")
	}
	start := i + len(`pgrep -f "`)
	pattern := cmd[start:strings.IndexByte(cmd[start:], '"')+start]
	selfMatched, err := regexp.MatchString(pattern, cmd)
	if err != nil {
		t.Fatalf("守卫模式非法正则: %v", err)
	}
	if selfMatched {
		t.Fatalf("守卫模式 %q 匹配 sh 自身命令行，轮询将空转满上限", pattern)
	}
	if ok, _ := regexp.MatchString(pattern, "/Applications/Swallowpaste.app/Contents/MacOS/swallowpaste"); !ok {
		t.Fatalf("守卫模式 %q 未匹配真实应用进程命令行", pattern)
	}
}
