import { findNativeDialogs, findNativeTitles } from '@star/ui/test-guards'
import { describe, expect, it } from 'vitest'

const files = import.meta.glob('/src/**/*.{ts,tsx}', { query: '?raw', import: 'default', eager: true }) as Record<string, string>

describe('界面规则', () => {
  it('扫描到了源码', () => {
    expect(Object.keys(files).length).toBeGreaterThan(10)
  })
  it('不使用浏览器自带的 confirm/alert/prompt', () => {
    expect(findNativeDialogs(files)).toEqual([])
  })
  it('不使用原生 title 提示', () => {
    expect(findNativeTitles(files)).toEqual([])
  })
})
