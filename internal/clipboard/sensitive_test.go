package clipboard

import (
	"strings"
	"testing"

	"github.com/thking/swallowpaste/internal/history"
)

// TestSensitiveMatchSourceHit 来源应用命中敏感名单即视为敏感。
func TestSensitiveMatchSourceHit(t *testing.T) {
	cfg := SensitiveConfig{Enabled: true, SourceApps: []string{"com.agilebits.onepassword"}}
	it := history.Item{Kind: history.KindText, Text: "hello", SourceApp: "com.agilebits.onepassword"}
	hit, rule := SensitiveMatch(it, cfg)
	if !hit || rule != "source" {
		t.Fatalf("期望来源命中(source)，得到 hit=%v rule=%q", hit, rule)
	}
}

// TestSensitiveMatchContentRules 每条内置内容规则至少一例命中。
func TestSensitiveMatchContentRules(t *testing.T) {
	cfg := SensitiveConfig{Enabled: true, EnabledRules: map[string]bool{
		SensitiveRuleDigits8:   true,
		SensitiveRuleHex32:     true,
		SensitiveRuleBase64_20: true,
		SensitiveRuleKeyword:   true,
		SensitiveRuleOTP6:      true,
	}}
	cases := []struct {
		text string
		rule string
	}{
		{"12345678", SensitiveRuleDigits8},
		{"abcd0123abcd0123abcd0123abcd0123", SensitiveRuleHex32},
		{"QWxhZGRpbjpvcGVuIHNlc2FtZQ==", SensitiveRuleBase64_20},
		{"my password is 12345", SensitiveRuleKeyword},
		{"code 123456", SensitiveRuleOTP6},
	}
	for _, c := range cases {
		it := history.Item{Kind: history.KindText, Text: c.text}
		hit, rule := SensitiveMatch(it, cfg)
		if !hit {
			t.Errorf("文本 %q 期望命中，得到不命中", c.text)
			continue
		}
		if rule != c.rule {
			t.Errorf("文本 %q 期望规则 %q，得到 %q", c.text, c.rule, rule)
		}
	}
}

// TestSensitiveMatchDisabled 总开关关闭时恒不命中。
func TestSensitiveMatchDisabled(t *testing.T) {
	cfg := SensitiveConfig{Enabled: false, SourceApps: []string{"com.agilebits.onepassword"}}
	it := history.Item{Kind: history.KindText, Text: "12345678", SourceApp: "com.agilebits.onepassword"}
	if hit, _ := SensitiveMatch(it, cfg); hit {
		t.Fatal("总开关关闭时不应命中")
	}
}

// TestSensitiveMatchNonText 非文本条目不参与内容识别（来源命中除外）。
func TestSensitiveMatchNonText(t *testing.T) {
	cfg := SensitiveConfig{Enabled: true}
	it := history.Item{Kind: history.KindImage, Text: "12345678"}
	if hit, _ := SensitiveMatch(it, cfg); hit {
		t.Fatal("图片条目不应命中内容规则")
	}
}

// TestSensitiveMatchRuleDisabled 规则被禁用时不命中该规则。
func TestSensitiveMatchRuleDisabled(t *testing.T) {
	cfg := SensitiveConfig{Enabled: true, EnabledRules: map[string]bool{SensitiveRuleDigits8: false}}
	it := history.Item{Kind: history.KindText, Text: "12345678"}
	if hit, _ := SensitiveMatch(it, cfg); hit {
		t.Fatal("规则禁用时不应命中")
	}
}

// TestSensitiveMatchFilePath 文件条目按路径参与内容识别（方案 L109：仅文本与文件路径）。
func TestSensitiveMatchFilePath(t *testing.T) {
	cfg := SensitiveConfig{Enabled: true}
	hit := map[string]bool{
		SensitiveRuleKeyword: false,
		SensitiveRuleHex32:   false,
	}
	for _, path := range []string{"/Users/x/passwords.txt", "/tmp/abcd0123abcd0123abcd0123abcd0123.key"} {
		it := history.Item{Kind: history.KindFile, FilePath: path}
		h, rule := SensitiveMatch(it, cfg)
		if !h {
			t.Fatalf("文件路径应命中：%q", path)
		}
		hit[rule] = true
	}
	for rule, ok := range hit {
		if !ok {
			t.Fatalf("规则 %s 的文件路径用例未覆盖", rule)
		}
	}
	it := history.Item{Kind: history.KindFile, FilePath: "/tmp/notes.txt"}
	if h, _ := SensitiveMatch(it, cfg); h {
		t.Fatal("普通文件路径不应命中")
	}
}

// TestMaskText 掩码按长度按比例生成（P3-4.2 修复后行为），空串返回空。
func TestMaskText(t *testing.T) {
	if got := MaskText(""); got != "" {
		t.Errorf("空串应返回空，得到 %q", got)
	}
	// 短串（2 rune）：下限 3 个圆点
	if got := MaskText("ab"); got != "•••" {
		t.Errorf("短串应为 3 个圆点（下限），得到 %q", got)
	}
	// 8 字符：8/3 ≈ 2，下限 3 个圆点
	if got := MaskText("password"); got != "•••" {
		t.Errorf("8 字符应为 3 个圆点，得到 %q", got)
	}
	// 长串（60 rune）：60/3 = 20，上限 20 个圆点
	long := strings.Repeat("a", 60)
	if got := MaskText(long); len([]rune(got)) != 20 {
		t.Errorf("60 字符应为 20 个圆点（上限），得到 %d 个", len([]rune(got)))
	}
}

// TestSensitiveMatchNoHit 干净文本与空配置（名单空、规则默认全启用）不命中。
func TestSensitiveMatchNoHit(t *testing.T) {
	cfg := SensitiveConfig{Enabled: true}
	for _, text := range []string{"hello world", "会议纪要 2026-12-17"} {
		it := history.Item{Kind: history.KindText, Text: text}
		if hit, _ := SensitiveMatch(it, cfg); hit {
			t.Fatalf("干净文本不应命中：%q", text)
		}
	}
}
