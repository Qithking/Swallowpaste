// Package updater 提供应用自动更新的核心逻辑：检查新版本、下载安装包、安装并重启。
// 所有外部依赖（HTTP、文件系统、进程管理）通过接口抽象，UI 层注入实例，测试注入 mock。
package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ReleaseInfo GitHub 发布信息。
type ReleaseInfo struct {
	TagName string  // 版本 tag（如 v0.1.3）
	HTMLURL string  // 发布页 URL
	Assets  []Asset // 下载资产列表
	Body    string  // 更新说明（release notes）
}

// Asset 单个下载资产。
type Asset struct {
	Name     string // 文件名
	URL      string // 下载 URL
	Size     int64  // 字节数
	Platform string // macos_universal / windows_x64 / windows_arm64 / linux_x64 / linux_arm64
}

// Checker 查询 GitHub 最新发布。
type Checker interface {
	Check() (*ReleaseInfo, error)
}

// Downloader 下载安装包到临时目录，回调进度（已下载字节，总字节）。ctx 取消时中断下载并返回错误，半成品文件由实现自行清理。
type Downloader interface {
	Download(ctx context.Context, url string, filename string, progress func(downloaded, total int64)) (string, error)
}

// Installer 安装指定路径的安装包（平台特定）。
type Installer interface {
	Install(path string) error
}

// Restarter 退出当前进程并启动新版本。
type Restarter interface {
	Restart() error
}

// Updater 组合检查、下载、安装、重启四个接口，驱动完整更新流程。
type Updater struct {
	Checker    Checker
	Downloader Downloader
	Installer  Installer
	Restarter  Restarter
	Channel    string // github / proxy
}

// githubRelease GitHub API 返回的单条 release（/releases 和 /releases/latest 共用）。
type githubRelease struct {
	TagName    string `json:"tag_name"`
	HTMLURL    string `json:"html_url"`
	Body       string `json:"body"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		Name        string `json:"name"`
		BrowserURL  string `json:"browser_download_url"`
		Size        int64  `json:"size"`
		ContentType string `json:"content_type"`
	} `json:"assets"`
}

// ErrNotModified 表示 ETag 命中 304：发布内容未变化，调用方按「已是最新」处理。
var ErrNotModified = errors.New("发布内容未变化")

// githubChecker 直连 GitHub API 的检查器。
// 缓存上次检查的 ETag，利用 GitHub 的 If-None-Match 机制减少 API 消耗（P3-4.6 修复）。
type githubChecker struct {
	apiURL string
	track  string // stable / beta
	client *http.Client
	etagMu sync.Mutex // 保护 etag：防重入约定外的并发调用（测试/未来多入口）不产生数据竞争
	etag   string     // 上次响应的 ETag，用于 If-None-Match 请求头
}

// NewChecker 创建默认 GitHub API 检查器。track 决定版本轨道：
// stable 仅取最新非 prerelease；beta 取最新 release（含 prerelease）。
func NewChecker(channel, track string) Checker {
	apiURL := "https://api.github.com/repos/Qithking/Swallowpaste/releases"
	if channel == "proxy" {
		apiURL = "https://gh-proxy.com/" + apiURL
	}
	if track == "" {
		track = "stable"
	}
	return &githubChecker{
		apiURL: apiURL,
		track:  track,
		client: &http.Client{Timeout: 10 * time.Second},
	}
}

func (g *githubChecker) Check() (*ReleaseInfo, error) {
	req, err := http.NewRequest("GET", g.apiURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	// ETag 缓存：携带上次响应的 ETag，GitHub 返回 304 Not Modified 时不消耗 API 配额（P3-4.6 修复）
	g.etagMu.Lock()
	lastETag := g.etag
	g.etagMu.Unlock()
	if lastETag != "" {
		req.Header.Set("If-None-Match", lastETag)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	// ETag 命中 304：无响应体可解析，按「已是最新」交调用方处理
	if resp.StatusCode == http.StatusNotModified {
		return nil, ErrNotModified
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("GitHub API 返回 %d", resp.StatusCode)
	}
	// 保存 ETag 供下次检查使用
	if etag := resp.Header.Get("ETag"); etag != "" {
		g.etagMu.Lock()
		g.etag = etag
		g.etagMu.Unlock()
	}
	// /releases 返回数组（按创建时间倒序），需按 track 过滤后取第一条
	var rels []githubRelease
	if err := json.NewDecoder(resp.Body).Decode(&rels); err != nil {
		return nil, err
	}
	// 按 track 过滤：stable 跳过 prerelease，beta 含 prerelease。
	// 取版本号最大的那条，而非列表第一条：/releases 顺序不可靠——gh-proxy 代理
	// 会重排返回顺序（实测 beta.7 排在 beta.11 之前），取第一条会永远停在旧版本。
	var best *githubRelease
	for i := range rels {
		r := &rels[i]
		if g.track == "stable" && r.Prerelease {
			continue
		}
		if best == nil || NewerSemver(r.TagName, best.TagName) {
			best = r
		}
	}
	if best != nil {
		return g.buildReleaseInfo(*best)
	}
	// stable 通道在列表中未找到非 prerelease（分页限制内全为 beta）：
	// 回退到 /releases/latest 端点，由 GitHub 服务端保证返回最新稳定版
	if g.track == "stable" {
		return g.checkLatest()
	}
	return nil, fmt.Errorf("没有符合当前版本轨道（%s）的 release", g.track)
}

// checkLatest 调用 /releases/latest 端点获取最新稳定版（stable 通道回退路径）。
func (g *githubChecker) checkLatest() (*ReleaseInfo, error) {
	latestURL := strings.TrimSuffix(g.apiURL, "/releases") + "/releases/latest"
	req, err := http.NewRequest("GET", latestURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("回退 /releases/latest 失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("回退 /releases/latest 返回 %d", resp.StatusCode)
	}
	var rel githubRelease
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return nil, err
	}
	return g.buildReleaseInfo(rel)
}

// buildReleaseInfo 把 GitHub release 结构转为 ReleaseInfo，按通道前缀处理下载 URL。
func (g *githubChecker) buildReleaseInfo(rel githubRelease) (*ReleaseInfo, error) {
	if rel.TagName == "" {
		return nil, fmt.Errorf("GitHub 返回的 tag_name 为空")
	}
	info := &ReleaseInfo{
		TagName: rel.TagName,
		HTMLURL: rel.HTMLURL,
		Body:    rel.Body,
	}
	for _, a := range rel.Assets {
		platform := classifyAsset(a.Name)
		if platform == "" {
			continue
		}
		url := a.BrowserURL
		if g.isProxy() {
			url = "https://gh-proxy.com/" + url
		}
		info.Assets = append(info.Assets, Asset{
			Name:     a.Name,
			URL:      url,
			Size:     a.Size,
			Platform: platform,
		})
	}
	return info, nil
}

func (g *githubChecker) isProxy() bool {
	return strings.Contains(g.apiURL, "gh-proxy.com")
}

// assetPlatforms 平台标识（位于文件名主段结尾，如 -macos-universal.dmg）与推断结果，按序匹配保确定性。
var assetPlatforms = []struct{ sfx, id string }{
	{"macos-universal", "macos_universal"}, {"macos_universal", "macos_universal"},
	{"windows-x64", "windows_x64"}, {"windows_x64", "windows_x64"},
	{"windows-arm64", "windows_arm64"}, {"windows_arm64", "windows_arm64"},
	{"linux_x64", "linux_x64"}, {"linux_arm64", "linux_arm64"}, {"linux-arm64", "linux_arm64"},
}

// classifyAsset 根据文件名推断平台标识：截扩展名与 Windows 安装器 -setup 尾缀后按结尾锚定，避免子串误分类。
func classifyAsset(name string) string {
	stem := name
	if i := strings.LastIndexByte(stem, '.'); i >= 0 {
		stem = stem[:i]
	}
	lower := strings.ToLower(strings.TrimSuffix(stem, "-setup"))
	for _, p := range assetPlatforms {
		if strings.HasSuffix(lower, p.sfx) {
			return p.id
		}
	}
	return ""
}

// SelectAsset 从发布信息中选择当前平台的下载资产。
func SelectAsset(info *ReleaseInfo) (Asset, bool) {
	want := currentPlatformAsset()
	for _, a := range info.Assets {
		if a.Platform == want {
			return a, true
		}
	}
	return Asset{}, false
}

// currentPlatformAsset 返回当前运行时对应的平台标识。
func currentPlatformAsset() string { return platformAsset(runtime.GOOS, runtime.GOARCH) }

// platformAsset 是 currentPlatformAsset 的可注入实现：按 GOOS/GOARCH 选择平台标识，便于单测覆盖全部分支。
func platformAsset(goos, goarch string) string {
	switch goos {
	case "darwin":
		return "macos_universal"
	case "windows":
		if goarch == "arm64" {
			return "windows_arm64"
		}
		return "windows_x64"
	case "linux":
		if goarch == "arm64" {
			return "linux_arm64"
		}
		return "linux_x64"
	default:
		return ""
	}
}

// httpDownloader 基于 http.Get 的下载器，下载到 os.TempDir()。
type httpDownloader struct {
	client *http.Client
}

// NewDownloader 创建默认 HTTP 下载器。
func NewDownloader() Downloader {
	return &httpDownloader{
		client: &http.Client{Timeout: 10 * time.Minute},
	}
}

func (d *httpDownloader) Download(ctx context.Context, url, filename string, progress func(int64, int64)) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("下载返回 %d", resp.StatusCode)
	}
	total := resp.ContentLength
	// 临时路径加随机后缀，避免并发下载同文件名互相截断；filepath.Base 防目录穿越
	name := filepath.Base(filename)
	if name == "." || name == "" {
		return "", fmt.Errorf("非法文件名: %q", filename)
	}
	dst := filepath.Join(os.TempDir(), fmt.Sprintf("%s.%d", name, time.Now().UnixNano()))
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	defer out.Close()
	// Windows 下打开中的句柄不带 FILE_SHARE_DELETE，须先关句柄再删，否则半成品残留 TempDir
	closeAndRemove := func() {
		_ = out.Close()
		_ = os.Remove(dst)
	}
	// 边下载边计算 SHA-256，下载完成后与同名 .sha256 校验文件比对（存在时）
	hasher := sha256.New()
	buf := make([]byte, 32*1024)
	var downloaded int64
	var lastProgress time.Time
	notify := func(force bool) {
		if progress == nil {
			return
		}
		now := time.Now()
		if force || now.Sub(lastProgress) >= 100*time.Millisecond {
			lastProgress = now
			progress(downloaded, total)
		}
	}
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				closeAndRemove()
				return "", werr
			}
			hasher.Write(buf[:n])
			downloaded += int64(n)
			notify(false)
		}
		if err == io.EOF {
			notify(true)
			break
		}
		if err != nil {
			closeAndRemove()
			return "", err
		}
	}
	// 校验完整性：下载同名 .sha256 文件（存在时）比对哈希
	if err := verifySHA256(ctx, d.client, url, hasher.Sum(nil)); err != nil {
		closeAndRemove()
		return "", fmt.Errorf("校验失败: %w", err)
	}
	return dst, nil
}

// verifySHA256 下载 url 同名 .sha256 文件并比对哈希。
// 返回 nil 代表「通过或无法校验」（后者会打 log，便于运维追溯）。
// 返回 error 代表「哈希不匹配」（必须阻断安装）。
func verifySHA256(ctx context.Context, client *http.Client, downloadURL string, actualHash []byte) error {
	checkURL := downloadURL + ".sha256"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, checkURL, nil)
	if err != nil {
		log.Printf("[updater] 校验 URL 构造失败，跳过完整性校验: %v", err)
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("[updater] 校验文件网络错误，跳过完整性校验: %v", err)
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		// 404 为发布流水线未上传 .sha256，属可接受情形；其他非 200 打 warning
		if resp.StatusCode == http.StatusNotFound {
			log.Printf("[updater] 发布流水线未上传 .sha256 校验文件，跳过完整性校验")
		} else {
			log.Printf("[updater] 校验文件状态 %d，跳过完整性校验", resp.StatusCode)
		}
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256))
	if err != nil {
		log.Printf("[updater] 校验文件读取失败，跳过完整性校验: %v", err)
		return nil
	}
	expected := strings.TrimSpace(strings.SplitN(string(body), " ", 2)[0])
	actual := hex.EncodeToString(actualHash)
	if !strings.EqualFold(expected, actual) {
		return fmt.Errorf("SHA-256 不匹配: 期望 %s, 实际 %s", expected, actual)
	}
	return nil
}

// NewerSemver 判断 latest 是否比 cur 更新：先比主段数字，相同时 stable > beta（beta 间比序号）。
// 完整排序：0.1.3 > 0.1.3-beta.2 > 0.1.3-beta.1 > 0.1.2；非 beta 预发布后缀按 beta.0 兜底。
func NewerSemver(latest, cur string) bool {
	lv, cv := parseSemver(latest), parseSemver(cur)
	// 先比较主版本号
	for i := 0; i < 3; i++ {
		if lv.nums[i] != cv.nums[i] {
			return lv.nums[i] > cv.nums[i]
		}
	}
	// 主版本号相同：stable 优先于 beta（beta 用户可升至正式版）；beta 之间比较序号
	switch {
	case !lv.isPre && cv.isPre:
		return true
	case lv.isPre && cv.isPre:
		return lv.preNum > cv.preNum
	default:
		return false // latest 是 beta 或同为 stable → 不更新
	}
}

// SemverParts 版本号拆为 [major, minor, patch]；缺段补 0，段内非数字后缀截断（如 3-beta → 3）。
// 保留供外部调用（about.go 等仅需要主版本号的场景）。
func SemverParts(v string) [3]int {
	return parseSemver(v).nums
}

// semverParts 别名（内部调用）。
func semverParts(v string) [3]int {
	return SemverParts(v)
}

// semverInfo 解析后的版本信息。
type semverInfo struct {
	nums   [3]int // major, minor, patch
	isPre  bool   // 是否预发布（带 - 后缀，beta/rc 等）
	preNum int    // 预发布序号（-beta.N → N；其他后缀或无号时为 0）
}

// parseSemver 解析版本号：主段 [major,minor,patch] + 预发布信息（-beta.N 或其他后缀按 beta.0 兜底）。
// 主段缺段补 0，段内非数字截断；beta 序号后多余尾巴忽略（如 beta.2-rc → 2）。
func parseSemver(v string) semverInfo {
	v = strings.TrimPrefix(v, "v")
	var info semverInfo
	if idx := strings.Index(v, "-"); idx >= 0 {
		info.isPre = true
		suf := v[idx+1:]
		if j := strings.IndexByte(suf, '-'); j >= 0 {
			suf = suf[:j]
		}
		if n, err := strconv.Atoi(strings.TrimPrefix(suf, "beta.")); err == nil {
			info.preNum = n
		}
		v = v[:idx]
	}
	segs := strings.Split(v, ".")
	for i := 0; i < 3 && i < len(segs); i++ {
		n, err := strconv.Atoi(segs[i])
		if err != nil {
			break
		}
		info.nums[i] = n
	}
	return info
}

// FormatProgress 把已下载/总字节数格式化为可读文本。
func FormatProgress(downloaded, total int64) string {
	if total <= 0 {
		return formatBytes(downloaded)
	}
	pct := float64(downloaded) / float64(total) * 100
	return fmt.Sprintf("%s / %s (%.0f%%)", formatBytes(downloaded), formatBytes(total), pct)
}

// formatBytes 把字节数格式化为可读文本（KB/MB）。
func formatBytes(b int64) string {
	if b < 1024 {
		return fmt.Sprintf("%d B", b)
	}
	if b < 1024*1024 {
		return fmt.Sprintf("%.1f KB", float64(b)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(b)/(1024*1024))
}

// CleanupTemp 删除临时下载文件。
func CleanupTemp(path string) {
	if path != "" {
		_ = os.Remove(path)
	}
}
