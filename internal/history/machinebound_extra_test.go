//go:build darwin

package history

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestKCNewCFStringAndRelease 用真实 CoreFoundation 符号创建/释放 CFString，覆盖符号解析与调用封装。
func TestKCNewCFStringAndRelease(t *testing.T) {
	syms := cfIokitSyms()
	if syms == nil {
		t.Skip("本机 CoreFoundation/IOKit 符号不可用")
	}
	cs := kcNewCFString(syms, "swallowpaste-测试")
	if cs == 0 {
		t.Fatal("CFString 创建失败")
	}
	kcCall(syms["CFRelease"], cs)
}

// TestOpenKeyLengthGuard 短于 salt+最小 GCM 输出的数据必须被长度守卫拒绝。
func TestOpenKeyLengthGuard(t *testing.T) {
	for _, n := range []int{0, 8, 16, 28} { // header(16)+nonce(12)=28 为下限
		if _, err := openKey("UUID-A", make([]byte, n)); !errors.Is(err, errDecrypt) {
			t.Fatalf("长度 %d 应返回 errDecrypt，got %v", n, err)
		}
	}
}

// TestMachineKeyDeterministicAndSalted HKDF 派生确定性：同因子同 salt 一致；salt/因子变化结果不同。
func TestMachineKeyDeterministicAndSalted(t *testing.T) {
	salt := bytes.Repeat([]byte{0x5A}, 16)
	k1, err := machineKey("UUID-A", salt)
	if err != nil || len(k1) != keyLen {
		t.Fatalf("machineKey 失败: %v", err)
	}
	k2, _ := machineKey("UUID-A", salt)
	if !bytes.Equal(k1, k2) {
		t.Fatal("同因子同 salt 派生应一致")
	}
	k3, _ := machineKey("UUID-A", bytes.Repeat([]byte{0x5B}, 16))
	if bytes.Equal(k1, k3) {
		t.Fatal("不同 salt 派生不应相同")
	}
	k4, _ := machineKey("UUID-B", salt)
	if bytes.Equal(k1, k4) {
		t.Fatal("不同因子派生不应相同")
	}
}

// TestWriteBoundKeyFileConvergesDirPerm 目录权限收敛到 0700、文件 0600（P3-4.4 修复回归）。
func TestWriteBoundKeyFileConvergesDirPerm(t *testing.T) {
	withMachineEnv(t, "UUID-PERM")
	dir := filepath.Dir(keyFilePath())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("预建目录失败: %v", err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatalf("预置 0755 失败: %v", err)
	}
	if err := writeBoundKeyFile(keyFilePath(), []byte("data")); err != nil {
		t.Fatalf("写包裹密钥文件失败: %v", err)
	}
	info, err := os.Stat(dir)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("目录权限应收敛到 0700，got %v %v", info, err)
	}
	finfo, err := os.Stat(keyFilePath())
	if err != nil || finfo.Mode().Perm() != 0o600 {
		t.Fatalf("密钥文件权限应为 0600，got %v %v", finfo, err)
	}
}

// TestLoadOrCreatePlatformKeyWriteFailure 密钥文件不可写入时返回 nil 降级内存库，不 panic。
func TestLoadOrCreatePlatformKeyWriteFailure(t *testing.T) {
	withMachineEnv(t, "UUID-W")
	// 用普通文件占用 swallowpaste 目录位，令 MkdirAll/ReadFile 均失败
	blocker := filepath.Dir(keyFilePath())
	if err := os.WriteFile(blocker, []byte("file"), 0o644); err != nil {
		t.Fatalf("构造阻断文件失败: %v", err)
	}
	if k := loadOrCreatePlatformKey(); k != nil {
		t.Fatal("写盘失败应返回 nil（降级内存库）")
	}
	if got, _ := os.ReadFile(blocker); string(got) != "file" {
		t.Fatal("不得破坏既有文件")
	}
}
