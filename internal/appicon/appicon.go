// Package appicon resolves macOS application icons (as PNG bytes) by bundle
// identifier, with an on-disk cache. Resolution order: cache → LaunchServices
// (osascript "path to application") → largest .icns in Resources → sips → PNG.
package appicon

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// cacheDirName 与应用标识一致，缓存位于用户缓存目录下。
const cacheDirName = "dev.thking.swallowpaste/appicons"

// bundleIDPattern 合法 bundle id：字母数字点连字符，防路径穿越。
var bundleIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.\-]*$`)

var (
	mu    sync.Mutex // 串行化首次解析，避免并发重复转换
	paths cachePaths
)

// cachePaths 惰性解析的缓存根目录。
type cachePaths struct{ root string }

// cachePath 返回 bundle id 对应的缓存 PNG 路径；非法 id 返回错误。
func cachePath(bundleID string) (string, error) {
	if !bundleIDPattern.MatchString(bundleID) {
		return "", os.ErrInvalid
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, cacheDirName, bundleID+".png"), nil
}

// PNG 返回 bundle id 对应应用图标的 PNG 字节；无法解析时返回 nil 与 nil 错误。
func PNG(bundleID string) ([]byte, error) {
	if !bundleIDPattern.MatchString(bundleID) {
		return nil, nil
	}

	mu.Lock()
	defer mu.Unlock()

	dst, err := cachePath(bundleID)
	if err != nil {
		return nil, nil
	}
	if data, err := os.ReadFile(dst); err == nil && len(data) > 0 {
		return data, nil
	}

	// LaunchServices 定位 .app（不依赖 Spotlight 索引，系统应用也可用）
	appPath := locateApp(bundleID)
	if appPath == "" {
		return nil, nil
	}
	iconPath, err := findIconFile(appPath)
	if err != nil || iconPath == "" {
		return nil, nil
	}

	// sips 转换并缩放到 32px（行首图标尺寸），落缓存
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return nil, nil
	}
	cmd := exec.Command("sips", "-s", "format", "png", "--resampleWidth", "32",
		iconPath, "--out", dst)
	if err := cmd.Run(); err != nil {
		return nil, nil
	}
	data, err := os.ReadFile(dst)
	if err != nil {
		return nil, nil
	}
	return data, nil
}

// locateApp 通过 osascript（LaunchServices）定位 bundle id 对应的 .app 路径。
func locateApp(bundleID string) string {
	out, err := exec.Command("osascript", "-e",
		`POSIX path of (path to application id "`+bundleID+`")`).Output()
	if err != nil {
		return ""
	}
	return parseOSAPath(string(out))
}

// parseOSAPath 清洗 osascript 输出：去空白与结尾斜杠。
func parseOSAPath(out string) string {
	p := strings.TrimSpace(out)
	return strings.TrimSuffix(p, "/")
}

// findIconFile 在 .app 的 Resources 中返回最大的 .icns 文件路径；没有则返回 ""。
// 主应用图标通常是体积最大的 icns。
func findIconFile(appPath string) (string, error) {
	res := filepath.Join(appPath, "Contents", "Resources")
	matches, err := filepath.Glob(filepath.Join(res, "*.icns"))
	if err != nil || len(matches) == 0 {
		return "", err
	}
	type sized struct {
		path string
		size int64
	}
	items := make([]sized, 0, len(matches))
	for _, m := range matches {
		st, err := os.Stat(m)
		if err != nil {
			continue
		}
		items = append(items, sized{m, st.Size()})
	}
	if len(items) == 0 {
		return "", nil
	}
	sort.Slice(items, func(i, j int) bool { return items[i].size > items[j].size })
	return items[0].path, nil
}
