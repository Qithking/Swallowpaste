// clipboard.go 纯逻辑单元测试：内容哈希（contentHash）、预览文本截断
// （truncate，含 Unicode rune 安全）、搜索过滤（FilterItems 四模式：
// 精确/大小写不敏感/正则/模糊/mixed 降级链）、条目构造（buildItem 长文本
// 预览截断）、轮询次数门控（countGate 序列号基线与跳过）、轮询间隔解析
// （durationFromMS 上下限）。不依赖系统剪贴板，全部内存构造输入，
// 表驱动用例（中文用例名）。
package clipboard

import (
	"testing"

	"github.com/thking/swallowpaste/internal/history"
)

func TestContentHash(t *testing.T) {
	h1 := contentHash([]byte("hello"))
	h2 := contentHash([]byte("hello"))
	h3 := contentHash([]byte("world"))

	if h1 != h2 {
		t.Error("same input should produce same hash")
	}
	if h1 == h3 {
		t.Error("different input should produce different hash")
	}
	if len(h1) != 64 {
		t.Errorf("expected 64-char hex hash, got %d chars", len(h1))
	}
}

func TestContentHashEmpty(t *testing.T) {
	h := contentHash([]byte(""))
	if h == "" {
		t.Error("hash of empty should not be empty string")
	}
}

func TestTruncate(t *testing.T) {
	tests := []struct {
		input    string
		maxChars int
		expected string
	}{
		{"hello", 80, "hello"},
		{"hello", 5, "hello"},
		{"hello world", 5, "hell…"},
		{"", 80, ""},
		{"ab", 80, "ab"},
		{"abc", 2, "a…"},
	}
	for _, tt := range tests {
		got := truncate(tt.input, tt.maxChars)
		if got != tt.expected {
			t.Errorf("truncate(%q, %d) = %q, want %q", tt.input, tt.maxChars, got, tt.expected)
		}
	}
}

func TestTruncateUnicode(t *testing.T) {
	input := "你好世界你好世界" // 8 runes
	got := truncate(input, 5)
	if len([]rune(got)) != 5 {
		t.Errorf("expected 5 runes, got %d", len([]rune(got)))
	}
	if got != "你好世界…" {
		t.Errorf("expected '你好世界…', got %q", got)
	}
}

func TestFilterItemsExact(t *testing.T) {
	items := []history.Item{
		{ID: 1, Preview: "Hello World", Hash: "h1"},
		{ID: 2, Preview: "Goodbye World", Hash: "h2"},
		{ID: 3, Preview: "Hello Again", Hash: "h3"},
	}

	result := FilterItems(items, "hello", "exact")
	if len(result) != 2 {
		t.Fatalf("expected 2 matches, got %d", len(result))
	}
	if result[0].ID != 1 || result[1].ID != 3 {
		t.Errorf("unexpected match order: IDs %d, %d", result[0].ID, result[1].ID)
	}
}

func TestFilterItemsCaseInsensitive(t *testing.T) {
	items := []history.Item{
		{ID: 1, Preview: "HELLO", Hash: "h1"},
		{ID: 2, Preview: "hello", Hash: "h2"},
	}
	result := FilterItems(items, "HELLO", "exact")
	if len(result) != 2 {
		t.Fatalf("expected 2 case-insensitive matches, got %d", len(result))
	}
}

func TestFilterItemsEmptyQuery(t *testing.T) {
	items := []history.Item{
		{ID: 1, Preview: "a", Hash: "h1"},
		{ID: 2, Preview: "b", Hash: "h2"},
	}
	result := FilterItems(items, "", "exact")
	if len(result) != 2 {
		t.Fatalf("empty query should return all, got %d", len(result))
	}
}

func TestFilterItemsNoMatch(t *testing.T) {
	items := []history.Item{
		{ID: 1, Preview: "hello", Hash: "h1"},
	}
	result := FilterItems(items, "xyz", "exact")
	if len(result) != 0 {
		t.Fatalf("expected 0 matches, got %d", len(result))
	}
}

func TestFilterItemsFuzzy(t *testing.T) {
	items := []history.Item{
		{ID: 1, Preview: "hello world", Hash: "h1"},
		{ID: 2, Preview: "hierarchical worm", Hash: "h2"},
		{ID: 3, Preview: "goodbye", Hash: "h3"},
	}
	result := FilterItems(items, "hw", "fuzzy")
	if len(result) != 2 {
		t.Fatalf("expected 2 fuzzy matches, got %d", len(result))
	}
}

func TestFilterItemsRegex(t *testing.T) {
	items := []history.Item{
		{ID: 1, Preview: "hello123", Hash: "h1"},
		{ID: 2, Preview: "world456", Hash: "h2"},
		{ID: 3, Preview: "hello world", Hash: "h3"},
	}
	// 匹配以 hello 开头且后跟数字
	result := FilterItems(items, `^hello\d+`, "regex")
	if len(result) != 1 || result[0].ID != 1 {
		t.Fatalf("regex ^hello\\d+ 应命中 1 条, got %d", len(result))
	}
}

func TestFilterItemsRegexInvalid(t *testing.T) {
	items := []history.Item{
		{ID: 1, Preview: "abc", Hash: "h1"},
		{ID: 2, Preview: "def", Hash: "h2"},
	}
	// 无效正则降级为子串匹配：查询串本身作为子串
	result := FilterItems(items, "[", "regex")
	if len(result) != 0 {
		t.Fatalf("无效正则应降级 exact, 命中 0 条, got %d", len(result))
	}
}

func TestFilterItemsMixed(t *testing.T) {
	items := []history.Item{
		{ID: 1, Preview: "hello world", Hash: "h1"},
		{ID: 2, Preview: "hierarchical worm", Hash: "h2"},
		{ID: 3, Preview: "goodbye", Hash: "h3"},
	}
	// mixed：子串命中优先
	r1 := FilterItems(items, "hello", "mixed")
	if len(r1) != 1 || r1[0].ID != 1 {
		t.Fatalf("mixed hello 应子串命中 1 条, got %d", len(r1))
	}
	// mixed：子串不命中，正则命中
	r2 := FilterItems(items, `^h\w+`, "mixed")
	if len(r2) == 0 {
		t.Fatal("mixed ^h\\w+ 应正则命中")
	}
	// mixed：子串/正则都不命中，模糊命中
	r3 := FilterItems(items, "hw", "mixed")
	if len(r3) == 0 {
		t.Fatal("mixed hw 应模糊命中")
	}
}

func TestFuzzyMatch(t *testing.T) {
	tests := []struct {
		text   string
		query  string
		expect bool
	}{
		{"hello world", "hw", true},
		{"hello world", "hlo", true},
		{"hello world", "hd", true},
		{"hello", "hello", true},
		{"hello", "", true},
		{"", "", true},
		{"", "a", false},
		{"abc", "ac", true},
		{"abc", "ca", false},
	}
	for _, tt := range tests {
		got := fuzzyMatch(tt.text, tt.query)
		if got != tt.expect {
			t.Errorf("fuzzyMatch(%q, %q) = %v, want %v", tt.text, tt.query, got, tt.expect)
		}
	}
}

func TestBuildItem(t *testing.T) {
	item := buildItem("test clipboard content")
	if item.Kind != history.KindText {
		t.Errorf("expected KindText, got %v", item.Kind)
	}
	if item.Text != "test clipboard content" {
		t.Errorf("expected Text='test clipboard content', got %q", item.Text)
	}
	if item.Preview != "test clipboard content" {
		t.Errorf("expected Preview='test clipboard content', got %q", item.Preview)
	}
	if item.Hash == "" {
		t.Error("expected non-empty hash")
	}
}

func TestBuildItemLongText(t *testing.T) {
	long := "this is a very long text that exceeds the preview limit of eighty characters and should be truncated with an ellipsis at the end"
	item := buildItem(long)
	if len([]rune(item.Preview)) > 80 {
		t.Errorf("preview should be <= 80 chars, got %d", len([]rune(item.Preview)))
	}
	// Last rune should be ellipsis
	runes := []rune(item.Preview)
	if runes[len(runes)-1] != '…' {
		t.Errorf("expected last char to be ellipsis, got %q", runes[len(runes)-1])
	}
	// Full text should be preserved
	if item.Text != long {
		t.Error("full text should be preserved in Text field")
	}
}

// TestCountGate 验证（第十二轮内存优化）：剪贴板序列号门控。
// 内容未变（同序列号）→ 跳过完整读取；首次/变化 → 读取；
// -1（平台不支持）→ 恒视为变化，回退每 tick 全量读取的旧逻辑。
func TestCountGate(t *testing.T) {
	var g countGate

	// 首次有效序列号：读取一次建立基线
	if !g.changed(10) {
		t.Fatal("首次序列号应触发读取")
	}
	// 未变：跳过
	if g.changed(10) {
		t.Error("同序列号应跳过读取")
	}
	// 变化：读取
	if !g.changed(11) {
		t.Error("序列号变化应触发读取")
	}
	if g.changed(11) {
		t.Error("同序列号应跳过读取")
	}
	// -1（平台不支持）：恒为变化
	if !g.changed(-1) {
		t.Error("不支持时应回退为读取")
	}
	if !g.changed(-1) {
		t.Error("持续不支持时应持续回退读取")
	}
	// 恢复有效值后继续门控
	if !g.changed(12) {
		t.Error("恢复支持后首次应读取")
	}
	if g.changed(12) {
		t.Error("同序列号应跳过读取")
	}
}

func TestDurationFromMS(t *testing.T) {
	tests := []struct {
		ms   int
		want int64 // in nanoseconds
	}{
		{500, 500 * 1e6},
		{0, 500 * 1e6},     // default
		{-1, 500 * 1e6},    // default
		{100, 200 * 1e6},   // minimum
		{200, 200 * 1e6},   // exact minimum
		{1000, 1000 * 1e6}, // normal
	}
	for _, tt := range tests {
		got := durationFromMS(tt.ms)
		if int64(got) != tt.want {
			t.Errorf("durationFromMS(%d) = %d ns, want %d ns", tt.ms, int64(got), tt.want)
		}
	}
}
