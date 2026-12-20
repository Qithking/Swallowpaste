package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/thking/swallowpaste/internal/history"
)

// TestPickRevealPath（P6-9.2）：共享定位逻辑——Files 优先、跳过内核引用与不存在路径、FilePath 回退。
func TestPickRevealPath(t *testing.T) {
	dir := t.TempDir()
	realA := filepath.Join(dir, "a.txt")
	realB := filepath.Join(dir, "b.txt")
	for _, p := range []string{realA, realB} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatalf("准备临时文件失败: %v", err)
		}
	}

	cases := []struct {
		name string
		it   history.Item
		want string
	}{
		{"Files 首个存在即返回", history.Item{Files: []string{realA, realB}}, realA},
		{"跳过不存在文件取后续", history.Item{Files: []string{filepath.Join(dir, "missing.txt"), realB}}, realB},
		{"跳过空串", history.Item{Files: []string{"", realA}}, realA},
		{"FilePath 回退", history.Item{FilePath: realB}, realB},
		{"Files 优先不合并 FilePath", history.Item{Files: []string{realA}, FilePath: realB}, realA},
		{"内核引用不可定位返回空", history.Item{Files: []string{"/.file/id=99999999"}}, ""},
		{"全部不可定位返回空", history.Item{Files: []string{filepath.Join(dir, "nope.txt")}}, ""},
		{"无路径返回空", history.Item{}, ""},
	}
	for _, c := range cases {
		if got := pickRevealPath(c.it); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}
