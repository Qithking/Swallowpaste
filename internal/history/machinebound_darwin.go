//go:build darwin

// macOS 密钥托管（机器绑定文件方案）：系统 Keychain 的 ACL 按应用签名身份放行，未固定签名的应用每次重新构建后读取都会弹授权框；Secure Enclave / DP Keychain 又强制要求 Apple 签发的受限 entitlement。故改为纯本地方案：数据库主密钥随机生成，用本机硬件标识（IOPlatformUUID）经 HKDF 派生的密钥 AES-256-GCM 包裹后落盘（0600）。应用全程纯 API 调用零弹框；整包文件拷到其他机器因机器因子不同无法解包。
package history

import (
	"crypto/rand"
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/crypto/hkdf"
)

// kCFStringEncodingUTF8 CFString 编码常量。
const kCFStringEncodingUTF8 = 0x08000100

// cfIokitSyms 缓存 CoreFoundation / IOKit 的 Dlsym 结果；任一符号缺失整体返回 nil（按机器因子不可用处理）。
var cfIokitSyms = sync.OnceValue(func() map[string]uintptr {
	cf, _ := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	iokit, _ := purego.Dlopen("/System/Library/Frameworks/IOKit.framework/IOKit", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if cf == 0 || iokit == 0 {
		return nil
	}
	syms := make(map[string]uintptr)
	for h, names := range map[uintptr][]string{
		cf:    {"CFStringCreateWithCString", "CFStringGetCString", "CFRelease"},
		iokit: {"IOServiceMatching", "IOServiceGetMatchingService", "IORegistryEntryCreateCFProperty", "IOObjectRelease"},
	} {
		for _, n := range names {
			sym, err := purego.Dlsym(h, n)
			if err != nil {
				return nil
			}
			syms[n] = sym
		}
	}
	return syms
})

// kcCall 调用 C 函数，取首寄存器结果（返回值是整数/指针）。
func kcCall(fn uintptr, args ...uintptr) uintptr {
	r1, _, _ := purego.SyscallN(fn, args...)
	return r1
}

// kcNewCFString 由 Go 字符串创建 CFString（调用方用完 CFRelease）。
func kcNewCFString(syms map[string]uintptr, s string) uintptr {
	cstr := append([]byte(s), 0)
	return kcCall(syms["CFStringCreateWithCString"], 0, uintptr(unsafe.Pointer(&cstr[0])), kCFStringEncodingUTF8)
}

// machineFactor 返回本机硬件标识 IOPlatformUUID（任何本地进程可读无需特权）；IOKit 符号缺失或属性不存在返回空串（密钥托管降级）。var 化便于测试注入。
var machineFactor = func() string {
	syms := cfIokitSyms()
	if syms == nil {
		return ""
	}
	release := func(obj uintptr) {
		if obj != 0 {
			kcCall(syms["CFRelease"], obj)
		}
	}
	// IOServiceGetMatchingService 消费 matching 字典引用（无论成功与否），不再释放
	matching := kcCall(syms["IOServiceMatching"], uintptr(unsafe.Pointer(&[]byte("IOPlatformExpertDevice\x00")[0])))
	if matching == 0 {
		return ""
	}
	svc := kcCall(syms["IOServiceGetMatchingService"], 0 /*kIOMainPortDefault*/, matching)
	if svc == 0 {
		return ""
	}
	defer kcCall(syms["IOObjectRelease"], svc)
	key := kcNewCFString(syms, "IOPlatformUUID")
	if key == 0 {
		return ""
	}
	defer release(key)
	prop := kcCall(syms["IORegistryEntryCreateCFProperty"], svc, key, 0, 0)
	if prop == 0 {
		return ""
	}
	defer release(prop)
	var buf [128]byte
	if kcCall(syms["CFStringGetCString"], prop, uintptr(unsafe.Pointer(&buf[0])), 128, kCFStringEncodingUTF8) == 0 {
		return ""
	}
	for i, b := range buf {
		if b == 0 {
			return string(buf[:i])
		}
	}
	return ""
}

// machineKey 由机器因子经 HKDF-SHA256 派生 32B 包裹密钥（salt 防跨应用复用因子）。
func machineKey(factor string, salt []byte) ([]byte, error) {
	r := hkdf.New(sha256.New, []byte(factor), salt, []byte("swallowpaste db key v1"))
	k := make([]byte, keyLen)
	if _, err := io.ReadFull(r, k); err != nil {
		return nil, err
	}
	return k, nil
}

// sealKey 用机器派生密钥包裹主密钥，输出 salt(16B)||GCM(主密钥)（含 nonce 前缀）。
func sealKey(factor string, master []byte) ([]byte, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	mk, err := machineKey(factor, salt)
	if err != nil {
		return nil, err
	}
	ct, err := encrypt(mk, master)
	if err != nil {
		return nil, err
	}
	return append(salt, ct...), nil
}

// openKey 反解 sealKey 输出；机器因子不符（拷贝到其他机器）或数据损坏返回 errDecrypt。
func openKey(factor string, data []byte) ([]byte, error) {
	const header = 16
	if len(data) < header+13 { // 至少容纳 salt + GCM 最小输出（nonce12+tag16 的空明文）
		return nil, errDecrypt
	}
	mk, err := machineKey(factor, data[:header])
	if err != nil {
		return nil, err
	}
	return decrypt(mk, data[header:])
}

// loadOrCreatePlatformKey darwin 生产密钥获取链（机器绑定文件）：db.key 存在且为包裹格式→机器因子解包；旧 32B 明文回退文件直接沿用；文件不存在→首次生成主密钥并包裹落盘；损坏→返回 nil 降级内存库绝不覆盖旧文件。
func loadOrCreatePlatformKey() []byte {
	factor := machineFactor()
	path := keyFilePath()
	data, err := os.ReadFile(path)
	if err == nil {
		if len(data) == keyLen {
			return data // 旧明文回退文件：直接沿用
		}
		if factor == "" {
			return nil
		}
		master, err := openKey(factor, data)
		if err != nil {
			return nil // 损坏/因子不符：不覆盖不重生成
		}
		return master
	}
	// 文件不存在：首次生成（需机器因子；拿不到则降级内存库不落盘）
	if factor == "" {
		return nil
	}
	master := make([]byte, keyLen)
	if _, err := rand.Read(master); err != nil {
		return nil
	}
	out, err := sealKey(factor, master)
	if err != nil {
		return nil
	}
	if err := writeBoundKeyFile(path, out); err != nil {
		return nil
	}
	return master
}

// writeBoundKeyFile 写包裹密钥文件（0600 仅本用户可读；目录 0700 仅本用户可访问，P3-4.4 修复：原 0755 允许其他用户列出目录内容）。
func writeBoundKeyFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// MkdirAll 不改既有目录权限：旧目录若残留 0755 强制收敛到 0700（Windows 上 Chmod 仅改只读位）
	_ = os.Chmod(dir, 0o700)
	return os.WriteFile(path, data, 0o600)
}
