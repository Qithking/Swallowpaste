//go:build !darwin

package history

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"testing"
)

// TestDecodeKey base64 密钥解码与长度校验。
func TestDecodeKey(t *testing.T) {
	if k, ok := decodeKey(base64.StdEncoding.EncodeToString(testKey())); !ok || len(k) != keyLen {
		t.Fatal("合法密钥解码应成功")
	}
	if _, ok := decodeKey(base64.StdEncoding.EncodeToString([]byte("short"))); ok {
		t.Fatal("长度不符应失败")
	}
	if _, ok := decodeKey("!!!非法!!"); ok {
		t.Fatal("非法 base64 应失败")
	}
}

// TestLoadOrCreateKeyNoRotateOnTransientFail 瞬时读失败（凭据管理器锁定等）绝不生成新密钥：
// 无文件回退 → 返回 nil 且不调用 Set（不覆盖原条目）；有文件回退 → 用文件密钥。
func TestLoadOrCreateKeyNoRotateOnTransientFail(t *testing.T) {
	dir := t.TempDir()
	oldGet, oldSet, oldCfg := platformSecretGet, platformSecretSet, userConfigDir
	defer func() { platformSecretGet, platformSecretSet, userConfigDir = oldGet, oldSet, oldCfg }()

	userConfigDir = func() (string, error) { return dir, nil }
	platformSecretGet = func() (string, error) { return "", errors.New("模拟凭据管理器锁定") }
	setCalled := false
	platformSecretSet = func(string) error { setCalled = true; return nil }

	// 无文件回退：降级内存库（nil），且绝不能写入新密钥（会覆盖原条目）
	if k := loadOrCreatePlatformKey(); k != nil {
		t.Fatal("瞬时读失败且无文件回退应返回 nil")
	}
	if setCalled {
		t.Fatal("瞬时读失败不得调用 Set（会覆盖原条目导致旧密文不可读）")
	}

	// 有文件回退：用文件密钥，仍不调用 Set
	if err := writeKeyFileIfAbsent(testKey()); err != nil {
		t.Fatalf("写入回退密钥文件失败: %v", err)
	}
	if k := loadOrCreatePlatformKey(); !bytes.Equal(k, testKey()) {
		t.Fatal("瞬时读失败且文件有旧密钥时应回退文件密钥")
	}
	if setCalled {
		t.Fatal("文件回退命中时不得调用 Set")
	}
}

// TestLoadOrCreateKeyFirstRun 条目不存在（首次运行）才允许生成并写入系统密码管理。
func TestLoadOrCreateKeyFirstRun(t *testing.T) {
	oldGet, oldSet := platformSecretGet, platformSecretSet
	defer func() { platformSecretGet, platformSecretSet = oldGet, oldSet }()

	platformSecretGet = func() (string, error) { return "", errSecretNotFound }
	var stored string
	platformSecretSet = func(secret string) error { stored = secret; return nil }

	k := loadOrCreatePlatformKey()
	if k == nil || len(k) != keyLen {
		t.Fatalf("首次生成应返回 %dB 密钥，got %v", keyLen, k)
	}
	if got, ok := decodeKey(stored); !ok || !bytes.Equal(got, k) {
		t.Fatal("写入系统密码管理的内容与返回密钥不一致")
	}
}

// TestKeyringE2E 本机端到端验证系统密码管理读写（设 KEYRING_E2E=1 才执行，CI 不触发）。
func TestKeyringE2E(t *testing.T) {
	if os.Getenv("KEYRING_E2E") != "1" {
		t.Skip("需 KEYRING_E2E=1 本机运行")
	}
	secret := base64.StdEncoding.EncodeToString(testKey())
	if err := platformSecretSet(secret); err != nil {
		t.Fatalf("写入系统密码管理失败: %v", err)
	}
	got, err := platformSecretGet()
	if err != nil {
		t.Fatalf("读回系统密码管理失败: %v", err)
	}
	if got != secret {
		t.Fatal("读回内容与写入不一致")
	}
}
