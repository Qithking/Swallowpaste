// Package clipboard 的敏感数据防护（能力扩展 15）：在忽略链之上叠加启发式识别，
// 命中后可丢弃或打码展示。规则为编译期常量，运行期只读启用开关；纯函数便于单测。
package clipboard

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/thking/swallowpaste/internal/history"
)

// 内置敏感特征规则 id（与 settings.SensitiveRules 默认键一致）。
const (
	SensitiveRuleDigits8   = "digits8"   // 纯数字 ≥8 位（银行卡/证件号等）
	SensitiveRuleHex32     = "hex32"     // 连续 hex ≥32 位（密钥/摘要）
	SensitiveRuleBase64_20 = "base64_20" // 连续 base64 字符 ≥20 位（令牌/密钥）
	SensitiveRuleKeyword   = "keyword"   // 含 password/token/secret/apikey 等关键词
	SensitiveRuleOTP6      = "otp6"      // 6 位数字验证码
)

// SensitiveRuleDesc 规则 id → 展示描述（设置页只读列表用）。
var SensitiveRuleDesc = map[string]string{
	SensitiveRuleDigits8:   "连续数字 ≥8 位（如银行卡号、证件号）；8 位日期与 11 位手机号放行",
	SensitiveRuleHex32:     "连续十六进制 ≥32 位（如密钥、摘要）",
	SensitiveRuleBase64_20: "连续 Base64 字符 ≥20 位（如令牌、密钥）",
	SensitiveRuleKeyword:   "含 password/token/secret/apikey 等关键词",
	SensitiveRuleOTP6:      "6 位数字验证码（需验证码/code 等上下文或整条恰为 6 位）",
}

// 内置规则正则（编译期一次编译）；digits8/otp6 带 P3-4.1 上下文约束以降低误报。
var (
	reDigitsRun = regexp.MustCompile(`\d+`)
	reYMD8      = regexp.MustCompile(`^(?:19|20)\d{2}(0[1-9]|1[0-2])(0[1-9]|[12]\d|3[01])$`)
	reMobileCN  = regexp.MustCompile(`^1[3-9]\d{9}$`)
	reHex32     = regexp.MustCompile(`[0-9a-fA-F]{32,}`)
	reBase64_20 = regexp.MustCompile(`[A-Za-z0-9+/]{20,}={0,2}`)
	reOTP6Ctx   = regexp.MustCompile(`(?i)(?:验证码|校验码|动态码|verification\s*code|\bcode\b|\botp\b)[^\n]{0,30}\b\d{6}\b`)
	reOTP6CtxR  = regexp.MustCompile(`(?i)\b\d{6}\b[^\n]{0,30}(?:验证码|校验码|动态码|verification\s*code|\bcode\b|\botp\b)`)
	reOTP6Alone = regexp.MustCompile(`^\s*\d{6}\s*$`)
)

// keywordList 敏感关键词（小写匹配）。
var keywordList = []string{"password", "passwd", "pwd", "token", "secret", "apikey", "api_key", "access_key", "private_key"}

// SensitiveConfig 敏感判定配置（由 settings 映射）。
type SensitiveConfig struct {
	Enabled      bool
	SourceApps   []string
	EnabledRules map[string]bool
}

// SensitiveMatch 报告条目是否命中敏感规则，返回命中与否与规则 id（"source" 为来源命中）。
// 先来源后内容；内容目标同 ContentMatches（文本取 Text、文件取路径、图片不参与），未启用恒不命中。
func SensitiveMatch(it history.Item, cfg SensitiveConfig) (bool, string) {
	if !cfg.Enabled {
		return false, ""
	}
	// 来源命中
	for _, id := range cfg.SourceApps {
		if id != "" && id == it.SourceApp {
			return true, "source"
		}
	}
	// 内容命中
	var targets []string
	switch it.Kind {
	case history.KindText:
		targets = []string{it.Text}
	case history.KindFile:
		targets = it.Paths()
	default:
		return false, ""
	}
	for _, t := range targets {
		if cfg.ruleEnabled(SensitiveRuleKeyword) {
			lower := strings.ToLower(t)
			for _, kw := range keywordList {
				if strings.Contains(lower, kw) {
					return true, SensitiveRuleKeyword
				}
			}
		}
		if cfg.ruleEnabled(SensitiveRuleDigits8) && digits8Hit(t) {
			return true, SensitiveRuleDigits8
		}
		if cfg.ruleEnabled(SensitiveRuleHex32) && reHex32.MatchString(t) {
			return true, SensitiveRuleHex32
		}
		if cfg.ruleEnabled(SensitiveRuleBase64_20) && reBase64_20.MatchString(t) {
			return true, SensitiveRuleBase64_20
		}
		if cfg.ruleEnabled(SensitiveRuleOTP6) && otp6Hit(t) {
			return true, SensitiveRuleOTP6
		}
	}
	return false, ""
}

// digits8Hit 逐段判定连续数字：≥8 位命中，但放行 8 位有效日期（YYYYMMDD）与 11 位手机号。
func digits8Hit(s string) bool {
	for _, seg := range reDigitsRun.FindAllString(s, -1) {
		if len(seg) < 8 {
			continue
		}
		if len(seg) == 8 && reYMD8.MatchString(seg) {
			continue
		}
		if len(seg) == 11 && reMobileCN.MatchString(seg) {
			continue
		}
		return true
	}
	return false
}

// otp6Hit 6 位验证码需上下文：同行含验证码/code/otp 等关键词（前后均可）或整条恰为 6 位数字。
func otp6Hit(s string) bool {
	return reOTP6Ctx.MatchString(s) || reOTP6CtxR.MatchString(s) || reOTP6Alone.MatchString(s)
}

// RuleEnabled 报告敏感规则是否启用：map 为 nil 或未列出时默认启用（与默认全启用一致）；引擎与设置页共用单源判断。
func RuleEnabled(rules map[string]bool, id string) bool {
	if v, ok := rules[id]; ok {
		return v
	}
	return true
}

func (c SensitiveConfig) ruleEnabled(id string) bool {
	return RuleEnabled(c.EnabledRules, id)
}

// MaskText 把文本渲染为按长度按比例的掩码圆点（不泄露任何字符），空串返回空。
// 圆点数量 = rune 数 / 3，下限 3、上限 20（P3-4.2 修复：原固定 6 圆点无法区分短密码与长 token）。
func MaskText(s string) string {
	if s == "" {
		return ""
	}
	n := utf8.RuneCountInString(s) / 3
	if n < 3 {
		n = 3
	}
	if n > 20 {
		n = 20
	}
	return strings.Repeat("•", n)
}
