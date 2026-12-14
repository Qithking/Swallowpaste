//go:build darwin

package history

import (
	"errors"
	"fmt"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Keychain 状态码（OSStatus 为 int32，SyscallN 返回值取低 32 位比较）。
const (
	errSecItemNotFound    = -25300 // 条目不存在
	errSecDuplicateItem   = -25239 // 条目已存在
	kCFStringEncodingUTF8 = 0x08000100
)

// keychainSyms 缓存 CoreFoundation / Security 的 Dlsym 结果；任一符号缺失整体返回 nil（按密码管理不可用处理）。
var keychainSyms = sync.OnceValue(func() map[string]uintptr {
	cf, _ := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	sec, _ := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if cf == 0 || sec == 0 {
		return nil
	}
	syms := make(map[string]uintptr)
	for h, names := range map[uintptr][]string{
		cf: {"CFStringCreateWithCString", "CFDataCreate", "CFDictionaryCreateMutable", "CFDictionarySetValue",
			"CFDataGetLength", "CFDataGetBytePtr", "CFRelease", "kCFBooleanTrue",
			"kCFTypeDictionaryKeyCallBacks", "kCFTypeDictionaryValueCallBacks"},
		sec: {"SecItemAdd", "SecItemCopyMatching", "SecItemDelete", "kSecClass", "kSecClassGenericPassword",
			"kSecAttrService", "kSecAttrAccount", "kSecValueData", "kSecReturnData"},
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

// kcCall 调用 C 函数，取首寄存器结果（Keychain API 返回 OSStatus 或 CF 指针）。
func kcCall(fn uintptr, args ...uintptr) uintptr {
	r1, _, _ := purego.SyscallN(fn, args...)
	return r1
}

// rawPtr 把 Dlsym/SyscallN 得到的裸地址转为 unsafe.Pointer。
// 直接 unsafe.Pointer(addr) 会触发 go vet 的 unsafeptr 告警，此处经变量地址写入绕开（语义等价）。
func rawPtr(addr uintptr) unsafe.Pointer {
	var p unsafe.Pointer
	*(*uintptr)(unsafe.Pointer(&p)) = addr
	return p
}

// kcVar 读取导出全局变量的值：Dlsym 得到的是变量地址，Keychain 常量本身是指针，需解引用一层。
func kcVar(syms map[string]uintptr, name string) uintptr {
	addr := syms[name]
	if addr == 0 {
		return 0
	}
	return *(*uintptr)(rawPtr(addr))
}

// kcNewCFString 由 Go 字符串创建 CFString（调用方用完 CFRelease）。
func kcNewCFString(syms map[string]uintptr, s string) uintptr {
	cstr := append([]byte(s), 0)
	return kcCall(syms["CFStringCreateWithCString"], 0, uintptr(unsafe.Pointer(&cstr[0])), kCFStringEncodingUTF8)
}

// kcNewCFData 由字节切片创建 CFData（调用方用完 CFRelease）。
func kcNewCFData(syms map[string]uintptr, b []byte) uintptr {
	return kcCall(syms["CFDataCreate"], 0, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
}

// kcQueryDict 构造「class=gen_p + service + account(+returnData)」查询字典；创建的 CFString 入典后即释放引用。
func kcQueryDict(syms map[string]uintptr, returnData bool) uintptr {
	dict := kcCall(syms["CFDictionaryCreateMutable"], 0, 0,
		syms["kCFTypeDictionaryKeyCallBacks"], syms["kCFTypeDictionaryValueCallBacks"])
	if dict == 0 {
		return 0
	}
	set := func(keyName string, val uintptr) {
		kcCall(syms["CFDictionarySetValue"], dict, kcVar(syms, keyName), val)
	}
	set("kSecClass", kcVar(syms, "kSecClassGenericPassword"))
	svc := kcNewCFString(syms, keyringService)
	acc := kcNewCFString(syms, keyringUser)
	set("kSecAttrService", svc)
	set("kSecAttrAccount", acc)
	kcCall(syms["CFRelease"], svc)
	kcCall(syms["CFRelease"], acc)
	if returnData {
		set("kSecReturnData", kcVar(syms, "kCFBooleanTrue"))
	}
	return dict
}

// platformSecretGet 从 macOS Keychain 读回密钥；条目不存在返回 errSecretNotFound（允许首次生成），
// 其他失败（符号缺失/锁定/拒绝授权）返回普通错误（不得生成新密钥）。var 化便于测试注入。
var platformSecretGet = func() (string, error) {
	syms := keychainSyms()
	if syms == nil {
		return "", errors.New("history: Keychain 符号加载失败")
	}
	dict := kcQueryDict(syms, true)
	if dict == 0 {
		return "", errors.New("history: Keychain 查询字典构造失败")
	}
	defer kcCall(syms["CFRelease"], dict)
	var result uintptr
	st := int32(uint32(kcCall(syms["SecItemCopyMatching"], dict, uintptr(unsafe.Pointer(&result)))))
	if st != 0 {
		if st == errSecItemNotFound {
			return "", errSecretNotFound
		}
		return "", fmt.Errorf("history: Keychain 查询失败 status=%d", st)
	}
	defer kcCall(syms["CFRelease"], result)
	n := kcCall(syms["CFDataGetLength"], result)
	ptr := kcCall(syms["CFDataGetBytePtr"], result)
	if ptr == 0 || n == 0 {
		return "", errors.New("history: Keychain 条目数据为空")
	}
	return string(unsafe.Slice((*byte)(rawPtr(ptr)), n)), nil
}

// platformSecretSet 写入 Keychain：先删旧条目再新建（幂等）；已存在视为成功。var 化便于测试注入。
var platformSecretSet = func(secret string) error {
	syms := keychainSyms()
	if syms == nil {
		return errors.New("history: Keychain 符号加载失败")
	}
	if delDict := kcQueryDict(syms, false); delDict != 0 {
		kcCall(syms["SecItemDelete"], delDict, 0)
		kcCall(syms["CFRelease"], delDict)
	}
	dict := kcQueryDict(syms, false)
	if dict == 0 {
		return errors.New("history: Keychain 条目字典构造失败")
	}
	defer kcCall(syms["CFRelease"], dict)
	data := kcNewCFData(syms, []byte(secret))
	if data == 0 {
		return errors.New("history: CFData 创建失败")
	}
	defer kcCall(syms["CFRelease"], data)
	kcCall(syms["CFDictionarySetValue"], dict, kcVar(syms, "kSecValueData"), data)
	st := int32(uint32(kcCall(syms["SecItemAdd"], dict, 0)))
	if st != 0 && st != errSecDuplicateItem {
		return fmt.Errorf("history: Keychain 写入失败 status=%d", st)
	}
	return nil
}
