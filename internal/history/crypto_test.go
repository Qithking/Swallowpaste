package history

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"testing"
)

// testKey 返回固定测试密钥（32B），避免单测触碰系统密码管理。
func testKey() []byte { return bytes.Repeat([]byte{0xAB}, keyLen) }

// TestEncryptDecryptRoundtrip 验证加解密往返一致（短文本 / 长二进制 / 单字节）。
func TestEncryptDecryptRoundtrip(t *testing.T) {
	key := testKey()
	cases := [][]byte{
		[]byte("hello 剪贴板"),
		bytes.Repeat([]byte{0x01}, 4096),
		[]byte("a"),
	}
	for i, plain := range cases {
		ct, err := encrypt(key, plain)
		if err != nil {
			t.Fatalf("case %d 加密失败: %v", i, err)
		}
		got, err := decrypt(key, ct)
		if err != nil {
			t.Fatalf("case %d 解密失败: %v", i, err)
		}
		if !bytes.Equal(got, plain) {
			t.Fatalf("case %d 往返不一致", i)
		}
	}
}

// TestDecryptWrongKeyFails 错误密钥解密必须失败（GCM tag 校验）。
func TestDecryptWrongKeyFails(t *testing.T) {
	ct, err := encrypt(testKey(), []byte("secret data"))
	if err != nil {
		t.Fatalf("加密失败: %v", err)
	}
	wrong := bytes.Repeat([]byte{0xCD}, keyLen)
	if _, err := decrypt(wrong, ct); err == nil {
		t.Fatal("错误密钥解密应当失败")
	}
}

// TestEncryptDecryptEmpty 空输入原样返回 nil（NULL 列不加密）。
func TestEncryptDecryptEmpty(t *testing.T) {
	ct, err := encrypt(testKey(), nil)
	if err != nil || ct != nil {
		t.Fatalf("空输入加密应返回 nil: %v", err)
	}
	got, err := decrypt(testKey(), nil)
	if err != nil || got != nil {
		t.Fatalf("空输入解密应返回 nil: %v", err)
	}
}

// TestEncryptOutputShape 每次加密输出含独立 nonce（同明文两次密文不同，且长度=12+明文+16）。
func TestEncryptOutputShape(t *testing.T) {
	key := testKey()
	plain := []byte("nonce uniqueness")
	a, _ := encrypt(key, plain)
	b, _ := encrypt(key, plain)
	if bytes.Equal(a, b) {
		t.Fatal("同一明文两次加密密文应不同（随机 nonce）")
	}
	if len(a) != 12+len(plain)+16 {
		t.Fatalf("密文长度 %d 不符 nonce+ct+tag 结构", len(a))
	}
}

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

// TestLoadOrCreateKeyNoRotateOnTransientFail 瞬时读失败（Keychain 锁定等）绝不生成新密钥：
// 无文件回退 → 返回 nil 且不调用 Set（不覆盖原条目）；有文件回退 → 用文件密钥。
func TestLoadOrCreateKeyNoRotateOnTransientFail(t *testing.T) {
	dir := t.TempDir()
	oldGet, oldSet, oldCfg := platformSecretGet, platformSecretSet, userConfigDir
	defer func() { platformSecretGet, platformSecretSet, userConfigDir = oldGet, oldSet, oldCfg }()

	userConfigDir = func() (string, error) { return dir, nil }
	platformSecretGet = func() (string, error) { return "", errors.New("模拟 Keychain 锁定") }
	setCalled := false
	platformSecretSet = func(string) error { setCalled = true; return nil }

	// 无文件回退：降级内存库（nil），且绝不能写入新密钥（会覆盖原条目）
	if k := loadOrCreateSystemKey(); k != nil {
		t.Fatal("瞬时读失败且无文件回退应返回 nil")
	}
	if setCalled {
		t.Fatal("瞬时读失败不得调用 Set（会覆盖原条目导致旧密文不可读）")
	}

	// 有文件回退：用文件密钥，仍不调用 Set
	if err := writeKeyFileIfAbsent(testKey()); err != nil {
		t.Fatalf("写入回退密钥文件失败: %v", err)
	}
	if k := loadOrCreateSystemKey(); !bytes.Equal(k, testKey()) {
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

	k := loadOrCreateSystemKey()
	if k == nil || len(k) != keyLen {
		t.Fatalf("首次生成应返回 %dB 密钥，got %v", keyLen, k)
	}
	if got, ok := decodeKey(stored); !ok || !bytes.Equal(got, k) {
		t.Fatal("写入系统密码管理的内容与返回密钥不一致")
	}
}

// TestKeychainE2E 本机端到端验证系统密码管理读写（设 KEYCHAIN_E2E=1 才执行，CI 不触发）。
func TestKeychainE2E(t *testing.T) {
	if os.Getenv("KEYCHAIN_E2E") != "1" {
		t.Skip("需 KEYCHAIN_E2E=1 本机运行")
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

// TestKeyFileFallback 文件回退：写入不覆盖、读回一致、0600 权限、无效长度视为缺失。
func TestKeyFileFallback(t *testing.T) {
	dir := t.TempDir()
	userConfigDir = func() (string, error) { return dir, nil }
	defer func() { userConfigDir = os.UserConfigDir }()

	if k := readKeyFile(); k != nil {
		t.Fatal("无文件时 readKeyFile 应返回 nil")
	}
	k1 := testKey()
	if err := writeKeyFileIfAbsent(k1); err != nil {
		t.Fatalf("写入密钥文件失败: %v", err)
	}
	// O_EXCL：二次写入被拒绝且不覆盖旧密钥
	if err := writeKeyFileIfAbsent(bytes.Repeat([]byte{0x1F}, keyLen)); err == nil {
		t.Fatal("重复写入应被拒绝")
	}
	if got := readKeyFile(); !bytes.Equal(got, k1) {
		t.Fatal("读回密钥与写入不一致")
	}
	if info, err := os.Stat(keyFilePath()); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("密钥文件权限应为 0600: %v %v", info, err)
	}
	// 长度不符视为无效（不作为密钥使用）
	_ = os.WriteFile(keyFilePath(), []byte("short"), 0o600)
	if k := readKeyFile(); k != nil {
		t.Fatal("无效长度应返回 nil")
	}
}
