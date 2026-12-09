//! 图片纹理缓存与降采样：缩略图/预览大图按需读库上传，原图数据用完即释放。

use super::*;

impl PopupApp {
    /// 取图片条目纹理：按需读库 + 降采样后上传（内存优化：不缓存原图数据，
    /// 纹理按显示尺寸缩到 max_dim 内，缩略图与预览各自独立缓存）。
    pub(crate) fn image_texture_for(
        &mut self,
        vi: usize,
        ctx: &egui::Context,
        max_dim: f32,
        cache: &mut HashMap<i64, egui::TextureHandle>,
    ) -> Option<egui::TextureHandle> {
        let id = self.items[vi].id;
        if let Some(tex) = cache.get(&id) {
            return Some(tex.clone());
        }
        let ItemKind::Image { .. } = self.items[vi].kind else {
            return None;
        };
        // 列表态不含 BLOB：按需读取，读出即降采样、原图数据立刻释放不回填
        let (rgba, width, height) = match self.store.load_image(id) {
            Ok(Some(data)) => data,
            _ => return None,
        };
        if width == 0 || height == 0 || rgba.len() != width * height * 4 {
            return None;
        }
        let (small, tw, th) = downsample_rgba(&rgba, width, height, max_dim);
        let image = egui::ColorImage::from_rgba_unmultiplied([tw, th], &small);
        let tex = ctx.load_texture(format!("item-{id}-{tw}x{th}"), image, egui::TextureOptions::LINEAR);
        cache.insert(id, tex.clone());
        Some(tex)
    }

    /// 行内缩略图纹理（行高 26px，2x Retina 足够清晰）。
    pub(crate) fn thumb_texture_for(&mut self, vi: usize, ctx: &egui::Context) -> Option<egui::TextureHandle> {
        let mut cache = std::mem::take(&mut self.thumb_textures);
        let tex = self.image_texture_for(vi, ctx, THUMB_MAX_DIM, &mut cache);
        self.thumb_textures = cache;
        tex
    }

    /// 预览面板大图纹理（预览宽 300，max_dim 覆盖高度余量）。
    pub(crate) fn preview_texture_for(&mut self, vi: usize, ctx: &egui::Context) -> Option<egui::TextureHandle> {
        let mut cache = std::mem::take(&mut self.preview_textures);
        let tex = self.image_texture_for(vi, ctx, PREVIEW_MAX_DIM, &mut cache);
        self.preview_textures = cache;
        tex
    }
}

/// RGBA 图片盒式降采样：等比缩小到最长边不超过 `max_dim`（只缩小不放大，小图原样返回）。
/// 内存优化（执行文档 2026-12-09）：纹理按显示尺寸上传，原图数据用完即释放、不常驻内存。
/// 调用方须保证 `rgba.len() == w * h * 4`（与 `texture_for` 的校验共用）。
/// 返回 `(rgba, width, height)`，目标尺寸不小于 1px。
fn downsample_rgba(rgba: &[u8], w: usize, h: usize, max_dim: f32) -> (Vec<u8>, usize, usize) {
    if w == 0 || h == 0 || (w.max(h) as f32) <= max_dim {
        return (rgba.to_vec(), w, h);
    }
    let scale = max_dim / w.max(h) as f32;
    let tw = ((w as f32 * scale).round() as usize).clamp(1, w);
    let th = ((h as f32 * scale).round() as usize).clamp(1, h);
    let mut out = vec![0u8; tw * th * 4];
    for ty in 0..th {
        // 目标行对应的源行范围（盒式均值，至少覆盖 1 行源像素）
        let sy0 = ty * h / th;
        let sy1 = ((ty + 1) * h / th).max(sy0 + 1);
        for tx in 0..tw {
            let sx0 = tx * w / tw;
            let sx1 = ((tx + 1) * w / tw).max(sx0 + 1);
            let (mut r, mut g, mut b, mut a, mut n) = (0u64, 0u64, 0u64, 0u64, 0u64);
            for sy in sy0..sy1 {
                for sx in sx0..sx1 {
                    let o = (sy * w + sx) * 4;
                    r += u64::from(rgba[o]);
                    g += u64::from(rgba[o + 1]);
                    b += u64::from(rgba[o + 2]);
                    a += u64::from(rgba[o + 3]);
                    n += 1;
                }
            }
            let o = (ty * tw + tx) * 4;
            out[o] = (r / n) as u8;
            out[o + 1] = (g / n) as u8;
            out[o + 2] = (b / n) as u8;
            out[o + 3] = (a / n) as u8;
        }
    }
    (out, tw, th)
}

#[cfg(test)]
mod tests {
    use super::*;

    /// 降采样：4:3 尺寸按最长边缩到 max_dim 内，等比缩到一半。
    #[test]
    fn downsample_scales_proportionally() {
        let rgba = vec![128u8; 8 * 6 * 4];
        let (out, tw, th) = downsample_rgba(&rgba, 8, 6, 4.0);
        assert_eq!((tw, th), (4, 3));
        assert_eq!(out.len(), 4 * 3 * 4);
    }

    /// 降采样：不超过 max_dim 的小图原样返回（不放大）。
    #[test]
    fn downsample_keeps_small_images_unchanged() {
        let rgba = vec![9u8; 4 * 3 * 4];
        let (out, tw, th) = downsample_rgba(&rgba, 4, 3, 16.0);
        assert_eq!((tw, th), (4, 3));
        assert_eq!(out, rgba);
    }

    /// 降采样：纯色区域均值保持纯色（盒式均值正确性）。
    #[test]
    fn downsample_preserves_solid_color() {
        let mut rgba = vec![0u8; 2 * 2 * 4];
        for px in rgba.chunks_exact_mut(4) {
            px.copy_from_slice(&[255, 0, 0, 255]);
        }
        let (out, tw, th) = downsample_rgba(&rgba, 2, 2, 1.0);
        assert_eq!((tw, th), (1, 1));
        assert_eq!(&out[..4], &[255, 0, 0, 255]);
    }

    /// 降采样：混色像素取区域均值（红/蓝各半 → 紫）。
    #[test]
    fn downsample_averages_mixed_pixels() {
        let mut rgba = vec![0u8; 1 * 2 * 4];
        rgba[0..4].copy_from_slice(&[255, 0, 0, 255]);
        rgba[4..8].copy_from_slice(&[0, 0, 255, 255]);
        let (out, tw, th) = downsample_rgba(&rgba, 1, 2, 1.0);
        assert_eq!((tw, th), (1, 1));
        assert_eq!(&out[..4], &[127, 0, 127, 255]);
    }

    /// 降采样：零尺寸输入原样返回（防御，纹理层已过滤无效尺寸）。
    #[test]
    fn downsample_handles_zero_dimensions() {
        assert_eq!(downsample_rgba(&[], 0, 0, 96.0), (Vec::<u8>::new(), 0, 0));
    }
}
