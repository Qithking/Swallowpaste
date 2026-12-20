// Package appicon 解析来源应用图标 PNG（列表行首图标，落盘缓存于用户缓存目录，跨启动复用）。平台分发：macOS 走 bundle id 解析链；Windows 走 exe 资源提取（SHDefExtractIcon）；Linux 走 .desktop 扫描表。全盘扫描是秒级操作，异步构建扫描表且绝不阻塞渲染路径。
package appicon

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
)

// cacheDirName 与应用标识一致，缓存位于用户缓存目录下。
const cacheDirName = "dev.thking.swallowpaste/appicons"

// bundleIDPattern 合法 bundle id：字母数字点连字符，防路径穿越。
var bundleIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.\-]*$`)

// table 扫描表状态：全盘扫描是秒级操作，表未就绪时 PNG/locateApp 立即返回空，就绪回调触发 UI 重渲染补画。
var table struct {
	mu      sync.RWMutex
	m       map[string]string // 就绪表；nil = 尚未就绪
	loading bool              // 后台构建进行中
	onReady func()            // 表就绪回调（构建完成后触发一次）
}

// tableCachePath 扫描表持久化路径；解析失败返回 ""（不持久化）。
func tableCachePath() string {
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, cacheDirName, "scan_table.json")
}

// saveScanTableTo 持久化扫描表（JSON）。
func saveScanTableTo(path string, m map[string]string) error {
	if path == "" {
		return os.ErrInvalid
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// loadScanTableFrom 读回扫描表；文件缺失/损坏返回 nil。
func loadScanTableFrom(path string) map[string]string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var m map[string]string
	if err := json.Unmarshal(data, &m); err != nil {
		return nil
	}
	return m
}

// ensureTable 返回就绪表；未就绪时启动（持久化加载或后台构建）并返回 nil，渲染路径永不阻塞。
func ensureTable() map[string]string {
	table.mu.Lock()
	defer table.mu.Unlock()
	if table.m != nil {
		return table.m
	}
	if table.loading {
		return nil // 已在后台构建
	}
	table.loading = true
	// 先试持久化表：跨进程复用上一次全盘扫描结果（毫秒级读盘）
	if m := loadScanTableFrom(tableCachePath()); len(m) > 0 {
		table.m = m
		table.loading = false
		return m
	}
	// 无持久化表：后台全盘扫描（秒级），完成后持久化并通知
	go func() {
		fillTable(buildScanTable())
	}()
	return nil
}

// fillTable 后台构建完成路径：调用方持有构建权（warmAll 单飞或 ensureTable 后台链），无条件置表、清构建标志并触发就绪回调。
func fillTable(m map[string]string) {
	table.mu.Lock()
	_ = saveScanTableTo(tableCachePath(), m)
	table.m = m
	table.loading = false
	cb := table.onReady
	table.mu.Unlock()
	if cb != nil {
		cb()
	}
}

// SetReadyCallback 注册表就绪回调（UI 补画图标用）；表已就绪时立即同步调用 fn。
func SetReadyCallback(fn func()) {
	table.mu.Lock()
	defer table.mu.Unlock()
	if table.m != nil {
		if fn != nil {
			fn()
		}
		return
	}
	table.onReady = fn
}

// iconCacheKey 图标缓存键：src 的 SHA-256 前 16 hex。Windows 的 exe 路径含 : \ 等字符不能直接作缓存文件名，统一哈希。
func iconCacheKey(src string) string {
	sum := sha256.Sum256([]byte(src))
	return hex.EncodeToString(sum[:8])
}

// setTableForTest / resetTableForTest 测试注入（跳过加载与构建）。
func setTableForTest(m map[string]string) {
	table.mu.Lock()
	table.m = m
	table.loading = false
	table.mu.Unlock()
}

func resetTableForTest() {
	table.mu.Lock()
	table.m = nil
	table.loading = false
	table.onReady = nil
	table.mu.Unlock()
}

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

// memIcons 进程内图标字节缓存（r100 M1）：图标应用启动后不变、条目数有限（几十个，驻留 <1MB），
// 行重建的高频 PNG() 调用避免重复读盘/资源提取分配。键为入参 id（bundle id / exe 路径 / AUMID）。
var memIcons sync.Map // id string -> []byte

// pngFailed 解析失败负缓存：无图标应用每次行重渲染都会重派 locateApp/sips 子进程，失败后进程内永久跳过（图标不会中途出现）。
var pngFailed sync.Map // id string -> struct{}

// PNG 返回来源应用图标 PNG 字节，无法解析返回 nil；进程内缓存命中直接返回（r100 M1）。
// 渲染路径安全：磁盘缓存未命中时返回 nil（不执行子进程），由 WarmPNG 异步加载后回调刷新。
func PNG(id string) ([]byte, error) {
	if v, ok := memIcons.Load(id); ok {
		return v.([]byte), nil
	}
	if _, failed := pngFailed.Load(id); failed {
		return nil, nil
	}
	// 渲染路径只读磁盘缓存，绝不执行 locateApp/sips 子进程
	if b := pngFromCache(id); b != nil {
		memIcons.Store(id, b)
		return b, nil
	}
	return nil, nil
}

// pngFromCache 只读磁盘缓存（不执行子进程），未命中返回 nil。
func pngFromCache(id string) []byte {
	if runtime.GOOS == "windows" || runtime.GOOS == "linux" {
		return nil
	}
	if !bundleIDPattern.MatchString(id) {
		return nil
	}
	dst, err := cachePath(id)
	if err != nil {
		return nil
	}
	data, err := os.ReadFile(dst)
	if err != nil || len(data) == 0 {
		return nil
	}
	return data
}

// pngWarming 正在异步加载的图标 id 集合：并发去重，避免列表重建时重复派生子进程。
var pngWarming sync.Map

// WarmPNG 异步加载图标（后台执行 locateApp + sips），完成后回调通知 UI 刷新。
// 渲染路径调用 PNG 未命中时由 UI 层触发此函数。
func WarmPNG(id string) {
	if _, ok := memIcons.Load(id); ok {
		return
	}
	if _, failed := pngFailed.Load(id); failed {
		return
	}
	if pngFromCache(id) != nil {
		return
	}
	if _, loading := pngWarming.LoadOrStore(id, struct{}{}); loading {
		return
	}
	go func() {
		defer pngWarming.Delete(id)
		b, err := pngUncached(id)
		if err == nil && b != nil {
			memIcons.Store(id, b)
			onPNGReadyMu.RLock()
			cb := onPNGReady
			onPNGReadyMu.RUnlock()
			if cb != nil {
				cb(id)
			}
			return
		}
		pngFailed.Store(id, struct{}{})
	}()
}

// SetPNGReadyCallback 注册图标就绪回调（UI 刷新用）。
func SetPNGReadyCallback(fn func(id string)) {
	onPNGReadyMu.Lock()
	onPNGReady = fn
	onPNGReadyMu.Unlock()
}

var (
	onPNGReadyMu sync.RWMutex
	onPNGReady   func(id string)
)

// pngUncached 无缓存解析链路（macOS 入参为 bundle id；Windows 入参为 exe 绝对路径；Linux 入参为 _GTK_APPLICATION_ID 或 WM_CLASS class）。
func pngUncached(bundleID string) ([]byte, error) {
	// Windows：走 SHDefExtractIcon 从 exe 资源提取（无 bundle id 概念）
	if runtime.GOOS == "windows" {
		return pngFromExe(bundleID), nil
	}
	// Linux：查 .desktop 扫描表读取 hicolor PNG（r85）
	if runtime.GOOS == "linux" {
		return pngFromDesktop(bundleID), nil
	}

	if !bundleIDPattern.MatchString(bundleID) {
		return nil, nil
	}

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

// locateApp 定位 bundle id 对应的 .app：优先本地扫描表；表就绪未命中才回退 Spotlight（mdfind 纯索引查询）。不用 osascript「path to application id」：它会向目标应用发 Apple 事件，macOS TCC 首次必弹授权框（r94 用户实测），每个新应用弹一次不可接受。
func locateApp(bundleID string) string {
	if p := scanLocateApp(bundleID); p != "" {
		return p
	}
	if ensureTable() == nil {
		return "" // 表未就绪：不在渲染路径执行子进程查询
	}
	if !bundleIDPattern.MatchString(bundleID) {
		return "" // 进入 Spotlight 查询串前再校验一次，防注入
	}
	out, err := exec.Command("mdfind",
		`kMDItemCFBundleIdentifier == "`+bundleID+`"`).Output()
	if err != nil {
		return ""
	}
	// mdfind 返回多行路径：取第一个 .app 结尾的命中
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasSuffix(line, ".app") {
			return line
		}
	}
	return ""
}

// scanLocateApp 在本地应用目录扫描表中查找 bundle id；找不到返回 ""。
func scanLocateApp(bundleID string) string {
	if !bundleIDPattern.MatchString(bundleID) {
		return ""
	}
	return ensureTable()[bundleID]
}

// findIconFile 在 .app 的 Resources 中返回最大的 .icns（主应用图标通常体积最大）；没有则返回 ""。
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
