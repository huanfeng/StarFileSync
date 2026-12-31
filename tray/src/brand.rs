//! 品牌图形的绘制（与 `web/public/favicon.svg` 相同的 32×32 坐标）。
//!
//! 托盘图标与 `build.rs` 生成的 exe 图标共用，因此不依赖本 crate 的其它模块。

pub type Rgb = [u8; 3];

pub const TEAL: Rgb = [26, 165, 154];
#[allow(dead_code)] // build.rs 不用
pub const GRAY: Rgb = [140, 146, 156];
pub const WHITE: Rgb = [255, 255, 255];

const STROKE: f32 = 2.4;

/// 按 `size×size` 画品牌图形，返回非预乘 RGBA。`overlay` 在每个像素上追加绘制，坐标为 32 格。
pub fn render(size: u32, base: Rgb, overlay: impl Fn(&mut [f32; 4], f32, f32)) -> Vec<u8> {
    let strokes = strokes();
    let scale = size as f32 / 32.0;
    let mut out = Vec::with_capacity((size * size * 4) as usize);
    for y in 0..size {
        for x in 0..size {
            let (px, py) = ((x as f32 + 0.5) / scale, (y as f32 + 0.5) / scale);
            let mut color = [0.0f32; 4];
            let bg = coverage(-rounded_rect_sdf(px, py, 16.0, 16.0, 16.0, 7.0) * scale);
            blend(&mut color, base, bg);
            let d = strokes
                .iter()
                .map(|s| segment_distance((px, py), s.0, s.1))
                .fold(f32::MAX, f32::min);
            blend(&mut color, WHITE, coverage((STROKE / 2.0 - d) * scale) * bg);
            overlay(&mut color, px, py);
            out.extend(color.map(|c| (c * 255.0).round().clamp(0.0, 255.0) as u8));
        }
    }
    out
}

type Point = (f32, f32);

/// 两条圆弧（拆成短线段）与两个箭头。下半部分是上半部分绕中心旋转 180°。
fn strokes() -> Vec<(Point, Point)> {
    // 半径 7.5、从 (9,14) 顺时针到 (22,10.5) 的弧：圆心由两端点与半径求得。
    let (a, b, r) = ((9.0f32, 14.0f32), (22.0f32, 10.5f32), 7.5f32);
    let (dx, dy) = (b.0 - a.0, b.1 - a.1);
    let half = (dx * dx + dy * dy).sqrt() / 2.0;
    let h = (r * r - half * half).max(0.0).sqrt();
    let c = (
        (a.0 + b.0) / 2.0 - dy / (2.0 * half) * h,
        (a.1 + b.1) / 2.0 + dx / (2.0 * half) * h,
    );
    let start = (a.1 - c.1).atan2(a.0 - c.0);
    let mut sweep = (b.1 - c.1).atan2(b.0 - c.0) - start;
    if sweep < 0.0 {
        sweep += std::f32::consts::TAU;
    }
    const N: usize = 24;
    let at = |i: usize| {
        let t = start + sweep * i as f32 / N as f32;
        (c.0 + r * t.cos(), c.1 + r * t.sin())
    };
    let mut top: Vec<_> = (0..N).map(|i| (at(i), at(i + 1))).collect();
    top.push(((23.0, 7.0), (23.0, 11.0)));
    top.push(((23.0, 11.0), (19.0, 11.0)));
    let turn = |p: Point| (32.0 - p.0, 32.0 - p.1);
    let bottom: Vec<_> = top.iter().map(|s| (turn(s.0), turn(s.1))).collect();
    top.extend(bottom);
    top
}

fn segment_distance(p: Point, a: Point, b: Point) -> f32 {
    let (abx, aby) = (b.0 - a.0, b.1 - a.1);
    let len2 = abx * abx + aby * aby;
    let t = (((p.0 - a.0) * abx + (p.1 - a.1) * aby) / len2.max(1e-6)).clamp(0.0, 1.0);
    let (dx, dy) = (p.0 - a.0 - abx * t, p.1 - a.1 - aby * t);
    (dx * dx + dy * dy).sqrt()
}

/// 有符号距离 → 覆盖率（1px 抗锯齿带）。
pub fn coverage(signed_inside: f32) -> f32 {
    (signed_inside + 0.5).clamp(0.0, 1.0)
}

/// 圆角矩形的有符号距离（外正内负）。
fn rounded_rect_sdf(px: f32, py: f32, cx: f32, cy: f32, half: f32, r: f32) -> f32 {
    let qx = (px - cx).abs() - (half - r);
    let qy = (py - cy).abs() - (half - r);
    let outside = (qx.max(0.0).powi(2) + qy.max(0.0).powi(2)).sqrt();
    outside + qx.max(qy).min(0.0) - r
}

/// 把颜色按覆盖率叠到 `dst`（非预乘 RGBA，0..1）。
pub fn blend(dst: &mut [f32; 4], src: Rgb, a: f32) {
    if a <= 0.0 {
        return;
    }
    let out_a = a + dst[3] * (1.0 - a);
    for c in 0..3 {
        let s = src[c] as f32 / 255.0;
        dst[c] = (s * a + dst[c] * dst[3] * (1.0 - a)) / out_a;
    }
    dst[3] = out_a;
}
