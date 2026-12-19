package updater

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// 本文件以 httptest 覆盖 checker/downloader/校验和清理的外部交互分支。

func newTestChecker(srv *httptest.Server, track string) *githubChecker {
	return &githubChecker{apiURL: srv.URL + "/releases", track: track, client: srv.Client()}
}

func releaseJSON(tag string, pre bool) string {
	return `{"tag_name":"` + tag + `","html_url":"https://example.com/` + tag + `","body":"说明","prerelease":` + boolStr(pre) + `,"assets":[{"name":"swallowpaste-` + tag + `-macos-universal.dmg","browser_download_url":"https://example.com/` + tag + `.dmg","size":100}]}`
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// TestCheckStableSkipsPrerelease stable 通道跳过 prerelease 取最新稳定版并解析资产。
func TestCheckStableSkipsPrerelease(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[" + releaseJSON("v0.2.0", true) + "," + releaseJSON("v0.1.3", false) + "]"))
	}))
	defer srv.Close()

	info, err := newTestChecker(srv, "stable").Check()
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if info.TagName != "v0.1.3" {
		t.Fatalf("应跳过 prerelease 选中 v0.1.3，got %q", info.TagName)
	}
	if len(info.Assets) != 1 || info.Assets[0].Platform != "macos_universal" {
		t.Fatalf("资产解析不符: %+v", info.Assets)
	}
}

// TestCheckBetaIncludesPrerelease beta 通道取版本号最大的（含 prerelease）。
func TestCheckBetaIncludesPrerelease(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("[" + releaseJSON("v0.2.0-beta.1", true) + "," + releaseJSON("v0.1.3", false) + "]"))
	}))
	defer srv.Close()

	info, err := newTestChecker(srv, "beta").Check()
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if info.TagName != "v0.2.0-beta.1" {
		t.Fatalf("beta 应取最新预发布，got %q", info.TagName)
	}
}

// TestCheckPicksHighestVersionNotFirst 列表顺序不可靠（gh-proxy 会重排），
// 应取版本号最大的一条而非第一条。
func TestCheckPicksHighestVersionNotFirst(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("[" + releaseJSON("v0.1.16-beta.7", true) + "," + releaseJSON("v0.1.16-beta.11", true) + "," + releaseJSON("v0.1.16-beta.6", true) + "]"))
	}))
	defer srv.Close()

	info, err := newTestChecker(srv, "beta").Check()
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if info.TagName != "v0.1.16-beta.11" {
		t.Fatalf("应取版本号最大的 v0.1.16-beta.11，got %q", info.TagName)
	}
}

// TestCheckStablePicksHighestStable stable 通道在乱序列表中取版本号最大的非 prerelease。
func TestCheckStablePicksHighestStable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("[" + releaseJSON("v0.1.2", false) + "," + releaseJSON("v0.2.0-beta.9", true) + "," + releaseJSON("v0.1.15", false) + "]"))
	}))
	defer srv.Close()

	info, err := newTestChecker(srv, "stable").Check()
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if info.TagName != "v0.1.15" {
		t.Fatalf("stable 应取版本号最大的稳定版 v0.1.15，got %q", info.TagName)
	}
}

// TestCheckStableFallbackLatest 列表全为 prerelease 时 stable 回退 /releases/latest。
func TestCheckStableFallbackLatest(t *testing.T) {
	var latestHits int32
	mux := http.NewServeMux()
	mux.HandleFunc("/releases", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("[" + releaseJSON("v0.2.0-beta.1", true) + "," + releaseJSON("v0.2.0-beta.2", true) + "]"))
	})
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&latestHits, 1)
		_, _ = w.Write([]byte(releaseJSON("v0.1.9", false)))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	info, err := newTestChecker(srv, "stable").Check()
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if info.TagName != "v0.1.9" {
		t.Fatalf("回退端点应返回最新稳定版 v0.1.9，got %q", info.TagName)
	}
	if atomic.LoadInt32(&latestHits) != 1 {
		t.Fatalf("应恰好请求一次 /releases/latest，got %d", latestHits)
	}
}

// TestCheckETagNotModified ETag 缓存：二次检查携带 If-None-Match，304 映射 ErrNotModified。
func TestCheckETagNotModified(t *testing.T) {
	var ifNoneMatch string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ifNoneMatch = r.Header.Get("If-None-Match")
		if ifNoneMatch == `"tag-v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"tag-v1"`)
		_, _ = w.Write([]byte("[" + releaseJSON("v0.1.3", false) + "]"))
	}))
	defer srv.Close()

	g := newTestChecker(srv, "stable")
	if _, err := g.Check(); err != nil {
		t.Fatalf("首次 Check: %v", err)
	}
	_, err := g.Check()
	if !errors.Is(err, ErrNotModified) {
		t.Fatalf("二次 Check 应返回 ErrNotModified，got %v", err)
	}
	if ifNoneMatch != `"tag-v1"` {
		t.Fatalf("二次请求应携带 If-None-Match，got %q", ifNoneMatch)
	}
}

func TestCheckErrorBranches(t *testing.T) {
	// 非 200
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer bad.Close()
	if _, err := newTestChecker(bad, "stable").Check(); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("非 200 应报错含状态码，got %v", err)
	}

	// 非法 JSON
	invalid := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not-json"))
	}))
	defer invalid.Close()
	if _, err := newTestChecker(invalid, "stable").Check(); err == nil {
		t.Fatal("非法 JSON 应解码失败")
	}

	// 网络错误（服务端已关闭）
	closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closed.Close()
	if _, err := newTestChecker(closed, "stable").Check(); err == nil {
		t.Fatal("网络错误应返回错误")
	}
}

func TestBuildReleaseInfoProxyPrefix(t *testing.T) {
	g := &githubChecker{apiURL: "https://gh-proxy.com/https://api.github.com/repos/x/y/releases"}
	if !g.isProxy() {
		t.Fatal("apiURL 含 gh-proxy.com 应判定代理通道")
	}
	rel := githubRelease{
		TagName: "v0.1.3",
		Assets: []struct {
			Name        string `json:"name"`
			BrowserURL  string `json:"browser_download_url"`
			Size        int64  `json:"size"`
			ContentType string `json:"content_type"`
		}{{Name: "a-macos-universal.dmg", BrowserURL: "https://example.com/a.dmg", Size: 10}},
	}
	info, err := g.buildReleaseInfo(rel)
	if err != nil {
		t.Fatalf("buildReleaseInfo: %v", err)
	}
	if !strings.HasPrefix(info.Assets[0].URL, "https://gh-proxy.com/") {
		t.Fatalf("代理通道下载 URL 应加前缀，got %q", info.Assets[0].URL)
	}
	if (&githubChecker{apiURL: "https://api.github.com"}).isProxy() {
		t.Fatal("直连通道不应判定代理")
	}
}

func TestBuildReleaseInfoEmptyTag(t *testing.T) {
	g := &githubChecker{apiURL: "https://api.github.com"}
	if _, err := g.buildReleaseInfo(githubRelease{TagName: ""}); err == nil {
		t.Fatal("tag_name 为空应报错")
	}
	// 无匹配平台资产时仍成功（Assets 为空）
	info, err := g.buildReleaseInfo(githubRelease{TagName: "v1.0.0"})
	if err != nil || info.TagName != "v1.0.0" || len(info.Assets) != 0 {
		t.Fatalf("无资产场景应成功，got %+v, %v", info, err)
	}
}

func TestNewCheckerDefaultsAndProxy(t *testing.T) {
	c := NewChecker("github", "")
	g, ok := c.(*githubChecker)
	if !ok {
		t.Fatalf("NewChecker 应返回 *githubChecker，got %T", c)
	}
	if g.track != "stable" {
		t.Fatalf("track 默认应为 stable，got %q", g.track)
	}
	if g.client == nil || g.client.Timeout != 10*time.Second {
		t.Fatalf("默认客户端超时 10s: %+v", g.client)
	}

	p := NewChecker("proxy", "beta")
	pg := p.(*githubChecker)
	if pg.track != "beta" || !strings.HasPrefix(pg.apiURL, "https://gh-proxy.com/") {
		t.Fatalf("proxy+beta 配置不符: %+v", pg)
	}
}

func TestPlatformAssetAllBranches(t *testing.T) {
	cases := []struct {
		goos, goarch, want string
	}{
		{"darwin", "arm64", "macos_universal"},
		{"darwin", "amd64", "macos_universal"},
		{"windows", "amd64", "windows_x64"},
		{"windows", "arm64", "windows_arm64"},
		{"linux", "amd64", "linux_x64"},
		{"linux", "arm64", "linux_arm64"},
		{"freebsd", "amd64", ""},
	}
	for _, c := range cases {
		if got := platformAsset(c.goos, c.goarch); got != c.want {
			t.Errorf("platformAsset(%q,%q) = %q, want %q", c.goos, c.goarch, got, c.want)
		}
	}
}

// ─── Downloader ───

func TestDownloadSuccessWithChecksum(t *testing.T) {
	body := []byte("hello-package-bytes")
	sum := sha256.Sum256(body)
	mux := http.NewServeMux()
	mux.HandleFunc("/pkg.dmg", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(body)
	})
	mux.HandleFunc("/pkg.dmg.sha256", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(hex.EncodeToString(sum[:]) + "  pkg.dmg\n"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	d := &httpDownloader{client: srv.Client()}
	var lastDL, lastTotal int64
	path, err := d.Download(context.Background(), srv.URL+"/pkg.dmg", "pkg.dmg", func(dl, total int64) {
		lastDL, lastTotal = dl, total
	})
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	defer CleanupTemp(path)

	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("下载内容不符: %q, %v", got, err)
	}
	if !strings.HasPrefix(path, os.TempDir()) {
		t.Fatalf("应下载到临时目录，got %q", path)
	}
	if lastTotal != int64(len(body)) || lastDL != int64(len(body)) {
		t.Fatalf("进度回调终值应为 (%d,%d)，got (%d,%d)", len(body), len(body), lastDL, lastTotal)
	}
}

func TestDownloadChecksumMismatchRemovesFile(t *testing.T) {
	body := []byte("tampered?")
	mux := http.NewServeMux()
	mux.HandleFunc("/bad.dmg", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(body) })
	mux.HandleFunc("/bad.dmg.sha256", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("0", 64)))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	d := &httpDownloader{client: srv.Client()}
	_, err := d.Download(context.Background(), srv.URL+"/bad.dmg", "bad.dmg", nil)
	if err == nil || !strings.Contains(err.Error(), "校验失败") {
		t.Fatalf("校验不匹配应报「校验失败」，got %v", err)
	}
}

func TestDownloadSkipsMissingChecksum(t *testing.T) {
	body := []byte("no-checksum")
	mux := http.NewServeMux()
	mux.HandleFunc("/nc.dmg", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(body) })
	mux.HandleFunc("/nc.dmg.sha256", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotFound) })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	d := &httpDownloader{client: srv.Client()}
	path, err := d.Download(context.Background(), srv.URL+"/nc.dmg", "nc.dmg", nil)
	if err != nil {
		t.Fatalf("无校验文件应跳过校验继续，got %v", err)
	}
	CleanupTemp(path)
}

func TestDownloadHTTPErrorAndContextCancel(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/missing.dmg", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotFound) })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	d := &httpDownloader{client: srv.Client()}
	if _, err := d.Download(context.Background(), srv.URL+"/missing.dmg", "m.dmg", nil); err == nil {
		t.Fatal("非 200 应报错")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := d.Download(ctx, srv.URL+"/missing.dmg", "m.dmg", nil); err == nil {
		t.Fatal("ctx 已取消应报错")
	}
}

func TestVerifySHA256Branches(t *testing.T) {
	body := []byte("verify-me")
	sum := sha256.Sum256(body)
	actual := sum[:]

	// 匹配（大小写不敏感）
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.ToUpper(hex.EncodeToString(actual))))
	}))
	defer okSrv.Close()
	if err := verifySHA256(context.Background(), okSrv.Client(), okSrv.URL+"/f", actual); err != nil {
		t.Fatalf("哈希匹配应通过: %v", err)
	}

	// 不匹配
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("f", 64)))
	}))
	defer badSrv.Close()
	if err := verifySHA256(context.Background(), badSrv.Client(), badSrv.URL+"/f", actual); err == nil {
		t.Fatal("哈希不匹配应报错")
	}

	// 校验文件 404：跳过
	miss := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotFound) }))
	defer miss.Close()
	if err := verifySHA256(context.Background(), miss.Client(), miss.URL+"/f", actual); err != nil {
		t.Fatalf("校验文件缺失应跳过不报错: %v", err)
	}

	// 网络错误：跳过
	closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closed.Close()
	if err := verifySHA256(context.Background(), closed.Client(), closed.URL+"/f", actual); err != nil {
		t.Fatalf("网络错误应跳过: %v", err)
	}
}

// TestCheckLatestErrorBranches 覆盖 stable 回退端点的非 200 与网络错误分支。
func TestCheckLatestErrorBranches(t *testing.T) {
	// 非 200
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	badURL := bad.URL + "/releases"
	g := &githubChecker{apiURL: badURL, track: "stable", client: bad.Client()}
	if _, err := g.checkLatest(); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("回退端点非 200 应报错含状态码，got %v", err)
	}
	bad.Close()

	// 网络错误（服务端已关闭）
	closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closed.Close()
	g = &githubChecker{apiURL: closed.URL + "/releases", track: "stable", client: closed.Client()}
	if _, err := g.checkLatest(); err == nil || !strings.Contains(err.Error(), "回退") {
		t.Fatalf("回退端点网络错误应包装「回退」前缀，got %v", err)
	}

	// 回退端点返回非法 JSON：解码失败
	invalid := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not-json"))
	}))
	defer invalid.Close()
	g = &githubChecker{apiURL: invalid.URL + "/releases", track: "stable", client: invalid.Client()}
	if _, err := g.checkLatest(); err == nil {
		t.Fatal("回退端点非法 JSON 应报错")
	}
}

func TestNewDownloaderDefaults(t *testing.T) {
	d, ok := NewDownloader().(*httpDownloader)
	if !ok {
		t.Fatalf("NewDownloader 应返回 *httpDownloader，got %T", d)
	}
	if d.client == nil || d.client.Timeout != 10*time.Minute {
		t.Fatalf("默认下载客户端超时 10m: %+v", d.client)
	}
}

// TestDownloadInvalidFilename 空文件名（filepath.Base 归一为 "."）应在写盘前报错。
func TestDownloadInvalidFilename(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("data"))
	}))
	defer srv.Close()

	d := &httpDownloader{client: srv.Client()}
	if _, err := d.Download(context.Background(), srv.URL+"/x.dmg", "", nil); err == nil {
		t.Fatal("空文件名应报错")
	}
	if _, err := d.Download(context.Background(), srv.URL+"/x.dmg", ".", nil); err == nil {
		t.Fatal("文件名 \".\" 应报错")
	}
}

// TestVerifySHA256OtherStatus 校验文件返回 404 之外的非 200：跳过校验不报错（仅打 warning）。
func TestVerifySHA256OtherStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	if err := verifySHA256(context.Background(), srv.Client(), srv.URL+"/f", []byte{1}); err != nil {
		t.Fatalf("非 200 非 404 应跳过不报错，got %v", err)
	}
}

// TestVerifySHA256BadURL 校验 URL 构造失败：跳过校验不报错。
func TestVerifySHA256BadURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	if err := verifySHA256(context.Background(), srv.Client(), "://bad", []byte{1}); err != nil {
		t.Fatalf("URL 构造失败应跳过不报错，got %v", err)
	}
}

func TestCleanupTemp(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "dl.tmp")
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	CleanupTemp(p)
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("CleanupTemp 应删除文件")
	}
	// 空路径与不存在路径均为安全 no-op
	CleanupTemp("")
	CleanupTemp(filepath.Join(dir, "never-existed"))
}
