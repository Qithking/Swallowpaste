//go:build darwin

// Package updater 的 macOS 安装器测试（r81）：hdiutil attach 挂载点解析。
// 背景：-quiet 会吞掉 stdout 导致挂载点解析为空，安装时报「dmg 内未找到 .app」；
// 修复后按真实输出格式（tab 分列，挂载点为 /Volumes/ 行的行尾列）解析。
package updater

import "testing"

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
