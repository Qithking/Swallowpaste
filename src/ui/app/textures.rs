//! 图片纹理缓存与降采样：缩略图/预览大图按需读库上传，原图数据用完即释放。
//! 降采样与流式读库在 services/history.rs（downsample_streaming / load_image_downsampled）。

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
        // 列表态不含 BLOB：按需读取并流式降采样（峰值 ≈ 单行像素 + 输出纹理，
        // 不物化全尺寸位图），读出即上传、原图数据立刻释放不回填
        let (rgba, width, height) = match self.store.load_image_downsampled(id, max_dim) {
            Ok(Some(data)) => data,
            _ => return None,
        };
        if width == 0 || height == 0 || rgba.len() != width * height * 4 {
            return None;
        }
        let image = egui::ColorImage::from_rgba_unmultiplied([width, height], &rgba);
        let tex = ctx.load_texture(format!("item-{id}-{width}x{height}"), image, egui::TextureOptions::LINEAR);
        // 缓存容量上限（CPU+GPU 双份内存，防长列表浏览累积）；满则整体清空，
        // 本帧已 clone 的 handle 由 egui 纹理管理器续持，无闪烁
        if cache.len() >= TEXTURE_CACHE_CAP {
            cache.clear();
        }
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
