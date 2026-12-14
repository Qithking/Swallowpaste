package history

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// errDecrypt 表示解密失败（密钥不匹配或数据损坏）；明文库迁移也用它区分「明文行 vs 已加密行」。
var errDecrypt = errors.New("history: 解密失败")

// testKeyOnce/testKeyBytes 测试环境进程内共享密钥（同进程多次 OpenStore 同库一致）。
var (
	testKeyOnce  sync.Once
	testKeyBytes []byte
)

// keyLen 是 AES-256 密钥字节长度。
const keyLen = 32

// encrypt 用 AES-256-GCM 加密，输出 nonce(12B)||密文(含 16B tag)；空输入返回 nil（NULL 列不加密）。
func encrypt(key, plain []byte) ([]byte, error) {
	if len(plain) == 0 {
		return nil, nil
	}
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plain, nil), nil
}

// decrypt 解开 encrypt 的输出；tag 校验失败返回 errDecrypt（密钥不对或数据损坏）。
func decrypt(key, data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, nil
	}
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	if len(data) <= gcm.NonceSize() {
		return nil, errDecrypt
	}
	return gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], nil)
}

// newGCM 构造 AES-256-GCM 实例。
func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// loadOrCreateKey 取回（或首次生成）32 字节数据库密钥：优先系统密码管理，不可用回退
// 0600 密钥文件；两者都失败返回 nil（调用方降级内存库，不落明文）。
func loadOrCreateKey() []byte {
	// 测试环境（含无头 CI）不触碰系统密码管理：SecItemAdd 会弹授权框在无头环境永久阻塞
	// （UI 测试经组件渲染触发 OpenStore 实测卡死）。用进程内共享一次性密钥，无跨进程持久需求。
	if testing.Testing() {
		testKeyOnce.Do(func() {
			testKeyBytes = make([]byte, keyLen)
			if _, err := rand.Read(testKeyBytes); err != nil {
				testKeyBytes = nil
			}
		})
		return testKeyBytes
	}
	return loadOrCreatePlatformKey()
}

// userConfigDir 可被测试替换（默认 os.UserConfigDir）。
var userConfigDir = os.UserConfigDir

// keyFilePath 返回回退密钥文件路径（用户配置目录/swallowpaste/db.key，存原始 32 字节）。
// UserConfigDir 失败时返回 ""：密钥文件不可用（空路径对 MkdirAll/OpenFile/ReadFile 天然报错），
// loadOrCreateKey 据此降级内存库，避免密钥落入临时目录（易被清理）。
func keyFilePath() string {
	dir, err := userConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "swallowpaste", "db.key")
}

// writeKeyFileIfAbsent 新建密钥文件（O_EXCL 保证不覆盖已存在文件），权限 0600 仅本用户可读。
func writeKeyFileIfAbsent(key []byte) error {
	path := keyFilePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(key)
	return err
}

// readKeyFile 读取文件回退密钥（长度须恰为 keyLen，否则视为无效返回 nil）。
func readKeyFile() []byte {
	key, err := os.ReadFile(keyFilePath())
	if err != nil || len(key) != keyLen {
		return nil
	}
	return key
}
