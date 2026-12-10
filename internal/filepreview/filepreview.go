// Package filepreview generates list previews for file history items:
// a Quick Look thumbnail (via qlmanage, 64px) cached on disk, or nil when
// one cannot be produced (the UI falls back to a type icon).
// 文件条目预览：Quick Look 缩略图（qlmanage 生成，落盘缓存）；
// 无法生成时返回 nil，由 UI 回退到按扩展名的类型图标。
package filepreview

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// cacheDirName 与应用标识一致，缩略图缓存位于用户缓存目录下。
const cacheDirName = "dev.thking.swallowpaste/filepreview"

// thumbSize 是生成的 Quick Look 缩略图边长（像素），列表 16pt 显示足够。
const thumbSize = 64

// qlTimeout 是单次 qlmanage 调用的超时，防止个别文件卡住轮询渲染。
const qlTimeout = 5 * time.Second

// mu 串行化 qlmanage 调用：其输出文件名取自文件基名，并发易冲突。
var mu sync.Mutex

// Thumb 返回文件的 Quick Look 缩略图 PNG 字节；无法生成时返回 nil。
// 缓存键为「路径 + 修改时间」，源文件更新后自动重新生成。
func Thumb(path string) []byte {
	if path == "" {
		return nil
	}
	key, err := cacheKey(path)
	if err != nil {
		return nil // 文件不存在或缓存目录不可用
	}
	return generate(path, key)
}

// ThumbCached 只读缓存不生成：命中返回 PNG 字节；未命中/无效路径返回 nil。
// 渲染路径安全（毫秒级读盘），绝不调用 qlmanage——面板显示时先用本函数
// 取已有缩略图，未命中的交给 ThumbAsync 后台生成。
func ThumbCached(path string) []byte {
	if path == "" {
		return nil
	}
	key, err := cacheKey(path)
	if err != nil {
		return nil
	}
	data, err := os.ReadFile(key)
	if err != nil || len(data) == 0 {
		return nil
	}
	return data
}

// inflight 进行中生成的缓存键 → 等待回调列表（同 key 并发请求合并为一次生成）。
var inflight = struct {
	mu      sync.Mutex
	waiters map[string][]func([]byte)
}{waiters: make(map[string][]func([]byte))}

// ThumbAsync 异步获取缩略图：缓存命中立即（同步）回调；未命中后台生成
// （qlmanage，至多 qlTimeout），同 key 并发请求去重只生成一次，完成后
// 逐个回调。done 可能在任意 goroutine 触发，UI 侧需经 cx.Post 切回主循环；
// 文件无效时回调 nil。
func ThumbAsync(path string, done func([]byte)) {
	if data := ThumbCached(path); data != nil {
		if done != nil {
			done(data)
		}
		return
	}
	key, err := cacheKey(path)
	if err != nil {
		if done != nil {
			done(nil) // 文件不存在或缓存目录不可用：直接回调空结果
		}
		return
	}

	inflight.mu.Lock()
	waiters := inflight.waiters[key]
	inflight.waiters[key] = append(waiters, done)
	first := len(waiters) == 0 // 第一个等待者负责发起生成
	inflight.mu.Unlock()
	if !first {
		return
	}

	go func() {
		data := generate(path, key)
		inflight.mu.Lock()
		list := inflight.waiters[key]
		delete(inflight.waiters, key)
		inflight.mu.Unlock()
		for _, fn := range list {
			if fn != nil {
				fn(data)
			}
		}
	}()
}

// generate 执行 qlmanage 生成缩略图并落缓存（mu 串行化）；失败返回 nil。
func generate(path, key string) []byte {
	mu.Lock()
	defer mu.Unlock()

	// 双检：排队期间可能已被另一次调用生成
	if data, err := os.ReadFile(key); err == nil && len(data) > 0 {
		return data
	}

	dir := filepath.Dir(key)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil
	}

	// qlmanage -t 生成缩略图到输出目录，输出名为 <基名>.png。
	// 参数为绝对路径（不经过 shell），无注入风险。
	ctx, cancel := context.WithTimeout(context.Background(), qlTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "qlmanage", "-t", "-s", strconv.Itoa(thumbSize), "-o", dir, path)
	if err := cmd.Run(); err != nil {
		return nil
	}
	out := filepath.Join(dir, filepath.Base(path)+".png")
	if err := os.Rename(out, key); err != nil {
		os.Remove(out)
		return nil
	}
	data, err := os.ReadFile(key)
	if err != nil {
		return nil
	}
	return data
}

// cacheKey 返回文件的缓存 PNG 路径；文件不存在时返回错误。
func cacheKey(path string) (string, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	h := sha1.Sum([]byte(path + strconv.FormatInt(fi.ModTime().UnixNano(), 10)))
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, cacheDirName, hex.EncodeToString(h[:])+".png"), nil
}
