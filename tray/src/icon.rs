//! 托盘图标：品牌图形（青绿圆角底 + 白色双向箭头，与网页图标一致）加右下角状态色点。
//!
//! - 空闲：只有品牌图形
//! - 运行中：蓝点
//! - 有错误：红点
//! - 引擎未连接：底色变灰，加灰点

use crate::brand::{self, blend, coverage, Rgb, GRAY, TEAL, WHITE};
use crate::state::IconState;

pub const SIZE: u32 = 32;

const BLUE: Rgb = [37, 99, 235];
const RED: Rgb = [220, 38, 38];
const DOT_GRAY: Rgb = [90, 96, 106];

/// 状态色点的圆心与半径（像素坐标，供测试取样）。
const DOT_CENTER: (f32, f32) = (24.5, 24.5);
const DOT_RADIUS: f32 = 6.5;

/// 生成 `SIZE×SIZE` 的 RGBA 像素（非预乘）。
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
    brand::render(SIZE, base, |color, px, py| {
        if let Some(dot) = dot {
            let d = ((px - DOT_CENTER.0).powi(2) + (py - DOT_CENTER.1).powi(2)).sqrt();
            // 先画白色描边，再画色点，让点在任何底色上都看得清。
            blend(color, WHITE, coverage(DOT_RADIUS + 1.5 - d));
            blend(color, dot, coverage(DOT_RADIUS - d));
        }
    })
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
        assert_eq!(px(&b, 3, 16), [TEAL[0], TEAL[1], TEAL[2], 255]);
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
