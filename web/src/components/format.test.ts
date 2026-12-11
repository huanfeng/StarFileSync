import { describe, expect, it } from 'vitest'
import { formatTime } from './format'

describe('formatTime', () => {
  it('固定为 24 小时制 YYYY-MM-DD HH:mm:ss', () => {
    const d = new Date(2026, 11, 11, 1, 47, 10) // 本地时间
    expect(formatTime(d.toISOString())).toBe('2026-12-11 01:47:10')
    expect(formatTime(new Date(2026, 0, 2, 13, 5, 9).toISOString())).toBe('2026-01-02 13:05:09')
  })
  it('空值与非法值', () => {
    expect(formatTime(null)).toBe('-')
    expect(formatTime('abc')).toBe('abc')
  })
})
