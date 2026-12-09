//! 来源应用图标采集（macOS）：bundle_id → 应用图标 RGBA 像素。
//!
//! 链路：NSWorkspace.URLForApplicationWithBundleIdentifier → iconForFile（.app 目录图标）
//! → NSImage::CGImageForProposedRect → CGBitmapContext（RGBA 预乘）→ 转未预乘 RGBA。
//! NSWorkspace/NSImage 仅可在主线程调用（MainThreadMarker 守卫）：
//! - 非主线程（如 cargo test 测试线程）返回 None；
//! - 非 macOS 平台恒为 None（设计文档 §7：来源应用采集仅 macOS 提供）。

/// 采集应用图标为未预乘 RGBA，返回 (宽, 高, 像素)。
/// 图标任意边超过 `max_px` 时等比缩小到该上限（egui 纹理内存可控）。
#[cfg(target_os = "macos")]
pub fn icon_rgba(bundle_id: &str, max_px: u32) -> Option<(usize, usize, Vec<u8>)> {
    use objc2::MainThreadMarker;
    use objc2_app_kit::NSWorkspace;
    use objc2_core_foundation::{CGPoint, CGRect, CGSize};
    use objc2_core_graphics::{
        CGBitmapContextCreate, CGBitmapContextGetData, CGColorSpace, CGImage, CGImageAlphaInfo,
        CGContext,
    };

    // NSWorkspace/NSImage 需要主线程；测试线程等非主线程环境直接放弃采集
    MainThreadMarker::new()?;
    let ws = NSWorkspace::sharedWorkspace();
    // bundle_id → 应用 URL → 应用目录（.app）路径 → 目录图标
    let bundle = objc2_foundation::NSString::from_str(bundle_id);
    let url = ws.URLForApplicationWithBundleIdentifier(&bundle)?;
    let path = url.path()?;
    let icon = ws.iconForFile(&path);
    // NSImage → CGImage（不指定目标矩形/上下文，取默认位图表示）
    let cg = unsafe { icon.CGImageForProposedRect_context_hints(std::ptr::null_mut(), None, None) }?;
    let (w, h) = (CGImage::width(Some(&*cg)), CGImage::height(Some(&*cg)));
    if w == 0 || h == 0 {
        return None;
    }
    // 等比缩小到 max_px 以内（iconForFile 常见返回 32pt@2x = 64px 及以上）
    let scale = (f64::from(max_px) / w.max(h) as f64).min(1.0);
    let (dw, dh) = (
        ((w as f64 * scale).round() as usize).max(1),
        ((h as f64 * scale).round() as usize).max(1),
    );
    // RGBA 预乘位图上下文（合法组合：8bpc × 4 通道 × premultipliedLast，无字节序标记）
    let space = CGColorSpace::new_device_rgb()?;
    let ctx = unsafe {
        CGBitmapContextCreate(
            std::ptr::null_mut(),
            dw,
            dh,
            8,
            dw * 4,
            Some(&*space),
            CGImageAlphaInfo::PremultipliedLast.0,
        )
    }?;
    CGContext::draw_image(
        Some(&*ctx),
        CGRect {
            origin: CGPoint { x: 0.0, y: 0.0 },
            size: CGSize {
                width: dw as f64,
                height: dh as f64,
            },
        },
        Some(&*cg),
    );
    let data = CGBitmapContextGetData(Some(&*ctx)) as *const u8;
    if data.is_null() {
        return None;
    }
    let premul = unsafe { std::slice::from_raw_parts(data, dw * dh * 4) };
    // 预乘 → 未预乘（egui ColorImage::from_rgba_unmultiplied 要求）；a=0 的像素保持 0
    let rgba = premul
        .chunks_exact(4)
        .flat_map(|p| {
            let a = p[3] as u32;
            if a == 0 {
                [0, 0, 0, 0]
            } else {
                [
                    (((p[0] as u32 * 255) + a / 2) / a).min(255) as u8,
                    (((p[1] as u32 * 255) + a / 2) / a).min(255) as u8,
                    (((p[2] as u32 * 255) + a / 2) / a).min(255) as u8,
                    p[3],
                ]
            }
        })
        .collect::<Vec<u8>>();
    Some((dw, dh, rgba))
}

/// 非 macOS 平台：无来源应用图标能力，恒返回 None。
#[cfg(not(target_os = "macos"))]
pub fn icon_rgba(_bundle_id: &str, _max_px: u32) -> Option<(usize, usize, Vec<u8>)> {
    None
}

#[cfg(test)]
mod tests {
    use super::*;

    /// 主线程守卫：cargo test 的测试线程非主线程，NSWorkspace 采集被拒绝返回 None
    /// （macOS 验证守卫路径；非 macOS 验证恒 None 路径）。真实图标显示由 GUI 手动验证。
    #[test]
    fn icon_rgba_requires_main_thread() {
        assert!(icon_rgba("com.apple.finder", 32).is_none());
    }
}
