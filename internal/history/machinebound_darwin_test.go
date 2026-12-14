//go:build darwin

package history

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// withMachineEnv 注入机器因子与用户配置目录（测试隔离），t.Cleanup 恢复。
func withMachineEnv(t *testing.T, factor string) {
	t.Helper()
	oldFactor, oldCfg := machineFactor, userConfigDir
	t.Cleanup(func() { machineFactor, userConfigDir = oldFactor, oldCfg })
	machineFactor = func() string { return factor }
	dir := t.TempDir()
	userConfigDir = func() (string, error) { return dir, nil }
}

// TestSealOpenKeyRoundtrip 包裹/解包往返一致；换机器（因子不符）必须解包失败。
func TestSealOpenKeyRoundtrip(t *testing.T) {
	master := testKey()
	data, err := sealKey("UUID-A", master)
	if err != nil {
		t.Fatalf("包裹失败: %v", err)
	}
	got, err := openKey("UUID-A", data)
	if err != nil || !bytes.Equal(got, master) {
		t.Fatalf("本机解包应还原主密钥: %v", err)
	}
	if _, err := openKey("UUID-OTHER", data); err == nil {
		t.Fatal("换机拷贝（因子不符）解包应当失败")
	}
}

// TestLoadOrCreatePlatformKeyFirstRun 首次运行生成主密钥并落盘 0600；二次读取同库同密钥。
func TestLoadOrCreatePlatformKeyFirstRun(t *testing.T) {
	withMachineEnv(t, "UUID-A")
	k := loadOrCreatePlatformKey()
	if len(k) != keyLen {
		t.Fatalf("首次生成应返回 %dB 密钥，got %v", keyLen, k)
	}
	info, err := os.Stat(keyFilePath())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("密钥文件权限应为 0600: %v %v", info, err)
	}
	if k2 := loadOrCreatePlatformKey(); !bytes.Equal(k, k2) {
		t.Fatal("二次读取应返回同一密钥（不重生成）")
	}
}

// TestLoadOrCreatePlatformKeyLegacyPlaintext 旧 32B 明文回退文件直接沿用。
func TestLoadOrCreatePlatformKeyLegacyPlaintext(t *testing.T) {
	withMachineEnv(t, "UUID-B")
	if err := os.MkdirAll(filepath.Dir(keyFilePath()), 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	if err := os.WriteFile(keyFilePath(), testKey(), 0o600); err != nil {
		t.Fatalf("写旧明文文件失败: %v", err)
	}
	if k := loadOrCreatePlatformKey(); !bytes.Equal(k, testKey()) {
		t.Fatal("旧 32B 明文文件应直接作为密钥沿用")
	}
}

// TestLoadOrCreatePlatformKeyBrokenKeepsFile 损坏/换机拷贝的包裹文件：返回 nil 降级内存库，绝不覆盖旧文件。
func TestLoadOrCreatePlatformKeyBrokenKeepsFile(t *testing.T) {
	withMachineEnv(t, "UUID-A")

	// 场景一：数据损坏（长度合法但校验不过）
	if err := os.MkdirAll(filepath.Dir(keyFilePath()), 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	broken := bytes.Repeat([]byte{0x07}, 40)
	if err := os.WriteFile(keyFilePath(), broken, 0o600); err != nil {
		t.Fatalf("写损坏文件失败: %v", err)
	}
	if k := loadOrCreatePlatformKey(); k != nil {
		t.Fatal("损坏文件应返回 nil（降级内存库）")
	}
	got, _ := os.ReadFile(keyFilePath())
	if !bytes.Equal(got, broken) {
		t.Fatal("损坏文件不得被覆盖")
	}

	// 场景二：换机拷贝（包裹因子 ≠ 本机因子）
	sealed, err := sealKey("UUID-OTHER-MACHINE", testKey())
	if err != nil {
		t.Fatalf("包裹失败: %v", err)
	}
	if err := os.WriteFile(keyFilePath(), sealed, 0o600); err != nil {
		t.Fatalf("写换机文件失败: %v", err)
	}
	if k := loadOrCreatePlatformKey(); k != nil {
		t.Fatal("因子不符应返回 nil（降级内存库）")
	}
	got, _ = os.ReadFile(keyFilePath())
	if !bytes.Equal(got, sealed) {
		t.Fatal("换机场景不得覆盖原文件（覆盖即毁原机数据）")
	}
}

// TestLoadOrCreatePlatformKeyNoFactor 无机器因子（IOKit 不可用）：不落盘直接降级内存库。
func TestLoadOrCreatePlatformKeyNoFactor(t *testing.T) {
	withMachineEnv(t, "")
	if k := loadOrCreatePlatformKey(); k != nil {
		t.Fatal("无机器因子应返回 nil")
	}
	if _, err := os.Stat(keyFilePath()); !os.IsNotExist(err) {
		t.Fatalf("无因子不得落盘密钥文件: %v", err)
	}
}
