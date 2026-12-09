//! macOS 剪贴板文件路径读取（原生实现）。
//!
//! Finder 复制文件时写入 `com.apple.alias-record`（Alias Manager 格式），
//! 而非 `public.file-url`。`arboard` 的 `file_list()` 用 `NSURL` 的
//! `readObjectsForClasses:options:` 无法读取 alias record，返回 Err。
//!
//! 本模块直接用 `NSPasteboard.dataForType:` 获取 alias 原始数据，
//! 再用 Carbon 的 `FSResolveAlias`（deprecated 但仍可用）解析为文件路径。
//!
//! 仅 macOS 编译；其他平台返回 None。

#![cfg(target_os = "macos")]

use std::path::PathBuf;

/// Carbon 类型定义（C FFI）
#[repr(C)]
struct OpaqueFSRef {
    data: [u8; 80],
}

/// AliasHandle 是指向 AliasRecord 的 Handle（指针的指针）
type AliasHandle = *mut *mut AliasRecord;

#[repr(C)]
struct AliasRecord {
    user_type: u32,
    alias_size: u16,
    // 后面是变长数据
}

#[link(name = "Carbon", kind = "framework")]
unsafe extern "C" {
    fn NewHandle(byteCount: isize) -> *mut *mut u8;
    fn DisposeHandle(h: *mut *mut u8);
    fn FSResolveAlias(
        fromFile: *const OpaqueFSRef,
        alias: AliasHandle,
        target: *mut OpaqueFSRef,
        wasChanged: *mut bool,
    ) -> i16;
}

/// 从系统剪贴板读取 Finder 复制的文件路径。
///
/// 检查 `com.apple.alias-record` pasteboard type，用 Carbon `FSResolveAlias`
/// 解析 alias data 为绝对路径。
/// 无文件复制时返回 None。
pub fn read_clipboard_files() -> Option<Vec<PathBuf>> {
    use objc2_app_kit::NSPasteboard;
    use objc2_foundation::NSString;

    let pb = NSPasteboard::generalPasteboard();

    // 尝试读 com.apple.alias-record
    let alias_type = NSString::from_str("com.apple.alias-record");
    let alias_data = pb.dataForType(&alias_type)?;

    if alias_data.length() == 0 {
        return None;
    }

    // SAFETY: alias_data 在当前作用域存活，不会被修改
    let bytes = unsafe { alias_data.as_bytes_unchecked() };
    let paths = resolve_alias_data(bytes)?;
    if paths.is_empty() {
        None
    } else {
        Some(paths)
    }
}

/// 用 Carbon FSResolveAlias 解析 alias 原始数据为文件路径列表。
///
/// alias data 可能包含一个或多个 alias record（Finder 单文件复制时只有一个）。
fn resolve_alias_data(data: &[u8]) -> Option<Vec<PathBuf>> {
    // 创建 Handle 并拷贝 alias data
    let handle = unsafe { NewHandle(data.len() as isize) };
    if handle.is_null() {
        return None;
    }

    unsafe {
        let ptr = *handle;
        if ptr.is_null() {
            DisposeHandle(handle);
            return None;
        }
        std::ptr::copy_nonoverlapping(data.as_ptr(), ptr, data.len());
    }

    let alias_handle: AliasHandle = handle as AliasHandle;

    let mut target = OpaqueFSRef {
        data: [0u8; 80],
    };
    let mut was_changed: bool = false;

    let err = unsafe {
        FSResolveAlias(
            std::ptr::null(),
            alias_handle,
            &mut target,
            &mut was_changed,
        )
    };

    unsafe { DisposeHandle(handle) };

    if err != 0 {
        return None;
    }

    // FSRef → 路径字符串：用 CFURLCreateFromFSRef
    let path = fsref_to_path(&target)?;
    Some(vec![path])
}

/// 把 FSRef 转为文件系统路径（通过 CFURLCreateFromFSRef）。
fn fsref_to_path(fsref: &OpaqueFSRef) -> Option<PathBuf> {
    #[link(name = "CoreFoundation", kind = "framework")]
    unsafe extern "C" {
        fn CFURLCreateFromFSRef(
            allocator: *const std::ffi::c_void,
            fsref: *const OpaqueFSRef,
        ) -> *const std::ffi::c_void;
        fn CFRelease(cf: *const std::ffi::c_void);
        fn CFURLGetFileSystemRepresentation(
            url: *const std::ffi::c_void,
            resolveAgainstBase: bool,
            buffer: *mut u8,
            maxBufLen: isize,
        ) -> bool;
    }

    let url = unsafe { CFURLCreateFromFSRef(std::ptr::null(), fsref) };
    if url.is_null() {
        return None;
    }

    let mut buf = vec![0u8; 4096];
    let ok = unsafe {
        CFURLGetFileSystemRepresentation(url, true, buf.as_mut_ptr(), buf.len() as isize)
    };

    unsafe { CFRelease(url) };

    if !ok {
        return None;
    }

    let len = buf.iter().position(|&b| b == 0).unwrap_or(buf.len());
    let path = String::from_utf8_lossy(&buf[..len]).into_owned();
    Some(PathBuf::from(path))
}
