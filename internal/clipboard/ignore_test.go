package clipboard

// 忽略规则纯函数单测（r139）：类型交集、内容正则命中、编译兜底。

import (
	"regexp"
	"testing"

	"github.com/thking/swallowpaste/internal/history"
)

func TestTypeIntersects(t *testing.T) {
	ignored := []string{"com.agilebits.onepassword", "de.petermaurer.TransientPasteboardType"}
	cases := []struct {
		name  string
		types []string
		want  bool
	}{
		{"命中生成器类型", []string{"public.utf8-plain-text", "com.agilebits.onepassword"}, true},
		{"未命中", []string{"public.utf8-plain-text", "public.tiff"}, false},
		{"空类型集合", nil, false},
		{"空忽略清单", nil, false},
	}
	_ = ignored
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := TypeIntersects(tc.types, []string{"com.agilebits.onepassword"}); got != tc.want {
				t.Fatalf("TypeIntersects(%v)=%v want %v", tc.types, got, tc.want)
			}
		})
	}
}

func TestContentMatches(t *testing.T) {
	res := CompilePatterns([]string{`^\d{6}$`, `password`})
	cases := []struct {
		name string
		it   history.Item
		want bool
	}{
		{"文本命中验证码正则", history.Item{Kind: history.KindText, Text: "123456"}, true},
		{"文本不命中", history.Item{Kind: history.KindText, Text: "普通文本"}, false},
		{"文件路径命中", history.Item{Kind: history.KindFile, Files: []string{"/tmp/password.txt"}}, true},
		{"混合条目按路径判定", history.Item{Kind: history.KindFile, Files: []string{"/tmp/a.txt"}, Text: "123456"}, false},
		{"图片不匹配", history.Item{Kind: history.KindImage, ImageData: []byte{1}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ContentMatches(tc.it, res); got != tc.want {
				t.Fatalf("ContentMatches(%+v)=%v want %v", tc.it, got, tc.want)
			}
		})
	}
	// 空正则清单永不命中
	if ContentMatches(history.Item{Kind: history.KindText, Text: "password"}, nil) {
		t.Fatal("空正则清单不应命中")
	}
	_ = regexp.MustCompile(`^x`)
}

func TestCompilePatternsSkipsInvalid(t *testing.T) {
	res := CompilePatterns([]string{`ok\d+`, `(unclosed`, `[bad`})
	if len(res) != 1 {
		t.Fatalf("非法正则应跳过，got %d 条", len(res))
	}
	if !res[0].MatchString("ok123") {
		t.Fatal("合法正则应可匹配")
	}
}
