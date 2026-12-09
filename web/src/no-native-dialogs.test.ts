import { describe, expect, it } from 'vitest'

// 取所有非测试源码的原文
const sources = import.meta.glob(['./**/*.{ts,tsx}', '!./**/*.test.{ts,tsx}'], {
  query: '?raw',
  import: 'default',
  eager: true,
}) as Record<string, string>

describe('不使用浏览器原生对话框', () => {
  it('源码中没有 window.confirm、window.alert 以及传字符串的裸 confirm 和 alert 调用', () => {
    expect(Object.keys(sources).length).toBeGreaterThan(10)
    const bad: string[] = []
    for (const [file, text] of Object.entries(sources)) {
      text.split('\n').forEach((line, i) => {
        if (/^\s*(\/\/|\*|\/\*)/.test(line)) return
        // useConfirm 的 confirm({…}) 传对象，不算原生对话框
        if (/window\.(confirm|alert)\(|(^|[^.\w])(confirm|alert)\(\s*[`'"]/.test(line)) {
          bad.push(`${file}:${i + 1}: ${line.trim()}`)
        }
      })
    }
    expect(bad).toEqual([])
  })
})
