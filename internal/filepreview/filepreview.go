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

	mu.Lock()
	defer mu.Unlock()

	key, err := cacheKey(path)
	if err != nil {
		return nil // 文件不存在或缓存目录不可用
	}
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
