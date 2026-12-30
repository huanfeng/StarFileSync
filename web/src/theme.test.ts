/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { configureTheme, initAccent, initTheme, setAccent, setTheme } from '@star/ui'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { STORAGE_PREFIX } from './lib/brand'

const html = document.documentElement
/** 执行 index.html 引用的首帧脚本 */
const runInitScript = () => new Function(readFileSync('public/theme-init.js', 'utf8'))()

beforeEach(() => {
  localStorage.clear()
  html.className = ''
  html.removeAttribute('data-accent')
})
afterEach(() => vi.unstubAllGlobals())

describe('主题', () => {
  it('跟随系统：matchMedia 变化时切换 dark 类', () => {
    let listener: (() => void) | null = null
    const mq = {
      matches: false,
      addEventListener: (_: string, fn: () => void) => (listener = fn),
      removeEventListener: () => {},
    }
    vi.stubGlobal('matchMedia', () => mq)
    configureTheme({ storagePrefix: STORAGE_PREFIX })
    setTheme('system')
    initTheme()
    expect(html).not.toHaveClass('dark')
    mq.matches = true
    listener!()
    expect(html).toHaveClass('dark')
  })

  it('首帧脚本与应用使用同一存储前缀', () => {
    configureTheme({ storagePrefix: STORAGE_PREFIX })
    setTheme('dark')
    html.className = ''
    runInitScript()
    expect(html).toHaveClass('dark')
    setTheme('system')
  })
})

describe('默认主题色', () => {
  /** 模拟打开一次页面：首帧脚本 → 入口 */
  function open() {
    html.removeAttribute('data-accent')
    runInitScript()
    configureTheme({ storagePrefix: STORAGE_PREFIX })
    initAccent()
    return html.getAttribute('data-accent')
  }

  it('首次访问为青色；用户改选后（包括 starui 的默认蓝色）保持用户的选择', () => {
    expect(open()).toBe('teal')
    setAccent('rose')
    expect(open()).toBe('rose')
    setAccent('blue')
    expect(open()).toBeNull()
  })
})

describe('样式', () => {
  it('没有作用于所有元素、且包含 all 或 transform 的过渡（会让 Radix 浮层从左上角飞入）', () => {
    for (const file of ['src/app.css', 'node_modules/@star/ui/src/styles.css']) {
      const css = readFileSync(file, 'utf8')
      const universal = [...css.matchAll(/(?:^|[\s,}])\*\s*\{([^}]*)\}/g)].map((m) => m[1])
      for (const body of universal) expect(body).not.toMatch(/transition(-property)?:[^;]*(\ball\b|transform)/)
    }
  })
})
