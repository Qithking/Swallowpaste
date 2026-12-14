//go:build !darwin

package history

import (
	"crypto/rand"
	"encoding/base64"
	"errors"

	"github.com/zalando/go-keyring"
)

// errSecretNotFound 表示系统密码管理中不存在目标条目（区别于锁定/拒绝授权等瞬时失败，
// 只有条目不存在才允许首次生成密钥，防止瞬时失败时生成新密钥覆盖原条目）。
var errSecretNotFound = errors.New("history: 密码管理条目不存在")

// 系统密码管理条目标识（Windows 凭据管理器 / Linux Secret Service 共用）。
const (
	keyringService = "swallowpaste"
	keyringUser    = "db-key"
)

// platformSecretGet 从系统密码管理读回密钥（Windows 凭据管理器 / Linux Secret Service；均为纯 Go 实现）；
// 条目不存在映射为 errSecretNotFound（允许首次生成），其他失败不得生成新密钥。var 化便于测试注入。
var platformSecretGet = func() (string, error) {
	s, err := keyring.Get(keyringService, keyringUser)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", errSecretNotFound
	}
	return s, err
}

// platformSecretSet 写入系统密码管理。var 化便于测试注入。
var platformSecretSet = func(secret string) error {
	return keyring.Set(keyringService, keyringUser, secret)
}

// decodeKey 校验并解码 base64 密钥字符串（解码后长度必须恰为 keyLen）。
func decodeKey(s string) ([]byte, bool) {
	k, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(k) != keyLen {
		return nil, false
	}
	return k, true
}

// loadOrCreatePlatformKey 生产密钥获取链：系统密码管理读回 → 文件回退 → 首次生成
// （单测直接测此函数，绕过测试短路）。
func loadOrCreatePlatformKey() []byte {
	// 1) 系统密码管理读回
	s, err := platformSecretGet()
	if err == nil {
		if k, ok := decodeKey(s); ok {
			return k
		}
		// 条目内容损坏：旧密文已不可解，视为不存在，走下方生成路径覆盖坏条目
	} else if !errors.Is(err, errSecretNotFound) {
		// 瞬时读失败（凭据管理器锁定等）：绝不生成新密钥——生成即覆盖原条目，
		// 旧密文将永久不可读；有文件回退则用文件密钥，否则降级内存库等下次启动重试
		if k := readKeyFile(); k != nil {
			return k
		}
		return nil
	}
	// 2) 文件回退已有旧密钥（不得覆盖重生成，否则已有密文作废）
	if k := readKeyFile(); k != nil {
		return k
	}
	// 3) 首次生成（仅确认条目不存在时到达）：写入系统密码管理；失败则落盘密钥文件
	k := make([]byte, keyLen)
	if _, err := rand.Read(k); err != nil {
		return nil
	}
	if err := platformSecretSet(base64.StdEncoding.EncodeToString(k)); err == nil {
		return k
	}
	if err := writeKeyFileIfAbsent(k); err != nil {
		return nil
	}
	return k
}
