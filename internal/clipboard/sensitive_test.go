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

// onlyDigits8 仅启用 digits8 的隔离配置。
func onlyDigits8() SensitiveConfig {
	return SensitiveConfig{Enabled: true, EnabledRules: map[string]bool{SensitiveRuleDigits8: true}}
}

// onlyOTP6 仅启用 otp6 的隔离配置。
func onlyOTP6() SensitiveConfig {
	return SensitiveConfig{Enabled: true, EnabledRules: map[string]bool{SensitiveRuleOTP6: true}}
}

// assertHit 断言文本条目的敏感命中结果。
func assertHit(t *testing.T, cfg SensitiveConfig, text string, wantHit bool, wantRule string) {
	t.Helper()
	it := history.Item{Kind: history.KindText, Text: text}
	hit, rule := SensitiveMatch(it, cfg)
	if hit != wantHit {
		t.Errorf("文本 %q 期望命中=%v，得到 %v（rule=%q）", text, wantHit, hit, rule)
		return
	}
	if wantHit && rule != wantRule {
		t.Errorf("文本 %q 期望规则 %q，得到 %q", text, wantRule, rule)
	}
}

// TestSensitiveMatchDigits8Context P3-4.1 修复：digits8 放行 8 位有效日期与 11 位手机号，其余 ≥8 位数字仍命中。
func TestSensitiveMatchDigits8Context(t *testing.T) {
	cfg := onlyDigits8()
	for _, text := range []string{
		"12345678",           // 非日期非手机号
		"账号 87654321",        // 8 位非日期
		"20261301",           // 13 月：非法日期
		"20260132",           // 32 日：非法日期
		"138001380000",       // 12 位：非手机号
		"订单 20261218123456",  // 14 位长段：非日期
	} {
		assertHit(t, cfg, text, true, SensitiveRuleDigits8)
	}
	for _, text := range []string{
		"20261218",              // 8 位有效日期
		"会议 20261218 下午",       // 日期嵌入文本
		"19991231",              // 20 世纪日期
		"20991231",              // 21 世纪日期
		"13812345678",           // 手机号
		"19912345678",           // 手机号（19x）
		"20261218 13812345678",  // 日期 + 手机号均放行
	} {
		assertHit(t, cfg, text, false, "")
	}
}

// TestSensitiveMatchOTP6Context P3-4.1 修复：otp6 需同行上下文关键词（验证码/校验码/动态码/code/otp）或整条恰为 6 位数字。
func TestSensitiveMatchOTP6Context(t *testing.T) {
	cfg := onlyOTP6()
	for _, text := range []string{
		"code 123456",           // 英文关键词在前（原用例保持命中）
		"验证码 882745",            // 中文关键词在前
		"882745 是您的验证码",        // 关键词在后
		"Your OTP: 654321",      // OTP 关键词
		"校验码 246810，10 分钟内有效",  // 校验码 + 距离约束内
		"动态码 135790",            // 动态码
		"882745",                // 整条恰为 6 位数字
	} {
		assertHit(t, cfg, text, true, SensitiveRuleOTP6)
	}
	for _, text := range []string{
		"订单号 123456",            // 无关键词的 6 位段
		"时间 120000",             // 时间数字
		"数量 100000",             // 数量
		"验证码已过期",                // 关键词但无数字
		"会议 123456 纪要",          // 无上下文的独立 6 位段
		"barcode 123456",        // code 仅为子串（bar|code 无词边界）
	} {
		assertHit(t, cfg, text, false, "")
	}
}

// TestSensitiveMatchNoHitAfterFix P3-4.1 组合场景：全规则启用下常见误报文本不再命中。
func TestSensitiveMatchNoHitAfterFix(t *testing.T) {
	cfg := SensitiveConfig{Enabled: true}
	for _, text := range []string{
		"会议 20261218 下午三点",           // 8 位日期
		"手机 13812345678 短信未收到",       // 手机号
		"订单号 123456 共 100000 件",      // 订单号 + 数量
		"月度报表 202612 合计 123456",      // 6 位年月 + 订单号
	} {
		assertHit(t, cfg, text, false, "")
	}
	// hex32 保持原行为：MD5 摘要仍命中（真敏感场景，收紧必然漏报）
	assertHit(t, cfg, "md5: abcd0123abcd0123abcd0123abcd0123", true, SensitiveRuleHex32)
}
