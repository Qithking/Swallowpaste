//go:build !darwin

package history

import (
	"errors"

	"github.com/zalando/go-keyring"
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
