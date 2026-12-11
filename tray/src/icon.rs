//! 托盘图标：代码生成的 RGBA（非预乘），青绿圆角底 + 白色环，右下角状态色点。
//!
//! - 空闲：只有底图
//! - 运行中：蓝点
//! - 有错误：红点
//! - 引擎未连接：底图变灰，加灰点

use crate::state::IconState;

pub const SIZE: u32 = 32;

type Rgb = [u8; 3];

const TEAL: Rgb = [13, 148, 136];
const GRAY: Rgb = [140, 146, 156];
const WHITE: Rgb = [255, 255, 255];
const BLUE: Rgb = [37, 99, 235];
const RED: Rgb = [220, 38, 38];
const DOT_GRAY: Rgb = [90, 96, 106];

/// 状态色点的圆心与半径（像素坐标，供测试取样）。
const DOT_CENTER: (f32, f32) = (24.5, 24.5);
const DOT_RADIUS: f32 = 6.5;

/// 生成 `SIZE×SIZE` 的 RGBA 像素。
pub fn rgba(state: IconState) -> Vec<u8> {
    let base = if state == IconState::Disconnected {
        GRAY
    } else {
        TEAL
    };
    let dot = match state {
        IconState::Idle => None,
        IconState::Running => Some(BLUE),
        IconState::Error => Some(RED),
        IconState::Disconnected => Some(DOT_GRAY),
    };
    let n = SIZE as usize;
    let mut out = vec![0u8; n * n * 4];
    for y in 0..n {
        for x in 0..n {
            let (px, py) = (x as f32 + 0.5, y as f32 + 0.5);
            // 底：圆角方块（留 1px 边）。
            let mut color = [0.0f32; 4];
            let a = coverage(-rounded_rect_sdf(px, py, 16.0, 16.0, 15.0, 6.0));
            blend(&mut color, base, a);
            // 白环：同心圆环，半径 8.5，线宽 3。
            let d = ((px - 16.0).powi(2) + (py - 16.0).powi(2)).sqrt();
            blend(&mut color, WHITE, coverage(1.5 - (d - 8.5).abs()) * a);
            if let Some(dot) = dot {
                let dd = ((px - DOT_CENTER.0).powi(2) + (py - DOT_CENTER.1).powi(2)).sqrt();
                // 先画白色描边，再画色点，让点在任何底色上都看得清。
                blend(&mut color, WHITE, coverage(DOT_RADIUS + 1.5 - dd));
                blend(&mut color, dot, coverage(DOT_RADIUS - dd));
            }
            let i = (y * n + x) * 4;
            for c in 0..4 {
                out[i + c] = (color[c] * 255.0).round().clamp(0.0, 255.0) as u8;
            }
        }
    }
    out
}

/// 有符号距离 → 覆盖率（1px 抗锯齿带）。
fn coverage(signed_inside: f32) -> f32 {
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
fn blend(dst: &mut [f32; 4], src: Rgb, a: f32) {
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

#[cfg(test)]
mod tests {
    use super::*;

    const ALL: [IconState; 4] = [
        IconState::Idle,
        IconState::Running,
        IconState::Error,
        IconState::Disconnected,
    ];

    fn px(buf: &[u8], x: usize, y: usize) -> [u8; 4] {
        let i = (y * SIZE as usize + x) * 4;
        [buf[i], buf[i + 1], buf[i + 2], buf[i + 3]]
    }

    #[test]
    fn size_matches() {
        for s in ALL {
            assert_eq!(rgba(s).len(), (SIZE * SIZE * 4) as usize);
        }
    }

    #[test]
    fn states_are_distinct() {
        for (i, a) in ALL.iter().enumerate() {
            for b in &ALL[i + 1..] {
                assert_ne!(rgba(*a), rgba(*b), "{a:?} vs {b:?}");
            }
        }
    }

    #[test]
    fn corner_is_transparent_and_body_is_teal() {
        let b = rgba(IconState::Idle);
        assert_eq!(px(&b, 0, 0)[3], 0);
        assert_eq!(px(&b, 4, 16), [TEAL[0], TEAL[1], TEAL[2], 255]);
    }

    #[test]
    fn dot_color_follows_state() {
        let (x, y) = (DOT_CENTER.0 as usize, DOT_CENTER.1 as usize);
        assert_eq!(
            px(&rgba(IconState::Error), x, y),
            [RED[0], RED[1], RED[2], 255]
        );
        assert_eq!(
            px(&rgba(IconState::Running), x, y),
            [BLUE[0], BLUE[1], BLUE[2], 255]
        );
    }
}
