// Package updater 提供应用自动更新的核心逻辑：检查新版本、下载安装包、安装并重启。
// 所有外部依赖（HTTP、文件系统、进程管理）通过接口抽象，UI 层注入实例，测试注入 mock。
package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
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

// githubChecker 直连 GitHub API 的检查器。
type githubChecker struct {
	apiURL string
	client *http.Client
}

// NewChecker 创建默认 GitHub API 检查器。
func NewChecker(channel string) Checker {
	apiURL := "https://api.github.com/repos/Qithking/Swallowpaste/releases/latest"
	if channel == "proxy" {
		apiURL = "https://gh-proxy.com/" + apiURL
	}
	return &githubChecker{
		apiURL: apiURL,
		client: &http.Client{Timeout: 10 * time.Second},
	}
}

func (g *githubChecker) Check() (*ReleaseInfo, error) {
	req, err := http.NewRequest("GET", g.apiURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("GitHub API 返回 %d", resp.StatusCode)
	}
	var rel struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
		Body    string `json:"body"`
		Assets  []struct {
			Name        string `json:"name"`
			BrowserURL  string `json:"browser_download_url"`
			Size        int64  `json:"size"`
			ContentType string `json:"content_type"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return nil, err
	}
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

// classifyAsset 根据文件名推断平台标识。
func classifyAsset(name string) string {
	switch {
	case strings.Contains(name, "macos-universal"), strings.Contains(name, "macos_universal"):
		return "macos_universal"
	case strings.Contains(name, "windows-x64"), strings.Contains(name, "windows_x64"):
		return "windows_x64"
	case strings.Contains(name, "windows-arm64"), strings.Contains(name, "windows_arm64"):
		return "windows_arm64"
	case strings.Contains(name, "linux_x64"):
		return "linux_x64"
	case strings.Contains(name, "linux_arm64"):
		return "linux_arm64"
	default:
		return ""
	}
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
func currentPlatformAsset() string {
	switch runtime.GOOS {
	case "darwin":
		return "macos_universal"
	case "windows":
		if runtime.GOARCH == "arm64" {
			return "windows_arm64"
		}
		return "windows_x64"
	case "linux":
		if runtime.GOARCH == "arm64" {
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
	// 临时路径加随机后缀，避免并发下载同文件名互相截断
	dst := filepath.Join(os.TempDir(), fmt.Sprintf("%s.%d", filename, time.Now().UnixNano()))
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

// verifySHA256 下载 url 同名 .sha256 文件并比对哈希；校验文件不存在时跳过（不阻塞更新）。
func verifySHA256(ctx context.Context, client *http.Client, downloadURL string, actualHash []byte) error {
	checkURL := downloadURL + ".sha256"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, checkURL, nil)
	if err != nil {
		return nil // URL 构造失败时跳过校验
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil // 网络错误时跳过校验（不阻塞更新）
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil // 校验文件不存在时跳过
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256))
	if err != nil {
		return nil
	}
	expected := strings.TrimSpace(strings.SplitN(string(body), " ", 2)[0])
	actual := hex.EncodeToString(actualHash)
	if !strings.EqualFold(expected, actual) {
		return fmt.Errorf("SHA-256 不匹配: 期望 %s, 实际 %s", expected, actual)
	}
	return nil
}

// NewerSemver 判断 latest 是否比 cur 更新（按点分段数字比较；相等或更旧返回 false）。
func NewerSemver(latest, cur string) bool {
	l, c := semverParts(latest), semverParts(cur)
	for i := 0; i < 3; i++ {
		if l[i] != c[i] {
			return l[i] > c[i]
		}
	}
	return false
}

// SemverParts 版本号拆为 [major, minor, patch]；缺段补 0，段内非数字后缀截断（如 3-beta → 3）。
func SemverParts(v string) [3]int {
	var out [3]int
	for i, seg := range strings.Split(strings.TrimPrefix(v, "v"), ".") {
		if i >= 3 {
			break
		}
		if end := strings.IndexFunc(seg, func(r rune) bool { return r < '0' || r > '9' }); end >= 0 {
			seg = seg[:end]
		}
		n, err := strconv.Atoi(seg)
		if err != nil {
			break
		}
		out[i] = n
	}
	return out
}

// semverParts 别名（内部调用）。
func semverParts(v string) [3]int {
	return SemverParts(v)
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
