/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { setTheme } from './theme'

describe('setTheme(system)', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    document.documentElement.classList.remove('dark')
  })

  it('跟随系统：matchMedia 变化时切换 dark 类', () => {
    let listener: (() => void) | null = null
    const mq = {
      matches: false,
      addEventListener: (_: string, fn: () => void) => (listener = fn),
      removeEventListener: () => {},
    }
    vi.stubGlobal('matchMedia', () => mq)
    setTheme('system')
    expect(document.documentElement.classList.contains('dark')).toBe(false)
    mq.matches = true
    listener!()
    expect(document.documentElement.classList.contains('dark')).toBe(true)
  })
})

describe('index.css', () => {
  it('全局 transition-property 不含 all 与 transform', () => {
    const css = readFileSync('src/index.css', 'utf8')
    const m = css.match(/transition-property:\s*([^;]+);/)
    expect(m).not.toBeNull()
    expect(m![1]).not.toMatch(/\ball\b|transform/)
  })
})
